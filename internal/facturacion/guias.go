package facturacion

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"contabb/internal/contab"
	"contabb/internal/localization/pe/cpe"
	"contabb/internal/localization/pe/gre"
	"contabb/internal/localization/pe/nubefact"
	"contabb/internal/localization/pe/see"
	"contabb/internal/localization/pe/sunatapi"
)

// CanalGuias sends guías de remisión to SUNAT, directly or through an OSE.
type CanalGuias interface {
	EmitirGuia(ctx context.Context, g *gre.Guia) (Resultado, error)
	// ConsultarGuia reads SUNAT's answer: by the ticket of the sending
	// (direct channel) or by the guía's number (OSE).
	ConsultarGuia(ctx context.Context, g *gre.Guia, ticket string) (Resultado, error)
}

func (s *Service) canalGuiasReal(ctx context.Context, c Config) (CanalGuias, error) {
	switch c.Canal {
	case "nubefact":
		k, err := s.canalReal(c)
		if err != nil {
			return nil, err
		}
		return k.(canalNubefact), nil
	case "sunat":
		k, err := s.canalSunat(c)
		if err != nil {
			return nil, err
		}
		cr, err := s.credencialesAPI(ctx, c.EmpresaID)
		if err != nil {
			return nil, err
		}
		return canalGuiaSunat{canalSunat: k.(canalSunat), api: s.api, cr: cr, beta: c.Ambiente != "produccion"}, nil
	}
	return nil, contab.ValidationError{"configure el canal de envío de la empresa (Facturación > Configuración)"}
}

func (n canalNubefact) EmitirGuia(ctx context.Context, g *gre.Guia) (Resultado, error) {
	r, err := n.c.GenerarGuia(ctx, g)
	return resultadoNubefact(r), err
}

func (n canalNubefact) ConsultarGuia(ctx context.Context, g *gre.Guia, ticket string) (Resultado, error) {
	r, err := n.c.ConsultarGuia(ctx, g.Serie, g.Numero)
	return resultadoNubefact(r), err
}

// canalGuiaSunat sends guías to SUNAT's REST API: it signs them with the
// company's certificate and authenticates with the API client and the
// secondary SOL user.
type canalGuiaSunat struct {
	canalSunat
	api  *sunatapi.Cliente
	cr   sunatapi.Credenciales
	beta bool
}

func (k canalGuiaSunat) EmitirGuia(ctx context.Context, g *gre.Guia) (Resultado, error) {
	doc, err := see.XMLGuia(k.emisor, g)
	if err != nil {
		return Resultado{}, contab.ValidationError{err.Error()}
	}
	firmado, hash, err := see.Firmar(doc, k.cert)
	if err != nil {
		return Resultado{}, err
	}
	nombre := see.NombreGuia(k.emisor.RUC, g)
	z, err := see.Zip(nombre, firmado)
	if err != nil {
		return Resultado{}, err
	}
	api, err := k.api.GRE(ctx, k.cr, k.beta)
	if err != nil {
		return Resultado{}, errorSUNAT(err)
	}
	ticket, err := api.Enviar(ctx, nombre, z)
	if err != nil {
		return Resultado{}, errorSUNAT(err)
	}
	res := Resultado{Estado: Pendiente, Ticket: ticket, Descripcion: "SUNAT recibió la guía con el ticket " + ticket + " y aún la procesa",
		Respuesta: map[string]string{"ticket": ticket}}
	// SUNAT usually answers within seconds; otherwise it is checked later
	for i := 0; i < 3; i++ {
		select {
		case <-ctx.Done():
			i = 3
			continue
		case <-time.After(k.api.Espera):
		}
		e, err := api.Consultar(ctx, ticket)
		if err != nil {
			break
		}
		if e.Codigo != sunatapi.GREEnProceso {
			res = resultadoGRE(e, ticket)
			break
		}
	}
	res.XMLFirmado, res.Hash = firmado, hash
	return res, nil
}

func (k canalGuiaSunat) ConsultarGuia(ctx context.Context, g *gre.Guia, ticket string) (Resultado, error) {
	if ticket == "" {
		return Resultado{}, contab.ValidationError{"la guía no tiene ticket de SUNAT"}
	}
	api, err := k.api.GRE(ctx, k.cr, k.beta)
	if err != nil {
		return Resultado{}, errorSUNAT(err)
	}
	e, err := api.Consultar(ctx, ticket)
	if err != nil {
		return Resultado{}, errorSUNAT(err)
	}
	return resultadoGRE(e, ticket), nil
}

// resultadoGRE reads the answer of a ticket. An error without CDR below
// 2000 means SUNAT did not process the guía: it goes back to draft, with
// its number, to be corrected and sent again.
func resultadoGRE(e sunatapi.EstadoGRE, ticket string) Resultado {
	res := Resultado{Ticket: ticket, Respuesta: map[string]string{"ticket": ticket, "codRespuesta": e.Codigo, "error": e.Error, "mensaje": e.Motivo}}
	switch {
	case e.Codigo == sunatapi.GREEnProceso:
		res.Estado, res.Descripcion = Pendiente, "SUNAT aún procesa la guía (ticket "+ticket+")"
	case len(e.CDR) > 0:
		cdr, err := see.LeerCDR(e.CDR)
		if err != nil {
			res.Estado, res.Descripcion = Pendiente, "SUNAT respondió con un CDR ilegible ("+err.Error()+"); consulte de nuevo"
			return res
		}
		res.CDRZip, res.Codigo, res.QR = cdr.Zip, cdr.Codigo, cdr.Enlace
		res.Descripcion = strings.TrimSpace(cdr.Descripcion + " " + strings.Join(cdr.Notas, " "))
		res.Estado = Rechazado
		if e.Codigo == sunatapi.GREAceptado && cdr.Aceptado() {
			res.Estado = Aceptado
		}
	case e.Codigo == sunatapi.GREAceptado:
		res.Estado, res.Descripcion = Pendiente, "SUNAT aceptó la guía pero aún no entrega el CDR; consulte de nuevo"
	default:
		n, _ := strconv.Atoi(e.Error)
		res.Codigo, res.Descripcion = e.Error, e.Motivo
		if n >= 2000 && n < 4000 {
			res.Estado = Rechazado
		} else {
			res.Estado = Borrador
			res.Descripcion = strings.TrimSpace("SUNAT no procesó la guía: " + e.Motivo + ". Corríjala y vuelva a emitirla.")
		}
	}
	return res
}

// DocGuia is a stored guía de remisión.
type DocGuia struct {
	ID                  int64
	Estado              string
	Canal               string
	Ambiente            string // beta or produccion, once sent
	Datos               gre.Guia
	PDF, XML, CDR       string // OSE links
	QR                  string // SUNAT's address of the guía
	Codigo, Descripcion string
	Ticket              string
	MotivoBaja          string
	Hash                string
	TieneXML, TieneCDR  bool
	CPEID               int64 // voucher it was made from
	OrdenID             int64 // sales order it delivers
	Creado              time.Time
}

func (d DocGuia) Editable() bool { return d.Estado == Borrador }

// EsPrueba tells a guía sent to the test environment.
func (d DocGuia) EsPrueba() bool { return d.Ambiente == "beta" }

// GuiaNueva is an empty guía with the company's defaults: it leaves from
// the fiscal address, today, in the issuer's own vehicle.
func (s *Service) GuiaNueva(ctx context.Context, empresa int) gre.Guia {
	hoy := time.Now().In(zonaPeru).Format("2006-01-02")
	g := gre.Guia{FechaEmision: hoy, FechaTraslado: hoy, Motivo: "01", Modalidad: gre.Privado, UnidadPeso: "KGM",
		DestinatarioTipoDoc: "6", Conductor: gre.Conductor{TipoDoc: "1"}, Items: []gre.Item{{Unidad: "NIU"}}}
	if cfg, err := s.Config(ctx, empresa); err == nil {
		g.Partida = gre.Punto{Ubigeo: cfg.Ubigeo, Direccion: cfg.Direccion}
		if cfg.Establecimiento != "0000" {
			g.Partida.Establecimiento = cfg.Establecimiento
		}
	}
	return g
}

// GuiaDesdeCPE is a new guía for the goods of an issued invoice or sales
// slip, addressed to its customer.
func (s *Service) GuiaDesdeCPE(ctx context.Context, empresa int, cpeID int64) (gre.Guia, error) {
	d, err := s.Documento(ctx, empresa, cpeID)
	if err != nil {
		return gre.Guia{}, err
	}
	v := d.Datos
	if v.Numero == 0 || (v.Tipo != cpe.Factura && v.Tipo != cpe.Boleta) {
		return gre.Guia{}, contab.ValidationError{"la guía se genera desde una factura o boleta emitida"}
	}
	g := s.GuiaNueva(ctx, empresa)
	g.DestinatarioTipoDoc, g.DestinatarioDoc, g.DestinatarioNombre = v.ClienteTipoDoc, v.ClienteDoc, v.ClienteNombre
	g.DestinatarioEmail = v.ClienteEmail
	if g.DestinatarioTipoDoc == "-" {
		g.DestinatarioTipoDoc, g.DestinatarioDoc = "1", ""
	}
	g.Llegada.Direccion = v.ClienteDireccion
	g.Documentos = []gre.Documento{{Tipo: v.Tipo, Numero: fmt.Sprintf("%s-%d", v.Serie, v.Numero)}}
	g.Items = nil
	for _, it := range v.Items {
		if it.AnticipoRegularizacion {
			continue
		}
		g.Items = append(g.Items, gre.Item{Codigo: it.Producto, CodigoSunat: it.CodigoSunat, Descripcion: it.Descripcion,
			Unidad: it.Unidad, Cantidad: it.Cantidad, Series: it.Series})
	}
	return g, nil
}

func (s *Service) rucEmpresa(ctx context.Context, empresa int) (string, error) {
	var ruc string
	err := s.pool.QueryRow(ctx, `SELECT ruc FROM empresas WHERE id=$1`, empresa).Scan(&ruc)
	return ruc, err
}

// GuardarGuia validates and stores a draft; id 0 creates it, linked to the
// voucher cpeID when it was made from one.
func (s *Service) GuardarGuia(ctx context.Context, empresa, usuario int, id, cpeID int64, g gre.Guia) (int64, error) {
	return s.GuardarGuiaOrden(ctx, empresa, usuario, id, cpeID, 0, g)
}

// GuardarGuiaOrden is GuardarGuia for a guía that may deliver a sales
// order: the items with linea_orden deliver those lines, up to what is
// still to be delivered. A draft keeps the order it was created for.
func (s *Service) GuardarGuiaOrden(ctx context.Context, empresa, usuario int, id, cpeID, ordenID int64, g gre.Guia) (int64, error) {
	ruc, err := s.rucEmpresa(ctx, empresa)
	if err != nil {
		return 0, err
	}
	if err := gre.Validar(&g, ruc); err != nil {
		return 0, err
	}
	if id != 0 {
		var ref *int64
		s.pool.QueryRow(ctx, `SELECT orden_id FROM guias WHERE id=$1 AND empresa_id=$2`, id, empresa).Scan(&ref)
		ordenID = 0
		if ref != nil {
			ordenID = *ref
		}
	}
	if err := s.validarEntrega(ctx, empresa, id, ordenID, g.Items); err != nil {
		return 0, err
	}
	if err := s.validarSeriesGuia(ctx, empresa, id, cpeID, ordenID, &g, false); err != nil {
		return 0, err
	}
	var activa bool
	if err := s.pool.QueryRow(ctx, `SELECT activo FROM series WHERE empresa_id=$1 AND serie=$2 AND tipo=$3`, empresa, g.Serie, gre.Remitente).
		Scan(&activa); err != nil || !activa {
		return 0, contab.ValidationError{"la serie " + g.Serie + " no está habilitada para guías de remisión"}
	}
	if id != 0 {
		var estado, serie string
		var numero *int
		if err := s.pool.QueryRow(ctx, `SELECT estado, serie, numero FROM guias WHERE id=$1 AND empresa_id=$2`, id, empresa).
			Scan(&estado, &serie, &numero); err != nil {
			return 0, contab.ValidationError{"la guía no existe"}
		}
		if estado != Borrador {
			return 0, contab.ValidationError{"solo se modifican los borradores"}
		}
		if numero != nil {
			if serie != g.Serie {
				return 0, contab.ValidationError{"el borrador ya tiene número en la serie " + serie}
			}
			g.Numero = *numero
		}
	} else {
		g.Numero = 0
	}
	g.HoraEmision = ""
	datos, err := json.Marshal(g)
	if err != nil {
		return 0, err
	}
	var ref *int64
	if cpeID != 0 {
		ref = &cpeID
	}
	var orden *int64
	if ordenID != 0 {
		orden = &ordenID
	}
	if id == 0 {
		err = s.pool.QueryRow(ctx, `INSERT INTO guias (empresa_id, serie, fecha_emision, fecha_traslado, destinatario_doc, destinatario_nombre,
				datos, cpe_id, usuario_id, orden_id)
			VALUES ($1,$2,$3,$4,$5,$6,$7,(SELECT id FROM cpe WHERE id=$8 AND empresa_id=$1),$9,
				(SELECT id FROM ordenes_venta WHERE id=$10 AND empresa_id=$1)) RETURNING id`,
			empresa, g.Serie, g.FechaEmision, g.FechaTraslado, g.DestinatarioDoc, g.DestinatarioNombre, datos, ref, nullUsuario(usuario),
			orden).Scan(&id)
	} else {
		_, err = s.pool.Exec(ctx, `UPDATE guias SET serie=$3, fecha_emision=$4, fecha_traslado=$5, destinatario_doc=$6, destinatario_nombre=$7,
				datos=$8, modificado=now() WHERE id=$1 AND empresa_id=$2`,
			id, empresa, g.Serie, g.FechaEmision, g.FechaTraslado, g.DestinatarioDoc, g.DestinatarioNombre, datos)
	}
	return id, err
}

func (s *Service) Guia(ctx context.Context, empresa int, id int64) (*DocGuia, error) {
	d := &DocGuia{ID: id}
	var datos []byte
	var ref *int64
	err := s.pool.QueryRow(ctx, `SELECT estado, canal, ambiente, datos, enlace_pdf, enlace_xml, enlace_cdr, enlace_qr, sunat_codigo,
			sunat_descripcion, ticket, motivo_baja, hash, xml_firmado IS NOT NULL, cdr IS NOT NULL, cpe_id, COALESCE(orden_id, 0), creado
		FROM guias WHERE id=$1 AND empresa_id=$2`, id, empresa).
		Scan(&d.Estado, &d.Canal, &d.Ambiente, &datos, &d.PDF, &d.XML, &d.CDR, &d.QR, &d.Codigo, &d.Descripcion, &d.Ticket,
			&d.MotivoBaja, &d.Hash, &d.TieneXML, &d.TieneCDR, &ref, &d.OrdenID, &d.Creado)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, contab.ValidationError{"la guía no existe"}
	}
	if err != nil {
		return nil, err
	}
	if ref != nil {
		d.CPEID = *ref
	}
	return d, json.Unmarshal(datos, &d.Datos)
}

// FilaGuia is a guía in a list.
type FilaGuia struct {
	ID                  int64
	Serie               string
	Numero              *int
	Fecha, Traslado     time.Time
	DestinatarioDoc     string
	DestinatarioNombre  string
	Motivo              string
	Estado, Descripcion string
	PDF                 string
	Ambiente            string
}

func (s *Service) Guias(ctx context.Context, empresa, anio, mes int) ([]FilaGuia, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, serie, numero, fecha_emision, fecha_traslado, destinatario_doc, destinatario_nombre,
			datos->>'motivo', estado, sunat_descripcion, enlace_pdf, ambiente
		FROM guias WHERE empresa_id=$1 AND extract(year FROM fecha_emision)=$2 AND ($3 = 0 OR extract(month FROM fecha_emision)=$3)
		ORDER BY fecha_emision DESC, serie, numero DESC NULLS FIRST`, empresa, anio, mes)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (FilaGuia, error) {
		var f FilaGuia
		return f, r.Scan(&f.ID, &f.Serie, &f.Numero, &f.Fecha, &f.Traslado, &f.DestinatarioDoc, &f.DestinatarioNombre, &f.Motivo,
			&f.Estado, &f.Descripcion, &f.PDF, &f.Ambiente)
	})
}

// GuiasDeCPE lists the guías made from a voucher.
func (s *Service) GuiasDeCPE(ctx context.Context, empresa int, cpeID int64) ([]FilaGuia, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, serie, numero, estado FROM guias WHERE empresa_id=$1 AND cpe_id=$2 ORDER BY id`, empresa, cpeID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (FilaGuia, error) {
		var f FilaGuia
		return f, r.Scan(&f.ID, &f.Serie, &f.Numero, &f.Estado)
	})
}

// EliminarGuia deletes a draft that never got a number, or a guía sent to
// the test environment.
func (s *Service) EliminarGuia(ctx context.Context, empresa int, id int64) error {
	d, err := s.Guia(ctx, empresa, id)
	if err != nil {
		return err
	}
	if !(d.Estado == Borrador && d.Datos.Numero == 0) && !d.EsPrueba() {
		return contab.ValidationError{"solo se eliminan borradores sin número y guías emitidas en el ambiente de pruebas"}
	}
	_, err = s.pool.Exec(ctx, `DELETE FROM guias WHERE id=$1 AND empresa_id=$2`, id, empresa)
	return err
}

// EmitirGuia numbers a draft (if needed), sends it and records the answer.
func (s *Service) EmitirGuia(ctx context.Context, empresa int, id int64) (string, error) {
	cfg, err := s.Config(ctx, empresa)
	if err != nil {
		return "", err
	}
	canal, err := s.canalGuias(ctx, cfg)
	if err != nil {
		return "", err
	}
	d, err := s.Guia(ctx, empresa, id)
	if err != nil {
		return "", err
	}
	if d.Estado != Borrador {
		return "", contab.ValidationError{"la guía ya fue enviada"}
	}
	g := d.Datos
	if err := gre.Validar(&g, cfg.ruc); err != nil { // the rules may have changed since it was saved
		return "", err
	}
	if err := s.validarSeriesGuia(ctx, empresa, id, d.CPEID, d.OrdenID, &g, true); err != nil {
		return "", err
	}
	if g.Numero == 0 {
		// numbering is committed before sending, so a number is never given twice
		err := s.pool.QueryRow(ctx, `UPDATE series SET ultimo = ultimo + 1 WHERE empresa_id=$1 AND serie=$2 AND tipo=$3 AND activo RETURNING ultimo`,
			empresa, g.Serie, gre.Remitente).Scan(&g.Numero)
		if err != nil {
			return "", contab.ValidationError{"la serie " + g.Serie + " no está habilitada"}
		}
	}
	g.HoraEmision = time.Now().In(zonaPeru).Format("15:04:05")
	datos, _ := json.Marshal(g)
	if _, err := s.pool.Exec(ctx, `UPDATE guias SET numero=$3, datos=$4, ambiente=$5, modificado=now() WHERE id=$1 AND empresa_id=$2`,
		id, empresa, g.Numero, datos, cfg.Ambiente); err != nil {
		return "", err
	}
	res, err := canal.EmitirGuia(ctx, &g)
	if err != nil {
		var ne *nubefact.Error
		if errors.As(err, &ne) && ne.Duplicado() {
			// a previous attempt reached NUBEFACT: read its state instead
			res, err = canal.ConsultarGuia(ctx, &g, "")
		}
		if err != nil {
			s.pool.Exec(ctx, `UPDATE guias SET sunat_descripcion=$3, modificado=now() WHERE id=$1 AND empresa_id=$2`, id, empresa, err.Error())
			return "", fmt.Errorf("no se emitió: %w", err)
		}
	}
	if err := s.registrarGuia(ctx, empresa, id, cfg.Canal, res); err != nil {
		return "", err
	}
	return avisoGuia(res), nil
}

func avisoGuia(res Resultado) string {
	switch res.Estado {
	case Aceptado:
		return "SUNAT aceptó la guía de remisión."
	case Rechazado:
		return "SUNAT rechazó la guía: " + res.Descripcion
	case Borrador:
		return res.Descripcion
	}
	return "SUNAT aún no responde; consulte el estado en unos minutos."
}

func (s *Service) registrarGuia(ctx context.Context, empresa int, id int64, canal string, r Resultado) error {
	raw, _ := json.Marshal(r.Respuesta)
	_, err := s.pool.Exec(ctx, `UPDATE guias SET estado=$3, canal=$4, respuesta=$5, enlace_pdf=COALESCE(NULLIF($6,''), enlace_pdf),
			enlace_xml=COALESCE(NULLIF($7,''), enlace_xml), enlace_cdr=COALESCE(NULLIF($8,''), enlace_cdr),
			enlace_qr=COALESCE(NULLIF($9,''), enlace_qr), sunat_codigo=$10, sunat_descripcion=$11,
			ticket=COALESCE(NULLIF($12,''), ticket), xml_firmado=COALESCE($13, xml_firmado), cdr=COALESCE($14, cdr),
			hash=COALESCE(NULLIF($15,''), hash), modificado=now()
		WHERE id=$1 AND empresa_id=$2`, id, empresa, r.Estado, canal, raw, r.PDF, r.XML, r.CDR, r.QR, r.Codigo, r.Descripcion,
		r.Ticket, r.XMLFirmado, r.CDRZip, r.Hash)
	return err
}

// ConsultarGuia refreshes the state of a sent guía.
func (s *Service) ConsultarGuia(ctx context.Context, empresa int, id int64) (string, error) {
	d, err := s.Guia(ctx, empresa, id)
	if err != nil {
		return "", err
	}
	if d.Estado == Borrador || d.Datos.Numero == 0 {
		return "", contab.ValidationError{"la guía no fue enviada"}
	}
	if d.Estado == Anulado {
		return "", contab.ValidationError{"la guía está anulada"}
	}
	cfg, err := s.Config(ctx, empresa)
	if err != nil {
		return "", err
	}
	canal, err := s.canalGuias(ctx, cfg)
	if err != nil {
		return "", err
	}
	g := d.Datos
	res, err := canal.ConsultarGuia(ctx, &g, d.Ticket)
	if err != nil {
		return "", err
	}
	if err := s.registrarGuia(ctx, empresa, id, d.Canal, res); err != nil {
		return "", err
	}
	return avisoGuia(res), nil
}

// AnularGuia records that a guía was cancelled. SUNAT has no web service
// for it: the issuer does it in SUNAT Operaciones en Línea before the
// transfer starts, and contabb keeps the reason.
func (s *Service) AnularGuia(ctx context.Context, empresa int, id int64, motivo string) error {
	motivo = strings.ToUpper(strings.TrimSpace(motivo))
	if motivo == "" || len(motivo) > 100 {
		return contab.ValidationError{"indique el motivo de la anulación (hasta 100 caracteres)"}
	}
	d, err := s.Guia(ctx, empresa, id)
	if err != nil {
		return err
	}
	if d.Estado != Aceptado && d.Estado != Pendiente {
		return contab.ValidationError{"solo se anulan guías aceptadas"}
	}
	_, err = s.pool.Exec(ctx, `UPDATE guias SET estado='anulado', motivo_baja=$3, modificado=now() WHERE id=$1 AND empresa_id=$2`,
		id, empresa, motivo)
	return err
}

// ArchivoGuia returns the signed XML or the CDR kept for a guía.
func (s *Service) ArchivoGuia(ctx context.Context, empresa int, id int64, cual string) ([]byte, string, error) {
	col, ext := "xml_firmado", ".xml"
	if cual == "cdr" {
		col, ext = "cdr", ".zip"
	}
	var data []byte
	var serie, ruc string
	var numero *int
	err := s.pool.QueryRow(ctx, `SELECT `+col+`, g.serie, g.numero, e.ruc FROM guias g JOIN empresas e ON e.id=g.empresa_id
		WHERE g.id=$1 AND g.empresa_id=$2`, id, empresa).Scan(&data, &serie, &numero, &ruc)
	if err != nil || data == nil || numero == nil {
		return nil, "", contab.ValidationError{"el archivo no existe"}
	}
	nombre := fmt.Sprintf("%s-%s-%s-%d", ruc, gre.Remitente, serie, *numero)
	if cual == "cdr" {
		nombre = "R-" + nombre
	}
	return data, nombre + ext, nil
}

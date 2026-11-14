package facturacion

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"contabb/internal/contab"
	"contabb/internal/localization/pe/cpe"
	"contabb/internal/localization/pe/nubefact"
	"contabb/internal/localization/pe/see"
)

// Voucher states.
const (
	Borrador      = "borrador"
	Firmado       = "firmado"   // direct channel: numbered and signed, to be sent within SUNAT's term
	Pendiente     = "pendiente" // received by the OSE, SUNAT has not answered yet
	Aceptado      = "aceptado"
	Rechazado     = "rechazado"
	BajaPendiente = "baja_pendiente"
	Anulado       = "anulado"
)

// Resultado is a channel answer, reduced to what contabb keeps.
type Resultado struct {
	Estado              string // Pendiente, Aceptado, Rechazado (or Anulado / BajaPendiente for cancellations)
	PDF, XML, CDR       string
	Codigo, Descripcion string
	Respuesta           any    // full answer, stored as JSON
	XMLFirmado, CDRZip  []byte // direct channel: contabb keeps the signed XML and the CDR
	Hash                string
	Ticket              string // cancellation sent as a summary, or a guía: query it later
	QR                  string // guía: SUNAT's address printed as a QR code
}

// Canal sends vouchers to SUNAT, directly or through an OSE.
type Canal interface {
	Emitir(ctx context.Context, v *cpe.Comprobante) (Resultado, error)
	Consultar(ctx context.Context, tipo, serie string, numero int) (Resultado, error)
	// Anular requests a cancellation; idBaja names it when the channel
	// sends it as a summary (RA-AAAAMMDD-n, RC-AAAAMMDD-n).
	Anular(ctx context.Context, v *cpe.Comprobante, motivo, idBaja string) (Resultado, error)
	ConsultarAnulacion(ctx context.Context, v *cpe.Comprobante, ticket string) (Resultado, error)
}

func (s *Service) canalReal(c Config) (Canal, error) {
	switch c.Canal {
	case "nubefact":
		if c.NubefactRuta == "" || c.token == "" {
			return nil, contab.ValidationError{"falta la ruta o el token de NUBEFACT en la configuración de facturación"}
		}
		return canalNubefact{nubefact.New(c.NubefactRuta, c.token)}, nil
	case "sunat":
		return s.canalSunat(c)
	}
	return nil, contab.ValidationError{"configure el canal de envío de la empresa (Facturación > Configuración)"}
}

type canalNubefact struct{ c *nubefact.Client }

func resultadoNubefact(r nubefact.Respuesta) Resultado {
	out := Resultado{Estado: Pendiente, PDF: r.EnlacePDF, XML: r.EnlaceXML, CDR: r.EnlaceCDR, Codigo: r.SunatCodigo, Respuesta: r,
		Descripcion: strings.TrimSpace(r.SunatDescripcion + " " + r.SunatNota + " " + r.SunatErrorSOAP)}
	switch {
	case r.AceptadaPorSunat:
		out.Estado = Aceptado
	case r.Rechazada():
		out.Estado = Rechazado
	}
	return out
}

func (n canalNubefact) Emitir(ctx context.Context, v *cpe.Comprobante) (Resultado, error) {
	r, err := n.c.Generar(ctx, v)
	return resultadoNubefact(r), err
}

func (n canalNubefact) Consultar(ctx context.Context, tipo, serie string, numero int) (Resultado, error) {
	r, err := n.c.Consultar(ctx, tipo, serie, numero)
	res := resultadoNubefact(r)
	if r.Anulado {
		res.Estado = Anulado
	}
	return res, err
}

func (n canalNubefact) Anular(ctx context.Context, v *cpe.Comprobante, motivo, idBaja string) (Resultado, error) {
	r, err := n.c.Anular(ctx, v.Tipo, v.Serie, v.Numero, motivo)
	return resultadoBaja(r), err
}

func (n canalNubefact) ConsultarAnulacion(ctx context.Context, v *cpe.Comprobante, ticket string) (Resultado, error) {
	r, err := n.c.ConsultarAnulacion(ctx, v.Tipo, v.Serie, v.Numero)
	return resultadoBaja(r), err
}

func resultadoBaja(r nubefact.Respuesta) Resultado {
	res := resultadoNubefact(r)
	switch res.Estado {
	case Aceptado:
		res.Estado = Anulado
	case Pendiente:
		res.Estado = BajaPendiente
	}
	return res
}

// Documento is a stored voucher.
type Documento struct {
	ID            int64
	Estado        string
	Canal         string
	Datos         cpe.Comprobante
	PDF, XML, CDR string
	Codigo        string
	Descripcion   string
	MotivoBaja    string
	TicketBaja    string
	IDBaja        string
	Hash          string
	TieneXML      bool // signed XML kept by contabb (direct channel)
	TieneCDR      bool
	ComprobanteID int64 // provision entry
	Creado        time.Time
	Ambiente      string    // beta or produccion, once sent
	Programado    time.Time // scheduled sending of a draft (zero: none)
	CorreoEnviado time.Time // last time it was mailed (zero: never)
	CorreoDestino string
}

func (d Documento) Editable() bool { return d.Estado == Borrador }

// EsPrueba tells a voucher sent to the test environment: it is worthless
// before SUNAT, so it can be deleted.
func (d Documento) EsPrueba() bool { return d.Ambiente == "beta" }

// Guardar computes, validates and stores a draft; id 0 creates it.
func (s *Service) Guardar(ctx context.Context, empresa, usuario int, id int64, v cpe.Comprobante) (int64, error) {
	if err := s.validarSeriesCPE(ctx, empresa, id, &v, false); err != nil {
		return 0, err
	}
	if p, ok := s.tasaReferencia(ctx, empresa, v); ok {
		v.PorcentajeIGV = p // a note changes a sale at the rate it was made
	}
	if err := cpe.Calcular(&v); err != nil {
		return 0, err
	}
	if err := cpe.Validar(&v); err != nil {
		return 0, err
	}
	// only the accounts typed on the items: the default one is checked by the setup
	if err := s.validarCuentasVentas(ctx, empresa, Config{}, v); err != nil {
		return 0, err
	}
	var activa bool
	if err := s.pool.QueryRow(ctx, `SELECT activo FROM series WHERE empresa_id=$1 AND serie=$2 AND tipo=$3`, empresa, v.Serie, v.Tipo).Scan(&activa); err != nil || !activa {
		return 0, contab.ValidationError{fmt.Sprintf("la serie %s no está habilitada para %s", v.Serie, strings.ToLower(cpe.NombreTipo[v.Tipo]))}
	}
	if id != 0 {
		var estado, serie string
		var numero *int
		if err := s.pool.QueryRow(ctx, `SELECT estado, serie, numero FROM cpe WHERE id=$1 AND empresa_id=$2`, id, empresa).Scan(&estado, &serie, &numero); err != nil {
			return 0, contab.ValidationError{"el comprobante no existe"}
		}
		if estado != Borrador {
			return 0, contab.ValidationError{"solo se modifican los borradores"}
		}
		if numero != nil {
			if serie != v.Serie {
				return 0, contab.ValidationError{"el borrador ya tiene número en la serie " + serie}
			}
			v.Numero = *numero
		}
	} else {
		v.Numero = 0
	}
	datos, err := json.Marshal(v)
	if err != nil {
		return 0, err
	}
	if id == 0 {
		err = s.pool.QueryRow(ctx, `INSERT INTO cpe (empresa_id, tipo, serie, fecha_emision, cliente_doc, cliente_nombre, moneda, total, datos, usuario_id)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) RETURNING id`, empresa, v.Tipo, v.Serie, v.FechaEmision, v.ClienteDoc, v.ClienteNombre,
			v.Moneda, v.Totales.Total, datos, nullUsuario(usuario)).Scan(&id)
	} else {
		_, err = s.pool.Exec(ctx, `UPDATE cpe SET tipo=$3, serie=$4, fecha_emision=$5, cliente_doc=$6, cliente_nombre=$7, moneda=$8, total=$9,
			datos=$10, modificado=now() WHERE id=$1 AND empresa_id=$2`, id, empresa, v.Tipo, v.Serie, v.FechaEmision, v.ClienteDoc,
			v.ClienteNombre, v.Moneda, v.Totales.Total, datos)
	}
	return id, err
}

func nullUsuario(id int) *int {
	if id == 0 {
		return nil
	}
	return &id
}

func (s *Service) Documento(ctx context.Context, empresa int, id int64) (*Documento, error) {
	d := &Documento{ID: id}
	var datos []byte
	var comp *int64
	var programado, correo *time.Time
	err := s.pool.QueryRow(ctx, `SELECT estado, canal, datos, enlace_pdf, enlace_xml, enlace_cdr, sunat_codigo, sunat_descripcion, motivo_baja,
			comprobante_id, creado, hash, xml_firmado IS NOT NULL, cdr IS NOT NULL, ticket_baja, id_baja, ambiente, envio_programado,
			correo_enviado, correo_destino
		FROM cpe WHERE id=$1 AND empresa_id=$2`, id, empresa).
		Scan(&d.Estado, &d.Canal, &datos, &d.PDF, &d.XML, &d.CDR, &d.Codigo, &d.Descripcion, &d.MotivoBaja, &comp, &d.Creado,
			&d.Hash, &d.TieneXML, &d.TieneCDR, &d.TicketBaja, &d.IDBaja, &d.Ambiente, &programado, &correo, &d.CorreoDestino)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, contab.ValidationError{"el comprobante no existe"}
	}
	if err != nil {
		return nil, err
	}
	if comp != nil {
		d.ComprobanteID = *comp
	}
	if programado != nil {
		d.Programado = programado.In(zonaPeru)
	}
	if correo != nil {
		d.CorreoEnviado = correo.In(zonaPeru)
	}
	return d, json.Unmarshal(datos, &d.Datos)
}

// Fila is a voucher in a list.
type Fila struct {
	ID                        int64
	Tipo, Serie               string
	Numero                    *int
	Fecha                     time.Time
	ClienteDoc, ClienteNombre string
	Moneda, Total             string
	Estado, Descripcion       string
	PDF                       string
	SinAsiento                bool // sent, but its provision entry is missing
	Ambiente                  string
	Programado                *time.Time
}

func (s *Service) Lista(ctx context.Context, empresa, anio, mes int) ([]Fila, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, tipo, serie, numero, fecha_emision, cliente_doc, cliente_nombre, moneda, total::text, estado,
			sunat_descripcion, enlace_pdf, estado IN ('aceptado', 'pendiente') AND comprobante_id IS NULL, ambiente,
			envio_programado AT TIME ZONE 'America/Lima'
		FROM cpe WHERE empresa_id=$1 AND extract(year FROM fecha_emision)=$2 AND ($3 = 0 OR extract(month FROM fecha_emision)=$3)
		ORDER BY fecha_emision DESC, serie, numero DESC NULLS FIRST`, empresa, anio, mes)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Fila, error) {
		var f Fila
		return f, r.Scan(&f.ID, &f.Tipo, &f.Serie, &f.Numero, &f.Fecha, &f.ClienteDoc, &f.ClienteNombre, &f.Moneda, &f.Total, &f.Estado,
			&f.Descripcion, &f.PDF, &f.SinAsiento, &f.Ambiente, &f.Programado)
	})
}

// Eliminar deletes a draft that never got a number, or a voucher sent to
// the test environment together with its provision entry.
func (s *Service) Eliminar(ctx context.Context, empresa int, id int64) error {
	d, err := s.Documento(ctx, empresa, id)
	if err != nil {
		return err
	}
	if !(d.Estado == Borrador && d.Datos.Numero == 0) && !d.EsPrueba() {
		return contab.ValidationError{"solo se eliminan borradores sin número y comprobantes emitidos en el ambiente de pruebas"}
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `DELETE FROM cpe WHERE id=$1 AND empresa_id=$2`, id, empresa); err != nil {
		return err
	}
	if d.ComprobanteID != 0 { // its lines and register document go with it
		if _, err := tx.Exec(ctx, `DELETE FROM comprobantes WHERE id=$1 AND empresa_id=$2`, d.ComprobanteID, empresa); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// Emitir numbers a draft (if needed), sends it and records the answer.
// When the channel accepts it, the provision entry is posted; the
// returned notice explains anything the user should review.
func (s *Service) Emitir(ctx context.Context, empresa, usuario int, id int64) (string, error) {
	cfg, err := s.Config(ctx, empresa)
	if err != nil {
		return "", err
	}
	canal, err := s.canal(cfg)
	if err != nil {
		return "", err
	}
	d, err := s.Documento(ctx, empresa, id)
	if err != nil {
		return "", err
	}
	if d.Estado != Borrador {
		return "", contab.ValidationError{"el comprobante ya fue enviado"}
	}
	if err := s.validarSeriesCPE(ctx, empresa, id, &d.Datos, true); err != nil {
		return "", err
	}
	v, err := s.numerar(ctx, empresa, id, cfg, d.Datos)
	if err != nil {
		return "", err
	}
	res, err := canal.Emitir(ctx, &v)
	if err != nil {
		var ne *nubefact.Error
		if errors.As(err, &ne) && ne.Duplicado() {
			// a previous attempt reached NUBEFACT: read its state instead
			res, err = canal.Consultar(ctx, v.Tipo, v.Serie, v.Numero)
		}
		if err != nil {
			s.pool.Exec(ctx, `UPDATE cpe SET sunat_descripcion=$3, modificado=now() WHERE id=$1 AND empresa_id=$2`, id, empresa, err.Error())
			return "", fmt.Errorf("no se emitió: %w", err)
		}
	}
	return s.enviado(ctx, empresa, usuario, id, cfg, v, res)
}

// numerar gives a draft its number (if it has none) and records the
// environment it goes to; issuing by hand cancels a scheduled sending.
func (s *Service) numerar(ctx context.Context, empresa int, id int64, cfg Config, v cpe.Comprobante) (cpe.Comprobante, error) {
	if v.Numero == 0 {
		// numbering is committed before sending, so a number is never given twice
		err := s.pool.QueryRow(ctx, `UPDATE series SET ultimo = ultimo + 1 WHERE empresa_id=$1 AND serie=$2 AND tipo=$3 AND activo RETURNING ultimo`,
			empresa, v.Serie, v.Tipo).Scan(&v.Numero)
		if err != nil {
			return v, contab.ValidationError{"la serie " + v.Serie + " no está habilitada"}
		}
		datos, _ := json.Marshal(v)
		if _, err := s.pool.Exec(ctx, `UPDATE cpe SET numero=$3, datos=$4, modificado=now() WHERE id=$1 AND empresa_id=$2`, id, empresa, v.Numero, datos); err != nil {
			return v, err
		}
	}
	if _, err := s.pool.Exec(ctx, `UPDATE cpe SET ambiente=$3, envio_programado=NULL, programado_por=NULL WHERE id=$1 AND empresa_id=$2`,
		id, empresa, cfg.Ambiente); err != nil {
		return v, err
	}
	v.EnviarCliente = v.EnviarCliente || cfg.EnviarCliente
	if v.FormatoPDF == "" {
		v.FormatoPDF = cfg.FormatoPDF
	}
	return v, nil
}

// enviado records the channel's answer to a voucher sent and, when it is
// accepted or pending, posts its provision entry and mails the customer.
func (s *Service) enviado(ctx context.Context, empresa, usuario int, id int64, cfg Config, v cpe.Comprobante, res Resultado) (string, error) {
	if err := s.registrar(ctx, empresa, id, cfg.Canal, res); err != nil {
		return "", err
	}
	switch res.Estado {
	case Rechazado:
		return "SUNAT rechazó el comprobante: " + res.Descripcion, nil
	case Pendiente, Aceptado:
		aviso, err := s.provision(ctx, empresa, usuario, id, cfg, v, 0)
		if err != nil {
			return "", err
		}
		if res.Estado == Pendiente {
			aviso = strings.TrimSpace("SUNAT aún no responde; consulte el estado más tarde. " + aviso)
		}
		// an OSE mails the customer itself; the direct channel does it here
		if res.Estado == Aceptado && cfg.Canal == "sunat" && v.EnviarCliente && v.ClienteEmail != "" {
			if err := s.EnviarCorreo(ctx, empresa, id, v.ClienteEmail); err != nil {
				aviso = strings.TrimSpace(aviso + " " + capitalizar(err.Error()) + ".")
			} else {
				aviso = strings.TrimSpace(aviso + " Se envió al correo " + v.ClienteEmail + ".")
			}
		}
		return aviso, nil
	}
	return "", nil
}

func (s *Service) registrar(ctx context.Context, empresa int, id int64, canal string, r Resultado) error {
	raw, _ := json.Marshal(r.Respuesta)
	_, err := s.pool.Exec(ctx, `UPDATE cpe SET estado=$3, canal=$4, respuesta=$5, enlace_pdf=COALESCE(NULLIF($6,''), enlace_pdf),
			enlace_xml=COALESCE(NULLIF($7,''), enlace_xml), enlace_cdr=COALESCE(NULLIF($8,''), enlace_cdr), sunat_codigo=$9,
			sunat_descripcion=$10, xml_firmado=COALESCE($11, xml_firmado), cdr=COALESCE($12, cdr),
			hash=COALESCE(NULLIF($13,''), hash), modificado=now()
		WHERE id=$1 AND empresa_id=$2`, id, empresa, r.Estado, canal, raw, r.PDF, r.XML, r.CDR, r.Codigo, r.Descripcion,
		r.XMLFirmado, r.CDRZip, r.Hash)
	return err
}

// Consultar refreshes the state of a sent voucher (or of its cancellation).
func (s *Service) Consultar(ctx context.Context, empresa, usuario int, id int64) (string, error) {
	d, err := s.Documento(ctx, empresa, id)
	if err != nil {
		return "", err
	}
	if d.Estado == Borrador || d.Datos.Numero == 0 {
		return "", contab.ValidationError{"el comprobante no fue enviado"}
	}
	cfg, err := s.Config(ctx, empresa)
	if err != nil {
		return "", err
	}
	canal, err := s.canal(cfg)
	if err != nil {
		return "", err
	}
	v := d.Datos
	var res Resultado
	baja := d.Estado == BajaPendiente || d.Estado == Anulado
	if baja {
		res, err = canal.ConsultarAnulacion(ctx, &v, d.TicketBaja)
	} else {
		res, err = canal.Consultar(ctx, v.Tipo, v.Serie, v.Numero)
	}
	if err != nil {
		return "", err
	}
	if baja {
		if res.Estado == Rechazado { // the cancellation was rejected: the voucher stays valid
			res.Estado, res.Descripcion = Aceptado, "SUNAT rechazó la baja: "+res.Descripcion
		}
		if res.CDRZip != nil {
			if _, err := s.pool.Exec(ctx, `UPDATE cpe SET cdr_baja=$3 WHERE id=$1 AND empresa_id=$2`, id, empresa, res.CDRZip); err != nil {
				return "", err
			}
			res.CDRZip = nil // the voucher's own CDR stays as it was
		}
	}
	if err := s.registrar(ctx, empresa, id, cfg.Canal, res); err != nil {
		return "", err
	}
	switch res.Estado {
	case Rechazado, Anulado:
		if d.ComprobanteID != 0 {
			if err := s.contab.Annul(ctx, empresa, d.ComprobanteID); err != nil {
				return "Estado actualizado, pero no se pudo anular el asiento: " + err.Error(), nil
			}
		}
	case Aceptado, Pendiente:
		if d.ComprobanteID == 0 {
			return s.provision(ctx, empresa, usuario, id, cfg, v, 0)
		}
	}
	return "Estado: " + res.Estado + ". " + res.Descripcion, nil
}

// Anular requests the cancellation of an accepted voucher.
func (s *Service) Anular(ctx context.Context, empresa int, id int64, motivo string) (string, error) {
	motivo = strings.ToUpper(strings.TrimSpace(motivo))
	if motivo == "" || len(motivo) > 100 {
		return "", contab.ValidationError{"indique el motivo de la anulación (hasta 100 caracteres)"}
	}
	d, err := s.Documento(ctx, empresa, id)
	if err != nil {
		return "", err
	}
	if d.Estado != Aceptado && d.Estado != Pendiente {
		return "", contab.ValidationError{"solo se anulan comprobantes aceptados"}
	}
	cfg, err := s.Config(ctx, empresa)
	if err != nil {
		return "", err
	}
	canal, err := s.canal(cfg)
	if err != nil {
		return "", err
	}
	v := d.Datos
	idBaja := ""
	if cfg.Canal == "sunat" {
		tipo, hoy := see.TipoBaja(&v), time.Now()
		var n int
		if err := s.pool.QueryRow(ctx, `INSERT INTO correlativos_baja (empresa_id, tipo, fecha, ultimo) VALUES ($1,$2,$3,1)
			ON CONFLICT (empresa_id, tipo, fecha) DO UPDATE SET ultimo = correlativos_baja.ultimo + 1 RETURNING ultimo`,
			empresa, tipo, hoy.Format("2006-01-02")).Scan(&n); err != nil {
			return "", err
		}
		idBaja = fmt.Sprintf("%s-%s-%d", tipo, hoy.Format("20060102"), n)
	}
	res, err := canal.Anular(ctx, &v, motivo, idBaja)
	if err != nil {
		return "", err
	}
	if res.Estado == Rechazado {
		return "SUNAT rechazó la anulación: " + res.Descripcion, nil
	}
	raw, _ := json.Marshal(res.Respuesta)
	if _, err := s.pool.Exec(ctx, `UPDATE cpe SET estado=$3, motivo_baja=$4, respuesta=$5, sunat_descripcion=$6, ticket_baja=$7,
			id_baja=$8, cdr_baja=COALESCE($9, cdr_baja), modificado=now()
		WHERE id=$1 AND empresa_id=$2`, id, empresa, res.Estado, motivo, raw, res.Descripcion, res.Ticket, idBaja, res.CDRZip); err != nil {
		return "", err
	}
	if res.Estado == Anulado && d.ComprobanteID != 0 {
		if err := s.contab.Annul(ctx, empresa, d.ComprobanteID); err != nil {
			return "Comprobante anulado, pero no se pudo anular el asiento: " + err.Error(), nil
		}
	}
	if res.Estado == BajaPendiente {
		return "Anulación enviada; SUNAT la procesa con un ticket. Consulte el estado más tarde.", nil
	}
	return "Comprobante anulado.", nil
}

// Archivo returns the signed XML or the CDR kept for a voucher.
func (s *Service) Archivo(ctx context.Context, empresa int, id int64, cual string) ([]byte, string, error) {
	col, ext := "xml_firmado", ".xml"
	switch cual {
	case "cdr":
		col, ext = "cdr", ".zip"
	case "cdr_baja":
		col, ext = "cdr_baja", ".zip"
	}
	var data []byte
	var tipo, serie, idBaja string
	var numero *int
	var ruc string
	err := s.pool.QueryRow(ctx, `SELECT `+col+`, c.tipo, c.serie, c.numero, c.id_baja, e.ruc FROM cpe c JOIN empresas e ON e.id=c.empresa_id
		WHERE c.id=$1 AND c.empresa_id=$2`, id, empresa).Scan(&data, &tipo, &serie, &numero, &idBaja, &ruc)
	if err != nil || data == nil || numero == nil {
		return nil, "", contab.ValidationError{"el archivo no existe"}
	}
	nombre := fmt.Sprintf("%s-%s-%s-%d", ruc, tipo, serie, *numero)
	switch cual {
	case "cdr":
		nombre = "R-" + nombre
	case "cdr_baja":
		nombre = "R-" + ruc + "-" + idBaja
	}
	return data, nombre + ext, nil
}

package facturacion

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"contabb/internal/contab"
	"contabb/internal/localization/pe/cpe"
	"contabb/internal/localization/pe/see"
	"contabb/internal/money"
)

// Comprobantes de retención electrónicos: a withholding agent issues one
// per supplier when it pays its invoices keeping 3% of the IGV. contabb
// makes them from a paid payment batch and sends them directly to SUNAT
// with the company's certificate and secondary SOL user, whatever channel
// its other vouchers use.

// TasaRetencion is the withholding rate of the general regime (catalogue 23, 01).
const TasaRetencion = "3.00"

// Retencion is a stored comprobante de retención.
type Retencion struct {
	ID             int64
	Estado         string
	Ambiente       string
	Datos          see.Retencion
	ProgramacionID int64
	TotalRetenido  money.Amount
	TotalPagado    money.Amount
	Codigo         string // SUNAT's answer
	Descripcion    string
	Hash           string
	MotivoBaja     string
	TieneXML       bool
	TieneCDR       bool
	Creado         time.Time
}

// Numero is the series and number, or the series and "borrador".
func (r Retencion) Numero() string {
	if r.Datos.Numero == 0 {
		return r.Datos.Serie + "-borrador"
	}
	return fmt.Sprintf("%s-%d", r.Datos.Serie, r.Datos.Numero)
}

// EsPrueba tells one sent to SUNAT's test environment.
func (r Retencion) EsPrueba() bool { return r.Ambiente == "beta" }

const retencionSelect = `SELECT id, estado, ambiente, datos, COALESCE(programacion_id, 0), total_retenido, total_pagado, sunat_codigo,
		sunat_descripcion, hash, motivo_baja, xml_firmado IS NOT NULL, cdr IS NOT NULL, creado FROM retenciones`

func scanRetencion(r pgx.CollectableRow) (Retencion, error) {
	var x Retencion
	var datos []byte
	if err := r.Scan(&x.ID, &x.Estado, &x.Ambiente, &datos, &x.ProgramacionID, &x.TotalRetenido, &x.TotalPagado, &x.Codigo, &x.Descripcion,
		&x.Hash, &x.MotivoBaja, &x.TieneXML, &x.TieneCDR, &x.Creado); err != nil {
		return x, err
	}
	return x, json.Unmarshal(datos, &x.Datos)
}

// Retenciones lists the comprobantes de retención of a month (the year
// when mes is 0), newest first.
func (s *Service) Retenciones(ctx context.Context, empresa, anio, mes int) ([]Retencion, error) {
	rows, err := s.pool.Query(ctx, retencionSelect+` WHERE empresa_id=$1 AND extract(year FROM fecha)=$2 AND ($3 = 0 OR extract(month FROM fecha)=$3)
		ORDER BY fecha DESC, serie, numero DESC NULLS FIRST`, empresa, anio, mes)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanRetencion)
}

// RetencionesDePago lists those made from a payment batch.
func (s *Service) RetencionesDePago(ctx context.Context, empresa int, pago int64) ([]Retencion, error) {
	rows, err := s.pool.Query(ctx, retencionSelect+` WHERE empresa_id=$1 AND programacion_id=$2 ORDER BY id`, empresa, pago)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanRetencion)
}

func (s *Service) Retencion(ctx context.Context, empresa int, id int64) (Retencion, error) {
	rows, err := s.pool.Query(ctx, retencionSelect+` WHERE empresa_id=$1 AND id=$2`, empresa, id)
	if err != nil {
		return Retencion{}, err
	}
	r, err := pgx.CollectExactlyOneRow(rows, scanRetencion)
	if errors.Is(err, pgx.ErrNoRows) {
		return r, contab.ValidationError{"el comprobante de retención no existe"}
	}
	return r, err
}

// GenerarRetenciones makes the drafts of a paid batch: one per supplier
// with withholdings that has none yet. Each invoice is read from the
// purchase register.
func (s *Service) GenerarRetenciones(ctx context.Context, empresa, usuario int, pago int64) ([]int64, error) {
	var fecha time.Time
	var moneda string
	var pagada bool
	// the withholding is dated when the payment was posted
	err := s.pool.QueryRow(ctx, `SELECT COALESCE(c.fecha, p.fecha), p.moneda, NOT p.anulada AND c.estado IS NOT DISTINCT FROM 'V'
		FROM programaciones_pago p LEFT JOIN comprobantes c ON c.id = p.comprobante_id WHERE p.id=$1 AND p.empresa_id=$2`, pago, empresa).
		Scan(&fecha, &moneda, &pagada)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, contab.ValidationError{"la programación de pago no existe"}
	}
	if err != nil {
		return nil, err
	}
	if !pagada {
		return nil, contab.ValidationError{"el comprobante de retención se emite al pagar: registre primero el pago"}
	}
	var serie string
	s.pool.QueryRow(ctx, `SELECT serie FROM series WHERE empresa_id=$1 AND tipo=$2 AND activo ORDER BY serie LIMIT 1`, empresa, see.TipoRetencion).
		Scan(&serie)
	if serie == "" {
		return nil, contab.ValidationError{"agregue una serie de comprobantes de retención (por ejemplo R001) en Facturación → Configuración"}
	}
	tc := big.NewRat(1, 1)
	if moneda == "US" {
		r, _, err := s.contab.RateFor(ctx, fecha, contab.ConvVenta)
		if err != nil {
			return nil, contab.ValidationError{err.Error()}
		}
		tc = new(big.Rat).SetFrac64(int64(r), 1_000_000)
	}
	rows, err := s.pool.Query(ctx, `SELECT l.anexo_codigo, l.proveedor, l.tipo_doc, l.num_doc, l.importe, l.retencion,
			COALESCE(g.codigo_fiscal, ''), r.fecha_emision, r.total, COALESCE(r.doc_identidad_tipo, ''), COALESCE(r.razon_social, '')
		FROM programaciones_pago_lineas l
		LEFT JOIN tablas_generales g ON g.empresa_id=$2 AND g.tabla=$3 AND g.clave = l.tipo_doc
		LEFT JOIN LATERAL (SELECT fecha_emision, total, doc_identidad_tipo, razon_social FROM registros
			WHERE empresa_id=$2 AND libro='C' AND doc_identidad = l.anexo_codigo AND tipo_doc = l.tipo_doc
				AND serie = split_part(l.num_doc, '-', 1) AND ltrim(numero, '0') = ltrim(split_part(l.num_doc, '-', 2), '0')
			ORDER BY fecha_emision LIMIT 1) r ON true
		WHERE l.programacion_id=$1 AND l.retencion > 0
			AND NOT EXISTS (SELECT 1 FROM retenciones x WHERE x.programacion_id=$1 AND x.proveedor_doc = l.anexo_codigo AND x.estado <> 'anulado')
		ORDER BY l.anexo_codigo, l.linea`, pago, empresa, contab.TablaTiposDocumento)
	if err != nil {
		return nil, err
	}
	type linea struct {
		anexo, proveedor, tipoDoc, numDoc string
		importe, retencion                money.Amount
		fiscal                            string
		emision                           *time.Time
		total                             *money.Amount
		tipoID, razon                     string
	}
	var lineas []linea
	for rows.Next() {
		var l linea
		if err := rows.Scan(&l.anexo, &l.proveedor, &l.tipoDoc, &l.numDoc, &l.importe, &l.retencion, &l.fiscal, &l.emision, &l.total,
			&l.tipoID, &l.razon); err != nil {
			rows.Close()
			return nil, err
		}
		lineas = append(lineas, l)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(lineas) == 0 {
		return nil, contab.ValidationError{"la programación no tiene retenciones pendientes de comprobante"}
	}
	soles := func(a money.Amount) *big.Rat {
		return new(big.Rat).Mul(new(big.Rat).SetFrac64(int64(a), 100), tc)
	}
	mon := map[string]string{"MN": "PEN", "US": "USD"}[moneda]
	var errs contab.ValidationError
	porProveedor := map[string]*see.Retencion{}
	var orden []string
	for _, l := range lineas {
		if l.emision == nil || l.total == nil {
			errs = append(errs, fmt.Sprintf("%s %s: no está en el registro de compras", l.tipoDoc, l.numDoc))
			continue
		}
		if l.fiscal != cpe.Factura && l.fiscal != cpe.NotaDebito {
			errs = append(errs, fmt.Sprintf("%s %s: solo se retiene sobre facturas y sus notas de débito", l.tipoDoc, l.numDoc))
			continue
		}
		pagado := soles(l.importe)
		retenido := new(big.Rat).Mul(new(big.Rat).SetFrac64(int64(l.retencion), 100), tc)
		esperado := new(big.Rat).Mul(pagado, big.NewRat(3, 100))
		if d := new(big.Rat).Sub(retenido, esperado); d.Cmp(big.NewRat(1, 1)) > 0 || d.Cmp(big.NewRat(-1, 1)) < 0 {
			errs = append(errs, fmt.Sprintf("%s %s: la retención (%s) no es el 3 %% de lo pagado", l.tipoDoc, l.numDoc, retenido.FloatString(2)))
			continue
		}
		r := porProveedor[l.anexo]
		if r == nil {
			nombre := l.razon
			if nombre == "" {
				nombre = l.proveedor
			}
			tipoID := l.tipoID
			if tipoID == "" {
				tipoID = "6"
			}
			r = &see.Retencion{Serie: serie, Fecha: fecha.Format("2006-01-02"), Regimen: "01", Tasa: TasaRetencion, TipoDoc: tipoID,
				Doc: l.anexo, Nombre: nombre}
			porProveedor[l.anexo] = r
			orden = append(orden, l.anexo)
		}
		d := see.DocRetencion{Tipo: l.fiscal, Numero: l.numDoc, Fecha: l.emision.Format("2006-01-02"), Moneda: mon,
			Total: l.total.String(), Pago: l.importe.String(), FechaPago: fecha.Format("2006-01-02"),
			Retenido: redondear(retenido), Neto: redondear(new(big.Rat).Sub(pagado, retenido))}
		if moneda == "US" {
			d.TipoCambio = tc.FloatString(6)
		}
		r.Documentos = append(r.Documentos, d)
	}
	if len(errs) > 0 {
		return nil, errs
	}
	var ids []int64
	for _, anexo := range orden {
		r := porProveedor[anexo]
		ret, pag := r.Totales()
		datos, err := json.Marshal(r)
		if err != nil {
			return ids, err
		}
		var id int64
		if err := s.pool.QueryRow(ctx, `INSERT INTO retenciones (empresa_id, serie, fecha, proveedor_doc, proveedor_nombre, programacion_id,
				total_retenido, total_pagado, datos, usuario_id) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) RETURNING id`,
			empresa, r.Serie, r.Fecha, r.Doc, r.Nombre, pago, ret, pag, datos, nullUsuario(usuario)).Scan(&id); err != nil {
			return ids, err
		}
		ids = append(ids, id)
	}
	return ids, nil
}

// redondear writes soles to the cent.
func redondear(r *big.Rat) string {
	x := new(big.Rat).Mul(r, big.NewRat(100, 1))
	q, m := new(big.Int).QuoRem(new(big.Int).Abs(x.Num()), x.Denom(), new(big.Int))
	if new(big.Int).Mul(m, big.NewInt(2)).Cmp(x.Denom()) >= 0 {
		q.Add(q, big.NewInt(1))
	}
	if x.Sign() < 0 {
		q.Neg(q)
	}
	return new(big.Rat).SetFrac(q, big.NewInt(100)).FloatString(2)
}

// clienteOtros connects to SUNAT's service for other vouchers with the
// company's direct-sending credentials.
func (s *Service) clienteOtros(ctx context.Context, empresa int) (*see.Cliente, canalSunat, string, error) {
	cfg, err := s.Config(ctx, empresa)
	if err != nil {
		return nil, canalSunat{}, "", err
	}
	c, err := s.canalSunat(cfg)
	if err != nil {
		return nil, canalSunat{}, "", contab.ValidationError{"el comprobante de retención se envía directo a SUNAT: " + err.Error()}
	}
	k := c.(canalSunat)
	url, ambiente := see.URLOtrosBeta, "beta"
	if cfg.Ambiente == "produccion" {
		url, ambiente = see.URLOtrosProduccion, "produccion"
	}
	if s.urlOtros != "" {
		url = s.urlOtros
	}
	return see.NuevoCliente(url, k.cli.Usuario, k.cli.Clave), k, ambiente, nil
}

// EmitirRetencion numbers, signs and sends a draft.
func (s *Service) EmitirRetencion(ctx context.Context, empresa int, id int64) (string, error) {
	r, err := s.Retencion(ctx, empresa, id)
	if err != nil {
		return "", err
	}
	if r.Estado != Borrador {
		return "", contab.ValidationError{"el comprobante de retención ya fue enviado"}
	}
	cli, k, ambiente, err := s.clienteOtros(ctx, empresa)
	if err != nil {
		return "", err
	}
	v := r.Datos
	if v.Numero == 0 {
		// numbering is committed before sending, so a number is never given twice
		if err := s.pool.QueryRow(ctx, `UPDATE series SET ultimo = ultimo + 1 WHERE empresa_id=$1 AND serie=$2 AND tipo=$3 AND activo RETURNING ultimo`,
			empresa, v.Serie, see.TipoRetencion).Scan(&v.Numero); err != nil {
			return "", contab.ValidationError{"la serie " + v.Serie + " no está habilitada"}
		}
		datos, _ := json.Marshal(v)
		if _, err := s.pool.Exec(ctx, `UPDATE retenciones SET numero=$3, datos=$4, modificado=now() WHERE id=$1 AND empresa_id=$2`,
			id, empresa, v.Numero, datos); err != nil {
			return "", err
		}
	}
	doc, err := see.XMLRetencion(k.emisor, v)
	if err != nil {
		return "", contab.ValidationError{err.Error()}
	}
	firmado, hash, err := see.Firmar(doc, k.cert)
	if err != nil {
		return "", err
	}
	s.pool.Exec(ctx, `UPDATE retenciones SET xml_firmado=$3, hash=$4, ambiente=$5, modificado=now() WHERE id=$1 AND empresa_id=$2`,
		id, empresa, firmado, hash, ambiente)
	cdr, err := cli.EnviarComprobante(ctx, see.NombreRetencion(k.emisor.RUC, v), firmado)
	var f *see.Fault
	switch {
	case errors.As(err, &f) && f.Rechazo():
		s.pool.Exec(ctx, `UPDATE retenciones SET estado='rechazado', sunat_codigo=$3, sunat_descripcion=$4, modificado=now()
			WHERE id=$1 AND empresa_id=$2`, id, empresa, f.Codigo, f.Mensaje)
		return fmt.Sprintf("SUNAT rechazó el comprobante de retención: %s", f.Mensaje), nil
	case err != nil:
		// not processed: it stays a draft with its number, to send again
		s.pool.Exec(ctx, `UPDATE retenciones SET sunat_descripcion=$3, modificado=now() WHERE id=$1 AND empresa_id=$2`, id, empresa, err.Error())
		return "", fmt.Errorf("no se envió: %w", err)
	}
	estado := Aceptado
	if !cdr.Aceptado() {
		estado = Rechazado
	}
	desc := cdr.Descripcion
	if len(cdr.Notas) > 0 {
		desc += " Observaciones: " + strings.Join(cdr.Notas, "; ")
	}
	if _, err := s.pool.Exec(ctx, `UPDATE retenciones SET estado=$3, sunat_codigo=$4, sunat_descripcion=$5, cdr=$6, modificado=now()
		WHERE id=$1 AND empresa_id=$2`, id, empresa, estado, cdr.Codigo, desc, cdr.Zip); err != nil {
		return "", err
	}
	if estado == Aceptado {
		return fmt.Sprintf("SUNAT aceptó el comprobante de retención %s-%d.", v.Serie, v.Numero), nil
	}
	return "SUNAT rechazó el comprobante de retención: " + desc, nil
}

// EliminarRetencion deletes a draft never numbered, or one rejected, so
// the batch's withholdings can be issued again.
func (s *Service) EliminarRetencion(ctx context.Context, empresa int, id int64) error {
	t, err := s.pool.Exec(ctx, `DELETE FROM retenciones WHERE id=$1 AND empresa_id=$2
		AND (estado = 'rechazado' OR estado = 'borrador' AND numero IS NULL)`, id, empresa)
	if err == nil && t.RowsAffected() == 0 {
		return contab.ValidationError{"solo se eliminan los borradores sin número y los rechazados; un aceptado se revierte"}
	}
	return err
}

// RevertirRetencion sends the comunicación de reversión of an accepted
// comprobante and checks its ticket once.
func (s *Service) RevertirRetencion(ctx context.Context, empresa int, id int64, motivo string) (string, error) {
	motivo = strings.TrimSpace(motivo)
	if motivo == "" {
		return "", contab.ValidationError{"indique el motivo de la reversión"}
	}
	r, err := s.Retencion(ctx, empresa, id)
	if err != nil {
		return "", err
	}
	if r.Estado != Aceptado {
		return "", contab.ValidationError{"solo se revierte un comprobante de retención aceptado"}
	}
	cli, k, _, err := s.clienteOtros(ctx, empresa)
	if err != nil {
		return "", err
	}
	hoy := time.Now().In(zonaPeru)
	var n int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) + 1 FROM retenciones WHERE empresa_id=$1 AND ticket_baja LIKE $2`,
		empresa, hoy.Format("20060102")+"|%").Scan(&n); err != nil {
		return "", err
	}
	idBaja := fmt.Sprintf("RR-%s-%d", hoy.Format("20060102"), n)
	doc, err := see.XMLBaja(k.emisor, idBaja, hoy.Format("2006-01-02"),
		[]*cpe.Comprobante{{Tipo: see.TipoRetencion, Serie: r.Datos.Serie, Numero: r.Datos.Numero, FechaEmision: r.Datos.Fecha}}, motivo)
	if err != nil {
		return "", err
	}
	firmado, _, err := see.Firmar(doc, k.cert)
	if err != nil {
		return "", err
	}
	ticket, err := cli.EnviarResumen(ctx, k.emisor.RUC+"-"+idBaja, firmado)
	if err != nil {
		return "", fmt.Errorf("no se envió la reversión: %w", err)
	}
	if _, err := s.pool.Exec(ctx, `UPDATE retenciones SET estado='baja_pendiente', ticket_baja=$3, motivo_baja=$4, modificado=now()
		WHERE id=$1 AND empresa_id=$2`, id, empresa, hoy.Format("20060102")+"|"+ticket, motivo); err != nil {
		return "", err
	}
	// SUNAT often refuses a query right after the sending: the state is read later
	if msg, err := s.ConsultarReversion(ctx, empresa, id); err == nil {
		return msg, nil
	}
	return "Reversión enviada a SUNAT; consulte su resultado en unos minutos.", nil
}

// ConsultarReversion asks SUNAT for the result of a pending reversal.
func (s *Service) ConsultarReversion(ctx context.Context, empresa int, id int64) (string, error) {
	var estado, ticket string
	if err := s.pool.QueryRow(ctx, `SELECT estado, ticket_baja FROM retenciones WHERE id=$1 AND empresa_id=$2`, id, empresa).
		Scan(&estado, &ticket); err != nil {
		return "", contab.ValidationError{"el comprobante de retención no existe"}
	}
	if estado != "baja_pendiente" {
		return "", contab.ValidationError{"el comprobante no tiene una reversión pendiente"}
	}
	_, ticket, _ = strings.Cut(ticket, "|")
	cli, _, _, err := s.clienteOtros(ctx, empresa)
	if err != nil {
		return "", err
	}
	cod, cdr, err := cli.ConsultarTicket(ctx, ticket)
	if err != nil {
		return "", err
	}
	switch {
	case cod == see.TicketEnProceso:
		return "SUNAT aún procesa la reversión; consulte en unos minutos.", nil
	case cdr.Aceptado():
		_, err = s.pool.Exec(ctx, `UPDATE retenciones SET estado='anulado', sunat_descripcion=$3, modificado=now() WHERE id=$1 AND empresa_id=$2`,
			id, empresa, cdr.Descripcion)
		return "SUNAT aceptó la reversión: el comprobante de retención quedó anulado.", err
	default:
		_, err = s.pool.Exec(ctx, `UPDATE retenciones SET estado='aceptado', ticket_baja='', sunat_descripcion=$3, modificado=now()
			WHERE id=$1 AND empresa_id=$2`, id, empresa, "Reversión rechazada: "+cdr.Descripcion)
		return "SUNAT rechazó la reversión: " + cdr.Descripcion, err
	}
}

// ArchivoRetencion returns the signed XML or the CDR.
func (s *Service) ArchivoRetencion(ctx context.Context, empresa int, id int64, cual string) ([]byte, string, error) {
	r, err := s.Retencion(ctx, empresa, id)
	if err != nil {
		return nil, "", err
	}
	var ruc string
	s.pool.QueryRow(ctx, `SELECT ruc FROM empresas WHERE id=$1`, empresa).Scan(&ruc)
	nombre := see.NombreRetencion(ruc, r.Datos)
	var b []byte
	switch cual {
	case "xml":
		err = s.pool.QueryRow(ctx, `SELECT xml_firmado FROM retenciones WHERE id=$1 AND empresa_id=$2`, id, empresa).Scan(&b)
		nombre += ".xml"
	case "cdr":
		err = s.pool.QueryRow(ctx, `SELECT cdr FROM retenciones WHERE id=$1 AND empresa_id=$2`, id, empresa).Scan(&b)
		nombre = "R-" + nombre + ".zip"
	default:
		return nil, "", contab.ValidationError{"archivo desconocido"}
	}
	if err != nil || len(b) == 0 {
		return nil, "", contab.ValidationError{"el archivo no está disponible"}
	}
	return b, nombre, nil
}

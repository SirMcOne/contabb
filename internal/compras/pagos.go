package compras

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"contabb/internal/contab"
	"contabb/internal/money"
)

// ---- cuentas por pagar ----

// Documento is a payable still open: a supplier's document with a credit
// balance in a 42 or 43 account.
type Documento struct {
	Cuenta, AnexoTipo, Anexo, Proveedor string
	TipoDoc, NumDoc                     string
	Moneda                              string // MN or US: the currency it was registered in
	FechaDoc, FechaVen                  time.Time
	Importe                             money.Amount // as registered
	Saldo                               money.Amount
	Programado                          money.Amount // in payment batches not paid yet
	Dias                                int          // days past due; negative: days to due
}

// Clave identifies the document in forms.
func (d Documento) Clave() string {
	return strings.Join([]string{d.Cuenta, d.Anexo, d.TipoDoc, d.NumDoc}, "|")
}

// PorProgramar is the balance not yet in a payment batch.
func (d Documento) PorProgramar() money.Amount { return d.Saldo - d.Programado }

// Tramo is the aging bracket of the document.
func (d Documento) Tramo() int {
	switch {
	case d.FechaVen.IsZero() || d.Dias <= 0:
		return 0
	case d.Dias <= 30:
		return 1
	case d.Dias <= 60:
		return 2
	case d.Dias <= 90:
		return 3
	}
	return 4
}

// Tramos name the aging brackets.
var Tramos = []string{"Por vencer", "1 a 30 días", "31 a 60 días", "61 a 90 días", "Más de 90 días"}

// FiltroCxP narrows the open payables.
type FiltroCxP struct {
	Hasta  time.Time // the balance date; zero: today
	Texto  string    // the supplier's name or code
	Moneda string    // MN, US or empty
}

// CuentasPorPagar lists the open payables at a date, by due date.
func (s *Service) CuentasPorPagar(ctx context.Context, empresa int, f FiltroCxP) ([]Documento, error) {
	if f.Hasta.IsZero() {
		f.Hasta = time.Now().In(time.FixedZone("PET", -5*3600))
	}
	// a calendar date: the parameter is compared with date columns
	hasta := time.Date(f.Hasta.Year(), f.Hasta.Month(), f.Hasta.Day(), 0, 0, 0, 0, time.UTC)
	rows, err := s.pool.Query(ctx, `WITH m AS (
			SELECT l.cuenta, l.anexo_tipo, l.anexo_codigo, l.tipo_doc, l.num_doc, c.moneda, c.fecha, c.id, l.dh, l.importe_mn, l.importe_us,
				l.fecha_doc, l.fecha_ven
			FROM comprobante_lineas l JOIN comprobantes c ON c.id = l.comprobante_id
			WHERE l.empresa_id=$1 AND c.estado='V' AND l.num_doc <> '' AND (l.cuenta LIKE '42%' OR l.cuenta LIKE '43%') AND c.fecha <= $2
		), d AS (
			SELECT cuenta, anexo_tipo, anexo_codigo, tipo_doc, num_doc,
				COALESCE((array_agg(moneda ORDER BY fecha, id) FILTER (WHERE dh='H'))[1], (array_agg(moneda ORDER BY fecha, id))[1]) AS moneda,
				min(fecha_doc) FILTER (WHERE dh='H') AS fdoc, min(fecha_ven) FILTER (WHERE dh='H') AS fven,
				sum(CASE WHEN dh='H' THEN importe_mn ELSE 0 END) AS h_mn, sum(CASE WHEN dh='H' THEN importe_us ELSE 0 END) AS h_us,
				sum(CASE WHEN dh='H' THEN importe_mn ELSE -importe_mn END) AS s_mn,
				sum(CASE WHEN dh='H' THEN importe_us ELSE -importe_us END) AS s_us
			FROM m GROUP BY 1, 2, 3, 4, 5
		)
		SELECT d.cuenta, d.anexo_tipo, d.anexo_codigo, COALESCE(a.descripcion, ''), d.tipo_doc, d.num_doc, d.moneda, d.fdoc, d.fven,
			CASE WHEN d.moneda='US' THEN d.h_us ELSE d.h_mn END, CASE WHEN d.moneda='US' THEN d.s_us ELSE d.s_mn END, COALESCE(p.importe, 0)
		FROM d
		LEFT JOIN anexos a ON a.empresa_id=$1 AND a.tipo = d.anexo_tipo AND a.codigo = d.anexo_codigo
		LEFT JOIN (SELECT pl.cuenta, pl.anexo_codigo, pl.tipo_doc, pl.num_doc, sum(pl.importe) AS importe
			FROM programaciones_pago_lineas pl JOIN programaciones_pago pp ON pp.id = pl.programacion_id
			LEFT JOIN comprobantes pc ON pc.id = pp.comprobante_id
			WHERE pp.empresa_id=$1 AND NOT pp.anulada AND COALESCE(pc.estado, 'A') <> 'V'
			GROUP BY 1, 2, 3, 4) p ON p.cuenta = d.cuenta AND p.anexo_codigo = d.anexo_codigo AND p.tipo_doc = d.tipo_doc AND p.num_doc = d.num_doc
		WHERE CASE WHEN d.moneda='US' THEN d.s_us ELSE d.s_mn END > 0
			AND ($3 = '' OR d.anexo_codigo LIKE $3 || '%' OR upper(a.descripcion) LIKE '%' || $3 || '%')
			AND ($4 = '' OR d.moneda = $4)
		ORDER BY d.fven NULLS LAST, 4, d.num_doc`, empresa, hasta, strings.ToUpper(strings.TrimSpace(f.Texto)), f.Moneda)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Documento, error) {
		var d Documento
		var fdoc, fven *time.Time
		err := r.Scan(&d.Cuenta, &d.AnexoTipo, &d.Anexo, &d.Proveedor, &d.TipoDoc, &d.NumDoc, &d.Moneda, &fdoc, &fven, &d.Importe, &d.Saldo,
			&d.Programado)
		if fdoc != nil {
			d.FechaDoc = *fdoc
		}
		if fven != nil {
			d.FechaVen = *fven
			d.Dias = int(hasta.Sub(fven.Truncate(24*time.Hour)).Hours() / 24)
		}
		return d, err
	})
}

// Antiguedad totals open payables by aging bracket, per currency.
type Antiguedad struct {
	Moneda string
	Tramos [5]money.Amount
	Total  money.Amount
}

// Resumir totals the documents by currency and aging bracket.
func Resumir(docs []Documento) []Antiguedad {
	var out []Antiguedad
	for _, m := range []string{"MN", "US"} {
		a := Antiguedad{Moneda: m}
		for _, d := range docs {
			if d.Moneda == m {
				a.Tramos[d.Tramo()] += d.Saldo
				a.Total += d.Saldo
			}
		}
		if a.Total != 0 {
			out = append(out, a)
		}
	}
	return out
}

// Sugerir proposes the SPOT deposit and the IGV withholding of paying a
// document in soles: the deposit at the highest rate of the goods or
// services its order bought, rounded to whole soles; the withholding, when
// the company withholds and there is no deposit, at 3% of the balance.
// Both apply only from S/ 700 and to the supplier's invoices.
func (s *Service) Sugerir(ctx context.Context, empresa int, cfg Config, d Documento) (detraccion, retencion money.Amount) {
	if d.Moneda != "MN" || d.Importe <= MinimoSPOT {
		return 0, 0
	}
	var factura bool
	s.pool.QueryRow(ctx, `SELECT codigo_fiscal = '01' FROM tablas_generales WHERE empresa_id=$1 AND tabla=$2 AND clave=$3`,
		empresa, contab.TablaTiposDocumento, d.TipoDoc).Scan(&factura)
	if !factura {
		return 0, 0
	}
	var ya bool // the deposit was already made
	s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM registros WHERE empresa_id=$1 AND libro='C' AND doc_identidad=$2 AND tipo_doc=$3
			AND serie=split_part($4, '-', 1) AND ltrim(numero, '0')=ltrim(split_part($4, '-', 2), '0') AND detraccion_numero <> '')`,
		empresa, d.Anexo, d.TipoDoc, d.NumDoc).Scan(&ya)
	if tasa := TasasDetraccion[s.CodigoDetraccion(ctx, empresa, d)]; tasa > 0 {
		if ya {
			return 0, 0
		}
		soles := math.Round(float64(d.Importe) * tasa / 100 / 100)
		return money.Amount(soles * 100), 0
	}
	if cfg.AgenteRetencion {
		retencion = money.Amount(math.Round(float64(d.PorProgramar()) * TasaRetencion / 10000))
	}
	return 0, retencion
}

// CodigoDetraccion is the good or service of SUNAT table 54 of a payable,
// from the products of its purchase order: the one with the highest rate.
func (s *Service) CodigoDetraccion(ctx context.Context, empresa int, d Documento) string {
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT p.detraccion FROM ordenes_compra o
		JOIN ordenes_compra_lineas l ON l.orden_id = o.id
		JOIN productos p ON p.empresa_id = o.empresa_id AND p.codigo = l.producto
		WHERE o.empresa_id=$1 AND o.proveedor_doc=$2 AND o.doc_tipo=$3 AND o.doc_numero=$4 AND NOT o.anulada AND p.detraccion <> ''`,
		empresa, d.Anexo, d.TipoDoc, d.NumDoc)
	if err != nil {
		return ""
	}
	codigos, _ := pgx.CollectRows(rows, pgx.RowTo[string])
	mejor := ""
	for _, c := range codigos {
		if TasasDetraccion[c] > TasasDetraccion[mejor] || TasasDetraccion[c] == TasasDetraccion[mejor] && c < mejor {
			mejor = c
		}
	}
	return mejor
}

// ---- programaciones de pago ----

// States of a payment batch.
const (
	PagoPendiente = "pendiente" // to be approved
	PagoAprobada  = "aprobada"  // can be paid
	PagoPagada    = "pagada"    // its entry is posted
	PagoAnulada   = "anulada"
)

// PagoLinea is a document a batch pays.
type PagoLinea struct {
	Cuenta, Anexo, Proveedor, TipoDoc, NumDoc string
	FechaVen                                  time.Time
	Importe                                   money.Amount // applied to the document
	Detraccion                                money.Amount // of it, deposited in the supplier's Banco de la Nación account
	Retencion                                 money.Amount // of it, withheld
	Constancia                                string       // the deposit's certificate
	DetraccionCodigo                          string       // the good or service of SUNAT table 54 the deposit is for
}

// Neto is what the supplier gets.
func (l PagoLinea) Neto() money.Amount { return l.Importe - l.Detraccion - l.Retencion }

// Programacion is a batch of payables paid together from one cash or bank account.
type Programacion struct {
	ID                                 int64
	Numero                             int
	Fecha                              time.Time
	Moneda                             string // MN or US
	CuentaCaja, AnexoCaja              string
	Referencia, Observaciones          string
	Estado                             string
	AprobadaPor                        string
	Aprobada                           time.Time
	ComprobanteID                      int64
	Total, Detraccion, Retencion, Neto money.Amount
	DetraccionLote                     string // of its SPOT mass deposit file, AANNNN; '' none made
	Lineas                             []PagoLinea
}

// Codigo is the batch's printed number.
func (p Programacion) Codigo() string { return fmt.Sprintf("PP-%06d", p.Numero) }

const pagoEstado = `CASE WHEN p.anulada THEN 'anulada' WHEN c.estado = 'V' THEN 'pagada'
	WHEN p.aprobada IS NOT NULL THEN 'aprobada' ELSE 'pendiente' END`

const pagoSelect = `SELECT p.id, p.numero, p.fecha, p.moneda, p.cuenta_caja, p.anexo_caja, p.referencia, p.observaciones, ` + pagoEstado + `,
		COALESCE(u.nombre, ''), p.aprobada, CASE WHEN c.estado = 'V' THEN c.id ELSE 0 END,
		COALESCE(t.importe, 0), COALESCE(t.detraccion, 0), COALESCE(t.retencion, 0), p.detraccion_lote
	FROM programaciones_pago p LEFT JOIN comprobantes c ON c.id = p.comprobante_id LEFT JOIN usuarios u ON u.id = p.aprobada_por
	LEFT JOIN (SELECT programacion_id, sum(importe) AS importe, sum(detraccion) AS detraccion, sum(retencion) AS retencion
		FROM programaciones_pago_lineas GROUP BY 1) t ON t.programacion_id = p.id`

func scanPago(r pgx.CollectableRow) (Programacion, error) {
	var p Programacion
	var aprobada *time.Time
	err := r.Scan(&p.ID, &p.Numero, &p.Fecha, &p.Moneda, &p.CuentaCaja, &p.AnexoCaja, &p.Referencia, &p.Observaciones, &p.Estado,
		&p.AprobadaPor, &aprobada, &p.ComprobanteID, &p.Total, &p.Detraccion, &p.Retencion, &p.DetraccionLote)
	if aprobada != nil {
		p.Aprobada = *aprobada
	}
	p.Neto = p.Total - p.Detraccion - p.Retencion
	return p, err
}

// Programaciones lists the payment batches of a year, newest first.
func (s *Service) Programaciones(ctx context.Context, empresa int, f Filtro) ([]Programacion, error) {
	rows, err := s.pool.Query(ctx, pagoSelect+` WHERE p.empresa_id=$1 AND extract(year FROM p.fecha)=$2
			AND ($3 = 0 OR extract(month FROM p.fecha)=$3) AND ($4 = '' OR `+pagoEstado+` = $4)
		ORDER BY p.numero DESC`, empresa, f.Anio, f.Mes, f.Estado)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanPago)
}

// Programacion reads a payment batch with its documents.
func (s *Service) Programacion(ctx context.Context, empresa int, id int64) (Programacion, error) {
	rows, err := s.pool.Query(ctx, pagoSelect+` WHERE p.id=$1 AND p.empresa_id=$2`, id, empresa)
	if err != nil {
		return Programacion{}, err
	}
	p, err := pgx.CollectExactlyOneRow(rows, scanPago)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, contab.ValidationError{"la programación de pago no existe"}
	}
	if err != nil {
		return p, err
	}
	rows, err = s.pool.Query(ctx, `SELECT cuenta, anexo_codigo, proveedor, tipo_doc, num_doc, fecha_ven, importe, detraccion, retencion, constancia,
			detraccion_codigo
		FROM programaciones_pago_lineas WHERE programacion_id=$1 ORDER BY linea`, id)
	if err != nil {
		return p, err
	}
	p.Lineas, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (PagoLinea, error) {
		var l PagoLinea
		var ven *time.Time
		err := r.Scan(&l.Cuenta, &l.Anexo, &l.Proveedor, &l.TipoDoc, &l.NumDoc, &ven, &l.Importe, &l.Detraccion, &l.Retencion, &l.Constancia,
			&l.DetraccionCodigo)
		if ven != nil {
			l.FechaVen = *ven
		}
		return l, err
	})
	return p, err
}

// abiertos indexes the open payables by their key.
func (s *Service) abiertos(ctx context.Context, empresa int, hasta time.Time) (map[string]Documento, error) {
	docs, err := s.CuentasPorPagar(ctx, empresa, FiltroCxP{Hasta: hasta})
	if err != nil {
		return nil, err
	}
	m := make(map[string]Documento, len(docs))
	for _, d := range docs {
		m[d.Clave()] = d
	}
	return m, nil
}

// GuardarProgramacion schedules the payment of open payables (by their
// Clave in Cuenta|Anexo|TipoDoc|NumDoc) from a cash or bank account, all in
// the batch's currency. The batch then waits for approval.
func (s *Service) GuardarProgramacion(ctx context.Context, empresa, usuario int, p Programacion) (int64, error) {
	p.CuentaCaja, p.AnexoCaja = strings.TrimSpace(p.CuentaCaja), strings.ToUpper(strings.TrimSpace(p.AnexoCaja))
	p.Referencia, p.Observaciones = strings.TrimSpace(p.Referencia), strings.TrimSpace(p.Observaciones)
	var errs contab.ValidationError
	if p.Fecha.IsZero() {
		errs = append(errs, "indique la fecha del pago")
	}
	if p.Moneda != "MN" && p.Moneda != "US" {
		errs = append(errs, "la moneda es soles o dólares")
	}
	if !strings.HasPrefix(p.CuentaCaja, "10") {
		errs = append(errs, "el pago sale de una cuenta de caja o bancos (10)")
	} else if m := s.cuentaImputable(ctx, empresa, p.CuentaCaja); m != "" {
		errs = append(errs, m)
	}
	docs, err := s.abiertos(ctx, empresa, time.Time{})
	if err != nil {
		return 0, err
	}
	var lineas []PagoLinea
	vistos := map[string]bool{}
	for _, l := range p.Lineas {
		k := strings.Join([]string{l.Cuenta, l.Anexo, l.TipoDoc, l.NumDoc}, "|")
		d, ok := docs[k]
		switch {
		case !ok:
			errs = append(errs, fmt.Sprintf("el documento %s %s ya no tiene saldo por pagar", l.TipoDoc, l.NumDoc))
			continue
		case vistos[k]:
			continue
		}
		vistos[k] = true
		nom := d.TipoDoc + " " + d.NumDoc
		switch {
		case l.Importe <= 0:
			errs = append(errs, nom+": el importe a pagar debe ser mayor que cero")
		case l.Importe > d.PorProgramar():
			errs = append(errs, fmt.Sprintf("%s: se puede programar hasta %s", nom, d.PorProgramar().Display()))
		case d.Moneda != p.Moneda:
			errs = append(errs, nom+": está en otra moneda que la programación")
		case l.Detraccion < 0 || l.Retencion < 0:
			errs = append(errs, nom+": la detracción y la retención no pueden ser negativas")
		case l.Detraccion+l.Retencion > l.Importe:
			errs = append(errs, nom+": la detracción y la retención superan el importe")
		case l.Detraccion > 0 && l.Retencion > 0:
			errs = append(errs, nom+": un documento con detracción no lleva retención")
		case l.Detraccion > 0 && p.Moneda != "MN":
			errs = append(errs, nom+": la detracción se deposita en soles; regístrela aparte para los documentos en dólares")
		}
		codigo := ""
		if l.Detraccion > 0 {
			codigo = strings.TrimSpace(l.DetraccionCodigo)
			if codigo == "" {
				codigo = s.CodigoDetraccion(ctx, empresa, d)
			}
			if TasasDetraccion[codigo] == 0 {
				errs = append(errs, nom+": elija el bien o servicio de la detracción")
			}
		}
		lineas = append(lineas, PagoLinea{Cuenta: d.Cuenta, Anexo: d.Anexo, Proveedor: d.Proveedor, TipoDoc: d.TipoDoc, NumDoc: d.NumDoc,
			FechaVen: d.FechaVen, Importe: l.Importe, Detraccion: l.Detraccion, Retencion: l.Retencion, DetraccionCodigo: codigo})
	}
	if len(lineas) == 0 && len(errs) == 0 {
		errs = append(errs, "elija al menos un documento por pagar")
	}
	if len(errs) > 0 {
		return 0, errs
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(7109, $1)`, empresa); err != nil {
		return 0, err
	}
	var id int64
	if err := tx.QueryRow(ctx, `INSERT INTO programaciones_pago (empresa_id, numero, fecha, moneda, cuenta_caja, anexo_caja, referencia,
			observaciones, usuario_id)
		SELECT $1, COALESCE(max(numero), 0) + 1, $2, $3, $4, $5, $6, $7, NULLIF($8, 0) FROM programaciones_pago WHERE empresa_id=$1 RETURNING id`,
		empresa, p.Fecha, p.Moneda, p.CuentaCaja, p.AnexoCaja, p.Referencia, p.Observaciones, usuario).Scan(&id); err != nil {
		return 0, err
	}
	for i, l := range lineas {
		if _, err := tx.Exec(ctx, `INSERT INTO programaciones_pago_lineas (programacion_id, linea, cuenta, anexo_codigo, proveedor, tipo_doc,
				num_doc, fecha_ven, importe, detraccion, retencion, detraccion_codigo) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`,
			id, i+1, l.Cuenta, l.Anexo, l.Proveedor, l.TipoDoc, l.NumDoc, nullFecha(l.FechaVen), l.Importe, l.Detraccion, l.Retencion,
			l.DetraccionCodigo); err != nil {
			return 0, err
		}
	}
	return id, tx.Commit(ctx)
}

// AprobarProgramacion approves a pending batch.
func (s *Service) AprobarProgramacion(ctx context.Context, empresa, usuario int, id int64) error {
	t, err := s.pool.Exec(ctx, `UPDATE programaciones_pago SET aprobada=now(), aprobada_por=NULLIF($3, 0), modificado=now()
		WHERE id=$1 AND empresa_id=$2 AND NOT anulada AND aprobada IS NULL`, id, empresa, usuario)
	if err != nil {
		return err
	}
	if t.RowsAffected() == 0 {
		return contab.ValidationError{"la programación no está pendiente de aprobación"}
	}
	return nil
}

// AnularProgramacion voids a batch not paid yet.
func (s *Service) AnularProgramacion(ctx context.Context, empresa int, id int64) error {
	p, err := s.Programacion(ctx, empresa, id)
	if err != nil {
		return err
	}
	if p.Estado == PagoPagada || p.Estado == PagoAnulada {
		return contab.ValidationError{"la programación ya está " + p.Estado + "; para revertir un pago anule su asiento"}
	}
	_, err = s.pool.Exec(ctx, `UPDATE programaciones_pago SET anulada=true, modificado=now() WHERE id=$1 AND empresa_id=$2`, id, empresa)
	return err
}

// Pagar posts the payment of an approved batch on a date (zero: the
// batch's), in the payments subdiario: each document's payable debited
// against the cash or bank account for what the suppliers get, the SPOT
// deposits and the IGV withheld. constancias holds the SPOT certificates by
// line (from 0), which also go to the purchase register. It returns the
// entry and any notice from posting it.
func (s *Service) Pagar(ctx context.Context, empresa, usuario int, id int64, fecha time.Time, constancias []string) (int64, string, error) {
	p, err := s.Programacion(ctx, empresa, id)
	if err != nil {
		return 0, "", err
	}
	if p.Estado != PagoAprobada {
		return 0, "", contab.ValidationError{"solo se pagan las programaciones aprobadas; esta está " + p.Estado}
	}
	cfg, err := s.Config(ctx, empresa)
	if err != nil {
		return 0, "", err
	}
	if cfg.SubdiarioPagos == "" {
		return 0, "", contab.ValidationError{"indique el subdiario de pagos en la configuración de compras"}
	}
	if p.Retencion > 0 && cfg.CtaRetenciones == "" {
		return 0, "", contab.ValidationError{"indique la cuenta de las retenciones del IGV en la configuración de compras"}
	}
	if fecha.IsZero() {
		fecha = p.Fecha
	}
	// the documents may have been paid some other way since scheduling
	docs, err := s.abiertos(ctx, empresa, fecha)
	if err != nil {
		return 0, "", err
	}
	var errs contab.ValidationError
	for _, l := range p.Lineas {
		d, ok := docs[strings.Join([]string{l.Cuenta, l.Anexo, l.TipoDoc, l.NumDoc}, "|")]
		if !ok || d.Saldo < l.Importe {
			errs = append(errs, fmt.Sprintf("el documento %s %s ya no tiene saldo para pagar %s a la fecha del pago", l.TipoDoc, l.NumDoc, l.Importe.Display()))
		}
	}
	if len(errs) > 0 {
		return 0, "", errs
	}
	ref := strings.TrimSpace(p.Referencia)
	var lines []contab.LineInput
	for _, l := range p.Lineas {
		lines = append(lines, contab.LineInput{Cuenta: l.Cuenta, AnexoCodigo: l.Anexo, DH: "D", Importe: l.Importe, TipoDoc: l.TipoDoc,
			NumDoc: l.NumDoc, FechaVen: l.FechaVen, Glosa: recortar("PAGO "+l.Proveedor, 60)})
	}
	if p.Neto > 0 {
		lines = append(lines, contab.LineInput{Cuenta: p.CuentaCaja, AnexoCodigo: p.AnexoCaja, DH: "H", Importe: p.Neto,
			Glosa: recortar(strings.TrimSpace("PAGO A PROVEEDORES "+ref), 60)})
	}
	for i, l := range p.Lineas {
		if l.Detraccion == 0 {
			continue
		}
		cuenta, anexo := cfg.CtaDetracciones, ""
		if cuenta == "" {
			cuenta, anexo = p.CuentaCaja, p.AnexoCaja
		}
		glosa := "DETRACCIÓN " + l.NumDoc
		if i < len(constancias) && strings.TrimSpace(constancias[i]) != "" {
			glosa += " CONST. " + strings.TrimSpace(constancias[i])
		}
		lines = append(lines, contab.LineInput{Cuenta: cuenta, AnexoCodigo: anexo, DH: "H", Importe: l.Detraccion, Glosa: recortar(glosa, 60)})
	}
	if p.Retencion > 0 {
		lines = append(lines, contab.LineInput{Cuenta: cfg.CtaRetenciones, DH: "H", Importe: p.Retencion, Glosa: "RETENCIÓN DEL IGV"})
	}
	in := contab.VoucherInput{Subdiario: cfg.SubdiarioPagos, Fecha: fecha, Moneda: p.Moneda, Conversion: contab.ConvVenta,
		Glosa: recortar(strings.TrimSpace(fmt.Sprintf("PAGO %s %s", p.Codigo(), ref)), 40), Lines: lines}
	vid, aviso, err := s.contab.SaveWithNotice(ctx, empresa, usuario, in)
	if err != nil {
		return 0, "", err
	}
	if _, err := s.pool.Exec(ctx, `UPDATE programaciones_pago SET comprobante_id=$3, modificado=now() WHERE id=$1 AND empresa_id=$2`,
		id, empresa, vid); err != nil {
		return vid, "", err
	}
	for i, l := range p.Lineas {
		if i >= len(constancias) || l.Detraccion == 0 {
			continue
		}
		c := strings.ToUpper(strings.TrimSpace(constancias[i]))
		if c == "" {
			continue
		}
		if _, err := s.pool.Exec(ctx, `UPDATE programaciones_pago_lineas SET constancia=$3 WHERE programacion_id=$1 AND linea=$2`, id, i+1, c); err != nil {
			return vid, "", err
		}
		// the certificate goes to the purchase register's columns for the SPOT
		if _, err := s.pool.Exec(ctx, `UPDATE registros SET detraccion_numero=$5, detraccion_fecha=$6
			WHERE empresa_id=$1 AND libro='C' AND doc_identidad=$2 AND tipo_doc=$3 AND serie=split_part($4, '-', 1)
				AND ltrim(numero, '0')=ltrim(split_part($4, '-', 2), '0')`, empresa, l.Anexo, l.TipoDoc, l.NumDoc, c, fecha); err != nil {
			return vid, "", err
		}
	}
	return vid, aviso, nil
}

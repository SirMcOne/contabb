package facturacion

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"contabb/internal/contab"
	"contabb/internal/localization/pe/cpe"
	"contabb/internal/money"
)

// ---- tasa del IGV ----

// TasaGeneral is the IGV rate (with the municipal promotion tax) of a
// company without periods of its own.
const TasaGeneral = "18.00"

// TramoIGV is a period in which a company's vouchers take a rate other than
// the general one, such as the special rate of small restaurants and
// hotels.
type TramoIGV struct {
	ID         int64
	Desde      time.Time
	Hasta      *time.Time // nil: in force
	Porcentaje string     // "10.50"
	BaseLegal  string
	Emitidos   int // vouchers issued within it
}

// Vigente tells whether the period covers a date.
func (t TramoIGV) Vigente(d time.Time) bool {
	return !d.Before(t.Desde) && (t.Hasta == nil || !d.After(*t.Hasta))
}

// fila is what TasaIGVEn needs of a pool or a transaction.
type fila interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// TasaIGVEn is the IGV rate of a company on a date, read with q (a pool or
// the caller's transaction).
func TasaIGVEn(ctx context.Context, q fila, empresa int, fecha time.Time) string {
	var p string
	if err := q.QueryRow(ctx, `SELECT to_char(porcentaje, 'FM990.00') FROM tasas_igv
		WHERE empresa_id=$1 AND desde <= $2 AND (hasta IS NULL OR hasta >= $2) ORDER BY desde DESC LIMIT 1`, empresa, fecha).Scan(&p); err != nil {
		return TasaGeneral
	}
	return p
}

// TasaIGV is the IGV rate of a company on a date: the vouchers issued that
// day take it.
func (s *Service) TasaIGV(ctx context.Context, empresa int, fecha time.Time) string {
	return TasaIGVEn(ctx, s.pool, empresa, fecha)
}

// TasaHoy is the IGV rate of a company today, in Peru.
func (s *Service) TasaHoy(ctx context.Context, empresa int) string {
	return s.TasaIGV(ctx, empresa, time.Now().In(zonaPeru))
}

// TasaComprobante is the IGV rate of a voucher of some items issued on a
// date (YYYY-MM-DD): the company's, or the general one when its taxed items
// are products marked to always go at it. SUNAT takes one rate per voucher
// (validation 3462), so items of both kinds are refused: they go on
// separate vouchers.
func (s *Service) TasaComprobante(ctx context.Context, empresa int, fecha string, items []cpe.Item) (string, error) {
	tasa := s.tasaDe(ctx, empresa, fecha)
	if tasa == TasaGeneral {
		return tasa, nil
	}
	var codigos []string
	gravados := 0
	for _, it := range items {
		if it.TipoIGV >= 1 && it.TipoIGV <= 7 && it.TipoIVAP == 0 && !it.AnticipoRegularizacion {
			gravados++
			if it.Producto != "" {
				codigos = append(codigos, strings.ToUpper(it.Producto))
			}
		}
	}
	if gravados == 0 {
		return tasa, nil
	}
	var generales []string
	if len(codigos) > 0 {
		rows, err := s.pool.Query(ctx, `SELECT codigo FROM productos WHERE empresa_id=$1 AND codigo = ANY($2) AND tasa_general ORDER BY codigo`,
			empresa, codigos)
		if err != nil {
			return "", err
		}
		if generales, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
			return "", err
		}
	}
	n := 0
	for _, c := range codigos {
		for _, g := range generales {
			if c == g {
				n++
				break
			}
		}
	}
	switch {
	case n == 0:
		return tasa, nil
	case n == gravados:
		return TasaGeneral, nil
	}
	return "", contab.ValidationError{fmt.Sprintf("SUNAT exige la misma tasa del IGV en todo el comprobante: %s va con la tasa general (18 %%) y "+
		"lo demás con la de la empresa (%s %%); emítalos en comprobantes separados", strings.Join(generales, ", "), tasa)}
}

// tasaDe is the rate of a voucher's issue date (YYYY-MM-DD); today when the
// date is not valid.
func (s *Service) tasaDe(ctx context.Context, empresa int, fecha string) string {
	f, err := time.ParseInLocation("2006-01-02", fecha, zonaPeru)
	if err != nil {
		f = time.Now().In(zonaPeru)
	}
	return s.TasaIGV(ctx, empresa, f)
}

// emitidosEn counts the issued vouchers (not drafts) dated within a range;
// otraTasa only those whose IGV was computed at another rate. Credit and
// debit notes keep the rate of the voucher they change, so they are left
// out.
const emitidosEn = `SELECT count(*)::int FROM cpe
	WHERE empresa_id=$1 AND estado <> 'borrador' AND fecha_emision >= $2 AND ($3::date IS NULL OR fecha_emision <= $3)`

// TramosIGV lists a company's periods, the latest first.
func (s *Service) TramosIGV(ctx context.Context, empresa int) ([]TramoIGV, error) {
	rows, err := s.pool.Query(ctx, `SELECT t.id, t.desde, t.hasta, to_char(t.porcentaje, 'FM990.00'), t.base_legal,
			(SELECT count(*)::int FROM cpe v WHERE v.empresa_id = t.empresa_id AND v.estado <> 'borrador' AND v.fecha_emision >= t.desde
				AND (t.hasta IS NULL OR v.fecha_emision <= t.hasta))
		FROM tasas_igv t WHERE t.empresa_id=$1 ORDER BY t.desde DESC`, empresa)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[TramoIGV])
}

// GuardarTramoIGV creates a period (ID 0) or changes one. Periods do not
// overlap, and the vouchers already issued keep their rate: a period cannot
// take in vouchers issued at another rate, nor change the rate or leave out
// vouchers it already holds.
func (s *Service) GuardarTramoIGV(ctx context.Context, empresa int, t TramoIGV) error {
	t.BaseLegal = strings.TrimSpace(t.BaseLegal)
	var errs contab.ValidationError
	pct, err := money.ParseRate(strings.TrimSpace(t.Porcentaje))
	if err != nil || pct <= 0 || pct > 18_000_000 {
		errs = append(errs, "el porcentaje del IGV debe ser mayor que 0 y no mayor que 18")
	}
	if t.Desde.IsZero() {
		errs = append(errs, "indique desde qué fecha rige la tasa")
	}
	if t.Hasta != nil && t.Hasta.Before(t.Desde) {
		errs = append(errs, "la tasa termina antes de empezar")
	}
	if len(errs) > 0 {
		return errs
	}
	t.Porcentaje = fmt.Sprintf("%.2f", float64(pct)/1_000_000)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(7160, $1)`, empresa); err != nil {
		return err
	}
	var choca string
	tx.QueryRow(ctx, `SELECT to_char(desde, 'DD/MM/YYYY') FROM tasas_igv WHERE empresa_id=$1 AND id <> $2
		AND desde <= COALESCE($4::date, 'infinity') AND COALESCE(hasta, 'infinity') >= $3 LIMIT 1`, empresa, t.ID, t.Desde, t.Hasta).Scan(&choca)
	if choca != "" {
		return contab.ValidationError{"se cruza con la tasa que rige desde el " + choca + ": ajuste sus fechas primero"}
	}
	if t.ID != 0 {
		var antes TramoIGV
		if err := tx.QueryRow(ctx, `SELECT desde, hasta, to_char(porcentaje, 'FM990.00') FROM tasas_igv WHERE id=$1 AND empresa_id=$2`,
			t.ID, empresa).Scan(&antes.Desde, &antes.Hasta, &antes.Porcentaje); err != nil {
			return contab.ValidationError{"la tasa no existe"}
		}
		var emitidos, fuera int
		tx.QueryRow(ctx, emitidosEn, empresa, antes.Desde, antes.Hasta).Scan(&emitidos)
		if emitidos > 0 && antes.Porcentaje != t.Porcentaje {
			return contab.ValidationError{fmt.Sprintf("ya hay %d comprobantes emitidos con el %s %%: no se cambia el porcentaje; cierre esta tasa y cree otra", emitidos, antes.Porcentaje)}
		}
		tx.QueryRow(ctx, emitidosEn+` AND NOT (fecha_emision >= $4 AND ($5::date IS NULL OR fecha_emision <= $5))`,
			empresa, antes.Desde, antes.Hasta, t.Desde, t.Hasta).Scan(&fuera)
		if fuera > 0 {
			return contab.ValidationError{fmt.Sprintf("%d comprobantes emitidos con esta tasa quedarían fuera de sus fechas", fuera)}
		}
	}
	var otraTasa int
	tx.QueryRow(ctx, emitidosEn+` AND tipo NOT IN ($4, $5) AND COALESCE(NULLIF(datos->'totales'->>'igv', ''), '0')::numeric <> 0
		AND COALESCE(NULLIF(datos->>'porcentaje_igv', ''), '18')::numeric <> $6::numeric`,
		empresa, t.Desde, t.Hasta, cpe.NotaCredito, cpe.NotaDebito, t.Porcentaje).Scan(&otraTasa)
	if otraTasa > 0 {
		return contab.ValidationError{fmt.Sprintf("en esas fechas ya hay %d comprobantes emitidos con otra tasa del IGV: la tasa nueva debe empezar después", otraTasa)}
	}
	if t.ID == 0 {
		_, err = tx.Exec(ctx, `INSERT INTO tasas_igv (empresa_id, desde, hasta, porcentaje, base_legal) VALUES ($1,$2,$3,$4,$5)`,
			empresa, t.Desde, t.Hasta, t.Porcentaje, t.BaseLegal)
	} else {
		_, err = tx.Exec(ctx, `UPDATE tasas_igv SET desde=$3, hasta=$4, porcentaje=$5, base_legal=$6 WHERE id=$1 AND empresa_id=$2`,
			t.ID, empresa, t.Desde, t.Hasta, t.Porcentaje, t.BaseLegal)
	}
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// EliminarTramoIGV deletes a period without issued vouchers.
func (s *Service) EliminarTramoIGV(ctx context.Context, empresa int, id int64) error {
	var t TramoIGV
	if err := s.pool.QueryRow(ctx, `SELECT desde, hasta FROM tasas_igv WHERE id=$1 AND empresa_id=$2`, id, empresa).Scan(&t.Desde, &t.Hasta); err != nil {
		return contab.ValidationError{"la tasa no existe"}
	}
	var emitidos int
	s.pool.QueryRow(ctx, emitidosEn, empresa, t.Desde, t.Hasta).Scan(&emitidos)
	if emitidos > 0 {
		return contab.ValidationError{fmt.Sprintf("la tasa tiene %d comprobantes emitidos: ciérrela con una fecha final en lugar de eliminarla", emitidos)}
	}
	_, err := s.pool.Exec(ctx, `DELETE FROM tasas_igv WHERE id=$1 AND empresa_id=$2`, id, empresa)
	return err
}

// tasaReferencia is the rate of the voucher a credit or debit note changes,
// when it is one of the company's.
func (s *Service) tasaReferencia(ctx context.Context, empresa int, v cpe.Comprobante) (string, bool) {
	if (v.Tipo != cpe.NotaCredito && v.Tipo != cpe.NotaDebito) || v.RefSerie == "" || v.RefNumero == 0 {
		return "", false
	}
	var p string
	if err := s.pool.QueryRow(ctx, `SELECT COALESCE(NULLIF(datos->>'porcentaje_igv', ''), '18.00') FROM cpe
		WHERE empresa_id=$1 AND tipo=$2 AND serie=$3 AND numero=$4 AND estado <> 'borrador'`, empresa, v.RefTipo, v.RefSerie, v.RefNumero).Scan(&p); err != nil {
		return "", false
	}
	return p, true
}

// ---- recálculo de valores al cambiar de tasa ----

// CambioValor is a catalogue or price-list value recomputed so its price
// with IGV stays the same under a new rate.
type CambioValor struct {
	Lista               string // "": the catalogue
	Producto            string
	Descripcion         string
	Antes, Despues      string // value without IGV
	PrecioAntes, Precio string // price with IGV, before and after
}

// RecalcularValores lists (aplicar false) or applies the change of the
// values without IGV of the taxed products in soles, of the catalogue and
// the price lists, so that one unit at the rate nueva costs, to the cent,
// what it cost at the rate anterior.
func (s *Service) RecalcularValores(ctx context.Context, empresa int, anterior, nueva string, aplicar bool) ([]CambioValor, error) {
	a, errA := money.ParseRate(strings.TrimSpace(anterior))
	n, errN := money.ParseRate(strings.TrimSpace(nueva))
	if errA != nil || errN != nil || a <= 0 || n <= 0 || a > 18_000_000 || n > 18_000_000 {
		return nil, contab.ValidationError{"indique las dos tasas, mayores que 0 y no mayores que 18"}
	}
	if a == n {
		return nil, contab.ValidationError{"las dos tasas son iguales: no hay nada que recalcular"}
	}
	ant, nue := fmt.Sprintf("%.2f", float64(a)/1_000_000), fmt.Sprintf("%.2f", float64(n)/1_000_000)
	// the price with IGV of one unit, as a voucher computes it: the value in
	// cents plus its IGV in cents; the new value keeps ten decimals
	const precio = `(round(%[1]s, 2) + round(round(%[1]s, 2) * %[2]s::numeric / 100, 2))`
	const valores = `WITH v AS (
			SELECT '' AS lista, p.codigo, p.descripcion, p.valor_unitario AS antes FROM productos p
			WHERE p.empresa_id=$1 AND p.tipo_igv = 1 AND p.moneda = 'PEN' AND p.valor_unitario > 0 AND NOT p.tasa_general
			UNION ALL
			SELECT i.lista, p.codigo, p.descripcion, i.valor_unitario FROM listas_precios_items i
			JOIN productos p ON p.empresa_id = i.empresa_id AND p.codigo = i.producto
			JOIN listas_precios l ON l.empresa_id = i.empresa_id AND l.codigo = i.lista
			WHERE i.empresa_id=$1 AND p.tipo_igv = 1 AND l.moneda = 'PEN' AND i.valor_unitario > 0 AND NOT p.tasa_general)
		SELECT lista, codigo, descripcion, antes, round(` + "(round(antes, 2) + round(round(antes, 2) * $2::numeric / 100, 2))" + ` / (1 + $3::numeric / 100), 10) AS despues FROM v`
	rows, err := s.pool.Query(ctx, `SELECT lista, codigo, descripcion, antes::text, despues::text,
			to_char(`+fmt.Sprintf(precio, "antes", "$2")+`, 'FM999999999990.00'), to_char(`+fmt.Sprintf(precio, "despues", "$3")+`, 'FM999999999990.00')
		FROM (`+valores+`) x ORDER BY lista, codigo`, empresa, ant, nue)
	if err != nil {
		return nil, err
	}
	cambios, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (CambioValor, error) {
		var c CambioValor
		err := r.Scan(&c.Lista, &c.Producto, &c.Descripcion, &c.Antes, &c.Despues, &c.PrecioAntes, &c.Precio)
		c.Antes, c.Despues = recortarCeros(c.Antes), recortarCeros(c.Despues)
		return c, err
	})
	if err != nil || !aplicar {
		return cambios, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	nuevo := func(v string) string {
		return "round(" + fmt.Sprintf(precio, v, "$2") + " / (1 + $3::numeric / 100), 10)"
	}
	if _, err := tx.Exec(ctx, `UPDATE productos SET valor_unitario = `+nuevo("valor_unitario")+`
		WHERE empresa_id=$1 AND tipo_igv = 1 AND moneda = 'PEN' AND valor_unitario > 0 AND NOT tasa_general`, empresa, ant, nue); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `UPDATE listas_precios_items i SET valor_unitario = `+nuevo("i.valor_unitario")+`
		FROM productos p, listas_precios l
		WHERE i.empresa_id=$1 AND p.empresa_id = i.empresa_id AND p.codigo = i.producto AND l.empresa_id = i.empresa_id AND l.codigo = i.lista
			AND p.tipo_igv = 1 AND l.moneda = 'PEN' AND i.valor_unitario > 0 AND NOT p.tasa_general`, empresa, ant, nue); err != nil {
		return nil, err
	}
	return cambios, tx.Commit(ctx)
}

// recortarCeros drops the trailing zeros of a decimal.
func recortarCeros(s string) string {
	if strings.Contains(s, ".") {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	return s
}

// TipoCambioSUNAT is SUNAT's dollar rate (buying and selling) for a day: the
// day's or the latest earlier one, fetched when missing.
func (s *Service) TipoCambioSUNAT(ctx context.Context, fecha time.Time) (compra, venta money.Rate, err error) {
	if compra, _, err = s.contab.RateFor(ctx, fecha, contab.ConvCompra); err != nil {
		return 0, 0, err
	}
	venta, _, err = s.contab.RateFor(ctx, fecha, contab.ConvVenta)
	return compra, venta, err
}

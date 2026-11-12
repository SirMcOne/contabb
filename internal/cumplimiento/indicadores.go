package cumplimiento

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"contabb/internal/money"
)

// Indicadores sum up how the company complies over twelve months up to
// Hasta: orders finished on time, what is overdue now, the fines exposed
// by the overdue obligations, and the findings.
type Indicadores struct {
	Desde, Hasta         time.Time
	Finalizadas, ATiempo int // finished in the period, and those by their due date
	NoAplica             int
	Abiertas, Vencidas   int // now
	MultaUIT             float64
	UIT                  money.Amount
	Exposicion           money.Amount // the fines of the overdue obligations, in soles
	PorArea              []FilaArea
	Contratistas         []FilaContratista
	Meses                []FilaMes
	HAbiertos, HVencidos int
	HCerrados, HNoEficaz int // findings closed in the period, and verifications that failed
	HPorSeveridad        map[string]int
	Monto                money.Amount // spent by the finished orders
}

// Pct is the share finished on time, or -1 with nothing finished.
func (i Indicadores) Pct() int { return pct(i.ATiempo, i.Finalizadas) }

func pct(a, b int) int {
	if b == 0 {
		return -1
	}
	return a * 100 / b
}

// FilaArea is an area's line.
type FilaArea struct {
	Area                 string
	Finalizadas, ATiempo int
	Abiertas, Vencidas   int
	Monto                money.Amount
}

func (f FilaArea) Pct() int { return pct(f.ATiempo, f.Finalizadas) }

// FilaContratista is a contractor's line.
type FilaContratista struct {
	Doc, Nombre          string
	Finalizadas, ATiempo int // against the agreed response time
	Dias                 float64
	Monto                money.Amount
}

func (f FilaContratista) Pct() int { return pct(f.ATiempo, f.Finalizadas) }

// FilaMes is a month's line.
type FilaMes struct {
	Mes                  time.Time
	Finalizadas, ATiempo int
}

func (f FilaMes) Pct() int { return pct(f.ATiempo, f.Finalizadas) }

// NumMes is the month's number, 1 to 12.
func (f FilaMes) NumMes() int { return int(f.Mes.Month()) }

func (s *Service) Indicadores(ctx context.Context, empresa int, hasta time.Time) (Indicadores, error) {
	ind := Indicadores{Hasta: hasta, Desde: time.Date(hasta.Year(), hasta.Month()-11, 1, 0, 0, 0, 0, time.UTC), HPorSeveridad: map[string]int{}}
	hoyF := hoy()
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE estado='finalizada'), count(*) FILTER (WHERE estado='finalizada' AND cerrada::date <= vence),
			count(*) FILTER (WHERE estado='no_aplica'), COALESCE(sum(monto) FILTER (WHERE estado='finalizada'), 0)
		FROM cumplimiento_ordenes WHERE empresa_id=$1 AND cerrada::date BETWEEN $2 AND $3`, empresa, ind.Desde, hasta).
		Scan(&ind.Finalizadas, &ind.ATiempo, &ind.NoAplica, &ind.Monto); err != nil {
		return ind, err
	}
	if err := s.pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE vence < $2) FROM cumplimiento_ordenes
		WHERE empresa_id=$1 AND estado NOT IN ('finalizada', 'no_aplica')`, empresa, hoyF).Scan(&ind.Abiertas, &ind.Vencidas); err != nil {
		return ind, err
	}
	// each overdue obligation counts its fine once
	if err := s.pool.QueryRow(ctx, `SELECT COALESCE(sum(b.multa_uit), 0)::float8 FROM cumplimiento_obligaciones b
		WHERE b.empresa_id=$1 AND EXISTS (SELECT 1 FROM cumplimiento_ordenes o WHERE o.obligacion_id = b.id
			AND o.estado NOT IN ('finalizada', 'no_aplica') AND o.vence < $2)`, empresa, hoyF).Scan(&ind.MultaUIT); err != nil {
		return ind, err
	}
	var uit *float64
	s.pool.QueryRow(ctx, `SELECT valor::float8 FROM laboral_parametros WHERE pais='PE' AND clave='uit' AND desde <= $1 ORDER BY desde DESC LIMIT 1`,
		hoyF).Scan(&uit)
	if uit != nil {
		ind.UIT = money.Amount(*uit * 100)
		ind.Exposicion = money.Amount(ind.MultaUIT * *uit * 100)
	}

	rows, err := s.pool.Query(ctx, `SELECT COALESCE(NULLIF(b.area, ''), '—'),
			count(*) FILTER (WHERE o.estado='finalizada' AND o.cerrada::date BETWEEN $2 AND $3),
			count(*) FILTER (WHERE o.estado='finalizada' AND o.cerrada::date BETWEEN $2 AND $3 AND o.cerrada::date <= o.vence),
			count(*) FILTER (WHERE o.estado NOT IN ('finalizada', 'no_aplica')),
			count(*) FILTER (WHERE o.estado NOT IN ('finalizada', 'no_aplica') AND o.vence < $4),
			COALESCE(sum(o.monto) FILTER (WHERE o.estado='finalizada' AND o.cerrada::date BETWEEN $2 AND $3), 0)
		FROM cumplimiento_ordenes o JOIN cumplimiento_obligaciones b ON b.id = o.obligacion_id
		WHERE o.empresa_id=$1 GROUP BY 1 ORDER BY 5 DESC, 1`, empresa, ind.Desde, hasta, hoyF)
	if err != nil {
		return ind, err
	}
	if ind.PorArea, err = pgx.CollectRows(rows, pgx.RowToStructByPos[FilaArea]); err != nil {
		return ind, err
	}

	rows, err = s.pool.Query(ctx, `SELECT o.proveedor_doc, (array_agg(b.proveedor ORDER BY o.id DESC))[1],
			count(*) FILTER (WHERE b.sla_dias > 0), count(*) FILTER (WHERE b.sla_dias > 0 AND o.cerrada::date - o.creado::date <= b.sla_dias),
			COALESCE(avg(o.cerrada::date - o.creado::date), 0)::float8, COALESCE(sum(o.monto), 0)
		FROM cumplimiento_ordenes o JOIN cumplimiento_obligaciones b ON b.id = o.obligacion_id
		WHERE o.empresa_id=$1 AND o.proveedor_doc <> '' AND o.estado='finalizada' AND o.cerrada::date BETWEEN $2 AND $3
		GROUP BY 1 ORDER BY 3 DESC, 2`, empresa, ind.Desde, hasta)
	if err != nil {
		return ind, err
	}
	if ind.Contratistas, err = pgx.CollectRows(rows, pgx.RowToStructByPos[FilaContratista]); err != nil {
		return ind, err
	}

	rows, err = s.pool.Query(ctx, `SELECT m::date,
			count(o.id) FILTER (WHERE o.estado='finalizada'), count(o.id) FILTER (WHERE o.estado='finalizada' AND o.cerrada::date <= o.vence)
		FROM generate_series($2::date, $3::date, '1 month') m
		LEFT JOIN cumplimiento_ordenes o ON o.empresa_id=$1 AND date_trunc('month', o.cerrada) = m
		GROUP BY 1 ORDER BY 1`, empresa, ind.Desde, time.Date(hasta.Year(), hasta.Month(), 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		return ind, err
	}
	if ind.Meses, err = pgx.CollectRows(rows, pgx.RowToStructByPos[FilaMes]); err != nil {
		return ind, err
	}

	if err := s.pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE estado NOT IN ('cerrado', 'anulado')),
			count(*) FILTER (WHERE estado NOT IN ('cerrado', 'anulado') AND limite < $4),
			count(*) FILTER (WHERE estado = 'cerrado' AND verificado::date BETWEEN $2 AND $3),
			count(*) FILTER (WHERE verificacion LIKE '%No eficaz%' AND creado::date BETWEEN $2 AND $3)
		FROM cumplimiento_hallazgos WHERE empresa_id=$1`, empresa, ind.Desde, hasta, hoyF).
		Scan(&ind.HAbiertos, &ind.HVencidos, &ind.HCerrados, &ind.HNoEficaz); err != nil {
		return ind, err
	}
	rows, err = s.pool.Query(ctx, `SELECT severidad, count(*)::int FROM cumplimiento_hallazgos WHERE empresa_id=$1
		AND estado NOT IN ('cerrado', 'anulado') GROUP BY 1`, empresa)
	if err != nil {
		return ind, err
	}
	defer rows.Close()
	for rows.Next() {
		var sev string
		var n int
		if err := rows.Scan(&sev, &n); err != nil {
			return ind, err
		}
		ind.HPorSeveridad[sev] = n
	}
	return ind, rows.Err()
}

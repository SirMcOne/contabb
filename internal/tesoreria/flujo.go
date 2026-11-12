package tesoreria

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"contabb/internal/compras"
	"contabb/internal/contab"
	"contabb/internal/crm"
	"contabb/internal/money"
)

// ---- partidas a mano ----

// Partida is an expected receipt or payment typed by hand, once or every
// month until a date.
type Partida struct {
	ID       int64
	Fecha    time.Time
	Concepto string
	Tipo     string // ingreso or egreso
	Importe  money.Amount
	Moneda   string
	Mensual  bool
	Hasta    time.Time
}

func (s *Service) Partidas(ctx context.Context, empresa int) ([]Partida, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, fecha, concepto, tipo, importe, moneda, mensual, COALESCE(hasta, '0001-01-01')
		FROM flujo_partidas WHERE empresa_id=$1 ORDER BY fecha, id`, empresa)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Partida])
}

func (s *Service) GuardarPartida(ctx context.Context, empresa int, p Partida) error {
	p.Concepto = strings.TrimSpace(p.Concepto)
	var errs contab.ValidationError
	if p.Fecha.IsZero() {
		errs = append(errs, "indique la fecha")
	}
	if p.Concepto == "" {
		errs = append(errs, "indique el concepto")
	}
	if p.Tipo != "ingreso" && p.Tipo != "egreso" {
		errs = append(errs, "elija si es un ingreso o un egreso")
	}
	if p.Importe <= 0 {
		errs = append(errs, "el importe debe ser mayor que cero")
	}
	if p.Moneda != "MN" && p.Moneda != "US" {
		errs = append(errs, "la moneda es soles o dólares")
	}
	if p.Mensual && !p.Hasta.IsZero() && p.Hasta.Before(p.Fecha) {
		errs = append(errs, "la última fecha es anterior a la primera")
	}
	if len(errs) > 0 {
		return errs
	}
	var hasta *time.Time
	if p.Mensual && !p.Hasta.IsZero() {
		hasta = &p.Hasta
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO flujo_partidas (empresa_id, fecha, concepto, tipo, importe, moneda, mensual, hasta)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`, empresa, p.Fecha, p.Concepto, p.Tipo, p.Importe, p.Moneda, p.Mensual, hasta)
	return err
}

func (s *Service) EliminarPartida(ctx context.Context, empresa int, id int64) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM flujo_partidas WHERE id=$1 AND empresa_id=$2`, id, empresa)
	return err
}

// ---- proyección ----

// Columna is a period of the projection.
type Columna struct {
	Desde, Hasta      time.Time
	Etiqueta          string
	Inicial           money.Amount
	Cobros, Pagos     money.Amount // from the receivables and payables by due date
	Ingresos, Egresos money.Amount // typed by hand
	Final             money.Amount
}

// Neto is what the period adds.
func (c Columna) Neto() money.Amount { return c.Cobros + c.Ingresos - c.Pagos - c.Egresos }

// Linea is a document or item behind a figure of the projection.
type Linea struct {
	Fecha    time.Time
	Concepto string
	Tercero  string
	Importe  money.Amount
	Vencido  bool
}

// Flujo is the cash projected for a currency.
type Flujo struct {
	Moneda         string
	Periodo        string       // semana or mes
	Saldo          money.Amount // cash and banks today
	Cuentas        []CuentaBanco
	Columnas       []Columna
	VencidoCobrar  money.Amount // overdue: counted in the first period
	VencidoPagar   money.Amount
	Cobros, Pagos  []Linea
	Otros          []Linea
	PrimerNegativo string // the first period that ends below zero
}

// columnas lays out the periods from hoy: 13 weeks from Monday, or 6 months.
func columnas(periodo string, hoy time.Time) []Columna {
	var cols []Columna
	if periodo == "mes" {
		d := time.Date(hoy.Year(), hoy.Month(), 1, 0, 0, 0, 0, time.UTC)
		meses := []string{"", "ene", "feb", "mar", "abr", "may", "jun", "jul", "ago", "sep", "oct", "nov", "dic"}
		for i := 0; i < 6; i++ {
			fin := d.AddDate(0, 1, -1)
			cols = append(cols, Columna{Desde: d, Hasta: fin, Etiqueta: fmt.Sprintf("%s %d", meses[d.Month()], d.Year())})
			d = d.AddDate(0, 1, 0)
		}
		return cols
	}
	d := hoy.AddDate(0, 0, -((int(hoy.Weekday()) + 6) % 7))
	for i := 0; i < 13; i++ {
		fin := d.AddDate(0, 0, 6)
		cols = append(cols, Columna{Desde: d, Hasta: fin, Etiqueta: d.Format("02/01")})
		d = d.AddDate(0, 0, 7)
	}
	return cols
}

// en is the index of the period holding a date; overdue goes to the first,
// beyond the horizon -1.
func en(cols []Columna, f time.Time) int {
	if f.Before(cols[0].Desde) {
		return 0
	}
	for i, c := range cols {
		if !f.After(c.Hasta) {
			return i
		}
	}
	return -1
}

// Proyeccion projects a currency's cash by week (13) or month (6).
func (s *Service) Proyeccion(ctx context.Context, empresa int, moneda, periodo string) (Flujo, error) {
	if moneda != "US" {
		moneda = "MN"
	}
	if periodo != "mes" {
		periodo = "semana"
	}
	h := hoy()
	f := Flujo{Moneda: moneda, Periodo: periodo, Columnas: columnas(periodo, h)}
	cuentas, err := s.Cuentas(ctx, empresa, h)
	if err != nil {
		return f, err
	}
	for _, c := range cuentas {
		if c.Moneda == moneda {
			f.Cuentas = append(f.Cuentas, c)
			f.Saldo += c.Saldo
		}
	}
	cxc, err := s.crm.CuentasPorCobrar(ctx, empresa, crm.FiltroCxC{Hasta: h, Moneda: moneda})
	if err != nil {
		return f, err
	}
	for _, d := range cxc {
		ven := d.FechaVen
		if ven.IsZero() {
			ven = d.FechaDoc
		}
		i := en(f.Columnas, ven)
		if i < 0 || d.Saldo <= 0 {
			continue
		}
		f.Columnas[i].Cobros += d.Saldo
		vencido := ven.Before(h)
		if vencido {
			f.VencidoCobrar += d.Saldo
		}
		f.Cobros = append(f.Cobros, Linea{Fecha: ven, Concepto: d.TipoDoc + " " + d.NumDoc, Tercero: d.Cliente, Importe: d.Saldo, Vencido: vencido})
	}
	cxp, err := s.cmp.CuentasPorPagar(ctx, empresa, compras.FiltroCxP{Hasta: h, Moneda: moneda})
	if err != nil {
		return f, err
	}
	for _, d := range cxp {
		ven := d.FechaVen
		if ven.IsZero() {
			ven = d.FechaDoc
		}
		i := en(f.Columnas, ven)
		if i < 0 || d.Saldo <= 0 {
			continue
		}
		f.Columnas[i].Pagos += d.Saldo
		vencido := ven.Before(h)
		if vencido {
			f.VencidoPagar += d.Saldo
		}
		f.Pagos = append(f.Pagos, Linea{Fecha: ven, Concepto: d.TipoDoc + " " + d.NumDoc, Tercero: d.Proveedor, Importe: d.Saldo, Vencido: vencido})
	}
	partidas, err := s.Partidas(ctx, empresa)
	if err != nil {
		return f, err
	}
	fin := f.Columnas[len(f.Columnas)-1].Hasta
	for _, p := range partidas {
		if p.Moneda != moneda {
			continue
		}
		for fecha := p.Fecha; !fecha.After(fin); fecha = fecha.AddDate(0, 1, 0) {
			if p.Mensual && p.Hasta.Year() > 1 && fecha.After(p.Hasta) {
				break
			}
			// a single item still expected counts even if late; a monthly one, from the current period
			if !p.Mensual || !fecha.Before(f.Columnas[0].Desde) {
				i := en(f.Columnas, fecha)
				imp := p.Importe
				if p.Tipo == "ingreso" {
					f.Columnas[i].Ingresos += imp
				} else {
					f.Columnas[i].Egresos += imp
					imp = -imp
				}
				f.Otros = append(f.Otros, Linea{Fecha: fecha, Concepto: p.Concepto, Importe: imp, Vencido: fecha.Before(h)})
			}
			if !p.Mensual {
				break
			}
		}
	}
	saldo := f.Saldo
	for i := range f.Columnas {
		c := &f.Columnas[i]
		c.Inicial = saldo
		saldo += c.Neto()
		c.Final = saldo
		if saldo < 0 && f.PrimerNegativo == "" {
			f.PrimerNegativo = c.Etiqueta
		}
	}
	return f, nil
}

// ---- flujo real ----

// MesReal is the money that came in and went out of cash and banks in a month.
type MesReal struct {
	Mes               time.Time
	Ingresos, Egresos money.Amount
}

func (m MesReal) Neto() money.Amount { return m.Ingresos - m.Egresos }

// Real sums the movements of the accounts 10 of a currency in the last six
// months up to hasta. Transfers between those accounts are left out.
func (s *Service) Real(ctx context.Context, empresa int, moneda string, hasta time.Time) ([]MesReal, error) {
	desde := time.Date(hasta.Year(), hasta.Month()-5, 1, 0, 0, 0, 0, time.UTC)
	rows, err := s.pool.Query(ctx, `SELECT m::date,
			COALESCE(sum(x.d), 0), COALESCE(sum(x.h), 0)
		FROM generate_series($2::date, $3::date, '1 month') m
		LEFT JOIN LATERAL (
			SELECT CASE WHEN l.dh='D' THEN l.`+columna(moneda)+` ELSE 0 END AS d, CASE WHEN l.dh='H' THEN l.`+columna(moneda)+` ELSE 0 END AS h
			FROM comprobante_lineas l JOIN comprobantes v ON v.id = l.comprobante_id JOIN cuentas c ON c.empresa_id = l.empresa_id AND c.codigo = l.cuenta
			WHERE l.empresa_id=$1 AND v.estado='V' AND l.cuenta LIKE '10%' AND (c.moneda_ref = 'US') = ($4 = 'US')
				AND date_trunc('month', v.fecha) = m
				AND EXISTS (SELECT 1 FROM comprobante_lineas o WHERE o.comprobante_id = l.comprobante_id AND o.cuenta NOT LIKE '10%')
		) x ON true
		GROUP BY 1 ORDER BY 1`, empresa, desde, time.Date(hasta.Year(), hasta.Month(), 1, 0, 0, 0, 0, time.UTC), moneda)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[MesReal])
}

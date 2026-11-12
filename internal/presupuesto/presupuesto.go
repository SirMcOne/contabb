// Package presupuesto keeps the budgets by account, cost center and month,
// and compares them with what was posted.
package presupuesto

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"contabb/internal/contab"
	"contabb/internal/money"
)

type Service struct {
	pool *pgxpool.Pool
}

func New(pool *pgxpool.Pool) *Service { return &Service{pool: pool} }

func nullUsuario(id int) *int {
	if id == 0 {
		return nil
	}
	return &id
}

// Presupuesto is a version of a year's budget.
type Presupuesto struct {
	ID       int64
	Anio     int
	Nombre   string
	Estado   string // borrador or aprobado
	Aprobado *time.Time
	Creado   time.Time
	Total    money.Amount // expenses less income: what the year costs
	Lineas   int
}

func (p Presupuesto) Borrador() bool { return p.Estado == "borrador" }

const presupuestoSelect = `SELECT p.id, p.anio, p.nombre, p.estado, p.aprobado, p.creado,
		COALESCE((SELECT sum(CASE WHEN i.cuenta LIKE '7%' THEN -i.importe ELSE i.importe END) FROM presupuesto_importes i WHERE i.presupuesto_id = p.id), 0),
		(SELECT count(DISTINCT (i.cuenta, i.centro)) FROM presupuesto_importes i WHERE i.presupuesto_id = p.id)::int
	FROM presupuestos p`

func (s *Service) Lista(ctx context.Context, empresa, anio int) ([]Presupuesto, error) {
	rows, err := s.pool.Query(ctx, presupuestoSelect+` WHERE p.empresa_id=$1 AND ($2 = 0 OR p.anio=$2) ORDER BY p.anio DESC, p.estado, p.id DESC`, empresa, anio)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Presupuesto])
}

func (s *Service) Presupuesto(ctx context.Context, empresa int, id int64) (Presupuesto, error) {
	rows, err := s.pool.Query(ctx, presupuestoSelect+` WHERE p.id=$1 AND p.empresa_id=$2`, id, empresa)
	if err != nil {
		return Presupuesto{}, err
	}
	return pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[Presupuesto])
}

// Aprobado is the approved budget of a year, if any.
func (s *Service) Aprobado(ctx context.Context, empresa, anio int) (int64, error) {
	var id int64
	err := s.pool.QueryRow(ctx, `SELECT id FROM presupuestos WHERE empresa_id=$1 AND anio=$2 AND estado='aprobado'`, empresa, anio).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	return id, err
}

// Base is where a new budget's amounts come from.
type Base struct {
	Origen      string // vacio, real (what was posted in a year) or copia (another budget)
	Anio        int    // of the posted amounts
	Presupuesto int64  // to copy
	Ajuste      money.Rate
}

// Crear opens a draft budget, empty or filled from a year's actuals or
// another budget, adjusted by a percentage.
func (s *Service) Crear(ctx context.Context, empresa, anio int, nombre string, b Base) (int64, error) {
	nombre = strings.TrimSpace(nombre)
	var errs contab.ValidationError
	if anio < 2000 || anio > 2100 {
		errs = append(errs, "indique el año")
	}
	if nombre == "" {
		errs = append(errs, "indique el nombre")
	}
	if b.Origen == "copia" && b.Presupuesto == 0 {
		errs = append(errs, "elija el presupuesto a copiar")
	}
	if len(errs) > 0 {
		return 0, errs
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	var id int64
	if err := tx.QueryRow(ctx, `INSERT INTO presupuestos (empresa_id, anio, nombre) VALUES ($1,$2,$3) RETURNING id`, empresa, anio, nombre).Scan(&id); err != nil {
		return 0, err
	}
	// the adjustment as a factor: 5 % is 1.05
	factor := fmt.Sprintf("(1 + %s / 100.0)", b.Ajuste.String())
	switch b.Origen {
	case "real":
		if _, err := tx.Exec(ctx, `INSERT INTO presupuesto_importes (presupuesto_id, cuenta, centro, mes, importe)
			SELECT $1, l.cuenta, l.centro_costo, v.mes,
				round(sum(CASE WHEN (l.cuenta LIKE '7%') = (l.dh = 'H') THEN l.importe_mn ELSE -l.importe_mn END) * `+factor+`, 2)
			FROM comprobante_lineas l JOIN comprobantes v ON v.id = l.comprobante_id
			WHERE l.empresa_id=$2 AND v.anio=$3 AND v.mes BETWEEN 1 AND 12 AND v.estado='V' AND (l.cuenta LIKE '6%' OR l.cuenta LIKE '7%') AND l.cuenta NOT LIKE '79%'
			GROUP BY l.cuenta, l.centro_costo, v.mes
			HAVING sum(CASE WHEN (l.cuenta LIKE '7%') = (l.dh = 'H') THEN l.importe_mn ELSE -l.importe_mn END) <> 0`, id, empresa, b.Anio); err != nil {
			return 0, err
		}
	case "copia":
		if _, err := tx.Exec(ctx, `INSERT INTO presupuesto_importes (presupuesto_id, cuenta, centro, mes, importe)
			SELECT $1, i.cuenta, i.centro, i.mes, round(i.importe * `+factor+`, 2)
			FROM presupuesto_importes i JOIN presupuestos p ON p.id = i.presupuesto_id WHERE p.id=$2 AND p.empresa_id=$3`, id, b.Presupuesto, empresa); err != nil {
			return 0, err
		}
	}
	return id, tx.Commit(ctx)
}

// Linea is a row of a budget: an account and cost center by month.
type Linea struct {
	Cuenta, Descripcion string
	Centro              string
	Meses               [12]money.Amount
}

func (l Linea) Total() money.Amount {
	var t money.Amount
	for _, m := range l.Meses {
		t += m
	}
	return t
}

// Ingreso tells income lines (class 7) from expenses.
func (l Linea) Ingreso() bool { return strings.HasPrefix(l.Cuenta, "7") }

func (s *Service) Lineas(ctx context.Context, empresa int, id int64) ([]Linea, error) {
	rows, err := s.pool.Query(ctx, `SELECT i.cuenta, COALESCE(c.descripcion, ''), i.centro, i.mes, i.importe
		FROM presupuesto_importes i JOIN presupuestos p ON p.id = i.presupuesto_id
		LEFT JOIN cuentas c ON c.empresa_id = p.empresa_id AND c.codigo = i.cuenta
		WHERE p.id=$1 AND p.empresa_id=$2 ORDER BY i.cuenta, i.centro, i.mes`, id, empresa)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Linea
	for rows.Next() {
		var cuenta, desc, centro string
		var mes int
		var imp money.Amount
		if err := rows.Scan(&cuenta, &desc, &centro, &mes, &imp); err != nil {
			return nil, err
		}
		if n := len(out); n == 0 || out[n-1].Cuenta != cuenta || out[n-1].Centro != centro {
			out = append(out, Linea{Cuenta: cuenta, Descripcion: desc, Centro: centro})
		}
		out[len(out)-1].Meses[mes-1] = imp
	}
	return out, rows.Err()
}

// Repartir spreads a yearly amount over the twelve months, the cents left
// over in December.
func Repartir(anual money.Amount) [12]money.Amount {
	var m [12]money.Amount
	cuota := anual / 12
	for i := range m {
		m[i] = cuota
	}
	m[11] += anual - cuota*12
	return m
}

func (s *Service) borrador(ctx context.Context, empresa int, id int64) error {
	var estado string
	if err := s.pool.QueryRow(ctx, `SELECT estado FROM presupuestos WHERE id=$1 AND empresa_id=$2`, id, empresa).Scan(&estado); err != nil {
		return contab.ValidationError{"el presupuesto no existe"}
	}
	if estado != "borrador" {
		return contab.ValidationError{"el presupuesto está aprobado: reábralo para cambiarlo"}
	}
	return nil
}

// validar checks the accounts and cost centers of the lines; a repeated
// account and center is an error.
func (s *Service) validar(ctx context.Context, empresa int, lineas []Linea) error {
	cuentas := map[string]bool{}
	rows, err := s.pool.Query(ctx, `SELECT codigo FROM cuentas WHERE empresa_id=$1 AND imputable`, empresa)
	if err != nil {
		return err
	}
	for rows.Next() {
		var c string
		rows.Scan(&c)
		cuentas[c] = true
	}
	rows.Close()
	centros := map[string]bool{"": true}
	rows, err = s.pool.Query(ctx, `SELECT clave FROM tablas_generales WHERE empresa_id=$1 AND tabla=$2`, empresa, contab.TablaCentrosCosto)
	if err != nil {
		return err
	}
	for rows.Next() {
		var c string
		rows.Scan(&c)
		centros[c] = true
	}
	rows.Close()
	var errs contab.ValidationError
	vistos := map[[2]string]bool{}
	for i, l := range lineas {
		n := fmt.Sprintf("línea %d: ", i+1)
		if !cuentas[l.Cuenta] {
			errs = append(errs, n+"la cuenta "+l.Cuenta+" no existe o no es imputable")
		}
		if !centros[l.Centro] {
			errs = append(errs, n+"el centro de costo "+l.Centro+" no existe")
		}
		k := [2]string{l.Cuenta, l.Centro}
		if vistos[k] {
			errs = append(errs, n+"la cuenta "+l.Cuenta+" con ese centro de costo se repite")
		}
		vistos[k] = true
		for _, m := range l.Meses {
			if m < 0 {
				errs = append(errs, n+"los importes no pueden ser negativos")
				break
			}
		}
	}
	if len(errs) > 0 {
		return errs
	}
	return nil
}

// Guardar replaces the lines of a draft budget. Lines with no amount are
// dropped.
func (s *Service) Guardar(ctx context.Context, empresa int, id int64, lineas []Linea) error {
	if err := s.borrador(ctx, empresa, id); err != nil {
		return err
	}
	var validas []Linea
	for _, l := range lineas {
		l.Cuenta, l.Centro = strings.TrimSpace(l.Cuenta), strings.TrimSpace(l.Centro)
		if l.Cuenta == "" && l.Total() == 0 {
			continue
		}
		validas = append(validas, l)
	}
	if err := s.validar(ctx, empresa, validas); err != nil {
		return err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `DELETE FROM presupuesto_importes WHERE presupuesto_id=$1`, id); err != nil {
		return err
	}
	for _, l := range validas {
		for m, imp := range l.Meses {
			if imp == 0 {
				continue
			}
			if _, err := tx.Exec(ctx, `INSERT INTO presupuesto_importes (presupuesto_id, cuenta, centro, mes, importe) VALUES ($1,$2,$3,$4,$5)`,
				id, l.Cuenta, l.Centro, m+1, imp); err != nil {
				return err
			}
		}
	}
	return tx.Commit(ctx)
}

// Importar adds or replaces lines from text: cuenta;centro;ene;…;dic, or
// cuenta;centro;anual to spread evenly.
func (s *Service) Importar(ctx context.Context, empresa int, id int64, texto string) (int, error) {
	if err := s.borrador(ctx, empresa, id); err != nil {
		return 0, err
	}
	var nuevas []Linea
	var errs contab.ValidationError
	for n, raw := range strings.Split(strings.ReplaceAll(texto, "\r", ""), "\n") {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		sep := ";"
		switch {
		case strings.Contains(raw, "\t"):
			sep = "\t"
		case !strings.Contains(raw, ";"):
			sep = ","
		}
		f := strings.Split(raw, sep)
		for i := range f {
			f[i] = strings.Trim(strings.TrimSpace(f[i]), `"`)
		}
		if len(f) != 3 && len(f) != 14 {
			if n == 0 {
				continue // a heading
			}
			errs = append(errs, fmt.Sprintf("línea %d: se esperan cuenta, centro y el importe anual o los doce meses", n+1))
			continue
		}
		l := Linea{Cuenta: f[0], Centro: f[1]}
		bad := false
		leer := func(v string) money.Amount {
			v = strings.ReplaceAll(v, ",", "")
			if v == "" {
				return 0
			}
			a, err := money.ParseAmount(v)
			if err != nil {
				bad = true
			}
			return a
		}
		if len(f) == 3 {
			l.Meses = Repartir(leer(f[2]))
		} else {
			for m := 0; m < 12; m++ {
				l.Meses[m] = leer(f[m+2])
			}
		}
		if bad {
			if n == 0 {
				continue
			}
			errs = append(errs, fmt.Sprintf("línea %d: importe no válido", n+1))
			continue
		}
		nuevas = append(nuevas, l)
	}
	if len(errs) > 0 {
		return 0, errs
	}
	if len(nuevas) == 0 {
		return 0, contab.ValidationError{"no hay líneas para importar"}
	}
	actuales, err := s.Lineas(ctx, empresa, id)
	if err != nil {
		return 0, err
	}
	pos := map[[2]string]int{}
	for i, l := range actuales {
		pos[[2]string{l.Cuenta, l.Centro}] = i
	}
	for _, l := range nuevas {
		if i, ok := pos[[2]string{l.Cuenta, l.Centro}]; ok {
			actuales[i].Meses = l.Meses
			continue
		}
		pos[[2]string{l.Cuenta, l.Centro}] = len(actuales)
		actuales = append(actuales, l)
	}
	return len(nuevas), s.Guardar(ctx, empresa, id, actuales)
}

// Aprobar makes a draft the year's budget; the one approved before goes
// back to draft.
func (s *Service) Aprobar(ctx context.Context, empresa, usuario int, id int64) error {
	p, err := s.Presupuesto(ctx, empresa, id)
	if err != nil {
		return contab.ValidationError{"el presupuesto no existe"}
	}
	if p.Lineas == 0 {
		return contab.ValidationError{"el presupuesto no tiene líneas"}
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `UPDATE presupuestos SET estado='borrador', aprobado=NULL, aprobado_por=NULL
		WHERE empresa_id=$1 AND anio=$2 AND estado='aprobado' AND id <> $3`, empresa, p.Anio, id); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE presupuestos SET estado='aprobado', aprobado=now(), aprobado_por=$3 WHERE id=$1 AND empresa_id=$2`,
		id, empresa, nullUsuario(usuario)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Service) Reabrir(ctx context.Context, empresa int, id int64) error {
	_, err := s.pool.Exec(ctx, `UPDATE presupuestos SET estado='borrador', aprobado=NULL, aprobado_por=NULL WHERE id=$1 AND empresa_id=$2`, id, empresa)
	return err
}

func (s *Service) Eliminar(ctx context.Context, empresa int, id int64) error {
	if err := s.borrador(ctx, empresa, id); err != nil {
		return err
	}
	_, err := s.pool.Exec(ctx, `DELETE FROM presupuestos WHERE id=$1 AND empresa_id=$2`, id, empresa)
	return err
}

// ---- ejecución ----

// Fila compares the budget of an account (and cost center) with what was
// posted in the months chosen.
type Fila struct {
	Cuenta, Descripcion string
	Centro              string
	Presupuesto, Real   money.Amount
	SinPresupuesto      bool // posted on an account the budget does not have
}

// Variacion is what the actual exceeds the budget by: for expenses,
// positive is overspent; for income, negative is a shortfall.
func (f Fila) Variacion() money.Amount { return f.Real - f.Presupuesto }

// Ejecutado is the actual as a percentage of the budget, in tenths.
func (f Fila) Ejecutado() int {
	if f.Presupuesto == 0 {
		return 0
	}
	return int(int64(f.Real) * 1000 / int64(f.Presupuesto))
}

func (f Fila) Ingreso() bool { return strings.HasPrefix(f.Cuenta, "7") }

// Excedido is an expense over its budget, or income under it.
func (f Fila) Excedido() bool {
	if f.Ingreso() {
		return f.Real < f.Presupuesto
	}
	return f.Real > f.Presupuesto
}

// Filtro chooses the months, the cost center (with its children) and
// whether to show each cost center or add them by account.
type Filtro struct {
	Desde, Hasta int
	Centro       string
	PorCentro    bool
}

// Ejecucion is the budget against the actuals.
type Ejecucion struct {
	Presupuesto
	Filtro
	Gastos, Ingresos []Fila
	// totals
	GastoPresupuesto, GastoReal     money.Amount
	IngresoPresupuesto, IngresoReal money.Amount
}

func (e Ejecucion) ResultadoPresupuesto() money.Amount {
	return e.IngresoPresupuesto - e.GastoPresupuesto
}
func (e Ejecucion) ResultadoReal() money.Amount { return e.IngresoReal - e.GastoReal }

func (s *Service) Ejecucion(ctx context.Context, empresa int, id int64, f Filtro) (Ejecucion, error) {
	p, err := s.Presupuesto(ctx, empresa, id)
	if err != nil {
		return Ejecucion{}, contab.ValidationError{"el presupuesto no existe"}
	}
	if f.Desde < 1 || f.Desde > 12 {
		f.Desde = 1
	}
	if f.Hasta < f.Desde || f.Hasta > 12 {
		f.Hasta = 12
	}
	f.Centro = strings.TrimSpace(f.Centro)
	e := Ejecucion{Presupuesto: p, Filtro: f}
	clave := func(cuenta, centro string) [2]string {
		if !f.PorCentro {
			centro = ""
		}
		return [2]string{cuenta, centro}
	}
	filas := map[[2]string]*Fila{}
	fila := func(cuenta, desc, centro string) *Fila {
		k := clave(cuenta, centro)
		if x, ok := filas[k]; ok {
			return x
		}
		x := &Fila{Cuenta: cuenta, Descripcion: desc, Centro: k[1]}
		filas[k] = x
		return x
	}
	rows, err := s.pool.Query(ctx, `SELECT i.cuenta, COALESCE(c.descripcion, ''), i.centro, sum(i.importe)
		FROM presupuesto_importes i LEFT JOIN cuentas c ON c.empresa_id=$2 AND c.codigo = i.cuenta
		WHERE i.presupuesto_id=$1 AND i.mes BETWEEN $3 AND $4 AND ($5 = '' OR i.centro LIKE $5 || '%')
		GROUP BY 1, 2, 3`, id, empresa, f.Desde, f.Hasta, f.Centro)
	if err != nil {
		return e, err
	}
	for rows.Next() {
		var cuenta, desc, centro string
		var imp money.Amount
		if err := rows.Scan(&cuenta, &desc, &centro, &imp); err != nil {
			rows.Close()
			return e, err
		}
		fila(cuenta, desc, centro).Presupuesto += imp
	}
	rows.Close()
	presupuestadas := map[string]bool{}
	for _, x := range filas {
		presupuestadas[x.Cuenta] = true
	}
	// the actuals: income (7) by its credits, the rest by its debits; 79 only
	// carries the expenses to the accounts 9, it is not income
	rows, err = s.pool.Query(ctx, `SELECT l.cuenta, COALESCE(c.descripcion, ''), l.centro_costo,
			sum(CASE WHEN (l.cuenta LIKE '7%') = (l.dh = 'H') THEN l.importe_mn ELSE -l.importe_mn END)
		FROM comprobante_lineas l JOIN comprobantes v ON v.id = l.comprobante_id
		LEFT JOIN cuentas c ON c.empresa_id = l.empresa_id AND c.codigo = l.cuenta
		WHERE l.empresa_id=$1 AND v.anio=$2 AND v.mes BETWEEN $3 AND $4 AND v.estado='V'
			AND ((l.cuenta LIKE '6%' OR l.cuenta LIKE '7%') AND l.cuenta NOT LIKE '79%' OR l.cuenta = ANY($6))
			AND ($5 = '' OR l.centro_costo LIKE $5 || '%')
		GROUP BY 1, 2, 3`, empresa, p.Anio, f.Desde, f.Hasta, f.Centro, keys(presupuestadas))
	if err != nil {
		return e, err
	}
	for rows.Next() {
		var cuenta, desc, centro string
		var imp money.Amount
		if err := rows.Scan(&cuenta, &desc, &centro, &imp); err != nil {
			rows.Close()
			return e, err
		}
		x := fila(cuenta, desc, centro)
		x.Real += imp
		x.SinPresupuesto = !presupuestadas[cuenta]
	}
	rows.Close()
	for _, x := range filas {
		if x.Presupuesto == 0 && x.Real == 0 {
			continue
		}
		if x.Ingreso() {
			e.Ingresos = append(e.Ingresos, *x)
			e.IngresoPresupuesto += x.Presupuesto
			e.IngresoReal += x.Real
		} else {
			e.Gastos = append(e.Gastos, *x)
			e.GastoPresupuesto += x.Presupuesto
			e.GastoReal += x.Real
		}
	}
	orden := func(l []Fila) {
		sort.Slice(l, func(i, j int) bool {
			if l[i].Cuenta != l[j].Cuenta {
				return l[i].Cuenta < l[j].Cuenta
			}
			return l[i].Centro < l[j].Centro
		})
	}
	orden(e.Gastos)
	orden(e.Ingresos)
	return e, nil
}

func keys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

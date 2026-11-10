package planilla

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"contabb/internal/contab"
	"contabb/internal/money"
)

// DefParametro describes a legal value: its key, name and unit.
type DefParametro struct{ Clave, Nombre, Unidad string }

// Parametros are the legal values the payroll reads, in display order.
var Parametros = []DefParametro{
	{"uit", "Unidad impositiva tributaria (UIT)", "S/"},
	{"rmv", "Remuneración mínima vital (RMV)", "S/"},
	{"essalud", "EsSalud a cargo del empleador", "%"},
	{"eps_credito", "Crédito contra EsSalud con EPS", "% del aporte"},
	{"onp", "Sistema Nacional de Pensiones (ONP)", "%"},
	{"asignacion_familiar", "Asignación familiar", "% de la RMV"},
	{"sobretiempo_25", "Sobretiempo: dos primeras horas", "% de recargo"},
	{"sobretiempo_35", "Sobretiempo: horas siguientes", "% de recargo"},
	{"nocturno", "Trabajo nocturno", "% sobre la RMV"},
	{"bonificacion_essalud", "Bonificación extraordinaria con EsSalud", "% de la gratificación"},
	{"bonificacion_eps", "Bonificación extraordinaria con EPS", "% de la gratificación"},
	{"quinta_deduccion_uit", "Deducción de rentas de quinta categoría", "UIT"},
	{"quinta_gastos_uit", "Deducción adicional por gastos", "UIT"},
	{"senati", "Contribución al SENATI (actividades industriales)", "%"},
}

func defParametro(clave string) (DefParametro, bool) {
	for _, d := range Parametros {
		if d.Clave == clave {
			return d, true
		}
	}
	return DefParametro{}, false
}

// Parametro is a legal value in force from a date.
type Parametro struct {
	DefParametro
	Desde time.Time
	Valor money.Rate
}

// AFP holds a private pension fund's rates (in %) from a month on.
type AFP struct {
	Codigo, Nombre                                             string
	Desde                                                      time.Time
	Aporte, Prima, ComisionFlujo, ComisionMixta, ComisionSaldo money.Rate
	Tope                                                       money.Amount
}

// Regimen is a labour regime and the benefits it grants.
type Regimen struct {
	Codigo, Nombre                       string
	Gratificacion                        money.Rate // salaries per bonus
	CTSDias, VacacionesDias              int
	AsignacionFamiliar                   bool
	IndemnizacionDias, IndemnizacionTope int
	Utilidades, CalculoEspecial, Activo  bool
	Notas                                string
}

// Tramo is an income tax bracket; HastaUIT is 0 for the last one.
type Tramo struct {
	Desde          time.Time
	HastaUIT, Tasa money.Rate
}

type Feriado struct {
	Fecha       time.Time
	Descripcion string
}

// Legislacion gathers a country's labour rules as of a date: the values
// in force, their history, the regimes, the brackets and the holidays of
// the date's year.
type Legislacion struct {
	Pais      string
	Fecha     time.Time
	Vigentes  []Parametro // one per key, the one in force at Fecha
	Historia  []Parametro
	AFP       []AFP // in force at Fecha
	AFPs      []AFP // every month loaded
	Regimenes []Regimen
	Quinta    []Tramo
	Feriados  []Feriado
}

// Valor is the value of a key in force at the date of l.
func (l Legislacion) Valor(clave string) money.Rate {
	for _, p := range l.Vigentes {
		if p.Clave == clave {
			return p.Valor
		}
	}
	return 0
}

func (s *Service) Legislacion(ctx context.Context, pais string, fecha time.Time) (Legislacion, error) {
	l := Legislacion{Pais: pais, Fecha: fecha}
	rows, err := s.pool.Query(ctx, `SELECT clave, desde, valor FROM laboral_parametros WHERE pais=$1 ORDER BY clave, desde DESC`, pais)
	if err != nil {
		return l, err
	}
	hist, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Parametro, error) {
		var p Parametro
		err := r.Scan(&p.Clave, &p.Desde, &p.Valor)
		return p, err
	})
	if err != nil {
		return l, err
	}
	for _, d := range Parametros {
		for _, p := range hist {
			if p.Clave != d.Clave {
				continue
			}
			p.DefParametro = d
			l.Historia = append(l.Historia, p)
			if !p.Desde.After(fecha) && (len(l.Vigentes) == 0 || l.Vigentes[len(l.Vigentes)-1].Clave != d.Clave) {
				l.Vigentes = append(l.Vigentes, p)
			}
		}
	}

	if l.AFPs, err = s.afps(ctx, pais); err != nil {
		return l, err
	}
	for _, a := range l.AFPs {
		if a.Desde.After(fecha) || len(l.AFP) > 0 && l.AFP[len(l.AFP)-1].Codigo == a.Codigo {
			continue
		}
		l.AFP = append(l.AFP, a)
	}
	if l.Regimenes, err = s.Regimenes(ctx, pais, true); err != nil {
		return l, err
	}

	rows, err = s.pool.Query(ctx, `SELECT desde, COALESCE(hasta_uit, 0), tasa FROM laboral_quinta_tramos
		WHERE pais=$1 AND desde = (SELECT max(desde) FROM laboral_quinta_tramos WHERE pais=$1 AND desde <= $2)
		ORDER BY hasta_uit NULLS LAST`, pais, fecha)
	if err != nil {
		return l, err
	}
	if l.Quinta, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Tramo, error) {
		var t Tramo
		err := r.Scan(&t.Desde, &t.HastaUIT, &t.Tasa)
		return t, err
	}); err != nil {
		return l, err
	}
	l.Feriados, err = s.Feriados(ctx, pais, fecha.Year())
	return l, err
}

// afps lists every month loaded, each fund's latest first.
func (s *Service) afps(ctx context.Context, pais string) ([]AFP, error) {
	rows, err := s.pool.Query(ctx, `SELECT a.codigo, COALESCE(t.abreviada, a.codigo), a.desde, a.aporte, a.prima, a.comision_flujo,
			a.comision_mixta, a.comision_saldo, a.tope
		FROM laboral_afp a LEFT JOIN laboral_tablas t ON t.pais=a.pais AND t.tabla=$2 AND t.clave=a.codigo
		WHERE a.pais=$1 ORDER BY a.codigo, a.desde DESC`, pais, TablaRegimenPensionario)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (AFP, error) {
		var a AFP
		err := r.Scan(&a.Codigo, &a.Nombre, &a.Desde, &a.Aporte, &a.Prima, &a.ComisionFlujo, &a.ComisionMixta, &a.ComisionSaldo, &a.Tope)
		return a, err
	})
}

// Regimenes lists the regimes; inactive ones only with todos.
func (s *Service) Regimenes(ctx context.Context, pais string, todos bool) ([]Regimen, error) {
	rows, err := s.pool.Query(ctx, `SELECT codigo, nombre, gratificacion, cts_dias, vacaciones_dias, asignacion_familiar, indemnizacion_dias,
			indemnizacion_tope, utilidades, calculo_especial, activo, notas
		FROM laboral_regimenes WHERE pais=$1 AND (activo OR $2) ORDER BY codigo`, pais, todos)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Regimen, error) {
		var g Regimen
		err := r.Scan(&g.Codigo, &g.Nombre, &g.Gratificacion, &g.CTSDias, &g.VacacionesDias, &g.AsignacionFamiliar, &g.IndemnizacionDias,
			&g.IndemnizacionTope, &g.Utilidades, &g.CalculoEspecial, &g.Activo, &g.Notas)
		return g, err
	})
}

func (s *Service) Feriados(ctx context.Context, pais string, anio int) ([]Feriado, error) {
	rows, err := s.pool.Query(ctx, `SELECT fecha, descripcion FROM laboral_feriados
		WHERE pais=$1 AND fecha >= make_date($2, 1, 1) AND fecha < make_date($2 + 1, 1, 1) ORDER BY fecha`, pais, anio)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Feriado, error) {
		var f Feriado
		err := r.Scan(&f.Fecha, &f.Descripcion)
		return f, err
	})
}

// ---- maintenance from the platform console (owner's connection) ----

// GuardarParametro sets the value of a key from a date on.
func (s *Service) GuardarParametro(ctx context.Context, autor Autor, pais, clave string, desde time.Time, valor money.Rate) error {
	var errs contab.ValidationError
	if _, ok := defParametro(clave); !ok {
		errs = append(errs, "elija el valor legal de la lista")
	}
	if desde.IsZero() {
		errs = append(errs, "indique desde cuándo rige")
	}
	if valor <= 0 {
		errs = append(errs, "el valor debe ser mayor que cero")
	}
	if len(errs) > 0 {
		return errs
	}
	d, _ := defParametro(clave)
	return s.registrar(ctx, autor, pais, "parametro", d.Nombre+" desde el "+desde.Format("02/01/2006"),
		`laboral_parametros t WHERE pais=$1 AND clave=$2 AND desde=$3`, []any{pais, clave, desde}, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `INSERT INTO laboral_parametros (pais, clave, desde, valor) VALUES ($1,$2,$3,$4)
				ON CONFLICT (pais, clave, desde) DO UPDATE SET valor=EXCLUDED.valor`, pais, clave, desde, valor)
			return err
		})
}

// EliminarParametro removes one value; the last value of a key stays.
func (s *Service) EliminarParametro(ctx context.Context, autor Autor, pais, clave string, desde time.Time) error {
	d, _ := defParametro(clave)
	return s.registrar(ctx, autor, pais, "parametro", d.Nombre+" desde el "+desde.Format("02/01/2006"),
		`laboral_parametros t WHERE pais=$1 AND clave=$2 AND desde=$3`, []any{pais, clave, desde}, func(tx pgx.Tx) error {
			tag, err := tx.Exec(ctx, `DELETE FROM laboral_parametros WHERE pais=$1 AND clave=$2 AND desde=$3
				AND (SELECT count(*) FROM laboral_parametros WHERE pais=$1 AND clave=$2) > 1`, pais, clave, desde)
			if err == nil && tag.RowsAffected() == 0 {
				return contab.ValidationError{"no se puede eliminar el único valor de " + strings.ToLower(d.Nombre)}
			}
			return err
		})
}

// GuardarAFP sets a fund's rates from a month on.
func (s *Service) GuardarAFP(ctx context.Context, autor Autor, pais string, a AFP) error {
	var errs contab.ValidationError
	o, ok, err := s.Opcion(ctx, pais, TablaRegimenPensionario, a.Codigo)
	if err != nil {
		return err
	}
	if !ok || !strings.HasPrefix(o.Descripcion, "SPP") {
		errs = append(errs, "elija una AFP")
	}
	if a.Desde.IsZero() {
		errs = append(errs, "indique el mes desde el que rigen las tasas")
	}
	a.Desde = time.Date(a.Desde.Year(), a.Desde.Month(), 1, 0, 0, 0, 0, time.UTC)
	if a.Aporte <= 0 || a.Prima < 0 || a.ComisionFlujo < 0 || a.ComisionMixta < 0 || a.ComisionSaldo < 0 {
		errs = append(errs, "revise las tasas: el aporte es mayor que cero y ninguna es negativa")
	}
	if a.Tope <= 0 {
		errs = append(errs, "indique la remuneración máxima asegurable")
	}
	if len(errs) > 0 {
		return errs
	}
	return s.registrar(ctx, autor, pais, "afp", o.Abreviada+" desde "+a.Desde.Format("01/2006"),
		`laboral_afp t WHERE pais=$1 AND codigo=$2 AND desde=$3`, []any{pais, a.Codigo, a.Desde}, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `INSERT INTO laboral_afp (pais, codigo, desde, aporte, prima, comision_flujo, comision_mixta,
					comision_saldo, tope)
				VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)
				ON CONFLICT (pais, codigo, desde) DO UPDATE SET aporte=EXCLUDED.aporte, prima=EXCLUDED.prima,
					comision_flujo=EXCLUDED.comision_flujo, comision_mixta=EXCLUDED.comision_mixta, comision_saldo=EXCLUDED.comision_saldo,
					tope=EXCLUDED.tope`,
				pais, a.Codigo, a.Desde, a.Aporte, a.Prima, a.ComisionFlujo, a.ComisionMixta, a.ComisionSaldo, a.Tope)
			return err
		})
}

func (s *Service) EliminarAFP(ctx context.Context, autor Autor, pais, codigo string, desde time.Time) error {
	o, _, err := s.Opcion(ctx, pais, TablaRegimenPensionario, codigo)
	if err != nil {
		return err
	}
	return s.registrar(ctx, autor, pais, "afp", o.Abreviada+" desde "+desde.Format("01/2006"),
		`laboral_afp t WHERE pais=$1 AND codigo=$2 AND desde=$3`, []any{pais, codigo, desde}, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `DELETE FROM laboral_afp WHERE pais=$1 AND codigo=$2 AND desde=$3`, pais, codigo, desde)
			return err
		})
}

// GuardarRegimen updates the benefits of a regime of table 33 (or adds it).
func (s *Service) GuardarRegimen(ctx context.Context, autor Autor, pais string, g Regimen) error {
	var errs contab.ValidationError
	g.Nombre = strings.TrimSpace(g.Nombre)
	if _, ok, err := s.Opcion(ctx, pais, TablaRegimenLaboral, g.Codigo); err != nil {
		return err
	} else if !ok {
		errs = append(errs, "el código debe ser un régimen laboral de la tabla 33")
	}
	if g.Nombre == "" {
		errs = append(errs, "indique el nombre del régimen")
	}
	if g.Gratificacion < 0 || g.Gratificacion > money.Rate(1_000_000) {
		errs = append(errs, "la gratificación va de 0 a 1 remuneración")
	}
	if g.CTSDias < 0 || g.CTSDias > 60 || g.VacacionesDias < 0 || g.VacacionesDias > 60 {
		errs = append(errs, "los días de CTS y de vacaciones van de 0 a 60")
	}
	if g.IndemnizacionDias < 0 || g.IndemnizacionTope < 0 {
		errs = append(errs, "la indemnización no puede ser negativa")
	}
	if len(errs) > 0 {
		return errs
	}
	return s.registrar(ctx, autor, pais, "regimen", "Régimen "+g.Codigo+" · "+g.Nombre, `laboral_regimenes t WHERE pais=$1 AND codigo=$2`,
		[]any{pais, g.Codigo}, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `INSERT INTO laboral_regimenes (pais, codigo, nombre, gratificacion, cts_dias, vacaciones_dias,
					asignacion_familiar, indemnizacion_dias, indemnizacion_tope, utilidades, calculo_especial, notas, activo)
				VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)
				ON CONFLICT (pais, codigo) DO UPDATE SET nombre=EXCLUDED.nombre, gratificacion=EXCLUDED.gratificacion,
					cts_dias=EXCLUDED.cts_dias, vacaciones_dias=EXCLUDED.vacaciones_dias, asignacion_familiar=EXCLUDED.asignacion_familiar,
					indemnizacion_dias=EXCLUDED.indemnizacion_dias, indemnizacion_tope=EXCLUDED.indemnizacion_tope,
					utilidades=EXCLUDED.utilidades, calculo_especial=EXCLUDED.calculo_especial, notas=EXCLUDED.notas, activo=EXCLUDED.activo`,
				pais, g.Codigo, g.Nombre, g.Gratificacion, g.CTSDias, g.VacacionesDias, g.AsignacionFamiliar, g.IndemnizacionDias,
				g.IndemnizacionTope, g.Utilidades, g.CalculoEspecial, strings.TrimSpace(g.Notas), g.Activo)
			return err
		})
}

func (s *Service) GuardarFeriado(ctx context.Context, autor Autor, pais string, f Feriado) error {
	f.Descripcion = strings.TrimSpace(f.Descripcion)
	if f.Fecha.IsZero() || f.Descripcion == "" {
		return contab.ValidationError{"indique la fecha y el motivo del feriado"}
	}
	return s.registrar(ctx, autor, pais, "feriado", "Feriado del "+f.Fecha.Format("02/01/2006"), `laboral_feriados t WHERE pais=$1 AND fecha=$2`,
		[]any{pais, f.Fecha}, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `INSERT INTO laboral_feriados (pais, fecha, descripcion) VALUES ($1,$2,$3)
				ON CONFLICT (pais, fecha) DO UPDATE SET descripcion=EXCLUDED.descripcion`, pais, f.Fecha, f.Descripcion)
			return err
		})
}

func (s *Service) EliminarFeriado(ctx context.Context, autor Autor, pais string, fecha time.Time) error {
	return s.registrar(ctx, autor, pais, "feriado", "Feriado del "+fecha.Format("02/01/2006"), `laboral_feriados t WHERE pais=$1 AND fecha=$2`,
		[]any{pais, fecha}, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `DELETE FROM laboral_feriados WHERE pais=$1 AND fecha=$2`, pais, fecha)
			return err
		})
}

// regimen returns one regime of the legislation.
func (s *Service) regimen(ctx context.Context, pais, codigo string) (Regimen, bool, error) {
	list, err := s.Regimenes(ctx, pais, false)
	if err != nil {
		return Regimen{}, false, err
	}
	for _, g := range list {
		if g.Codigo == codigo {
			return g, true, nil
		}
	}
	return Regimen{}, false, nil
}

// valor is the value of key in force at fecha, or an error naming it.
func (s *Service) valor(ctx context.Context, pais, clave string, fecha time.Time) (money.Rate, error) {
	var v money.Rate
	err := s.pool.QueryRow(ctx, `SELECT valor FROM laboral_parametros WHERE pais=$1 AND clave=$2 AND desde <= $3 ORDER BY desde DESC LIMIT 1`,
		pais, clave, fecha).Scan(&v)
	if errors.Is(err, pgx.ErrNoRows) {
		d, _ := defParametro(clave)
		return 0, fmt.Errorf("falta el valor de %s al %s en la legislación", strings.ToLower(d.Nombre), fecha.Format("02/01/2006"))
	}
	return v, err
}

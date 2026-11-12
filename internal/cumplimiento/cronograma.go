package cumplimiento

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"contabb/internal/contab"
)

// SUNAT sets every year the due dates of the monthly obligations by the
// last digit of the RUC: one schedule for the IGV-Renta returns and the
// PLAME, another for the electronic books. The platform console loads them;
// the obligations "según el cronograma de SUNAT" take their due dates from
// it, by the company's RUC.

// Cronogramas lists the schedules an obligation can follow.
var Cronogramas = []Opcion{{"mensuales", "Declaraciones mensuales (IGV-Renta, PLAME)"}, {"ple", "Libros electrónicos (PLE)"}}

// digitoRUC is the last digit of a company's RUC.
func (s *Service) digitoRUC(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, empresa int) (int, error) {
	var ruc string
	if err := q.QueryRow(ctx, `SELECT ruc FROM empresas WHERE id=$1`, empresa).Scan(&ruc); err != nil {
		return 0, err
	}
	ruc = strings.TrimSpace(ruc)
	if ruc == "" || ruc[len(ruc)-1] < '0' || ruc[len(ruc)-1] > '9' {
		return 0, contab.ValidationError{"la empresa no tiene RUC para ubicar su cronograma de SUNAT"}
	}
	return int(ruc[len(ruc)-1] - '0'), nil
}

// Vencimiento is a due date of the schedule, with the period it declares.
type Vencimiento struct {
	Anio, Mes int
	Fecha     time.Time
}

// siguienteSunat is the first due date of the schedule for the RUC's digit
// after (or, with incluir, on) desde.
func siguienteSunat(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, tipo string, digito int, desde time.Time, incluir bool) (Vencimiento, bool) {
	var v Vencimiento
	op := ">"
	if incluir {
		op = ">="
	}
	err := q.QueryRow(ctx, `SELECT anio, mes, fecha FROM cumplimiento_cronograma WHERE tipo=$1 AND digito=$2 AND fecha `+op+` $3
		ORDER BY fecha LIMIT 1`, tipo, digito, desde).Scan(&v.Anio, &v.Mes, &v.Fecha)
	return v, err == nil
}

// periodoSunat is the period whose due date is fecha, for the RUC's digit.
func periodoSunat(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, tipo string, digito int, fecha time.Time) string {
	var anio, mes int
	if err := q.QueryRow(ctx, `SELECT anio, mes FROM cumplimiento_cronograma WHERE tipo=$1 AND digito=$2 AND fecha=$3`, tipo, digito, fecha).
		Scan(&anio, &mes); err != nil {
		return ""
	}
	return fmt.Sprintf("%02d/%d", mes, anio)
}

// Cronograma loads and lists the schedules, through the platform's
// connection (the web server only reads them).
type Cronograma struct{ pool *pgxpool.Pool }

func NuevoCronograma(pool *pgxpool.Pool) *Cronograma { return &Cronograma{pool: pool} }

// ResumenCronograma is what a schedule has loaded for a year.
type ResumenCronograma struct {
	Tipo         string
	Anio, Meses  int
	Desde, Hasta time.Time
}

func (c *Cronograma) Resumen(ctx context.Context) ([]ResumenCronograma, error) {
	rows, err := c.pool.Query(ctx, `SELECT tipo, anio, count(DISTINCT mes)::int, min(fecha), max(fecha) FROM cumplimiento_cronograma
		GROUP BY 1, 2 ORDER BY 2 DESC, 1`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[ResumenCronograma])
}

// Cargar reads lines "tipo;AAAA-MM;dígitos;AAAA-MM-DD" (the digits as 0,
// 2-3 or 4,5) and stores them, replacing the dates already loaded for the
// same period and digit. Every line is checked first: with any error
// nothing is saved. It returns how many dates it stored.
func (c *Cronograma) Cargar(ctx context.Context, texto string) (int, error) {
	type fila struct {
		tipo           string
		anio, mes, dig int
		fecha          time.Time
	}
	var filas []fila
	var errs contab.ValidationError
	for n, linea := range strings.Split(texto, "\n") {
		linea = strings.TrimSpace(linea)
		if linea == "" || strings.HasPrefix(linea, "#") {
			continue
		}
		mal := func(m string) { errs = append(errs, fmt.Sprintf("línea %d: %s", n+1, m)) }
		p := strings.Split(linea, ";")
		if len(p) != 4 {
			mal("use tipo;AAAA-MM;dígitos;AAAA-MM-DD")
			continue
		}
		tipo := strings.ToLower(strings.TrimSpace(p[0]))
		if !valido(Cronogramas, tipo) {
			mal("el tipo es mensuales o ple")
			continue
		}
		periodo, err := time.Parse("2006-01", strings.TrimSpace(p[1]))
		if err != nil {
			mal("el periodo es AAAA-MM")
			continue
		}
		fecha, err := time.Parse("2006-01-02", strings.TrimSpace(p[3]))
		if err != nil || !fecha.After(periodo) {
			mal("la fecha es AAAA-MM-DD, posterior al periodo")
			continue
		}
		digitos, err := leerDigitos(p[2])
		if err != nil {
			mal(err.Error())
			continue
		}
		for _, d := range digitos {
			filas = append(filas, fila{tipo, periodo.Year(), int(periodo.Month()), d, fecha})
		}
	}
	if len(errs) > 0 {
		return 0, errs
	}
	if len(filas) == 0 {
		return 0, contab.ValidationError{"pegue al menos una línea del cronograma"}
	}
	tx, err := c.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	for _, f := range filas {
		if _, err := tx.Exec(ctx, `INSERT INTO cumplimiento_cronograma (tipo, anio, mes, digito, fecha) VALUES ($1,$2,$3,$4,$5)
			ON CONFLICT (tipo, anio, mes, digito) DO UPDATE SET fecha=EXCLUDED.fecha`, f.tipo, f.anio, f.mes, f.dig, f.fecha); err != nil {
			return 0, err
		}
	}
	return len(filas), tx.Commit(ctx)
}

// leerDigitos reads "0", "2-3" or "4,5".
func leerDigitos(s string) ([]int, error) {
	var out []int
	for _, parte := range strings.Split(s, ",") {
		parte = strings.TrimSpace(parte)
		desde, hasta, rango := strings.Cut(parte, "-")
		a, err1 := strconv.Atoi(strings.TrimSpace(desde))
		b := a
		var err2 error
		if rango {
			b, err2 = strconv.Atoi(strings.TrimSpace(hasta))
		}
		if err1 != nil || err2 != nil || a < 0 || b > 9 || a > b {
			return nil, fmt.Errorf("los dígitos van de 0 a 9 (por ejemplo 0, 2-3 o 4,5)")
		}
		for d := a; d <= b; d++ {
			out = append(out, d)
		}
	}
	return out, nil
}

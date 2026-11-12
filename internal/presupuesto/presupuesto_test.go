package presupuesto

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"contabb/internal/contab"
	"contabb/internal/db"
	_ "contabb/internal/localization/pe"
	"contabb/internal/money"
)

func day(s string) time.Time { t, _ := time.Parse("2006-01-02", s); return t }

func setup(t *testing.T) (*Service, *contab.Service, context.Context, int) {
	t.Helper()
	url := os.Getenv("CONTABB_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("CONTABB_TEST_DATABASE_URL no definido")
	}
	ctx := context.Background()
	owner, err := db.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(owner.Close)
	if _, err := owner.Exec(ctx, `DROP SCHEMA public CASCADE; CREATE SCHEMA public;
		DO $$ BEGIN IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = '`+db.AppRole+`') THEN CREATE ROLE `+db.AppRole+` NOLOGIN; END IF; END $$`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx, owner); err != nil {
		t.Fatal(err)
	}
	if err := db.GrantApp(ctx, owner); err != nil {
		t.Fatal(err)
	}
	var lic int
	owner.QueryRow(ctx, `INSERT INTO licencias (codigo, nombre) VALUES ('prueba','PRUEBA') RETURNING id`).Scan(&lic)
	pool, err := db.Open(ctx, url, db.AppRole)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	ctx = db.ConLicencia(ctx, lic)
	cs := contab.New(pool)
	if _, err := pool.Exec(ctx, `INSERT INTO tipos_cambio (moneda, fecha, compra, venta)
		SELECT 'US', d, 3.70, 3.72 FROM generate_series('2026-01-01'::date, '2026-12-31', '1 day') d`); err != nil {
		t.Fatal(err)
	}
	emp, err := cs.CrearEmpresaConPlan(ctx, "0001", "EMPRESA", "20101710913", "PE", "completo")
	if err != nil {
		t.Fatal(err)
	}
	return New(pool), cs, ctx, emp
}

func TestPresupuesto(t *testing.T) {
	s, cs, ctx, emp := setup(t)
	var centro string
	s.pool.QueryRow(ctx, `SELECT clave FROM tablas_generales WHERE empresa_id=$1 AND tabla=$2 ORDER BY clave LIMIT 1`, emp, contab.TablaCentrosCosto).Scan(&centro)
	asiento := func(fecha string, l ...contab.LineInput) {
		t.Helper()
		if _, err := cs.Save(ctx, emp, 0, contab.VoucherInput{Subdiario: "02", Fecha: day(fecha), Moneda: "MN", Glosa: "X", Lines: l}); err != nil {
			t.Fatal(err)
		}
	}
	// bank charges with a cost center (carried to 9x/79), a sale, an expense not budgeted
	asiento("2026-03-10", contab.LineInput{Cuenta: "639101", CentroCosto: centro, DH: "D", Importe: 150000},
		contab.LineInput{Cuenta: "101101", DH: "H", Importe: 150000})
	asiento("2026-03-15", contab.LineInput{Cuenta: "101101", DH: "D", Importe: 1000000},
		contab.LineInput{Cuenta: "701111", DH: "H", Importe: 1000000})
	asiento("2026-04-02", contab.LineInput{Cuenta: "632101", CentroCosto: centro, DH: "D", Importe: 80000},
		contab.LineInput{Cuenta: "101101", DH: "H", Importe: 80000})

	if _, err := s.Crear(ctx, emp, 2026, "", Base{}); err == nil {
		t.Error("a budget without a name")
	}
	id, err := s.Crear(ctx, emp, 2026, "Presupuesto 2026", Base{Origen: "vacio"})
	if err != nil {
		t.Fatal(err)
	}
	var cargos [12]money.Amount
	cargos[2] = 100000
	lineas := []Linea{{Cuenta: "639101", Centro: centro, Meses: cargos}, {Cuenta: "701111", Meses: Repartir(12000000)}}
	for _, mal := range [][]Linea{
		append(lineas, Linea{Cuenta: "639101", Centro: centro}),
		{{Cuenta: "6391", Meses: cargos}},
		{{Cuenta: "639101", Centro: "ZZZ", Meses: cargos}},
		{{Cuenta: "639101", Meses: [12]money.Amount{-1}}},
	} {
		if err := s.Guardar(ctx, emp, id, mal); err == nil {
			t.Errorf("saved %+v", mal)
		}
	}
	if err := s.Guardar(ctx, emp, id, append(lineas, Linea{})); err != nil {
		t.Fatal(err)
	}
	if r := Repartir(100); r[0] != 8 || r[11] != 12 {
		t.Errorf("spread %v", r)
	}
	n, err := s.Importar(ctx, emp, id, "Cuenta;Centro;Anual\n632101;;1,200.00\n701111;;120000")
	if err != nil || n != 2 {
		t.Fatalf("imported %d %v", n, err)
	}
	if _, err := s.Importar(ctx, emp, id, "632101;;x\n"); err == nil {
		t.Error("imported a bad amount")
	}
	ls, _ := s.Lineas(ctx, emp, id)
	if len(ls) != 3 || ls[1].Cuenta != "639101" || ls[1].Meses[2] != 100000 || ls[0].Total() != 120000 || ls[2].Total() != 12000000 {
		t.Fatalf("lines %+v", ls)
	}

	e, err := s.Ejecucion(ctx, emp, id, Filtro{Desde: 1, Hasta: 4})
	if err != nil {
		t.Fatal(err)
	}
	if len(e.Gastos) != 2 || len(e.Ingresos) != 1 {
		t.Fatalf("rows %+v %+v", e.Gastos, e.Ingresos)
	}
	adm, banco := e.Gastos[0], e.Gastos[1]
	if adm.Cuenta != "632101" || adm.Presupuesto != 40000 || adm.Real != 80000 || adm.SinPresupuesto || !adm.Excedido() {
		t.Errorf("administrative %+v", adm)
	}
	if banco.Centro != "" || banco.Presupuesto != 100000 || banco.Real != 150000 || banco.Ejecutado() != 1500 || banco.Variacion() != 50000 {
		t.Errorf("bank charges %+v", banco)
	}
	ing := e.Ingresos[0]
	if ing.Presupuesto != 4000000 || ing.Real != 1000000 || !ing.Excedido() || e.ResultadoReal() != 1000000-230000 {
		t.Errorf("income %+v result %v", ing, e.ResultadoReal().Display())
	}
	// a cost center shows only its lines
	e, _ = s.Ejecucion(ctx, emp, id, Filtro{Desde: 3, Hasta: 3, Centro: centro})
	if len(e.Gastos) != 1 || e.Gastos[0].Cuenta != "639101" || len(e.Ingresos) != 0 {
		t.Errorf("by cost center %+v %+v", e.Gastos, e.Ingresos)
	}

	if err := s.Aprobar(ctx, emp, 0, id); err != nil {
		t.Fatal(err)
	}
	if err := s.Guardar(ctx, emp, id, lineas); err == nil || !strings.Contains(err.Error(), "aprobado") {
		t.Errorf("changed an approved budget: %v", err)
	}
	if ap, _ := s.Aprobado(ctx, emp, 2026); ap != id {
		t.Errorf("approved %d", ap)
	}
	// a revised copy, 10 % up, replaces it once approved
	copia, err := s.Crear(ctx, emp, 2026, "Revisión", Base{Origen: "copia", Presupuesto: id, Ajuste: money.Rate(10_000000)})
	if err != nil {
		t.Fatal(err)
	}
	ls, _ = s.Lineas(ctx, emp, copia)
	if len(ls) != 3 || ls[2].Meses[0] != 1100000 {
		t.Fatalf("copy %+v", ls)
	}
	if err := s.Aprobar(ctx, emp, 0, copia); err != nil {
		t.Fatal(err)
	}
	if p, _ := s.Presupuesto(ctx, emp, id); p.Estado != "borrador" {
		t.Errorf("the first is still %s", p.Estado)
	}
	if err := s.Eliminar(ctx, emp, copia); err == nil {
		t.Error("deleted the approved budget")
	}
	// from the actuals: the accounts 6 and 7, not 79
	real, err := s.Crear(ctx, emp, 2027, "Base real", Base{Origen: "real", Anio: 2026})
	if err != nil {
		t.Fatal(err)
	}
	ls, _ = s.Lineas(ctx, emp, real)
	if len(ls) != 3 {
		t.Fatalf("from the actuals %+v", ls)
	}
	for _, l := range ls {
		if strings.HasPrefix(l.Cuenta, "79") {
			t.Errorf("79 in the budget: %+v", l)
		}
	}
	if ls[2].Cuenta != "701111" || ls[2].Meses[2] != 1000000 {
		t.Errorf("sales %+v", ls[2])
	}
}

package tesoreria

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"contabb/internal/compras"
	"contabb/internal/contab"
	"contabb/internal/crm"
	"contabb/internal/db"
	"contabb/internal/facturacion"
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
		SELECT 'US', d, 3.70, 3.72 FROM generate_series('2025-01-01'::date, '2028-12-31', '1 day') d`); err != nil {
		t.Fatal(err)
	}
	emp, err := cs.CrearEmpresaConPlan(ctx, "0001", "EMPRESA", "20101710913", "PE", "completo")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO anexos (empresa_id, tipo, codigo, descripcion) VALUES ($1, '0', '1931234567', 'BCP CTA CTE')`, emp); err != nil {
		t.Fatal(err)
	}
	fac := facturacion.New(pool, cs, nil)
	return New(pool, cs, compras.New(pool, cs), crm.New(pool, cs, fac)), cs, ctx, emp
}

func TestConciliacion(t *testing.T) {
	s, cs, ctx, emp := setup(t)
	asiento := func(fecha string, glosa string, lineas ...contab.LineInput) int64 {
		t.Helper()
		id, err := cs.Save(ctx, emp, 0, contab.VoucherInput{Subdiario: "02", Fecha: day(fecha), Moneda: "MN", Glosa: glosa, Lines: lineas})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	// opening balance, a deposit, a payment cashed and one not cashed yet
	asiento("2026-09-30", "APERTURA", contab.LineInput{Cuenta: "104101", AnexoCodigo: "1931234567", DH: "D", Importe: 1000000},
		contab.LineInput{Cuenta: "201111", DH: "H", Importe: 1000000})
	asiento("2026-10-05", "DEPOSITO OP 778899", contab.LineInput{Cuenta: "104101", AnexoCodigo: "1931234567", DH: "D", Importe: 250000},
		contab.LineInput{Cuenta: "101101", DH: "H", Importe: 250000})
	asiento("2026-10-08", "PAGO PROVEEDOR", contab.LineInput{Cuenta: "104101", AnexoCodigo: "1931234567", DH: "H", Importe: 118000},
		contab.LineInput{Cuenta: "101101", DH: "D", Importe: 118000})
	asiento("2026-10-30", "CHEQUE 0045", contab.LineInput{Cuenta: "104101", AnexoCodigo: "1931234567", DH: "H", Importe: 50000},
		contab.LineInput{Cuenta: "101101", DH: "D", Importe: 50000})

	// the bank's statement: the same deposit and payment, a charge not in the books
	extracto := `Fecha;Descripción;Operación;Cargo;Abono
01/10/2026;SALDO INICIAL;;;
06/10/2026;DEPOSITO EFECTIVO;778899;;2,500.00
09/10/2026;TRANSF. A TERCEROS;112233;1,180.00;
31/10/2026;COMISION MANTENIMIENTO;;35.00;`
	if _, err := s.ImportarExtracto(ctx, emp, 0, "104101", 1000000, 1100000, "octubre.csv", extracto); err == nil ||
		!strings.Contains(err.Error(), "no cuadra") {
		t.Fatalf("unbalanced statement: %v", err)
	}
	if _, err := s.ImportarExtracto(ctx, emp, 0, "421201", 0, 0, "", extracto); err == nil {
		t.Error("statement of an account that is not 10")
	}
	id, err := s.ImportarExtracto(ctx, emp, 0, "104101", 1000000, 1128500, "octubre.csv", extracto)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ImportarExtracto(ctx, emp, 0, "104101", 1000000, 1128500, "octubre.csv", extracto); err == nil {
		t.Error("the same statement twice")
	}
	e, _ := s.Extracto(ctx, emp, id)
	if e.Movimientos != 3 || !e.Desde.Equal(day("2026-10-06")) || !e.Hasta.Equal(day("2026-10-31")) {
		t.Fatalf("statement %+v", e)
	}

	n, err := s.Autoconciliar(ctx, emp, 0, id)
	if err != nil || n != 2 {
		t.Fatalf("matched %d %v", n, err)
	}
	movs, _ := s.Movimientos(ctx, emp, id)
	if !movs[0].Conciliado() || !movs[0].Automatico || !movs[1].Conciliado() || movs[2].Conciliado() {
		t.Fatalf("movements %+v", movs)
	}

	// before posting the charge the reconciliation already explains everything
	c, err := s.Conciliacion(ctx, emp, id)
	if err != nil {
		t.Fatal(err)
	}
	// books: 10,000 + 2,500 - 1,180 - 500 = 10,820; bank 11,285
	if c.SaldoLibros != 1082000 || c.TotalPagos != 50000 || c.TotalCargos != 3500 || c.Diferencia() != 0 {
		t.Fatalf("reconciliation books %v pending %v charges %v difference %v (deposits %+v)", c.SaldoLibros.Display(),
			c.TotalPagos.Display(), c.TotalCargos.Display(), c.Diferencia().Display(), c.DepositosTransito)
	}
	// the opening entry of the books is not pending: the bank's opening balance already has it
	_ = c

	// the bank charge becomes an entry, matched
	if _, err := s.CrearAsiento(ctx, emp, 0, movs[2].ID, "639101", "", ""); err == nil || !strings.Contains(err.Error(), "subdiario") {
		t.Fatalf("entry without a journal: %v", err)
	}
	if err := s.GuardarConfig(ctx, emp, Config{Subdiario: "02"}); err != nil {
		t.Fatal(err)
	}
	var centro string
	s.pool.QueryRow(ctx, `SELECT clave FROM tablas_generales WHERE empresa_id=$1 AND tabla=$2 ORDER BY clave LIMIT 1`, emp, contab.TablaCentrosCosto).Scan(&centro)
	comp, err := s.CrearAsiento(ctx, emp, 0, movs[2].ID, "639101", centro, "")
	if err != nil {
		t.Fatal(err)
	}
	v, _ := cs.Get(ctx, emp, comp)
	if len(v.Lines) != 2 || v.Lines[0].Cuenta != "104101" || v.Lines[0].DH != "H" || v.Lines[0].Importe != 3500 ||
		v.Glosa != "COMISION MANTENIMIENTO" {
		t.Fatalf("charge entry %+v", v)
	}
	c, _ = s.Conciliacion(ctx, emp, id)
	if c.TotalCargos != 0 || c.SaldoLibros != 1078500 || c.Diferencia() != 0 || len(c.PagosPendientes) != 1 {
		t.Fatalf("after the charge %+v", c)
	}

	// matching by hand checks the amount; undoing frees the line
	if err := s.Desconciliar(ctx, emp, movs[1].ID); err != nil {
		t.Fatal(err)
	}
	pend, _ := s.LineasPendientes(ctx, emp, e)
	var cheque, pago LineaLibro
	for _, l := range pend {
		switch l.Importe {
		case -50000:
			cheque = l
		case -118000:
			pago = l
		}
	}
	if err := s.Conciliar(ctx, emp, 0, movs[1].ID, cheque.ComprobanteID, cheque.Secuencia); err == nil {
		t.Error("matched different amounts")
	}
	if err := s.Conciliar(ctx, emp, 0, movs[1].ID, pago.ComprobanteID, pago.Secuencia); err != nil {
		t.Fatal(err)
	}
	if err := s.Conciliar(ctx, emp, 0, movs[0].ID, pago.ComprobanteID, pago.Secuencia); err == nil {
		t.Error("a ledger line matched twice")
	}
}

func TestFlujo(t *testing.T) {
	s, cs, ctx, emp := setup(t)
	h := hoy()
	cs.Save(ctx, emp, 0, contab.VoucherInput{Subdiario: "02", Fecha: h, Moneda: "MN", Glosa: "APERTURA",
		Lines: []contab.LineInput{{Cuenta: "104101", AnexoCodigo: "1931234567", DH: "D", Importe: 500000}, {Cuenta: "201111", DH: "H", Importe: 500000}}})
	var tipo string
	s.pool.QueryRow(ctx, `SELECT tipo_anexo FROM cuentas WHERE empresa_id=$1 AND codigo='121201'`, emp).Scan(&tipo)
	s.pool.Exec(ctx, `INSERT INTO anexos (empresa_id, tipo, codigo, descripcion, ruc) VALUES ($1, $2, '20100070970', 'CLIENTE SAC', '20100070970')`, emp, tipo)
	// a sale due in ten days, one overdue
	for _, v := range []struct {
		num     string
		vence   time.Time
		importe money.Amount
	}{{"F001-1", h.AddDate(0, 0, 10), 300000}, {"F001-2", h.AddDate(0, 0, -5), 100000}} {
		if _, err := cs.Save(ctx, emp, 0, contab.VoucherInput{Subdiario: "01", Fecha: h.AddDate(0, 0, -20), Moneda: "MN", Glosa: "VENTA",
			Lines: []contab.LineInput{{Cuenta: "121201", AnexoCodigo: "20100070970", DH: "D", Importe: v.importe, TipoDoc: "FT", NumDoc: v.num,
				FechaDoc: h.AddDate(0, 0, -20), FechaVen: v.vence}, {Cuenta: "701111", DH: "H", Importe: v.importe}}}); err != nil {
			t.Fatal(err)
		}
	}
	// the payroll every month, a single loan payment
	if err := s.GuardarPartida(ctx, emp, Partida{Fecha: h.AddDate(0, 0, 3), Concepto: "Planilla", Tipo: "egreso", Importe: 900000, Moneda: "MN",
		Mensual: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.GuardarPartida(ctx, emp, Partida{Fecha: h.AddDate(0, 0, 40), Concepto: "Cuota del préstamo", Tipo: "egreso", Importe: 50000,
		Moneda: "MN"}); err != nil {
		t.Fatal(err)
	}
	if err := s.GuardarPartida(ctx, emp, Partida{Concepto: "x"}); err == nil {
		t.Error("an item without date or amount")
	}

	f, err := s.Proyeccion(ctx, emp, "MN", "semana")
	if err != nil {
		t.Fatal(err)
	}
	if f.Saldo != 500000 || len(f.Columnas) != 13 || f.VencidoCobrar != 100000 || len(f.Cobros) != 2 {
		t.Fatalf("flow %+v", f)
	}
	var cobros, egresos money.Amount
	for _, c := range f.Columnas {
		cobros += c.Cobros
		egresos += c.Egresos
	}
	// 13 weeks hold three or four payrolls and the loan
	if cobros != 400000 || egresos < 3*900000+50000 || f.Columnas[0].Cobros < 100000 {
		t.Fatalf("totals cobros %v egresos %v", cobros.Display(), egresos.Display())
	}
	last := f.Columnas[len(f.Columnas)-1]
	if last.Final != f.Saldo+cobros-egresos || f.PrimerNegativo == "" {
		t.Errorf("closing %v, first negative %q", last.Final.Display(), f.PrimerNegativo)
	}
	m, err := s.Proyeccion(ctx, emp, "MN", "mes")
	if err != nil || len(m.Columnas) != 6 {
		t.Fatalf("monthly %+v %v", m.Columnas, err)
	}
	if real, err := s.Real(ctx, emp, "MN", h); err != nil || len(real) != 6 || real[5].Ingresos != 500000 {
		t.Fatalf("real %+v %v", real, err)
	}
}

package contab

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"contabb/internal/db"
	L "contabb/internal/localization"
	_ "contabb/internal/localization/pe"
	"contabb/internal/money"
)

// testCtx carries the test licence; the tests use it instead of
// context.Background() because rows are only visible inside a licence.
var testCtx context.Context

// testOwner connects with the owner role (no row-level security).
var testOwner *pgxpool.Pool

// Integration tests run against CONTABB_TEST_DATABASE_URL, which is wiped.
// They use the application role, so row-level security applies.
func setup(t *testing.T) (*Service, int) {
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
	testOwner = owner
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
	if err := owner.QueryRow(ctx, `INSERT INTO licencias (codigo, nombre) VALUES ('prueba','PRUEBA') RETURNING id`).Scan(&lic); err != nil {
		t.Fatal(err)
	}
	pool, err := db.Open(ctx, url, db.AppRole)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	ctx = db.ConLicencia(ctx, lic)
	testCtx = ctx
	var emp int
	must := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	if err := pool.QueryRow(ctx, `INSERT INTO empresas (codigo, nombre) VALUES ('0001','PRUEBA') RETURNING id`).Scan(&emp); err != nil {
		t.Fatal(err)
	}
	must(`INSERT INTO tablas_generales (empresa_id, tabla, clave, descripcion, codigo_fiscal) VALUES
		($1,'subdiarios','00','APERTURA',''),($1,'subdiarios','11','REGISTRO COMPRAS LOCALES',''),($1,'subdiarios','21','BANCOS',''),
		($1,'centros_costo','100','PRODUCCION',''),($1,'tipos_documento','FT','FACTURA','01')`, emp)
	must(`INSERT INTO cuentas (empresa_id, codigo, descripcion, imputable, tipo_cuenta, nivel_saldo, tipo_anexo, requiere_cc, cta_cargo, cta_abono) VALUES
		($1,'10','EFECTIVO',false,'X','1','',false,'',''),
		($1,'101101','CAJA',true,'A','1','',false,'',''),
		($1,'421201','FACTURAS POR PAGAR',true,'P','3','P',false,'',''),
		($1,'401111','IGV',true,'P','1','',false,'',''),
		($1,'636101','ENERGIA',true,'G','1','',true,'941101','791101'),
		($1,'941101','GASTOS ADM',true,'G','1','',false,'',''),
		($1,'791101','CARGAS IMPUTABLES',true,'G','1','',false,'',''),
		($1,'701101','VENTAS',true,'G','1','',false,'',''),
		($1,'501101','CAPITAL',true,'P','1','',false,'','')`, emp)
	must(`INSERT INTO anexos (empresa_id, tipo, codigo, descripcion) VALUES ($1,'P','20100070970','LUZ DEL SUR')`, emp)
	must(`INSERT INTO tipos_cambio (moneda, fecha, compra, venta) VALUES ('US','2026-03-02',3.512,3.519)`)
	return New(pool), emp
}

func d(s string) time.Time { t, _ := time.Parse("2006-01-02", s); return t }
func a(s string) money.Amount {
	v, err := money.ParseAmount(s)
	if err != nil {
		panic(err)
	}
	return v
}

func compra(amount string) VoucherInput {
	return VoucherInput{Subdiario: "11", Fecha: d("2026-03-05"), Moneda: "MN", Conversion: ConvVenta, Glosa: "RECIBO DE LUZ",
		Lines: []LineInput{
			{Cuenta: "636101", DH: "D", Importe: a(amount), CentroCosto: "100"},
			{Cuenta: "401111", DH: "D", Importe: a("18.00")},
			{Cuenta: "421201", DH: "H", Importe: a(amount) + a("18.00"), AnexoCodigo: "20100070970", TipoDoc: "FT", NumDoc: "F001-123"},
		}}
}

func TestSaveVoucherWithAutomaticLines(t *testing.T) {
	s, emp := setup(t)
	ctx := testCtx
	id, err := s.Save(ctx, emp, 0, compra("100.00"))
	if err != nil {
		t.Fatal(err)
	}
	v, err := s.Get(ctx, emp, id)
	if err != nil {
		t.Fatal(err)
	}
	if v.Numero != "030001" || v.Mes != 3 {
		t.Errorf("numero %s mes %d", v.Numero, v.Mes)
	}
	if v.TipoCambio.String() != "3.519000" {
		t.Errorf("tipo de cambio venta esperado 3.519, got %s", v.TipoCambio)
	}
	if len(v.Lines) != 5 {
		t.Fatalf("esperaba 5 líneas (2 automáticas), got %d", len(v.Lines))
	}
	if v.Lines[1].Cuenta != "941101" || v.Lines[1].DH != "D" || !v.Lines[1].Automatica ||
		v.Lines[2].Cuenta != "791101" || v.Lines[2].DH != "H" {
		t.Errorf("líneas automáticas incorrectas: %+v %+v", v.Lines[1], v.Lines[2])
	}
	if v.TotalDebe != v.TotalHaber || v.TotalDebe != a("218.00") {
		t.Errorf("totales %s / %s", v.TotalDebe, v.TotalHaber)
	}
	var dUS, hUS money.Amount
	for _, l := range v.Lines {
		if l.DH == "D" {
			dUS += l.ImporteUS
		} else {
			hUS += l.ImporteUS
		}
	}
	if dUS != hUS {
		t.Errorf("US$ no cuadra tras redondeo: %s vs %s", dUS, hUS)
	}

	id2, err := s.Save(ctx, emp, 0, compra("50.00"))
	if err != nil {
		t.Fatal(err)
	}
	v2, _ := s.Get(ctx, emp, id2)
	if v2.Numero != "030002" {
		t.Errorf("correlativo: %s", v2.Numero)
	}
}

func TestValidation(t *testing.T) {
	s, emp := setup(t)
	ctx := testCtx
	in := compra("100.00")
	in.Lines[0].CentroCosto = ""                                                   // required by 636101
	in.Lines[2].NumDoc = ""                                                        // nivel 3 needs document
	in.Lines = append(in.Lines, LineInput{Cuenta: "10", DH: "D", Importe: a("1")}) // title account
	_, err := s.Save(ctx, emp, 0, in)
	var verr ValidationError
	if !errors.As(err, &verr) {
		t.Fatalf("esperaba ValidationError, got %v", err)
	}
	msg := verr.Error()
	for _, want := range []string{"centro de costo", "documento", "título"} {
		if !strings.Contains(msg, want) {
			t.Errorf("falta %q en %q", want, msg)
		}
	}

	unbalanced := compra("100.00")
	unbalanced.Lines[2].Importe = a("117.99")
	if _, err := s.Save(ctx, emp, 0, unbalanced); err == nil || !strings.Contains(err.Error(), "no cuadra") {
		t.Errorf("esperaba descuadre, got %v", err)
	}

	noRate := compra("100.00")
	noRate.Fecha = d("2026-02-01")
	if _, err := s.Save(ctx, emp, 0, noRate); err == nil || !strings.Contains(err.Error(), "tipo de cambio") {
		t.Errorf("esperaba error de tipo de cambio, got %v", err)
	}
}

func TestDollarVoucherAndReports(t *testing.T) {
	s, emp := setup(t)
	ctx := testCtx
	apertura := VoucherInput{Subdiario: "00", Fecha: d("2026-03-02"), Moneda: "US", Conversion: ConvEspecial, TipoCambio: 3_500_000, Glosa: "APERTURA",
		Lines: []LineInput{{Cuenta: "101101", DH: "D", Importe: a("1000")}, {Cuenta: "501101", DH: "H", Importe: a("1000")}}}
	if _, err := s.Save(ctx, emp, 0, apertura); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Save(ctx, emp, 0, compra("100.00")); err != nil {
		t.Fatal(err)
	}

	mayor, err := s.Mayor(ctx, emp, 2026, 3, 3, "101101", "101101", "MN")
	if err != nil {
		t.Fatal(err)
	}
	if len(mayor) != 1 || mayor[0].SaldoAnterior != a("3500.00") || len(mayor[0].Movs) != 0 {
		t.Errorf("mayor caja: %+v", mayor)
	}

	b, err := s.Balance(ctx, emp, 2026, 3, 2, "MN")
	if err != nil {
		t.Fatal(err)
	}
	if b.Total.Debe != b.Total.Haber || b.Total.Deudor != b.Total.Acreedor {
		t.Errorf("balance no cuadra: %+v", b.Total)
	}
	if b.Total.Activo+b.Resultado.Activo != b.Total.Pasivo+b.Resultado.Pasivo {
		t.Errorf("inventario no cuadra con el resultado: %+v %+v", b.Total, b.Resultado)
	}
	// the 100.00 energy expense is a loss both by nature (63) and by function (94)
	if b.Resultado.Descripcion != "PÉRDIDA DEL EJERCICIO" || b.Resultado.Activo != a("100.00") ||
		b.Total.FuncPerdidas+b.Resultado.FuncPerdidas != b.Total.FuncGanancias+b.Resultado.FuncGanancias {
		t.Errorf("resultado: %+v / total %+v", b.Resultado, b.Total)
	}

	diario, err := s.Diario(ctx, emp, 2026, 0, 3, "MN")
	if err != nil {
		t.Fatal(err)
	}
	if len(diario.Entries) != 2 || diario.Debe != diario.Haber {
		t.Errorf("diario: %d asientos, %s/%s", len(diario.Entries), diario.Debe, diario.Haber)
	}
}

func TestAnnulAndClosedPeriod(t *testing.T) {
	s, emp := setup(t)
	ctx := testCtx
	id, err := s.Save(ctx, emp, 0, compra("100.00"))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Annul(ctx, emp, id); err != nil {
		t.Fatal(err)
	}
	b, _ := s.Balance(ctx, emp, 2026, 12, 0, "MN")
	if len(b.Rows) != 0 {
		t.Errorf("un comprobante anulado no debe figurar en el balance")
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO periodos VALUES ($1, 2026, 3, true)`, emp); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Save(ctx, emp, 0, compra("10.00")); err == nil || !strings.Contains(err.Error(), "cerrado") {
		t.Errorf("esperaba periodo cerrado, got %v", err)
	}
}

func TestRegistroDesdeAsiento(t *testing.T) {
	s, emp := setup(t)
	ctx := testCtx
	id, notice, err := s.SaveWithNotice(ctx, emp, 0, compra("100.00"))
	if err != nil || notice != "" {
		t.Fatalf("err %v notice %q", err, notice)
	}
	reg, err := s.RegistroDeComprobante(ctx, emp, id)
	if err != nil || reg == nil {
		t.Fatalf("registro: %v %v", reg, err)
	}
	if reg.Libro != "C" || reg.Total != a("118.00") || reg.IGV != a("18.00") || reg.Base != a("100.00") || reg.NoGravado != 0 ||
		reg.Serie != "F001" || reg.Numero != "123" || reg.RazonSocial != "LUZ DEL SUR" || reg.TipoFiscal != "01" {
		t.Errorf("registro: %+v", reg)
	}

	// a hand-edited document survives later edits of its voucher
	reg.Serie = "F999"
	if err := s.SaveRegistro(ctx, emp, *reg); err != nil {
		t.Fatal(err)
	}
	in := compra("200.00")
	in.ID = id
	if _, err := s.Save(ctx, emp, 0, in); err != nil {
		t.Fatal(err)
	}
	reg, _ = s.RegistroDeComprobante(ctx, emp, id)
	if reg.Serie != "F999" || reg.Total != a("118.00") {
		t.Errorf("el documento editado a mano no debe regenerarse: %+v", reg)
	}

	bad := *reg
	bad.Total = a("1.00")
	if err := s.SaveRegistro(ctx, emp, bad); err == nil || !strings.Contains(err.Error(), "no coincide") {
		t.Errorf("esperaba error de total, got %v", err)
	}

	list, tot, err := s.Registros(ctx, emp, "C", 2026, 3)
	if err != nil || len(list) != 1 || tot.Total != a("118.00") {
		t.Errorf("listado: %d docs, total %s, %v", len(list), tot.Total, err)
	}

	// a purchase without a payable line with a document produces a notice
	sinDoc := VoucherInput{Subdiario: "11", Fecha: d("2026-03-06"), Moneda: "MN", Conversion: ConvVenta, Glosa: "AJUSTE",
		Lines: []LineInput{{Cuenta: "101101", DH: "D", Importe: a("5")}, {Cuenta: "701101", DH: "H", Importe: a("5")}}}
	if _, notice, err := s.SaveWithNotice(ctx, emp, 0, sinDoc); err != nil || !strings.Contains(notice, "no se registró") {
		t.Errorf("aviso esperado, got %q %v", notice, err)
	}
}

func TestCrearEmpresa(t *testing.T) {
	s, _ := setup(t)
	ctx := testCtx
	emp, err := s.CrearEmpresa(ctx, "0009", "empresa nueva", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CrearEmpresa(ctx, "0009", "OTRA", "", ""); err == nil {
		t.Error("duplicate code accepted")
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO anexos (empresa_id, tipo, codigo, descripcion) VALUES ($1,'P','20100070970','LUZ DEL SUR')`, emp); err != nil {
		t.Fatal(err)
	}
	// the starting chart and tables are enough to post a purchase with its register document
	id, notice, err := s.SaveWithNotice(ctx, emp, 0, VoucherInput{Subdiario: "01", Fecha: d("2026-03-05"), Moneda: "MN", Glosa: "RECIBO DE LUZ",
		Lines: []LineInput{
			{Cuenta: "6361", DH: "D", Importe: a("100.00")},
			{Cuenta: "4011", DH: "D", Importe: a("18.00")},
			{Cuenta: "4212", DH: "H", Importe: a("118.00"), AnexoCodigo: "20100070970", TipoDoc: "FT", NumDoc: "F001-9"},
		}})
	if err != nil || notice != "" {
		t.Fatalf("err %v notice %q", err, notice)
	}
	reg, err := s.RegistroDeComprobante(ctx, emp, id)
	if err != nil || reg == nil || reg.Libro != "C" || reg.TipoFiscal != "01" || reg.IGV != a("18.00") {
		t.Fatalf("registro: %+v %v", reg, err)
	}
}

type tasaFija struct{ llamadas int }

func (t *tasaFija) TipoCambioDia(ctx context.Context, fecha time.Time) (time.Time, money.Rate, money.Rate, error) {
	t.llamadas++
	return fecha, 3_446_000, 3_452_000, nil
}

func TestTipoCambioAutomatico(t *testing.T) {
	s, _ := setup(t)
	ctx := testCtx
	prov := &tasaFija{}
	s.Tasas = prov
	r, used, err := s.RateFor(ctx, d("2026-03-04"), ConvCompra)
	if err != nil || r != 3_446_000 || used != d("2026-03-04") {
		t.Fatalf("rate %v %v %v", r, used, err)
	}
	if r, _, _ := s.RateFor(ctx, d("2026-03-04"), ConvVenta); r != 3_452_000 || prov.llamadas != 1 {
		t.Fatalf("saved rate not reused: %v, %d calls", r, prov.llamadas)
	}
	if _, _, err := s.RateFor(ctx, time.Now().AddDate(0, 0, 3), ConvVenta); prov.llamadas != 1 {
		t.Fatalf("future date fetched: %v", err)
	}
}

func TestAislamientoEntreLicencias(t *testing.T) {
	s, emp := setup(t)
	ctxA := testCtx
	if _, err := s.Save(ctxA, emp, 0, compra("100.00")); err != nil {
		t.Fatal(err)
	}
	var otra int
	if err := testOwner.QueryRow(context.Background(), `INSERT INTO licencias (codigo, nombre) VALUES ('otra','OTRA') RETURNING id`).Scan(&otra); err != nil {
		t.Fatal(err)
	}
	ctxB := db.ConLicencia(context.Background(), otra)
	empB, err := s.CrearEmpresa(ctxB, "0001", "EMPRESA DE OTRA LICENCIA", "", "")
	if err != nil {
		t.Fatalf("same company code in another licence: %v", err)
	}

	count := func(ctx context.Context, sql string) int {
		var n int
		if err := s.pool.QueryRow(ctx, sql).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := count(ctxB, `SELECT count(*) FROM comprobantes`); n != 0 {
		t.Errorf("licence B sees %d vouchers of licence A", n)
	}
	if n := count(ctxB, `SELECT count(*) FROM empresas`); n != 1 {
		t.Errorf("licence B sees %d companies, want only its own", n)
	}
	if n := count(ctxA, `SELECT count(*) FROM cuentas WHERE empresa_id = `+itoa(empB)); n != 0 {
		t.Errorf("licence A sees %d accounts of licence B", n)
	}
	if n := count(context.Background(), `SELECT count(*) FROM empresas`); n != 0 {
		t.Errorf("a query without licence sees %d companies", n)
	}
	// writing into another licence is rejected by the policy
	if _, err := s.pool.Exec(ctxA, `INSERT INTO anexos (licencia_id, empresa_id, tipo, codigo, descripcion) VALUES ($1,$2,'P','1','X')`, otra, empB); err == nil {
		t.Error("licence A wrote a row for licence B")
	}
	if _, err := s.pool.Exec(context.Background(), `INSERT INTO anexos (empresa_id, tipo, codigo, descripcion) VALUES ($1,'P','2','X')`, emp); err == nil {
		t.Error("a row was written without licence")
	}
	if tag, _ := s.pool.Exec(ctxB, `UPDATE comprobantes SET glosa = 'X'`); tag.RowsAffected() != 0 {
		t.Error("licence B updated vouchers of licence A")
	}
	// the application role cannot create licences
	if _, err := s.pool.Exec(ctxA, `INSERT INTO licencias (codigo, nombre) VALUES ('mala','X')`); err == nil {
		t.Error("the application role created a licence")
	}
}

func itoa(n int) string { return strconv.Itoa(n) }

// paisPrueba is a made-up country with a different chart and a 16 % tax,
// to check that the core takes every rule from the localization.
type paisPrueba struct{}

func (paisPrueba) Codigo() string                   { return "ZZ" }
func (paisPrueba) Nombre() string                   { return "Prueba" }
func (paisPrueba) Moneda() string                   { return "XTS" }
func (paisPrueba) IDFiscalValido(n string) bool     { return len(n) == 12 }
func (paisPrueba) DocIdentidadValido(n string) bool { return n != "" }
func (paisPrueba) TipoIDFiscal(n string) string     { return "RFC" }
func (paisPrueba) TipoComprobante(c string) string  { return "I" }
func (paisPrueba) EsDestino(cuenta string) bool     { return false }
func (paisPrueba) Semilla() ([]L.FilaTabla, []L.CuentaSemilla) {
	return []L.FilaTabla{
		{Tabla: L.TablaSubdiarios, Clave: "C1", Descripcion: "REGISTRO DE COMPRAS"},
		{Tabla: L.TablaTiposDocumento, Clave: "FA", Descripcion: "FACTURA", CodigoFiscal: "I"},
	}, []L.CuentaSemilla{
		{Codigo: "1101", Descripcion: "BANCOS", Tipo: "A", Nivel: "1", Imputable: true},
		{Codigo: "2101", Descripcion: "PROVEEDORES", Tipo: "P", Nivel: "1", Imputable: true},
		{Codigo: "1190", Descripcion: "IVA ACREDITABLE", Tipo: "A", Nivel: "1", Imputable: true},
		{Codigo: "6000", Descripcion: "GASTOS", Tipo: "G", Nivel: "1", Imputable: true},
	}
}
func (paisPrueba) ClasificarBalance(c string) L.Columnas {
	if c[0] <= '3' {
		return L.Columnas{Inventario: true}
	}
	return L.Columnas{Naturaleza: true}
}
func (paisPrueba) Registro() L.ReglasRegistro {
	return L.ReglasRegistro{CuentasPorPagar: []string{"21"}, CuentaImpuesto: "1190", TasaImpuesto: 160_000, TipoDocIDFiscal: "RFC"}
}

func TestOtroPais(t *testing.T) {
	L.Registrar(paisPrueba{})
	s, _ := setup(t)
	ctx := testCtx
	emp, err := s.CrearEmpresa(ctx, "0100", "EMPRESA DE PRUEBA", "", "ZZ")
	if err != nil {
		t.Fatal(err)
	}
	id, notice, err := s.SaveWithNotice(ctx, emp, 0, VoucherInput{Subdiario: "C1", Fecha: d("2026-03-05"), Moneda: "MN", Glosa: "COMPRA",
		Lines: []LineInput{
			{Cuenta: "6000", DH: "D", Importe: a("100.00")},
			{Cuenta: "1190", DH: "D", Importe: a("16.00")},
			{Cuenta: "2101", DH: "H", Importe: a("116.00"), TipoDoc: "FA", NumDoc: "A-77"},
		}})
	if err != nil || notice != "" {
		t.Fatalf("err %v notice %q", err, notice)
	}
	reg, err := s.RegistroDeComprobante(ctx, emp, id)
	if err != nil || reg == nil || reg.Base != a("100.00") || reg.IGV != a("16.00") || reg.TipoFiscal != "I" || reg.Serie != "A" {
		t.Fatalf("registro: %+v %v", reg, err)
	}
	b, err := s.Balance(ctx, emp, 2026, 12, 0, "MN")
	if err != nil {
		t.Fatal(err)
	}
	if b.Total.Activo != a("16.00") || b.Total.Pasivo != a("116.00") || b.Total.Perdidas != a("100.00") || b.ConFuncion {
		t.Fatalf("balance %+v", b.Total)
	}
}

func TestImportarPlan(t *testing.T) {
	s, emp := setup(t)
	ctx := testCtx
	plan, err := s.ExportarPlan(ctx, emp)
	if err != nil || len(plan) != 9 {
		t.Fatalf("export: %d %v", len(plan), err)
	}
	var buf strings.Builder
	if err := EscribirPlanCSV(&buf, plan); err != nil {
		t.Fatal(err)
	}
	leido, err := LeerPlanCSV(strings.NewReader(buf.String()))
	if err != nil || len(leido) != 9 || leido[5].CtaCargo != "941101" || !leido[5].RequiereCC || leido[0].Imputable {
		t.Fatalf("CSV round trip: %+v %v", leido, err)
	}
	if n, u, err := s.ImportarPlan(ctx, emp, leido); err != nil || n != 0 || u != 9 {
		t.Fatalf("reimport: %d new %d updated %v", n, u, err)
	}

	// semicolons and Spanish yes/no, as saved by a spreadsheet
	csvES := "codigo;descripcion;imputable;nivel_saldo;tipo_anexo\n70;VENTAS;no;;\n7012;Ventas locales;sí;2;C\n"
	nuevas, err := LeerPlanCSV(strings.NewReader(csvES))
	if err != nil {
		t.Fatal(err)
	}
	if n, u, err := s.ImportarPlan(ctx, emp, nuevas); err != nil || n != 2 || u != 0 {
		t.Fatalf("import: %d new %d updated %v", n, u, err)
	}
	var desc, nivel string
	var imp bool
	s.pool.QueryRow(ctx, `SELECT descripcion, nivel_saldo, imputable FROM cuentas WHERE empresa_id=$1 AND codigo='7012'`, emp).Scan(&desc, &nivel, &imp)
	if desc != "Ventas locales" || nivel != "2" || !imp {
		t.Errorf("7012 stored as %q %q %v", desc, nivel, imp)
	}

	// one bad row rejects the whole file
	malo := `[{"codigo":"8001","descripcion":"OK"},{"codigo":"8002","descripcion":"MAL","cta_cargo":"999999"},{"codigo":"8X","descripcion":"X"}]`
	p, err := LeerPlanJSON(strings.NewReader(malo))
	if err != nil || !p[0].Imputable || !p[0].Activo {
		t.Fatalf("JSON defaults: %+v %v", p, err)
	}
	_, _, err = s.ImportarPlan(ctx, emp, p)
	var ve ValidationError
	if !errors.As(err, &ve) || len(ve) != 2 {
		t.Fatalf("want 2 errors, got %v", err)
	}
	var existe bool
	s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM cuentas WHERE empresa_id=$1 AND codigo='8001')`, emp).Scan(&existe)
	if existe {
		t.Error("a valid row was imported although the file had errors")
	}
}

// TestDestinoPorCentro: the class 9 destination comes from the line's cost
// center (or its nearest parent) for accounts that follow it, and from the
// account itself otherwise.
func TestDestinoPorCentro(t *testing.T) {
	s, emp := setup(t)
	ctx := testCtx
	for _, sql := range []string{
		`INSERT INTO tablas_generales (empresa_id, tabla, clave, descripcion) VALUES ($1,'centros_costo','1','INMOBILIARIA'),
			($1,'centros_costo','101','GALERIA'),($1,'centros_costo','2','CORPORATIVO'),($1,'centros_costo','300','VENTAS')`,
		`INSERT INTO cuentas (empresa_id, codigo, descripcion, imputable, tipo_cuenta, nivel_saldo, cta_cargo, cta_abono, destino_cc) VALUES
			($1,'911101','COSTO INMOBILIARIO',true,'G','1','','',false),($1,'971101','GASTOS FINANCIEROS',true,'G','1','','',false),
			($1,'673101','INTERESES',true,'G','1','971101','791101',false)`,
		`UPDATE cuentas SET destino_cc = true WHERE empresa_id=$1 AND codigo = '636101'`,
	} {
		if _, err := s.pool.Exec(ctx, sql, emp); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	if err := s.GuardarDestino(ctx, emp, "2", "701101", "791101"); err == nil {
		t.Error("destino fuera de la clase 9 aceptado")
	}
	for _, x := range [][3]string{{"1", "911101", "791101"}, {"2", "941101", "791101"}} {
		if err := s.GuardarDestino(ctx, emp, x[0], x[1], x[2]); err != nil {
			t.Fatal(err)
		}
	}
	id, err := s.Save(ctx, emp, 0, VoucherInput{Subdiario: "11", Fecha: d("2026-03-05"), Moneda: "MN", Conversion: ConvVenta, Glosa: "GASTOS",
		Lines: []LineInput{
			{Cuenta: "636101", DH: "D", Importe: a("60"), CentroCosto: "101"}, // inherits the destination of 1
			{Cuenta: "636101", DH: "D", Importe: a("40"), CentroCosto: "300"}, // no destination: the account's own
			{Cuenta: "673101", DH: "D", Importe: a("10"), CentroCosto: "2"},   // financial: keeps 97
			{Cuenta: "101101", DH: "H", Importe: a("110")},
		}})
	if err != nil {
		t.Fatal(err)
	}
	v, _ := s.Get(ctx, emp, id)
	auto := map[string]money.Amount{}
	for _, l := range v.Lines {
		if l.Automatica {
			auto[l.DH+l.Cuenta+"/"+l.CentroCosto] += l.Importe
		}
	}
	if auto["D911101/101"] != a("60") || auto["D941101/300"] != a("40") || auto["D971101/2"] != a("10") ||
		auto["H791101/101"]+auto["H791101/300"]+auto["H791101/2"] != a("110") || len(auto) != 6 {
		t.Errorf("líneas de destino: %v", auto)
	}

	cs, err := s.CentrosCosto(ctx, emp)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]CentroCosto{}
	for _, c := range cs {
		got[c.Clave] = c
	}
	if got["101"].Padre != "1" || got["101"].Nivel != 2 || got["101"].Heredado != "1" || got["101"].HCargo != "911101" ||
		got["100"].Padre != "1" || got["2"].Nivel != 1 || got["300"].Heredado != "" || cs[0].Clave != "1" {
		t.Errorf("jerarquía: %+v", cs)
	}
}

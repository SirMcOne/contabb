package compras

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

// setup migrates a clean database and returns the service on the web
// server's role, the licence context and a company with the full chart of
// accounts and one cost center.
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
	emp, err := cs.CrearEmpresaConPlan(ctx, "0001", "EMPRESA", "20101710913", "PE", "completo")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO tablas_generales (empresa_id, tabla, clave, descripcion) VALUES ($1, $2, 'ADM', 'ADMINISTRACION')`,
		emp, contab.TablaCentrosCosto); err != nil {
		t.Fatal(err)
	}
	pool.Exec(ctx, `INSERT INTO tipos_cambio (moneda, fecha, compra, venta) VALUES ('US','2026-11-05',3.446,3.452)`)
	return New(pool, cs), cs, ctx, emp
}

func orden() Orden {
	return Orden{Fecha: day("2026-11-05"), ProveedorTipoDoc: "6", ProveedorDoc: "20100070970", ProveedorNombre: "Proveedor del Sur SAC",
		ProveedorEmail: "ventas@proveedor.pe", Moneda: "PEN", CondicionPago: "CRÉDITO 30 DÍAS", FechaEntrega: day("2026-11-10"),
		Lineas: []Linea{
			{Descripcion: "CAJAS DE CARTÓN", Unidad: "NIU", Cantidad: "100", ValorUnitario: "2.50", TipoIGV: 1},
			{Descripcion: "LIBROS TÉCNICOS", Unidad: "NIU", Cantidad: "2", ValorUnitario: "60", TipoIGV: 8, Cuenta: "603101"},
			{Descripcion: "SERVICIO DE LIMPIEZA", Unidad: "ZZ", Cantidad: "1", ValorUnitario: "300", TipoIGV: 1, Cuenta: "632101", CentroCosto: "ADM"},
			{}, // an empty row of the form is skipped
		}}
}

func TestOrdenDeCompra(t *testing.T) {
	s, _, ctx, emp := setup(t)
	if _, err := s.Guardar(ctx, emp, 0, Orden{Fecha: day("2026-11-05")}); err == nil {
		t.Fatal("order without supplier or lines accepted")
	}
	malo := orden()
	malo.Lineas[0].Cantidad = "0"
	if _, err := s.Guardar(ctx, emp, 0, malo); err == nil || !strings.Contains(err.Error(), "línea 1") {
		t.Fatalf("zero quantity: %v", err)
	}
	id, err := s.Guardar(ctx, emp, 0, orden())
	if err != nil {
		t.Fatal(err)
	}
	o, err := s.Orden(ctx, emp, id)
	if err != nil {
		t.Fatal(err)
	}
	// 250 + 300 taxed, 120 exempt; IGV 99
	if o.Codigo() != "OC-000001" || o.Estado != Emitida || len(o.Lineas) != 3 || o.Gravada != 55000 || o.NoGravada != 12000 ||
		o.IGV != 9900 || o.Total != 76900 || o.ProveedorNombre != "PROVEEDOR DEL SUR SAC" {
		t.Fatalf("order: %+v", o)
	}
	if o.Lineas[0].Subtotal != 25000 || o.Lineas[0].IGV != 4500 || o.Lineas[1].IGV != 0 {
		t.Fatalf("lines: %+v", o.Lineas)
	}

	// registering needs the setup
	f := Factura{TipoDoc: "FT", Numero: "F001-00123", Emision: day("2026-11-08"), Vencimiento: day("2026-12-08")}
	if _, _, err := s.Registrar(ctx, emp, 0, id, f); err == nil || !strings.Contains(err.Error(), "configuración") {
		t.Fatalf("registered without setup: %v", err)
	}
	if err := s.GuardarConfig(ctx, emp, Config{Subdiario: "01", CtaPagarMN: "421201", CtaIGV: "40111", CtaCompras: "601101"}); err == nil {
		t.Fatal("non-imputable IGV account accepted")
	}
	if err := s.GuardarConfig(ctx, emp, Config{Subdiario: "01", CtaPagarMN: "421201", CtaIGV: "401111", CtaCompras: "601101"}); err != nil {
		t.Fatal(err)
	}
	vid, _, err := s.Registrar(ctx, emp, 0, id, f)
	if err != nil {
		t.Fatal(err)
	}
	o, _ = s.Orden(ctx, emp, id)
	if o.Estado != Registrada || o.ComprobanteID != vid || o.DocNumero != "F001-123" {
		t.Fatalf("registered order: %+v", o)
	}
	if _, err := s.Guardar(ctx, emp, 0, o); err == nil {
		t.Fatal("registered order changed")
	}

	// the entry: each account with its cost center, IGV and the payable
	type mov struct {
		cuenta, cc, dh string
		imp            money.Amount
	}
	rows, _ := s.pool.Query(ctx, `SELECT cuenta, centro_costo, dh, importe_mn FROM comprobante_lineas WHERE comprobante_id=$1 AND NOT automatica
		ORDER BY secuencia`, vid)
	var movs []mov
	for rows.Next() {
		var m mov
		rows.Scan(&m.cuenta, &m.cc, &m.dh, &m.imp)
		movs = append(movs, m)
	}
	want := []mov{{"601101", "", "D", 25000}, {"603101", "", "D", 12000}, {"632101", "ADM", "D", 30000}, {"401111", "", "D", 9900},
		{"421201", "", "H", 76900}}
	if len(movs) != len(want) {
		t.Fatalf("entry: %+v", movs)
	}
	for i := range want {
		if movs[i] != want[i] {
			t.Fatalf("line %d: %+v, want %+v", i+1, movs[i], want[i])
		}
	}
	// the purchase register gets the document
	var serie, numero, ruc string
	var base, igv, total money.Amount
	if err := s.pool.QueryRow(ctx, `SELECT serie, numero, doc_identidad, base, igv, total FROM registros WHERE comprobante_id=$1 AND libro='C'`, vid).
		Scan(&serie, &numero, &ruc, &base, &igv, &total); err != nil {
		t.Fatal(err)
	}
	if serie != "F001" || numero != "123" || ruc != "20100070970" || base != 55000 || igv != 9900 || total != 76900 {
		t.Fatalf("register: %s-%s %s %v %v %v", serie, numero, ruc, base, igv, total)
	}

	// the same invoice cannot be registered twice
	otro, err := s.Guardar(ctx, emp, 0, orden())
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Registrar(ctx, emp, 0, otro, f); err == nil || !strings.Contains(err.Error(), "ya está en el registro") {
		t.Fatalf("duplicate invoice: %v", err)
	}
	// voiding the entry leaves the order to be registered again
	cs := contab.New(s.pool)
	if err := cs.Annul(ctx, emp, vid); err != nil {
		t.Fatal(err)
	}
	if o, _ = s.Orden(ctx, emp, id); o.Estado != Emitida {
		t.Fatalf("after voiding the entry: %s", o.Estado)
	}
	if _, _, err := s.Registrar(ctx, emp, 0, id, f); err != nil {
		t.Fatalf("registering again: %v", err)
	}
	if err := s.Anular(ctx, emp, id); err == nil {
		t.Fatal("registered order voided")
	}
	if err := s.Anular(ctx, emp, otro); err != nil {
		t.Fatal(err)
	}
	lista, err := s.Ordenes(ctx, emp, Filtro{Anio: 2026, Mes: 11, Estado: Anulada})
	if err != nil || len(lista) != 1 || lista[0].ID != otro {
		t.Fatalf("voided orders: %v %+v", err, lista)
	}
}

// TestCuentaDeCategoria takes the purchase account from the item and then
// from its category.
func TestCuentaDeCategoria(t *testing.T) {
	s, _, ctx, emp := setup(t)
	s.pool.Exec(ctx, `INSERT INTO catalogo_categorias (empresa_id, codigo, descripcion, cuenta_compras) VALUES ($1, 'SUM', 'SUMINISTROS', '603201')`, emp)
	s.pool.Exec(ctx, `INSERT INTO productos (empresa_id, codigo, descripcion, unidad, categoria) VALUES ($1, 'PAPEL', 'PAPEL BOND A4', 'NIU', 'SUM')`, emp)
	s.pool.Exec(ctx, `INSERT INTO productos (empresa_id, codigo, descripcion, unidad, cuenta_compras, categoria) VALUES ($1, 'TONER', 'TÓNER', 'NIU', '603301', 'SUM')`, emp)
	if err := s.GuardarConfig(ctx, emp, Config{Subdiario: "01", CtaPagarMN: "421201", CtaIGV: "401111"}); err != nil {
		t.Fatal(err)
	}
	o := Orden{Fecha: day("2026-11-05"), ProveedorTipoDoc: "6", ProveedorDoc: "20100070970", ProveedorNombre: "LIBRERÍA",
		Lineas: []Linea{{Producto: "papel", Cantidad: "10", ValorUnitario: "20"}, {Producto: "TONER", Cantidad: "1", ValorUnitario: "150"},
			{Descripcion: "OTRO", Cantidad: "1", ValorUnitario: "10"}}}
	id, err := s.Guardar(ctx, emp, 0, o)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := s.Orden(ctx, emp, id)
	if got.Lineas[0].Descripcion != "PAPEL BOND A4" || got.Lineas[0].Producto != "PAPEL" {
		t.Fatalf("line from the catalogue: %+v", got.Lineas[0])
	}
	f := Factura{TipoDoc: "FT", Numero: "F002-9", Emision: day("2026-11-06")}
	if _, _, err := s.Registrar(ctx, emp, 0, id, f); err == nil || !strings.Contains(err.Error(), "línea 3") {
		t.Fatalf("line without account: %v", err)
	}
	got.Lineas[2].Cuenta = "603101"
	if _, err := s.Guardar(ctx, emp, 0, got); err != nil {
		t.Fatal(err)
	}
	vid, _, err := s.Registrar(ctx, emp, 0, id, f)
	if err != nil {
		t.Fatal(err)
	}
	var cuentas string
	s.pool.QueryRow(ctx, `SELECT string_agg(cuenta, ',' ORDER BY secuencia) FROM comprobante_lineas WHERE comprobante_id=$1 AND dh='D' AND NOT automatica`,
		vid).Scan(&cuentas)
	if cuentas != "603201,603301,603101,401111" {
		t.Fatalf("accounts: %s", cuentas)
	}
}

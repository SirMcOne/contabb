package inventario

import (
	"context"
	"math"
	"os"
	"strings"
	"testing"
	"time"

	"contabb/internal/compras"
	"contabb/internal/contab"
	"contabb/internal/db"
	"contabb/internal/localization/pe"
	"contabb/internal/money"
)

func day(s string) time.Time { t, _ := time.Parse("2006-01-02", s); return t }

func cerca(a, b float64) bool { return math.Abs(a-b) < 1e-6 }

func costo(f float64) *float64 { return &f }

// TestCalcularPEPSyLotes checks the costing methods and lots on movements
// in memory.
func TestCalcularPEPSyLotes(t *testing.T) {
	movs := []Mov{
		{Fecha: day("2026-11-01"), Tipo: "E", Producto: "A", Almacen: "P", Lote: "L2", Vencimiento: day("2027-01-31"), Cantidad: 10, Costo: costo(1)},
		{Fecha: day("2026-11-02"), Tipo: "E", Producto: "A", Almacen: "P", Lote: "L1", Vencimiento: day("2026-12-31"), Cantidad: 10, Costo: costo(2)},
		{Fecha: day("2026-11-03"), Tipo: "S", Producto: "A", Almacen: "P", Cantidad: 15},
	}
	peps := calcular(PEPS, append([]Mov(nil), movs...))
	// FIFO: 10 at 1.00 and 5 at 2.00
	if peps.Movs[2].Total != 2000 || peps.Saldos["A"].Total != 1000 || !cerca(peps.Saldos["A"].Cantidad, 5) {
		t.Fatalf("FIFO: %+v %+v", peps.Movs[2], peps.Saldos["A"])
	}
	prom := calcular(Promedio, append([]Mov(nil), movs...))
	// average 1.50
	if prom.Movs[2].Total != 2250 || prom.Saldos["A"].Total != 750 {
		t.Fatalf("average: %+v %+v", prom.Movs[2], prom.Saldos["A"])
	}
	// the exit with no lot takes the lot expiring first (L1), then L2
	var l1, l2 float64
	for _, x := range prom.Existencias {
		switch x.Lote {
		case "L1":
			l1 = x.Cantidad
		case "L2":
			l2 = x.Cantidad
		}
	}
	if l1 != 0 || !cerca(l2, 5) {
		t.Fatalf("lots: %+v", prom.Existencias)
	}
	neg := calcular(Promedio, []Mov{{Fecha: day("2026-11-01"), Tipo: "S", Producto: "B", Almacen: "P", Cantidad: 1}})
	if !neg.Movs[0].Negativo || !neg.Saldos["B"].Negativo {
		t.Fatalf("negative stock not flagged: %+v", neg.Movs[0])
	}
}

func setup(t *testing.T) (*Service, *compras.Service, *contab.Service, context.Context, int) {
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
	pool.Exec(ctx, `INSERT INTO tipos_cambio (moneda, fecha, compra, venta) VALUES ('US','2026-11-05',3.446,3.452)`)
	return New(pool, cs), compras.New(pool, cs), cs, ctx, emp
}

func TestKardexYCosteo(t *testing.T) {
	s, cmp, cs, ctx, emp := setup(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := s.pool.Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	must(cmp.GuardarConfig(ctx, emp, compras.Config{Inventario: true, Subdiario: "01", CtaPagarMN: "421201", CtaIGV: "401111", CtaCompras: "601101"}))
	must(s.GuardarAlmacen(ctx, emp, Almacen{Codigo: "prin", Descripcion: "Principal", Activo: true}))
	must(s.GuardarAlmacen(ctx, emp, Almacen{Codigo: "SEC", Descripcion: "Secundario", Activo: true}))
	must(s.GuardarConfig(ctx, emp, Config{Metodo: Promedio, Desde: day("2026-10-01"), Almacen: "PRIN", Subdiario: "04",
		CtaFaltantes: "691221", CtaSobrantes: "754101", CtaOtrasSalidas: "691221"}))
	exec(`INSERT INTO catalogo_categorias (empresa_id, codigo, descripcion, cuenta_existencias, cuenta_costo) VALUES ($1,'MERC','MERCADERIAS','201111','691211')`, emp)
	exec(`INSERT INTO productos (empresa_id, codigo, descripcion, unidad, tipo, inventariable, categoria, tipo_existencia, stock_minimo)
		VALUES ($1,'CAJ','CAJA','NIU','B',true,'MERC','01',200)`, emp)

	// opening balance: 100 at 2.00
	if _, err := s.GuardarMovimiento(ctx, emp, 0, Movimiento{Fecha: day("2026-10-01"), Tipo: "E", Operacion: "16", Almacen: "PRIN",
		Lineas: []LineaMovimiento{{Producto: "CAJ", Cantidad: "100"}}}); err == nil || !strings.Contains(err.Error(), "costo") {
		t.Fatalf("opening balance with no cost: %v", err)
	}
	_, err := s.GuardarMovimiento(ctx, emp, 0, Movimiento{Fecha: day("2026-10-01"), Tipo: "E", Operacion: "16", Almacen: "PRIN",
		Lineas: []LineaMovimiento{{Producto: "caj", Cantidad: "100", CostoUnitario: "2"}}})
	must(err)

	// a purchase order received: 100 at 3.00
	oid, err := cmp.Guardar(ctx, emp, 0, compras.Orden{Fecha: day("2026-11-02"), ProveedorTipoDoc: "6", ProveedorDoc: "20100070970",
		ProveedorNombre: "PROVEEDOR", Moneda: "PEN", Lineas: []compras.Linea{{Producto: "CAJ", Cantidad: "100", ValorUnitario: "3", TipoIGV: 1}}})
	must(err)
	_, err = cmp.Recibir(ctx, emp, 0, oid, compras.Recepcion{Fecha: day("2026-11-03"), Guia: "T001-5",
		Lineas: []compras.RecepcionLinea{{Linea: 1, Cantidad: "100"}}})
	must(err)

	// sales: an invoice with no guide (50), an invoice dispatched with a guide (30, counted once), one in beta (ignored)
	item := func(campo string, n int) string {
		return `{"motivo": "01", "tipo_nota_credito": 7, "items": [{"` + campo + `": "CAJ", "cantidad": "` + map[int]string{50: "50", 30: "30", 10: "10", 99: "99"}[n] + `"}]}`
	}
	exec(`INSERT INTO cpe (empresa_id, tipo, serie, numero, fecha_emision, moneda, estado, ambiente, datos, cliente_nombre)
		VALUES ($1,'01','F001',1,'2026-11-05','PEN','aceptado','produccion',$2,'CLIENTE')`, emp, item("producto", 50))
	var conGuia int64
	s.pool.QueryRow(ctx, `INSERT INTO cpe (empresa_id, tipo, serie, numero, fecha_emision, moneda, estado, ambiente, datos)
		VALUES ($1,'01','F001',2,'2026-11-06','PEN','aceptado','produccion',$2) RETURNING id`, emp, item("producto", 30)).Scan(&conGuia)
	exec(`INSERT INTO guias (empresa_id, serie, numero, fecha_emision, fecha_traslado, estado, ambiente, datos, cpe_id)
		VALUES ($1,'T001',1,'2026-11-06','2026-11-06','aceptado','produccion',$2,$3)`, emp, item("codigo", 30), conGuia)
	exec(`INSERT INTO cpe (empresa_id, tipo, serie, numero, fecha_emision, moneda, estado, ambiente, datos)
		VALUES ($1,'01','F001',3,'2026-11-06','PEN','aceptado','beta',$2)`, emp, item("producto", 99))
	// a credit note returning 10
	exec(`INSERT INTO cpe (empresa_id, tipo, serie, numero, fecha_emision, moneda, estado, ambiente, datos)
		VALUES ($1,'07','FC01',1,'2026-11-10','PEN','aceptado','produccion',$2)`, emp, item("producto", 10))
	// a transfer of 20 to the second warehouse
	_, err = s.GuardarMovimiento(ctx, emp, 0, Movimiento{Fecha: day("2026-11-12"), Tipo: "T", Operacion: "11", Almacen: "PRIN", Destino: "SEC",
		Lineas: []LineaMovimiento{{Producto: "CAJ", Cantidad: "20"}}})
	must(err)

	stock, err := s.Stock(ctx, emp, day("2026-11-30"), "")
	must(err)
	// 100 + 100 - 50 - 30 + 10 = 130 at the average 2.50
	if len(stock) != 1 || !cerca(stock[0].Cantidad, 130) || stock[0].Total != 32500 || !cerca(stock[0].Unitario, 2.5) || !stock[0].BajoMinimo() {
		t.Fatalf("stock: %+v", stock)
	}
	sec, _ := s.Stock(ctx, emp, day("2026-11-30"), "SEC")
	if !cerca(sec[0].Cantidad, 20) || sec[0].Total != 5000 {
		t.Fatalf("second warehouse: %+v", sec)
	}

	// a physical count of the second warehouse finds 18
	tid, err := s.NuevaToma(ctx, emp, 0, day("2026-11-20"), "SEC", "")
	must(err)
	must(s.GuardarConteo(ctx, emp, tid, []Conteo{{Producto: "CAJ", Cantidad: "18"}}))
	must(s.CerrarToma(ctx, emp, 0, tid))
	tm, _ := s.Toma(ctx, emp, tid)
	if tm.Estado != "cerrada" || len(tm.Movimientos) != 1 || tm.Movimientos[0].Tipo != "S" {
		t.Fatalf("count: %+v", tm)
	}

	k, err := s.KardexDe(ctx, emp, "CAJ", day("2026-11-01"), day("2026-11-30"))
	must(err)
	if !cerca(k.InicialCantidad, 100) || k.InicialTotal != 20000 || len(k.Movs) != 5 || k.SalidaTotal != 20500 || k.EntradaTotal != 32500 {
		t.Fatalf("kardex: %+v", k)
	}

	// the month's cost entry
	co, err := s.Costear(ctx, emp, 2026, 11)
	must(err)
	var got []string
	for _, l := range co.Lineas {
		got = append(got, l.Concepto+" "+l.CuentaDebe+"/"+l.CuentaHaber+" "+l.Importe.String())
	}
	want := "Costo de ventas 691211/201111 200.00, Devoluciones de clientes 201111/691211 25.00, Faltantes de inventario 691221/201111 5.00"
	if strings.Join(got, ", ") != want || len(co.Faltan) != 0 {
		t.Fatalf("cost entry: %v %v", got, co.Faltan)
	}
	vid, _, err := s.Contabilizar(ctx, emp, 0, 2026, 11)
	must(err)
	v, err := cs.Get(ctx, emp, vid)
	must(err)
	var debe money.Amount
	for _, l := range v.Lines {
		if l.DH == "D" && !l.Automatica {
			debe += l.Importe
		}
	}
	if v.Subdiario != "04" || debe != 23000 || !v.Fecha.Equal(day("2026-11-30")) {
		t.Fatalf("posted cost entry: %+v", v)
	}
	// posting again updates the same entry
	vid2, _, err := s.Contabilizar(ctx, emp, 0, 2026, 11)
	must(err)
	if vid2 != vid {
		t.Fatalf("cost entry posted twice: %d %d", vid, vid2)
	}

	// the inventory books of November
	lineas, err := s.LineasPLE(ctx, emp, 2026, 11)
	must(err)
	if len(lineas) != 6 || lineas[0].Operacion != "16" || lineas[0].EntradaTotal != 20000 || lineas[5].SaldoTotal != 32000 {
		t.Fatalf("PLE lines: %+v", lineas)
	}
	txt := pe.Kardex131(2026, 11, lineas)
	if n := strings.Count(txt, "\r\n"); n != 6 || !strings.HasPrefix(txt, "20261100|") || !strings.Contains(txt, "|07|1|100.00|2.00|200.00|") {
		t.Fatalf("PLE 13.1:\n%s", txt)
	}

	// voiding the count brings the stock back
	must(s.AnularToma(ctx, emp, tid))
	if stock, _ = s.Stock(ctx, emp, day("2026-11-30"), ""); !cerca(stock[0].Cantidad, 130) {
		t.Fatalf("stock after voiding the count: %+v", stock[0])
	}
}

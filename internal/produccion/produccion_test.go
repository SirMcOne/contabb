package produccion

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
	"contabb/internal/inventario"
	_ "contabb/internal/localization/pe"
	"contabb/internal/money"
)

func day(s string) time.Time { t, _ := time.Parse("2006-01-02", s); return t }

func setup(t *testing.T) (*Service, *inventario.Service, context.Context, int) {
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
	inv := inventario.New(pool, cs)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(compras.New(pool, cs).GuardarConfig(ctx, emp, compras.Config{Inventario: true, Subdiario: "01", CtaPagarMN: "421201", CtaIGV: "401111",
		CtaCompras: "601101"}))
	must(inv.GuardarAlmacen(ctx, emp, inventario.Almacen{Codigo: "MP", Descripcion: "Materias primas", Activo: true}))
	must(inv.GuardarAlmacen(ctx, emp, inventario.Almacen{Codigo: "PT", Descripcion: "Productos terminados", Activo: true}))
	must(inv.GuardarConfig(ctx, emp, inventario.Config{Metodo: inventario.Promedio, Desde: day("2026-11-01"), Almacen: "PT", Subdiario: "04",
		CtaConsumo: "612101", CtaProduccion: "711101"}))
	for _, q := range []string{
		`INSERT INTO catalogo_categorias (empresa_id, codigo, descripcion, cuenta_existencias, cuenta_costo) VALUES ($1,'MP','MATERIAS PRIMAS','241101','')`,
		`INSERT INTO catalogo_categorias (empresa_id, codigo, descripcion, cuenta_existencias, cuenta_costo) VALUES ($1,'PT','TERMINADOS','211111','692111')`,
		`INSERT INTO productos (empresa_id, codigo, descripcion, unidad, tipo, inventariable, categoria, tipo_existencia) VALUES
			($1,'VERDE','CAFE VERDE','KGM','B',true,'MP','03'), ($1,'BOLSA','BOLSA 1 KG','NIU','B',true,'MP','03'),
			($1,'TOSTADO','CAFE TOSTADO','KGM','B',true,'PT','02'), ($1,'FLETE','FLETE','ZZ','S',false,'','')`,
	} {
		if _, err := pool.Exec(ctx, q, emp); err != nil {
			t.Fatal(err)
		}
	}
	_, err = inv.GuardarMovimiento(ctx, emp, 0, inventario.Movimiento{Fecha: day("2026-11-01"), Tipo: "E", Operacion: "16", Almacen: "MP",
		Lineas: []inventario.LineaMovimiento{{Producto: "VERDE", Cantidad: "100", CostoUnitario: "8"}, {Producto: "BOLSA", Cantidad: "100", CostoUnitario: "0.5"}}})
	must(err)
	return New(pool, inv), inv, ctx, emp
}

func TestProduccion(t *testing.T) {
	s, inv, ctx, emp := setup(t)
	receta := Receta{Producto: "tostado", Cantidad: "10", ManoObra: 5000, Indirectos: 3000, Activo: true,
		Insumos: []Insumo{{Producto: "VERDE", Cantidad: "12.5"}, {Producto: "BOLSA", Cantidad: "10", Merma: "20"}}}
	for _, mal := range []Receta{
		{Producto: "TOSTADO", Cantidad: "10", Insumos: []Insumo{{Producto: "FLETE", Cantidad: "1"}}},
		{Producto: "TOSTADO", Cantidad: "10", Insumos: []Insumo{{Producto: "TOSTADO", Cantidad: "1"}}},
		{Producto: "TOSTADO", Cantidad: "10", Insumos: []Insumo{{Producto: "VERDE", Cantidad: "1"}, {Producto: "VERDE", Cantidad: "2"}}},
		{Producto: "TOSTADO", Cantidad: "0", Insumos: []Insumo{{Producto: "VERDE", Cantidad: "1"}}},
		{Producto: "TOSTADO", Cantidad: "10", Insumos: []Insumo{{Producto: "VERDE", Cantidad: "1", Merma: "100"}}},
	} {
		if _, err := s.GuardarReceta(ctx, emp, mal); err == nil {
			t.Errorf("saved %+v", mal)
		}
	}
	rid, err := s.GuardarReceta(ctx, emp, receta)
	if err != nil {
		t.Fatal(err)
	}
	x, _ := s.Receta(ctx, emp, rid)
	if x.Nombre != "Principal" || len(x.Insumos) != 2 || x.Insumos[1].Merma != "20" {
		t.Fatalf("recipe %+v", x)
	}
	// standard: 12.5 x 8 + 10 x 0.5 = 105 of materials, 80 of conversion, for 10 kg
	co, err := s.CostoEstandar(ctx, emp, &x)
	if err != nil || co.Materiales != 10500 || co.Conversion != 8000 || math.Abs(co.Unitario-18.5) > 1e-9 {
		t.Fatalf("standard cost %+v %v", co, err)
	}

	if _, err := s.NuevaOrden(ctx, emp, 0, Orden{RecetaID: rid, Fecha: day("2026-11-04"), Cantidad: "20", AlmacenInsumos: "MP", AlmacenProducto: "X"}); err == nil {
		t.Error("an order to a warehouse that does not exist")
	}
	oid, err := s.NuevaOrden(ctx, emp, 0, Orden{RecetaID: rid, Fecha: day("2026-11-04"), Cantidad: "20", AlmacenInsumos: "mp", AlmacenProducto: "pt"})
	if err != nil {
		t.Fatal(err)
	}
	o, _ := s.Orden(ctx, emp, oid)
	// the bags: 20 for 20 kg, with 20 % waste: 25
	if o.Codigo() != "OP-000001" || o.Consumos[0].Estandar != "25" || o.Consumos[1].Estandar != "25" {
		t.Fatalf("order %+v", o)
	}
	if err := s.Terminar(ctx, emp, 0, oid, Cierre{Fecha: day("2026-11-03"), Producida: "19.5"}); err == nil {
		t.Error("finished before the order's date")
	}
	// 19.5 kg made, 26 kg of green coffee used, the bags as planned
	if err := s.Terminar(ctx, emp, 0, oid, Cierre{Fecha: day("2026-11-05"), Producida: "19.5", Reales: []string{"26", ""}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Terminar(ctx, emp, 0, oid, Cierre{Producida: "1"}); err == nil {
		t.Error("finished twice")
	}
	o, _ = s.Orden(ctx, emp, oid)
	// materials 26 x 8 + 25 x 0.5 = 220.50; conversion 80 x 19.5 / 10 = 156
	if o.Estado != "terminada" || o.CostoMateriales != 22050 || o.CostoConversion != 15600 || o.Consumos[0].Real != "26" ||
		math.Abs(o.CostoUnitario()-376.5/19.5) > 1e-9 {
		t.Fatalf("finished %+v unit %v", o, o.CostoUnitario())
	}
	calc, _ := inv.Calcular(ctx, emp, day("2026-11-30"), "")
	if pt := calc.Saldos["TOSTADO"]; pt == nil || math.Abs(pt.Cantidad-19.5) > 1e-9 || pt.Total != 37650 {
		t.Fatalf("finished goods %+v", pt)
	}
	if v := calc.Saldos["VERDE"]; math.Abs(v.Cantidad-74) > 1e-9 {
		t.Errorf("green coffee %+v", v)
	}
	// the month's cost entry posts both movements
	costeo, err := inv.Costear(ctx, emp, 2026, 11)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]money.Amount{}
	for _, l := range costeo.Lineas {
		got[l.Concepto+" "+l.CuentaDebe+"/"+l.CuentaHaber] = l.Importe
	}
	if got["Consumo en producción 612101/241101"] != 22050 || got["Producción terminada 211111/711101"] != 37650 || len(costeo.Faltan) != 0 {
		t.Errorf("cost entry %+v missing %v", got, costeo.Faltan)
	}

	// the green coffee's opening cost corrected: the order follows
	if dif, err := s.Recalcular(ctx, emp, oid); err != nil || dif != 0 {
		t.Errorf("recalculated with nothing changed: %v %v", dif, err)
	}
	s.pool.Exec(ctx, `UPDATE inventario_movimientos_lineas SET costo_unitario=9 WHERE producto='VERDE' AND costo_unitario=8`)
	if dif, err := s.Recalcular(ctx, emp, oid); err != nil || dif != 2600 {
		t.Errorf("recalculated %v %v", dif, err)
	}
	calc, _ = inv.Calcular(ctx, emp, day("2026-11-30"), "TOSTADO")
	if pt := calc.Saldos["TOSTADO"]; pt.Total != 40250 {
		t.Errorf("after recalculating %+v", pt)
	}

	if err := s.Anular(ctx, emp, oid); err != nil {
		t.Fatal(err)
	}
	calc, _ = inv.Calcular(ctx, emp, day("2026-11-30"), "")
	if pt := calc.Saldos["TOSTADO"]; pt != nil && pt.Cantidad != 0 {
		t.Errorf("voided order left stock %+v", pt)
	}
	if v := calc.Saldos["VERDE"]; math.Abs(v.Cantidad-100) > 1e-9 {
		t.Errorf("voided order kept the consumption %+v", v)
	}
	if err := s.Anular(ctx, emp, oid); err == nil || !strings.Contains(err.Error(), "anulada") {
		t.Errorf("voided twice: %v", err)
	}
}

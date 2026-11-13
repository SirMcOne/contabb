package pos

import (
	"strings"
	"testing"
	"time"

	"contabb/internal/compras"
	"contabb/internal/facturacion"
	"contabb/internal/inventario"
	"contabb/internal/localization/pe/cpe"
	"contabb/internal/produccion"
)

// TestDescargoRecetas closes a shift that sold dishes with recipes: their
// materials leave the kitchen's and the till's warehouses once, with the
// loss of the recipe, and a recalculation takes a corrected recipe.
func TestDescargoRecetas(t *testing.T) {
	s, _, ctx, emp := setup(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	inv := s.inv
	prod := produccion.New(s.pool, inv)
	must(compras.New(s.pool, s.contab).GuardarConfig(ctx, emp, compras.Config{Inventario: true, Subdiario: "01", CtaPagarMN: "421201",
		CtaIGV: "401111", CtaCompras: "601101"}))
	for _, a := range []string{"CEN", "COC"} {
		must(inv.GuardarAlmacen(ctx, emp, inventario.Almacen{Codigo: a, Descripcion: "Almacén " + a, Activo: true}))
	}
	must(inv.GuardarConfig(ctx, emp, inventario.Config{Metodo: inventario.Promedio, Almacen: "CEN"}))
	_, err := s.pool.Exec(ctx, `UPDATE facturacion_config SET ambiente = 'produccion' WHERE empresa_id=$1`, emp)
	must(err)
	must(s.GuardarArea(ctx, emp, Area{Codigo: "COCINA", Descripcion: "Cocina", Almacen: "COC", Activo: true}))
	for _, p := range []facturacion.Producto{
		{Codigo: "ARROZ", Descripcion: "ARROZ", Unidad: "KGM", ValorUnitario: "4", Inventariable: true},
		{Codigo: "POLLO", Descripcion: "POLLO", Unidad: "KGM", ValorUnitario: "10", Inventariable: true},
		{Codigo: "AZUCAR", Descripcion: "AZUCAR", Unidad: "KGM", ValorUnitario: "3", Inventariable: true},
		{Codigo: "ARROZPOLLO", Descripcion: "ARROZ CON POLLO", ValorUnitario: "20", Area: "COCINA"},
	} {
		p.TipoIGV, p.Activo, p.Moneda, p.Tipo = 1, true, "PEN", "B"
		must(s.fac.GuardarProducto(ctx, emp, p))
	}
	for alm, l := range map[string][]inventario.LineaMovimiento{
		"COC": {{Producto: "ARROZ", Cantidad: "10", CostoUnitario: "3"}, {Producto: "POLLO", Cantidad: "10", CostoUnitario: "8"}},
		"CEN": {{Producto: "AZUCAR", Cantidad: "5", CostoUnitario: "2"}},
	} {
		_, err := inv.GuardarMovimiento(ctx, emp, 0, inventario.Movimiento{Fecha: hoy().AddDate(0, 0, -1), Tipo: "E", Operacion: "16", Almacen: alm, Lineas: l})
		must(err)
	}
	// a dish that is not stocked takes a recipe; a production order of it does not
	receta, err := prod.GuardarReceta(ctx, emp, produccion.Receta{Producto: "ARROZPOLLO", Cantidad: "4", Activo: true,
		Insumos: []produccion.Insumo{{Producto: "ARROZ", Cantidad: "1"}, {Producto: "POLLO", Cantidad: "2", Merma: "20"}}})
	must(err)
	_, err = prod.GuardarReceta(ctx, emp, produccion.Receta{Producto: "CAFE", Cantidad: "1", Activo: true,
		Insumos: []produccion.Insumo{{Producto: "AZUCAR", Cantidad: "0.01"}}})
	must(err)
	if _, err := prod.NuevaOrden(ctx, emp, 0, produccion.Orden{RecetaID: receta, Cantidad: "4", Fecha: hoy(), AlmacenInsumos: "COC",
		AlmacenProducto: "COC"}); err == nil {
		t.Error("a production order of a dish that is not stocked")
	}

	must(s.GuardarConfig(ctx, emp, Config{Descargo: DescargoCierre}))
	caja, err := s.GuardarCaja(ctx, emp, Caja{Codigo: "C1", Nombre: "Caja", SerieBoleta: "B001", CtaEfectivo: "101101", Almacen: "CEN", Activo: true})
	must(err)
	turno, err := s.AbrirTurno(ctx, emp, 0, caja, 0)
	must(err)
	_, err = s.Vender(ctx, emp, 0, turno, Venta{Tipo: cpe.Boleta, Items: []ItemVenta{{Producto: "ARROZPOLLO", Cantidad: "2"}, {Producto: "CAFE"}}})
	must(err)
	res, _ := s.Turno(ctx, emp, turno)
	aviso, err := s.CerrarTurno(ctx, emp, 0, turno, Cierre{Contado: res.EfectivoEsperado()})
	must(err)
	if !strings.Contains(aviso, "2 almacenes") {
		t.Fatalf("close: %q", aviso)
	}
	stock := func(producto, almacen string) float64 {
		calc, err := inv.Calcular(ctx, emp, hoy().Add(24*time.Hour), producto)
		must(err)
		var q float64
		for _, e := range calc.Existencias {
			if e.Almacen == almacen {
				q += e.Cantidad
			}
		}
		return q
	}
	// 2 dishes of a 4-dish batch: half a kilo of rice, 2 × 2 ÷ 4 ÷ 0.8 of chicken
	if a, p, z := stock("ARROZ", "COC"), stock("POLLO", "COC"), stock("AZUCAR", "CEN"); a != 9.5 || p != 8.75 || z < 4.989 || z > 4.991 {
		t.Errorf("stock rice %v chicken %v sugar %v", a, p, z)
	}
	if m, err := s.DescargarRecetas(ctx, emp, 0, turno); err != nil || m != "" {
		t.Errorf("discharged twice: %q %v", m, err)
	}
	if res, _ = s.Turno(ctx, emp, turno); res.Descargos != 2 {
		t.Errorf("discharge movements %d", res.Descargos)
	}
	// the recipe takes twice the rice: the recalculation follows it
	_, err = prod.GuardarReceta(ctx, emp, produccion.Receta{ID: receta, Producto: "ARROZPOLLO", Cantidad: "4", Activo: true,
		Insumos: []produccion.Insumo{{Producto: "ARROZ", Cantidad: "2"}, {Producto: "POLLO", Cantidad: "2", Merma: "20"}}})
	must(err)
	_, err = s.RecalcularDescargo(ctx, emp, 0, turno)
	must(err)
	if a := stock("ARROZ", "COC"); a != 9 {
		t.Errorf("rice after recalculating %v", a)
	}
	if res, _ = s.Turno(ctx, emp, turno); res.Descargos != 2 {
		t.Errorf("discharge movements after recalculating %d", res.Descargos)
	}
}

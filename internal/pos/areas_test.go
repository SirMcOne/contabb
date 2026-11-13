package pos

import (
	"strings"
	"testing"

	"contabb/internal/compras"
	"contabb/internal/contab"
	"contabb/internal/facturacion"
	"contabb/internal/inventario"
	"contabb/internal/localization/pe/cpe"
	"contabb/internal/money"
)

// TestAlmacenesYAreas sells from two tills with their own warehouses, an
// area with its cost centre and a barcode, checks the stock control and
// posts the cash difference.
func TestAlmacenesYAreas(t *testing.T) {
	s, _, ctx, emp := setup(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	inv := s.inv
	must(compras.New(s.pool, s.contab).GuardarConfig(ctx, emp, compras.Config{Inventario: true, Subdiario: "01", CtaPagarMN: "421201",
		CtaIGV: "401111", CtaCompras: "601101"}))
	for _, a := range []string{"TDA1", "TDA2", "CEN"} {
		must(inv.GuardarAlmacen(ctx, emp, inventario.Almacen{Codigo: a, Descripcion: "Almacén " + a, Activo: true}))
	}
	must(inv.GuardarConfig(ctx, emp, inventario.Config{Metodo: inventario.Promedio, Almacen: "CEN"}))
	_, err := s.pool.Exec(ctx, `INSERT INTO tablas_generales (empresa_id, tabla, clave, descripcion) VALUES ($1, $2, '101', 'BAR')`,
		emp, contab.TablaCentrosCosto)
	must(err)
	must(s.GuardarArea(ctx, emp, Area{Codigo: "bar", Descripcion: "Barra", CentroCosto: "101", Activo: true}))
	if err := s.GuardarArea(ctx, emp, Area{Codigo: "X", Descripcion: "X", CentroCosto: "999"}); err == nil {
		t.Error("an area with a cost centre that does not exist")
	}
	must(s.fac.GuardarProducto(ctx, emp, facturacion.Producto{Codigo: "GASEOSA", Descripcion: "GASEOSA 500 ML", ValorUnitario: "2",
		TipoIGV: 1, Activo: true, Tipo: "B", Inventariable: true, Area: "BAR", CodigoBarras: "7751234567890"}))
	must(s.fac.GuardarProducto(ctx, emp, facturacion.Producto{Codigo: "AGUA", Descripcion: "AGUA 625 ML", ValorUnitario: "1",
		TipoIGV: 1, Activo: true, Tipo: "B", Inventariable: true, AlmacenVenta: "CEN"}))
	if err := s.fac.GuardarProducto(ctx, emp, facturacion.Producto{Codigo: "TE", Descripcion: "TE", ValorUnitario: "1", TipoIGV: 1, Activo: true,
		Tipo: "B", CodigoBarras: "7751234567890"}); err == nil {
		t.Error("two items with the same barcode")
	}
	ayer := hoy().AddDate(0, 0, -1)
	for alm, q := range map[string]string{"TDA1": "10", "TDA2": "5"} {
		_, err := inv.GuardarMovimiento(ctx, emp, 0, inventario.Movimiento{Fecha: ayer, Tipo: "E", Operacion: "16", Almacen: alm,
			Lineas: []inventario.LineaMovimiento{{Producto: "GASEOSA", Cantidad: q, CostoUnitario: "1"}}})
		must(err)
	}
	// the sales account asks for a cost centre: the area's goes in the entry
	_, err = s.pool.Exec(ctx, `UPDATE cuentas SET requiere_cc = true WHERE empresa_id=$1 AND codigo='701111'`, emp)
	must(err)
	// vouchers of the test environment do not move stock
	_, err = s.pool.Exec(ctx, `UPDATE facturacion_config SET ambiente = 'produccion' WHERE empresa_id=$1`, emp)
	must(err)

	if _, err := s.GuardarCaja(ctx, emp, Caja{Codigo: "T1", Nombre: "Tienda 1", SerieBoleta: "B001", CtaEfectivo: "101101", Almacen: "NOEXISTE",
		Activo: true}); err == nil {
		t.Error("a till with a warehouse that does not exist")
	}
	c1, err := s.GuardarCaja(ctx, emp, Caja{Codigo: "T1", Nombre: "Tienda 1", SerieBoleta: "B001", CtaEfectivo: "101101", Almacen: "tda1", Activo: true})
	must(err)
	c2, err := s.GuardarCaja(ctx, emp, Caja{Codigo: "T2", Nombre: "Tienda 2", SerieBoleta: "B001", CtaEfectivo: "101101", Almacen: "TDA2", Activo: true})
	must(err)
	var falta, sobra string
	s.pool.QueryRow(ctx, `SELECT min(codigo) FROM cuentas WHERE empresa_id=$1 AND imputable AND codigo LIKE '659%' AND tipo_anexo = ''`, emp).Scan(&falta)
	s.pool.QueryRow(ctx, `SELECT min(codigo) FROM cuentas WHERE empresa_id=$1 AND imputable AND codigo LIKE '759%' AND tipo_anexo = ''`, emp).Scan(&sobra)
	_, err = s.pool.Exec(ctx, `UPDATE cuentas SET requiere_cc = false, destino_cc = false WHERE empresa_id=$1 AND codigo IN ($2, $3)`, emp, falta, sobra)
	must(err)
	must(s.GuardarConfig(ctx, emp, Config{CtaFaltante: falta, CtaSobrante: sobra, Stock: StockBloquear}))

	t1, err := s.AbrirTurno(ctx, emp, 0, c1, 0)
	must(err)
	t2, err := s.AbrirTurno(ctx, emp, 0, c2, 0)
	must(err)
	// the scanner reads the barcode; the goods leave the till's warehouse
	r, err := s.Vender(ctx, emp, 0, t1, Venta{Tipo: cpe.Boleta, Items: []ItemVenta{{Producto: "7751234567890", Cantidad: "4"}}})
	must(err)
	d, err := s.fac.Documento(ctx, emp, r.CpeID)
	must(err)
	if it := d.Datos.Items[0]; it.Producto != "GASEOSA" || it.Almacen != "TDA1" || it.Area != "BAR" || it.CentroCosto != "101" {
		t.Fatalf("item %+v", it)
	}
	var cc string
	s.pool.QueryRow(ctx, `SELECT centro_costo FROM comprobante_lineas WHERE comprobante_id = (SELECT comprobante_id FROM cpe WHERE id=$1)
		AND cuenta='701111'`, r.CpeID).Scan(&cc)
	if cc != "101" {
		t.Errorf("the sales line has cost centre %q", cc)
	}
	_, err = s.Vender(ctx, emp, 0, t2, Venta{Tipo: cpe.Boleta, Items: []ItemVenta{{Producto: "GASEOSA", Cantidad: "2"}}})
	must(err)
	stock := func(alm string) float64 {
		calc, err := inv.Calcular(ctx, emp, hoy(), "GASEOSA")
		must(err)
		var q float64
		for _, e := range calc.Existencias {
			if e.Almacen == alm {
				q += e.Cantidad
			}
		}
		return q
	}
	if a, b := stock("TDA1"), stock("TDA2"); a != 6 || b != 3 {
		t.Errorf("stock TDA1 %v TDA2 %v, want 6 and 3", a, b)
	}
	// no more than what is left, adding up the lines of the same good
	if _, err := s.Vender(ctx, emp, 0, t2, Venta{Tipo: cpe.Boleta, Items: []ItemVenta{{Producto: "GASEOSA", Cantidad: "2"},
		{Producto: "GASEOSA", Cantidad: "2"}}}); err == nil || !strings.Contains(err.Error(), "stock") {
		t.Errorf("sold more than the stock: %v", err)
	}
	// the item's own warehouse wins over the till's
	if _, err := s.Vender(ctx, emp, 0, t1, Venta{Tipo: cpe.Boleta, Items: []ItemVenta{{Producto: "AGUA"}}}); err == nil ||
		!strings.Contains(err.Error(), "CEN") {
		t.Errorf("sold water with no stock in its own warehouse: %v", err)
	}
	must(s.GuardarConfig(ctx, emp, Config{CtaFaltante: falta, CtaSobrante: sobra, Stock: StockAvisar}))
	r, err = s.Vender(ctx, emp, 0, t1, Venta{Tipo: cpe.Boleta, Items: []ItemVenta{{Producto: "AGUA"}}})
	if err != nil || !strings.Contains(r.Aviso, "Stock insuficiente") {
		t.Errorf("warning: %q %v", r.Aviso, err)
	}

	res, err := s.Turno(ctx, emp, t1)
	must(err)
	if len(res.PorDocumento) != 1 || res.PorDocumento[0].Nombre != "Boletas" || res.PorDocumento[0].Ventas != 2 ||
		len(res.PorAlmacen) != 2 || len(res.PorArea) != 2 {
		t.Errorf("breakdowns %+v %+v %+v", res.PorDocumento, res.PorAlmacen, res.PorArea)
	}
	// closing 0.50 short: the shortage is posted against the till's cash
	aviso, err := s.CerrarTurno(ctx, emp, 0, t1, Cierre{Contado: res.EfectivoEsperado() - 50})
	must(err)
	res, _ = s.Turno(ctx, emp, t1)
	if res.AsientoDiferencia == nil || !strings.Contains(aviso, "faltante") {
		t.Fatalf("difference not posted: %q", aviso)
	}
	var debe, haber string
	s.pool.QueryRow(ctx, `SELECT max(cuenta) FILTER (WHERE dh='D'), max(cuenta) FILTER (WHERE dh='H') FROM comprobante_lineas
		WHERE comprobante_id=$1 AND importe_mn = 0.50`, *res.AsientoDiferencia).Scan(&debe, &haber)
	if debe != falta || haber != "101101" {
		t.Errorf("shortage entry: debit %q credit %q", debe, haber)
	}
	if m, err := s.ContabilizarDiferencia(ctx, emp, 0, t1); err != nil || m != "" {
		t.Errorf("posted twice: %q %v", m, err)
	}
	// a surplus with no account is only a notice
	must(s.GuardarConfig(ctx, emp, Config{CtaFaltante: falta, Stock: StockPermitir}))
	res2, _ := s.Turno(ctx, emp, t2)
	aviso, err = s.CerrarTurno(ctx, emp, 0, t2, Cierre{Contado: res2.EfectivoEsperado() + 100})
	if err != nil || !strings.Contains(aviso, "sobrante") || !strings.Contains(aviso, "no se contabilizó") {
		t.Errorf("surplus without account: %q %v", aviso, err)
	}
	ventas, err := s.VentasPorArea(ctx, emp, hoy(), hoy())
	must(err)
	var bar money.Amount
	for _, v := range ventas {
		if v.Area == "BAR" && v.CentroCosto == "101" {
			bar = v.Total
		}
	}
	if bar != 1200 {
		t.Errorf("sales of the bar %v: %+v", bar.Display(), ventas)
	}
}

package pos

import (
	"strings"
	"testing"

	"contabb/internal/compras"
	"contabb/internal/crm"
	"contabb/internal/facturacion"
	"contabb/internal/inventario"
	"contabb/internal/localization/pe/cpe"
)

// TestNotasYCredito sells on credit with the customer's credit line, issues
// sales orders (paid, and left on account), posts the paid one as an
// advance and applies it once exchanged, and exchanges another at the
// close. The order moves the stock once.
func TestNotasYCredito(t *testing.T) {
	s, cr, ctx, emp := setup(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	inv := s.inv
	must(compras.New(s.pool, s.contab).GuardarConfig(ctx, emp, compras.Config{Inventario: true, Subdiario: "01", CtaPagarMN: "421201",
		CtaIGV: "401111", CtaCompras: "601101"}))
	must(inv.GuardarAlmacen(ctx, emp, inventario.Almacen{Codigo: "TDA", Descripcion: "Tienda", Activo: true}))
	must(inv.GuardarConfig(ctx, emp, inventario.Config{Metodo: inventario.Promedio, Almacen: "TDA"}))
	must(s.fac.GuardarProducto(ctx, emp, facturacion.Producto{Codigo: "SACO", Descripcion: "SACO DE ARROZ", ValorUnitario: "10", TipoIGV: 1,
		Activo: true, Tipo: "B", Inventariable: true}))
	_, err := inv.GuardarMovimiento(ctx, emp, 0, inventario.Movimiento{Fecha: hoy().AddDate(0, 0, -1), Tipo: "E", Operacion: "16", Almacen: "TDA",
		Lineas: []inventario.LineaMovimiento{{Producto: "SACO", Cantidad: "20", CostoUnitario: "5"}}})
	must(err)
	_, err = s.pool.Exec(ctx, `UPDATE facturacion_config SET ambiente = 'produccion' WHERE empresa_id=$1`, emp)
	must(err)
	stock := func() float64 {
		calc, err := inv.Calcular(ctx, emp, hoy(), "SACO")
		must(err)
		var q float64
		for _, e := range calc.Existencias {
			q += e.Cantidad
		}
		return q
	}

	var anticipos string
	s.pool.QueryRow(ctx, `SELECT min(codigo) FROM cuentas WHERE empresa_id=$1 AND imputable AND codigo LIKE '122%'`, emp).Scan(&anticipos)
	must(s.GuardarConfig(ctx, emp, Config{CtaAnticipos: anticipos, NotasVenta: true}))
	must(cr.GuardarCliente(ctx, emp, crm.Cliente{Doc: "20100070970", Nombre: "BODEGA SAC", Limite: 100000, Dias: 15}))
	caja, err := s.GuardarCaja(ctx, emp, Caja{Codigo: "C1", Nombre: "Caja 1", SerieBoleta: "B001", SerieFactura: "F001", CtaEfectivo: "101101", Activo: true})
	must(err)
	turno, err := s.AbrirTurno(ctx, emp, 0, caja, 0)
	must(err)

	// credit: only with the permission and a credit line
	credito := Venta{Tipo: cpe.Factura, ClienteDoc: "20100070970", ClienteNombre: "BODEGA SAC", ClienteDireccion: "AV. LIMA 1",
		Items: []ItemVenta{{Producto: "SACO", Cantidad: "2"}}, Pagos: []Pago{{Medio: MedioCredito, Importe: 2360}}}
	if _, err := s.Vender(ctx, emp, 0, turno, credito); err == nil || !strings.Contains(err.Error(), "permiso") {
		t.Errorf("credit without the permission: %v", err)
	}
	credito.PuedeCredito = true
	sinLinea := credito
	sinLinea.ClienteDoc, sinLinea.ClienteNombre = "20131312955", "OTRO SAC"
	if _, err := s.Vender(ctx, emp, 0, turno, sinLinea); err == nil || !strings.Contains(err.Error(), "línea de crédito") {
		t.Errorf("credit without a credit line: %v", err)
	}
	r, err := s.Vender(ctx, emp, 0, turno, credito)
	must(err)
	d, err := s.fac.Documento(ctx, emp, r.CpeID)
	must(err)
	if d.Datos.MedioPago != "CREDITO" || len(d.Datos.Cuotas) != 1 || d.Datos.Cuotas[0].Fecha != hoy().AddDate(0, 0, 15).Format("2006-01-02") {
		t.Errorf("credit voucher %+v %+v", d.Datos.MedioPago, d.Datos.Cuotas)
	}

	// a sales order paid in cash, and one left on account
	r1, err := s.Vender(ctx, emp, 0, turno, Venta{Documento: DocNota, ClienteDoc: "12345678", ClienteNombre: "ANA PEREZ",
		Items: []ItemVenta{{Producto: "SACO", Cantidad: "3"}}, Pagos: []Pago{{Medio: "efectivo", Importe: 5000}}})
	must(err)
	if r1.OrdenID == 0 || r1.CpeID != 0 || r1.Vuelto != 1460 || !strings.Contains(r1.Aviso, "OV-") {
		t.Fatalf("sales order %+v", r1)
	}
	if _, err := s.Vender(ctx, emp, 0, turno, Venta{Documento: DocNota, Items: []ItemVenta{{Producto: "SACO"}},
		Pagos: []Pago{{Medio: MedioCredito, Importe: 1180}}, PuedeCredito: true}); err == nil {
		t.Error("an order on account for no customer")
	}
	_, err = s.Vender(ctx, emp, 0, turno, Venta{Documento: DocNota, ClienteDoc: "20100070970", ClienteNombre: "BODEGA SAC",
		Items: []ItemVenta{{Producto: "SACO"}}, Pagos: []Pago{{Medio: MedioCredito, Importe: 1180}}, PuedeCredito: true})
	must(err)
	if q := stock(); q != 14 {
		t.Errorf("stock after the sales %v, want 14", q)
	}
	res, err := s.Turno(ctx, emp, turno)
	must(err)
	if res.PorMedio[MedioCredito] != 3540 || res.EfectivoEsperado() != 3540 {
		t.Errorf("credit %v cash %v", res.PorMedio[MedioCredito].Display(), res.EfectivoEsperado().Display())
	}

	// closing without exchanging: the paid order is an advance
	cierre, err := s.CerrarTurno(ctx, emp, 0, turno, Cierre{Contado: 3540})
	must(err)
	res, _ = s.Turno(ctx, emp, turno)
	if res.PorContabilizar != 0 || res.PorAplicar != 1 {
		t.Fatalf("after closing (%s): to post %d, to apply %d", cierre, res.PorContabilizar, res.PorAplicar)
	}
	// exchanged later from invoicing: the advance is applied
	cid, err := s.fac.Canjear(ctx, emp, 0, []int64{r1.OrdenID}, hoy().Format("2006-01-02"))
	must(err)
	_, err = s.fac.Emitir(ctx, emp, 0, cid)
	must(err)
	if q := stock(); q != 14 {
		t.Errorf("the exchanged voucher moved the stock again: %v", q)
	}
	_, _, err = s.Contabilizar(ctx, emp, 0, turno)
	must(err)
	if res, _ = s.Turno(ctx, emp, turno); res.PorAplicar != 0 {
		t.Errorf("advance not applied")
	}
	docs, _ := cr.CuentasPorCobrar(ctx, emp, crm.FiltroCxC{Hasta: hoy()})
	for _, x := range docs {
		if x.Cliente == "ANA PEREZ" || x.Anexo == "12345678" {
			t.Errorf("the exchanged voucher is still owed: %+v", x)
		}
	}

	// another shift: the paid order is exchanged at the close and its
	// payment goes straight to the voucher
	turno2, err := s.AbrirTurno(ctx, emp, 0, caja, 0)
	must(err)
	r2, err := s.Vender(ctx, emp, 0, turno2, Venta{Documento: DocNota, Items: []ItemVenta{{Producto: "SACO"}}})
	must(err)
	aviso, err := s.CerrarTurno(ctx, emp, 0, turno2, Cierre{Contado: 1180, CanjearNotas: true})
	must(err)
	if !strings.Contains(aviso, "1 nota de venta") {
		t.Errorf("close with exchange: %q", aviso)
	}
	if res, _ = s.Turno(ctx, emp, turno2); res.PorContabilizar != 0 || res.PorAplicar != 0 {
		t.Errorf("second shift: to post %d, to apply %d", res.PorContabilizar, res.PorAplicar)
	}
	var anticipo *int64
	s.pool.QueryRow(ctx, `SELECT anticipo_id FROM pos_pagos WHERE venta_id=$1`, r2.VentaID).Scan(&anticipo)
	if anticipo != nil {
		t.Error("an order exchanged at the close went through advances")
	}
	if q := stock(); q != 13 {
		t.Errorf("stock at the end %v, want 13", q)
	}
}

package pos

import (
	"strings"
	"testing"

	"contabb/internal/facturacion"
	"contabb/internal/localization/pe/cpe"
	"contabb/internal/money"
)

// TestSalon serves a table in two rounds for two areas, voids a line sent
// to the kitchen, moves and joins tables, splits the bill by items and in
// equal parts, and serves a delivery with its fee.
func TestSalon(t *testing.T) {
	s, _, ctx, emp := setup(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.GuardarArea(ctx, emp, Area{Codigo: "COCINA", Descripcion: "Cocina", Comanda: true, Activo: true}))
	must(s.GuardarArea(ctx, emp, Area{Codigo: "BAR", Descripcion: "Barra", Comanda: true, Activo: true}))
	must(s.GuardarArea(ctx, emp, Area{Codigo: "CAJA", Descripcion: "Mostrador", Activo: true}))
	for _, p := range []facturacion.Producto{
		{Codigo: "LOMO", Descripcion: "LOMO SALTADO", ValorUnitario: "25", Area: "COCINA"},
		{Codigo: "CHICHA", Descripcion: "CHICHA MORADA", ValorUnitario: "5", Area: "BAR"},
		{Codigo: "GALLETA", Descripcion: "GALLETA", ValorUnitario: "1", Area: "CAJA"},
		{Codigo: "DELIV", Descripcion: "RECARGO DELIVERY", ValorUnitario: "4", Tipo: "S", Unidad: "ZZ"},
	} {
		p.TipoIGV, p.Activo, p.Moneda = 1, true, "PEN"
		must(s.fac.GuardarProducto(ctx, emp, p))
	}
	must(s.GuardarConfig(ctx, emp, Config{ProductoRecargo: "deliv"}))
	for _, m := range []string{"1", "2", "3"} {
		must(s.GuardarMesa(ctx, emp, Mesa{Codigo: m, Zona: "Salón", Capacidad: 4, Activo: true}))
	}
	mesas, err := s.Mesas(ctx, emp, true)
	must(err)
	caja, err := s.GuardarCaja(ctx, emp, Caja{Codigo: "C1", Nombre: "Caja", SerieBoleta: "B001", SerieFactura: "F001", CtaEfectivo: "101101",
		Modalidades: []string{ModalidadSalon, ModalidadDelivery, "otra"}, Activo: true})
	must(err)
	c, _ := s.Caja(ctx, emp, caja)
	if !c.Ofrece(ModalidadSalon) || c.Ofrece(ModalidadDirecta) || len(c.Modalidades) != 2 {
		t.Errorf("modes %v", c.Modalidades)
	}
	turno, err := s.AbrirTurno(ctx, emp, 0, caja, 0)
	must(err)

	if _, err := s.NuevoPedido(ctx, emp, 0, turno, Pedido{Modalidad: ModalidadLlevar, Referencia: "ANA"}); err == nil {
		t.Error("a mode the till does not offer")
	}
	p1, err := s.NuevoPedido(ctx, emp, 0, turno, Pedido{Modalidad: ModalidadSalon, MesaID: mesas[0].ID, Personas: 3})
	must(err)
	if _, err := s.NuevoPedido(ctx, emp, 0, turno, Pedido{Modalidad: ModalidadSalon, MesaID: mesas[0].ID}); err == nil {
		t.Error("two orders on a table")
	}
	// first round: two dishes and a drink; the cookie needs no ticket
	must(s.AgregarLineas(ctx, emp, p1, []LineaNueva{{Producto: "lomo", Cantidad: "2", Nota: "uno sin cebolla"}, {Producto: "CHICHA"},
		{Producto: "GALLETA"}}))
	ronda, err := s.Enviar(ctx, emp, p1)
	must(err)
	if ronda != 1 {
		t.Errorf("round %d", ronda)
	}
	if _, err := s.Enviar(ctx, emp, p1); err == nil {
		t.Error("sent a round with nothing new")
	}
	coc, err := s.Comandas(ctx, emp, "COCINA", 0, 0)
	must(err)
	if len(coc) != 1 || len(coc[0].Lineas) != 1 || coc[0].Lineas[0].Nota != "uno sin cebolla" || coc[0].Pedido.Mesa != "Mesa 1" {
		t.Fatalf("kitchen tickets %+v", coc)
	}
	todas, _ := s.Comandas(ctx, emp, "", 0, 0)
	if len(todas) != 2 {
		t.Errorf("tickets of the round: %d, want 2 (kitchen and bar)", len(todas))
	}
	must(s.MarcarLista(ctx, emp, coc[0].ID))
	if coc, _ = s.Comandas(ctx, emp, "COCINA", 0, 0); len(coc) != 0 {
		t.Error("a ticket marked ready is still pending")
	}
	// second round
	must(s.AgregarLineas(ctx, emp, p1, []LineaNueva{{Producto: "CHICHA", Cantidad: "2"}}))
	if ronda, _ = s.Enviar(ctx, emp, p1); ronda != 2 {
		t.Errorf("second round %d", ronda)
	}
	// voiding a line sent to the kitchen needs the permission and a reason
	if err := s.AnularLinea(ctx, emp, 0, p1, 4, "", true); err == nil {
		t.Error("voided without a reason")
	}
	if err := s.AnularLinea(ctx, emp, 0, p1, 4, "se equivocó", false); err == nil {
		t.Error("voided without the permission")
	}
	must(s.AnularLinea(ctx, emp, 0, p1, 4, "se equivocó", true))

	// table 1 moves to table 2; table 3 joins it
	must(s.MoverPedido(ctx, emp, p1, mesas[1].ID))
	p3, err := s.NuevoPedido(ctx, emp, 0, turno, Pedido{Modalidad: ModalidadSalon, MesaID: mesas[2].ID})
	must(err)
	must(s.AgregarLineas(ctx, emp, p3, []LineaNueva{{Producto: "CHICHA"}}))
	if err := s.MoverPedido(ctx, emp, p3, mesas[1].ID); err == nil {
		t.Error("moved to a busy table")
	}
	must(s.UnirPedidos(ctx, emp, p3, p1))
	mesas, _ = s.Mesas(ctx, emp, true)
	if mesas[0].Ocupada() || !mesas[1].Ocupada() || mesas[2].Ocupada() {
		t.Errorf("tables %+v", mesas)
	}
	// pre-bill: 2 lomo + 2 chicha + galleta = (50 + 10 + 1) × 1.18
	_, pre, err := s.Precuenta(ctx, emp, p1)
	must(err)
	if pre.Totales.Total != "71.98" {
		t.Errorf("pre-bill total %s", pre.Totales.Total)
	}

	// split by items: one lomo and one chicha first
	p, _ := s.Pedido(ctx, emp, p1)
	v := p.VentaDePedido()
	var parte Venta
	parte = v
	parte.Items = nil
	for _, it := range v.Items {
		switch it.Producto {
		case "LOMO":
			it.Cantidad = "1"
			parte.Items = append(parte.Items, it)
		case "CHICHA":
			if len(parte.Items) == 1 {
				parte.Items = append(parte.Items, it)
			}
		}
	}
	parte.Tipo = cpe.Boleta
	r, err := s.Vender(ctx, emp, 0, turno, parte)
	must(err)
	if r.Total != 3540 {
		t.Errorf("first part %v", r.Total.Display())
	}
	if _, err := s.Vender(ctx, emp, 0, turno, parte); err == nil {
		t.Error("charged the same chicha twice")
	}
	// the rest in two equal parts that add up exactly
	p, _ = s.Pedido(ctx, emp, p1)
	var resto money.Amount
	for partes := 2; partes >= 1; partes-- {
		v := p.VentaParte(partes)
		v.Tipo = cpe.Boleta
		r, err := s.Vender(ctx, emp, 0, turno, v)
		must(err)
		resto += r.Total
		p, _ = s.Pedido(ctx, emp, p1)
	}
	if p.Estado != "cobrado" {
		t.Errorf("order after the last part: %s", p.Estado)
	}
	if d := resto - (7198 - 3540); d < -2 || d > 2 {
		t.Errorf("the parts add %v, want about %v", resto.Display(), money.Amount(7198-3540).Display())
	}

	// a delivery takes its fee and the customer's data
	if _, err := s.NuevoPedido(ctx, emp, 0, turno, Pedido{Modalidad: ModalidadDelivery, Referencia: "LUIS"}); err == nil ||
		!strings.Contains(err.Error(), "teléfono") {
		t.Errorf("a delivery without phone: %v", err)
	}
	pd, err := s.NuevoPedido(ctx, emp, 0, turno, Pedido{Modalidad: ModalidadDelivery, Referencia: "LUIS", Telefono: "999888777",
		Direccion: "JR. UNIÓN 123"})
	must(err)
	d, _ := s.Pedido(ctx, emp, pd)
	if len(d.Lineas) != 1 || d.Lineas[0].Producto != "DELIV" || d.Lineas[0].Enviado == nil {
		t.Errorf("delivery %+v", d)
	}
	if _, err := s.PonerEnEspera(ctx, emp, 0, turno, Venta{PedidoID: pd, Items: []ItemVenta{{Producto: "LOMO"}}}); err == nil {
		t.Error("an order with lines sent replaced from the hold screen")
	}
}

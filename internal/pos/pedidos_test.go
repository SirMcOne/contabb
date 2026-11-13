package pos

import (
	"strings"
	"testing"

	"contabb/internal/facturacion"
	"contabb/internal/localization/pe/cpe"
)

// TestPedidos puts a sale on hold, brings it back, charges it with another
// price list and checks that open orders stop the shift from closing.
func TestPedidos(t *testing.T) {
	s, _, ctx, emp := setup(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.fac.GuardarListaPrecios(ctx, emp, facturacion.ListaPrecios{Codigo: "MAY", Descripcion: "MAYORISTAS", Moneda: "PEN", Activo: true}))
	must(s.fac.GuardarPrecios(ctx, emp, "MAY", map[string]string{"CAFE": "5"}))
	caja, err := s.GuardarCaja(ctx, emp, Caja{Codigo: "C1", Nombre: "Caja 1", SerieBoleta: "B001", CtaEfectivo: "101101", Vista: VistaCuadricula,
		AnchoTicket: 58, Activo: true})
	must(err)
	c, _ := s.Caja(ctx, emp, caja)
	if c.Vista != VistaCuadricula || c.AnchoTicket != 58 {
		t.Errorf("till %+v", c)
	}
	turno, err := s.AbrirTurno(ctx, emp, 0, caja, 0)
	must(err)

	if _, err := s.PonerEnEspera(ctx, emp, 0, turno, Venta{Items: []ItemVenta{{Producto: "TE"}}}); err == nil {
		t.Error("an order on hold with a product that does not exist")
	}
	id, err := s.PonerEnEspera(ctx, emp, 0, turno, Venta{Referencia: "Señora del polo rojo", Items: []ItemVenta{{}, {Producto: "cafe", Cantidad: "3"}}})
	must(err)
	abiertos, err := s.PedidosAbiertos(ctx, emp, caja)
	must(err)
	if len(abiertos) != 1 || abiertos[0].Codigo() != "P-000001" || abiertos[0].Referencia != "Señora del polo rojo" ||
		len(abiertos[0].Lineas) != 1 || abiertos[0].Lineas[0].Cantidad != "3" || abiertos[0].Lineas[0].Descripcion != "CAFE AMERICANO" {
		t.Fatalf("orders on hold %+v", abiertos)
	}
	// changed and kept on hold again: its lines are replaced
	v := abiertos[0].VentaDePedido()
	v.Items[0].Cantidad = "2"
	if again, err := s.PonerEnEspera(ctx, emp, 0, turno, v); err != nil || again != id {
		t.Fatalf("kept again: %d %v", again, err)
	}
	if _, err := s.CerrarTurno(ctx, emp, 0, turno, Cierre{Contado: 0}); err == nil || !strings.Contains(err.Error(), "en espera") {
		t.Errorf("closed with an order on hold: %v", err)
	}

	// charged with the wholesale list: 2 × 5.90
	p, err := s.Pedido(ctx, emp, id)
	must(err)
	v = p.VentaDePedido()
	v.Lista = "may"
	r, err := s.Vender(ctx, emp, 0, turno, v)
	must(err)
	if r.Total != 1180 {
		t.Errorf("total with the wholesale list %v", r.Total.Display())
	}
	if p, _ = s.Pedido(ctx, emp, id); p.Estado != "cobrado" || p.Lineas[0].Pendiente() {
		t.Errorf("charged order %+v", p)
	}
	if _, err := s.Vender(ctx, emp, 0, turno, v); err == nil {
		t.Error("an order charged twice")
	}
	if _, err := s.Vender(ctx, emp, 0, turno, Venta{Tipo: cpe.Boleta, Lista: "NOEXISTE", Items: []ItemVenta{{Producto: "CAFE"}}}); err == nil {
		t.Error("a price list that does not exist")
	}
	cpeID, ordenID, ancho, err := s.Ticket(ctx, emp, r.VentaID)
	if err != nil || cpeID != r.CpeID || ordenID != 0 || ancho != 58 {
		t.Errorf("ticket %d %d %v", cpeID, ancho, err)
	}

	// another order: voided, or left for the next shift
	id2, err := s.PonerEnEspera(ctx, emp, 0, turno, Venta{Items: []ItemVenta{{Producto: "CAFE"}}})
	must(err)
	must(s.AnularPedido(ctx, emp, id2))
	if err := s.AnularPedido(ctx, emp, id2); err == nil {
		t.Error("voided twice")
	}
	_, err = s.PonerEnEspera(ctx, emp, 0, turno, Venta{Items: []ItemVenta{{Producto: "CAFE"}}})
	must(err)
	if _, err := s.CerrarTurno(ctx, emp, 0, turno, Cierre{Contado: 1180, DejarPedidos: true}); err != nil {
		t.Fatal(err)
	}
	turno2, err := s.AbrirTurno(ctx, emp, 0, caja, 0)
	must(err)
	if abiertos, _ = s.PedidosAbiertos(ctx, emp, caja); len(abiertos) != 1 {
		t.Fatalf("the order left for the next shift: %+v", abiertos)
	}
	if _, err := s.Vender(ctx, emp, 0, turno2, abiertos[0].VentaDePedido()); err != nil {
		t.Errorf("charged in the next shift: %v", err)
	}
}

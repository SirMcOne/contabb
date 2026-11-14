package pos

import (
	"testing"

	"contabb/internal/facturacion"
	"contabb/internal/localization/pe/cpe"
)

// TestTasaEspecial checks that a sale takes the company's IGV rate of the
// day: the catalogue keeps the value before IGV and the price follows it.
func TestTasaEspecial(t *testing.T) {
	s, _, ctx, emp := setup(t)
	if err := s.fac.GuardarTramoIGV(ctx, emp, facturacion.TramoIGV{Desde: hoy().AddDate(0, 0, -1), Porcentaje: "10.50"}); err != nil {
		t.Fatal(err)
	}
	comp, err := s.Preparar(ctx, emp, Caja{SerieBoleta: "B001"}, Venta{Tipo: cpe.Boleta, Items: []ItemVenta{{Producto: "CAFE", Cantidad: "2"}}})
	if err != nil {
		t.Fatal(err)
	}
	if comp.PorcentajeIGV != "10.50" || comp.Totales.Gravada != "20.00" || comp.Totales.IGV != "2.10" || comp.Totales.Total != "22.10" {
		t.Errorf("sale at the special rate %s %+v", comp.PorcentajeIGV, comp.Totales)
	}
}

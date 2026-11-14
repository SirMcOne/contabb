package web

import (
	"strings"
	"testing"
	"time"

	"contabb/internal/facturacion"
)

// TestTasasIGVRender checks the IGV rate periods on the billing setup and
// the recomputation page.
func TestTasasIGVRender(t *testing.T) {
	s, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	desde := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	hasta := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)
	tramos := []facturacion.TramoIGV{{ID: 7, Desde: desde, Hasta: &hasta, Porcentaje: "10.50", BaseLegal: "Ley 32219", Emitidos: 3},
		{ID: 8, Desde: hasta.AddDate(1, 0, 1), Porcentaje: "12.00"}}
	casos := map[string]struct {
		pagina string
		data   map[string]any
		want   []string
	}{
		"config": {"facturacion_config", map[string]any{"C": facturacion.Config{}, "Tipos": facturacion.TiposSerie, "Tramos": tramos,
			"Tramo": tramos[0], "TasaHoy": "10.50"}, []string{"Tasa de hoy: <strong>10.50 %", "01/01/2026", "31/12/2026", "Ley 32219", "vigente",
			`action="/facturacion/tasas/8/eliminar"`, `name="porcentaje" value="10.50"`, `name="hasta" value="2026-12-31"`, "Guardar cambios",
			"/facturacion/tasas/recalcular"}},
		"recalcular": {"fac_recalcular", map[string]any{"Anterior": "18", "Nueva": "10.50", "Consultado": true, "Cambios": []facturacion.CambioValor{
			{Producto: "MENU", Descripcion: "MENU DEL DIA", Antes: "100", Despues: "106.7873303167", PrecioAntes: "118.00", Precio: "118.00"},
			{Lista: "VIP", Producto: "MENU", Antes: "50", Despues: "53.39", PrecioAntes: "59.00", Precio: "59.00"}}},
			[]string{"Recalcular 2 valores", "Catálogo", "VIP", "106.7873303167", "118.00", `name="nueva" value="10.50"`}},
	}
	for nombre, c := range casos {
		var buf strings.Builder
		if err := s.pages[c.pagina].Execute(&buf, page{S: &session{EsAdmin: true}, Data: c.data}); err != nil {
			t.Fatalf("%s: %v", nombre, err)
		}
		for _, w := range c.want {
			if !strings.Contains(buf.String(), w) {
				t.Errorf("%s: missing %q", nombre, w)
			}
		}
		if nombre == "config" && strings.Contains(buf.String(), `action="/facturacion/tasas/7/eliminar"`) {
			t.Error("a period with issued vouchers offers to delete it")
		}
	}
}

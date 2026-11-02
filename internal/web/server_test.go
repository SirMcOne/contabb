package web

import (
	"html/template"
	"strings"
	"testing"

	"contabb/internal/facturacion"
	"contabb/internal/localization/pe/cpe"
)

// New registers every route and parses every template; conflicting
// patterns or template errors fail here instead of at startup.
func TestNewServer(t *testing.T) {
	if _, err := New(nil); err != nil {
		t.Fatal(err)
	}
}

func TestImpresionRender(t *testing.T) {
	s, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	v := cpe.Comprobante{Tipo: cpe.Factura, Serie: "F001", Numero: 7, FechaEmision: "2026-10-29", Moneda: "PEN", ClienteTipoDoc: "6",
		ClienteDoc: "20123456786", ClienteNombre: "CLIENTE", Items: []cpe.Item{{Descripcion: "X", Cantidad: "1", ValorUnitario: "100", TipoIGV: 1}},
		Cuotas: []cpe.Cuota{{Fecha: "2026-11-29", Importe: "118"}}}
	cpe.Calcular(&v)
	var b strings.Builder
	err = s.pages["cpe_impresion"].Execute(&b, page{S: &session{}, Data: map[string]any{
		"D": &facturacion.Documento{ID: 1, Datos: v, Hash: "abc="}, "C": facturacion.Config{}, "Tipos": cpe.NombreTipo,
		"QR": template.URL("data:image/png;base64,AAAA"), "Letras": "CIENTO DIECIOCHO CON 00/100 SOLES"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"F001-7", "CIENTO DIECIOCHO", "abc=", "Crédito", "118.00"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("missing %q", want)
		}
	}
}

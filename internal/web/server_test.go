package web

import (
	"html/template"
	"strings"
	"testing"

	"contabb/internal/facturacion"
	"contabb/internal/localization/pe/cpe"
	"contabb/internal/localization/pe/gre"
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
	data := map[string]any{
		"D": &facturacion.Documento{ID: 1, Datos: v, Hash: "abc="}, "C": facturacion.Config{}, "Tipos": cpe.NombreTipo,
		"QR": template.URL("data:image/png;base64,AAAA"), "Letras": "CIENTO DIECIOCHO CON 00/100 SOLES"}
	if err := s.pages["cpe_impresion"].Execute(&b, page{S: &session{}, Data: data}); err != nil {
		t.Fatal(err)
	}
	// the same representation as a standalone page, attached to the mail
	var c strings.Builder
	if err := s.pages["cpe_impresion"].ExecuteTemplate(&c, "correo_impresion", page{Data: data}); err != nil {
		t.Fatal(err)
	}
	for _, html := range []string{b.String(), c.String()} {
		for _, want := range []string{"F001-7", "CIENTO DIECIOCHO", "abc=", "Crédito", "118.00"} {
			if !strings.Contains(html, want) {
				t.Errorf("missing %q", want)
			}
		}
	}
	if !strings.HasPrefix(c.String(), "<!doctype html>") || strings.Contains(c.String(), "/static/") {
		t.Error("the mailed page must stand alone")
	}
}

func TestGuiaRender(t *testing.T) {
	s, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	g := gre.Guia{Serie: "T001", Numero: 4, FechaEmision: "2026-11-03", FechaTraslado: "2026-11-03", DestinatarioTipoDoc: "6",
		DestinatarioDoc: "20101710913", DestinatarioNombre: "CLIENTE", Motivo: "04", Modalidad: gre.Privado, Peso: "5", UnidadPeso: "KGM",
		Placa: "ABC123", Conductor: gre.Conductor{Doc: "12345678", Nombres: "JUAN", Apellidos: "PEREZ", Licencia: "Q1"},
		Partida: gre.Punto{Ubigeo: "150101", Direccion: "AV. 1"}, Llegada: gre.Punto{Ubigeo: "040101", Direccion: "CALLE 2"},
		Documentos: []gre.Documento{{Tipo: "01", Numero: "F001-9"}}, Items: []gre.Item{{Descripcion: "CAJAS", Unidad: "NIU", Cantidad: "2"}}}
	d := &facturacion.DocGuia{ID: 1, Estado: "aceptado", Datos: g, Hash: "abc=", TieneXML: true}
	paginas := map[string]map[string]any{
		"guias":          {"Lista": []facturacion.FilaGuia{{ID: 1, Serie: "T001", Motivo: "04", Estado: "aceptado"}}, "Motivos": gre.Motivos},
		"guia_ver":       {"D": d, "Motivos": gre.Motivos, "Relacionados": gre.Relacionados},
		"guia_impresion": {"D": d, "C": facturacion.Config{}, "QR": template.URL("data:image/png;base64,AAAA"), "Motivos": gre.Motivos, "Relacionados": gre.Relacionados},
		"guia_form":      {"G": g, "Series": []facturacion.Serie{{Serie: "T001"}}, "Motivos": gre.Motivos, "Relacionados": gre.Relacionados},
	}
	for nombre, data := range paginas {
		var b strings.Builder
		if err := s.pages[nombre].Execute(&b, page{S: &session{}, Data: data}); err != nil {
			t.Fatalf("%s: %v", nombre, err)
		}
		for _, want := range []string{"T001", "Traslado entre establecimientos de la misma empresa"} {
			if nombre != "guia_form" && !strings.Contains(b.String(), want) {
				t.Errorf("%s: missing %q", nombre, want)
			}
		}
		if nombre == "guia_form" && !strings.Contains(b.String(), `value="F001-9"`) {
			t.Error("guia_form: related document missing")
		}
	}
}

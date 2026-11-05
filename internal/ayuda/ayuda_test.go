package ayuda

import (
	"context"
	"strings"
	"testing"
)

func TestManuales(t *testing.T) {
	b, err := Cargar()
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Manuales) < 10 {
		t.Fatalf("%d manuals", len(b.Manuales))
	}
	for i, m := range b.Manuales {
		if m.Titulo == "" || m.Resumen == "" || len(m.Secciones) == 0 || m.HTML == "" {
			t.Errorf("%s: title %q, summary %q, %d sections", m.Slug, m.Titulo, m.Resumen, len(m.Secciones))
		}
		if i > 0 && m.Orden <= b.Manuales[i-1].Orden {
			t.Errorf("%s: out of order", m.Slug)
		}
		ids := map[string]bool{}
		for _, s := range m.Secciones {
			if s.ID == "" || ids[s.ID] {
				t.Errorf("%s: section %q has an empty or repeated anchor %q", m.Slug, s.Titulo, s.ID)
			}
			ids[s.ID] = true
			// every anchor exists in the rendered manual
			if !strings.Contains(string(m.HTML), `id="`+s.ID+`"`) {
				t.Errorf("%s: anchor %q not in the HTML", m.Slug, s.ID)
			}
			if !strings.HasPrefix(s.Texto, "#") {
				t.Errorf("%s: section %q does not start at its heading", m.Slug, s.Titulo)
			}
		}
		if strings.Contains(string(m.HTML), "<script") {
			t.Errorf("%s: raw HTML rendered", m.Slug)
		}
	}
	if _, ok := b.Manual("facturacion-electronica"); !ok {
		t.Error("manual by slug")
	}
}

func TestBuscar(t *testing.T) {
	b, err := Cargar()
	if err != nil {
		t.Fatal(err)
	}
	casos := []struct{ pregunta, manual, seccion string }{
		{"¿Cómo anulo una factura?", "facturacion-electronica", "Anular un comprobante"},
		{"SUNAT aún prepara la propuesta del SIRE, qué hago con el ticket", "registros-ple-sire", "Ticket de la propuesta"},
		{"canjear órdenes de venta por una factura", "ventas-plantillas-ordenes-lotes", "Canjear órdenes por un comprobante"},
		{"enviar comprobantes firmados por lotes", "ventas-plantillas-ordenes-lotes", "Pendientes de envío"},
		{"protesto de letras", "letras-de-cambio", "Movimientos de una letra por cobrar"},
		{"cerrar el mes", "comprobantes-contables", "Periodos"},
		{"depreciación tributaria de intangibles", "activos-fijos", "Registrar un activo"},
	}
	for _, c := range casos {
		res := b.Buscar(c.pregunta, 3)
		if len(res) == 0 {
			t.Errorf("%q: nothing found", c.pregunta)
			continue
		}
		ok := false
		for _, r := range res {
			if r.Manual.Slug == c.manual && r.Titulo == c.seccion {
				ok = true
			}
		}
		if !ok {
			var got []string
			for _, r := range res {
				got = append(got, r.Ruta())
			}
			t.Errorf("%q: want %s › %s in the top 3, got %q", c.pregunta, c.manual, c.seccion, got)
		}
	}
	if res := b.Buscar("de la el", 5); len(res) != 0 {
		t.Errorf("stop words matched %d sections", len(res))
	}
}

type modeloFalso struct{ sistema, prompt string }

func (m *modeloFalso) Generar(ctx context.Context, sistema, prompt string, json bool) (string, error) {
	m.sistema, m.prompt = sistema, prompt
	return "  Vaya a Facturación [1].  ", nil
}

func TestPreguntar(t *testing.T) {
	b, err := Cargar()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	// without a model: the sections only
	r, err := b.Preguntar(ctx, nil, "¿cómo anulo una factura?")
	if err != nil || r.Texto != "" || len(r.Fuentes) == 0 {
		t.Fatalf("without a model: %+v %v", r, err)
	}
	m := &modeloFalso{}
	r, err = b.Preguntar(ctx, m, "¿cómo anulo una factura?")
	if err != nil {
		t.Fatal(err)
	}
	if r.Texto != "Vaya a Facturación [1]." || len(r.Fuentes) != Fragmentos {
		t.Fatalf("answer %+v", r)
	}
	if !strings.Contains(m.sistema, "SOLO con la información de los fragmentos") || !strings.Contains(m.prompt, "[1] "+r.Fuentes[0].Ruta()) ||
		!strings.HasSuffix(m.prompt, "Pregunta del usuario: ¿cómo anulo una factura?") {
		t.Errorf("prompt %q", m.prompt)
	}
	// nothing to ground an answer on: the model is not asked
	m.prompt = ""
	if r, _ := b.Preguntar(ctx, m, "zzzz qqqq"); r.Texto != "" || m.prompt != "" {
		t.Error("model asked without sections")
	}
}

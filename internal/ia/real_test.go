package ia

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"testing"
	"time"

	"contabb/internal/ayuda"
	"contabb/internal/db"
)

type tokenFijo string

func (t tokenFijo) Token(ctx context.Context) (string, error) { return string(t), nil }

// TestGeminiReal asks the real model (Agent Platform) to write queries.
// Runs only with CONTABB_IA_PRUEBA_TOKEN and CONTABB_IA_PROYECTO.
func TestGeminiReal(t *testing.T) {
	tok, proyecto := os.Getenv("CONTABB_IA_PRUEBA_TOKEN"), os.Getenv("CONTABB_IA_PROYECTO")
	if tok == "" || proyecto == "" {
		t.Skip("sin token de prueba")
	}
	g := &gemini{cfg: Config{Proyecto: proyecto, Region: "global", Modelo: "gemini-3-flash-preview"},
		http: &http.Client{Timeout: 90 * time.Second}, token: tokenFijo(tok)}
	for _, p := range []string{"¿Cuáles fueron mis 10 mayores gastos de este año por cuenta?",
		"ventas por mes de este año según el registro de ventas", "¿qué clientes me deben más?"} {
		raw, err := g.Generar(context.Background(), instrucciones+"\n\n"+esquema, p, true)
		if err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		var r struct{ SQL, Explicacion string }
		if err := json.Unmarshal([]byte(limpiarJSON(raw)), &r); err != nil {
			t.Fatalf("%s: JSON %v: %s", p, err, raw)
		}
		t.Logf("%s\n  SQL: %s\n  %s\n  validar: %v", p, r.SQL, r.Explicacion, Validar(r.SQL))
		if Validar(r.SQL) != nil {
			t.Errorf("%s: invalid SQL", p)
		}
	}
}

// TestPreguntarReal runs the whole flow on the local database (read-only).
func TestPreguntarReal(t *testing.T) {
	tok, proyecto, url := os.Getenv("CONTABB_IA_PRUEBA_TOKEN"), os.Getenv("CONTABB_IA_PROYECTO"), os.Getenv("CONTABB_IA_PRUEBA_DB")
	if tok == "" || proyecto == "" || url == "" {
		t.Skip("sin token o base de prueba")
	}
	pool, err := db.Open(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	g := &gemini{cfg: Config{Proyecto: proyecto, Region: "global", Modelo: "gemini-3-flash-preview"},
		http: &http.Client{Timeout: 90 * time.Second}, token: tokenFijo(tok)}
	s := New(pool, g)
	ctx := db.ConLicencia(context.Background(), 1)
	r, err := s.Preguntar(ctx, Contexto{EmpresaID: 3, Empresas: []int{3}, Anio: 2025, Mes: 12, Enterprise: true},
		"¿Cuáles fueron las ventas de cada mes de este año según el registro de ventas?")
	if err != nil {
		t.Fatalf("%v (SQL: %v)", err, r)
	}
	t.Logf("SQL: %s\ncolumnas: %v\nfilas: %d, primera: %v\nresumen: %s", r.SQL, r.Columnas, len(r.Filas), r.Filas[0], r.Resumen)
	if len(r.Filas) != 12 || r.Resumen == "" {
		t.Errorf("want 12 months and a summary")
	}
}

// TestAyudaReal asks the real model a question about the manuals (the
// help assistant).
func TestAyudaReal(t *testing.T) {
	tok, proyecto := os.Getenv("CONTABB_IA_PRUEBA_TOKEN"), os.Getenv("CONTABB_IA_PROYECTO")
	if tok == "" || proyecto == "" {
		t.Skip("sin token de prueba")
	}
	b, err := ayuda.Cargar()
	if err != nil {
		t.Fatal(err)
	}
	g := &gemini{cfg: Config{Proyecto: proyecto, Region: "global", Modelo: "gemini-3-flash-preview"},
		http: &http.Client{Timeout: 90 * time.Second}, token: tokenFijo(tok)}
	for _, p := range []string{"¿Cómo envío por lotes los comprobantes firmados?", "¿Cuál es la capital de Francia?"} {
		r, err := b.Preguntar(context.Background(), g, p)
		if err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		t.Logf("%s\n%s\nfuentes: %d", p, r.Texto, len(r.Fuentes))
		if r.Texto == "" && len(r.Fuentes) > 0 {
			t.Errorf("%s: no answer", p)
		}
	}
}

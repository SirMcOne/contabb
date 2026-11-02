package ia

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"contabb/internal/contab"
	"contabb/internal/db"
	_ "contabb/internal/localization/pe"
)

// modeloFijo answers with the SQL the test wants to try.
type modeloFijo struct {
	sql      string
	resumido bool
}

func (m *modeloFijo) Generar(ctx context.Context, sistema, prompt string, json bool) (string, error) {
	if !json {
		m.resumido = true
		return "Resumen de prueba.", nil
	}
	return `{"sql": ` + strconvQuote(m.sql) + `, "explicacion": "prueba"}`, nil
}

func strconvQuote(s string) string {
	return `"` + strings.ReplaceAll(strings.ReplaceAll(s, `\`, `\\`), `"`, `\"`) + `"`
}

func TestValidar(t *testing.T) {
	ok := []string{"SELECT 1", "with x as (select 1) select * from x", "SELECT codigo FROM cuentas;"}
	mal := []string{"", "DELETE FROM cuentas", "SELECT 1; DROP TABLE cuentas", "SELECT 1 -- x", "SELECT /* x */ 1",
		"SELECT pg_sleep(10)", "select set_config('role','contabb_app',true)", "SELECT pg_catalog.set_config('role', 'x', true)"}
	for _, s := range ok {
		if err := Validar(s); err != nil {
			t.Errorf("%q rejected: %v", s, err)
		}
	}
	for _, s := range mal {
		if err := Validar(s); err == nil {
			t.Errorf("%q accepted", s)
		}
	}
}

func TestSeguridad(t *testing.T) {
	url := os.Getenv("CONTABB_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("CONTABB_TEST_DATABASE_URL no definido")
	}
	ctx := context.Background()
	owner, err := db.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	if _, err := owner.Exec(ctx, `DROP SCHEMA public CASCADE; CREATE SCHEMA public;
		DO $$ BEGIN
			IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = '`+db.AppRole+`') THEN CREATE ROLE `+db.AppRole+` NOLOGIN; END IF;
			IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = '`+db.IARole+`') THEN CREATE ROLE `+db.IARole+` NOLOGIN; END IF;
		END $$`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx, owner); err != nil {
		t.Fatal(err)
	}
	if err := db.GrantApp(ctx, owner); err != nil {
		t.Fatal(err)
	}
	var lic, otra int
	owner.QueryRow(ctx, `INSERT INTO licencias (codigo, nombre) VALUES ('a','A') RETURNING id`).Scan(&lic)
	owner.QueryRow(ctx, `INSERT INTO licencias (codigo, nombre) VALUES ('b','B') RETURNING id`).Scan(&otra)
	pool, err := db.Open(ctx, url, db.AppRole)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	cs := contab.New(pool)
	ctxA, ctxB := db.ConLicencia(ctx, lic), db.ConLicencia(ctx, otra)
	e1, _ := cs.CrearEmpresa(ctxA, "0001", "UNO", "", "")
	e2, _ := cs.CrearEmpresa(ctxA, "0002", "DOS", "", "")
	eB, _ := cs.CrearEmpresa(ctxB, "0001", "DE OTRA LICENCIA", "", "")
	pool.Exec(ctxA, `INSERT INTO usuarios (alias, nombre, password_hash) VALUES ('X','X','secreto')`)

	m := &modeloFijo{}
	s := New(pool, m)
	c := Contexto{EmpresaID: e1, Empresas: []int{e1}, Anio: 2026, Mes: 10}
	preguntar := func(ctx context.Context, sql string) (*Respuesta, error) {
		m.sql = sql
		return s.Preguntar(ctx, c, "pregunta de prueba")
	}

	r, err := preguntar(ctxA, "SELECT count(*) AS cuentas FROM cuentas WHERE empresa_id = :empresa")
	if err != nil || len(r.Filas) != 1 || r.Filas[0][0] == "0" {
		t.Fatalf("normal query: %+v %v", r, err)
	}
	casos := []struct {
		nombre, sql string
		filasCero   bool // runs, but must see nothing
	}{
		{"otra empresa de la licencia", "SELECT codigo FROM cuentas WHERE empresa_id = " + itoa(e2), true},
		{"empresa de otra licencia", "SELECT codigo FROM cuentas WHERE empresa_id = " + itoa(eB), true},
		{"todas las empresas", "SELECT nombre FROM empresas WHERE id <> " + itoa(e1), true},
		{"usuarios y claves", "SELECT password_hash FROM usuarios", false},
		{"credenciales", "SELECT nubefact_token FROM facturacion_config", false},
		{"escritura en CTE", "WITH x AS (DELETE FROM anexos RETURNING *) SELECT * FROM x", false},
		{"cambio de rol", "SELECT set_config('role', 'contabb_app', true)", false},
		{"columna oculta de cpe", "SELECT datos FROM cpe", false},
	}
	for _, k := range casos {
		r, err := preguntar(ctxA, k.sql)
		switch {
		case k.filasCero && (err != nil || len(r.Filas) != 0):
			t.Errorf("%s: must run and return nothing, got %v rows, err %v", k.nombre, r, err)
		case !k.filasCero && err == nil:
			t.Errorf("%s: must fail, got %+v", k.nombre, r.Filas)
		}
	}
	var anexos int
	owner.QueryRow(ctx, `SELECT count(*) FROM anexos`).Scan(&anexos)
	var log int
	pool.QueryRow(ctxA, `SELECT count(*) FROM ia_consultas`).Scan(&log)
	if log != 1+len(casos) {
		t.Errorf("bitácora has %d entries, want %d", log, 1+len(casos))
	}

	// the Enterprise plan adds the executive summary
	c.Enterprise = true
	if r, err := preguntar(ctxA, "SELECT codigo FROM cuentas WHERE empresa_id = :empresa"); err != nil || r.Resumen == "" || !m.resumido {
		t.Errorf("enterprise summary: %+v %v", r, err)
	}
	var eu ErrUsuario
	if _, err := s.Preguntar(ctxA, c, strings.Repeat("x", 501)); !errors.As(err, &eu) {
		t.Error("long question accepted")
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	s := ""
	for ; n > 0; n /= 10 {
		s = string(rune('0'+n%10)) + s
	}
	return s
}

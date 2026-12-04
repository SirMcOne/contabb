package plataforma

import (
	"bytes"
	"context"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// TestTablasClasificadas fails when a table is in neither list, or the
// deletion order would break a foreign key: a deleted table must go before
// those it references without cascade, and a kept table may only point to
// a deleted one with ON DELETE SET NULL.
func TestTablasClasificadas(t *testing.T) {
	s, ctx := setup(t)
	rows, err := s.pool.Query(ctx, `SELECT relname FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace AND n.nspname = 'public'
		WHERE relkind = 'r'`)
	if err != nil {
		t.Fatal(err)
	}
	tablas, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range tablas {
		if slices.Contains(TablasLimpiadas, x) == slices.Contains(TablasConservadas, x) {
			t.Errorf("%s: clasifíquela en TablasLimpiadas o en TablasConservadas (una sola)", x)
		}
	}
	for _, x := range append(slices.Clone(TablasLimpiadas), TablasConservadas...) {
		if !slices.Contains(tablas, x) {
			t.Errorf("%s no existe", x)
		}
	}
	rows, err = s.pool.Query(ctx, `SELECT cl.relname, ct.relname, k.confdeltype FROM pg_constraint k
		JOIN pg_class cl ON cl.oid = k.conrelid JOIN pg_class ct ON ct.oid = k.confrelid
		WHERE k.contype = 'f' AND cl.relname <> ct.relname`)
	if err != nil {
		t.Fatal(err)
	}
	fks, err := pgx.CollectRows(rows, pgx.RowToStructByPos[struct{ Hija, Padre, Accion string }])
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range fks {
		padre := slices.Index(TablasLimpiadas, f.Padre)
		if padre < 0 {
			continue
		}
		hija := slices.Index(TablasLimpiadas, f.Hija)
		switch {
		case hija < 0 && f.Accion != "n":
			t.Errorf("%s se conserva pero su referencia a %s no es ON DELETE SET NULL", f.Hija, f.Padre)
		case hija > padre && (f.Accion == "a" || f.Accion == "r"):
			t.Errorf("%s debe borrarse antes que %s", f.Hija, f.Padre)
		}
	}
}

func TestLimpieza(t *testing.T) {
	s, ctx := setup(t)
	b := &buzon{}
	s.Enviar = b.enviar
	if _, err := s.pool.Exec(ctx, `UPDATE plataforma_config SET smtp_servidor = 'smtp.x.pe', smtp_remitente = 'no-responder@x.pe'`); err != nil {
		t.Fatal(err)
	}
	var usuario int
	if err := s.pool.QueryRow(ctx, `INSERT INTO plataforma_usuarios (correo, nombre, password_hash) VALUES ('d@x.pe', 'DUEÑO', 'x')
		RETURNING id`).Scan(&usuario); err != nil {
		t.Fatal(err)
	}
	// two licences with one company each and the same data
	var lic, emp [2]int
	for i, c := range []string{"uno", "dos"} {
		l, err := s.GuardarLicencia(ctx, Licencia{Codigo: c, Nombre: c, Plan: "mype", Activo: true, Moneda: "PEN", Periodicidad: "mensual",
			ContactoCorreo: c + "@x.pe"}, 0)
		if err != nil {
			t.Fatal(err)
		}
		lic[i] = l
		if err := s.pool.QueryRow(ctx, `INSERT INTO empresas (licencia_id, codigo, nombre) VALUES ($1, '0001', 'EMPRESA') RETURNING id`,
			l).Scan(&emp[i]); err != nil {
			t.Fatal(err)
		}
		for _, q := range []string{
			`INSERT INTO comprobantes (licencia_id, empresa_id, anio, mes, subdiario, numero, fecha, moneda, tipo_cambio)
				VALUES ($1, $2, 2026, 11, '05', '0001', '2026-11-20', 'MN', 1)`,
			`INSERT INTO correlativos (licencia_id, empresa_id, subdiario, anio, mes, ultimo) VALUES ($1, $2, '05', 2026, 11, 1)`,
			`INSERT INTO periodos (licencia_id, empresa_id, anio, mes, cerrado) VALUES ($1, $2, 2026, 10, true)`,
			`INSERT INTO series (licencia_id, empresa_id, serie, tipo, ultimo) VALUES ($1, $2, 'F001', '01', 7)`,
			`INSERT INTO anexos (licencia_id, empresa_id, tipo, codigo, descripcion) VALUES ($1, $2, 'C', '20100070970', 'CLIENTE')`,
			`WITH d AS (INSERT INTO etiqueta_dimensiones (licencia_id, codigo, nombre) VALUES ($1, 'D', 'D') RETURNING id),
				e AS (INSERT INTO etiquetas (licencia_id, dimension_id, codigo, nombre) SELECT $1, id, 'E', 'E' FROM d RETURNING id, dimension_id)
				INSERT INTO etiqueta_asignaciones (licencia_id, objeto, objeto_id, dimension_id, etiqueta_id)
				SELECT $1, o, 1, e.dimension_id, e.id FROM e, (VALUES ('activo'), ('unidad')) v(o) WHERE $2 > 0`,
		} {
			if _, err := s.pool.Exec(ctx, q, l, emp[i]); err != nil {
				t.Fatalf("%s: %v", q, err)
			}
		}
	}
	// without a backup it cannot be scheduled
	if _, err := s.ProgramarLimpieza(ctx, lic[0], usuario, time.Now()); err == nil || !strings.Contains(err.Error(), "respaldo") {
		t.Fatalf("sin respaldo: %v", err)
	}
	if err := s.Respaldo(ctx, usuario, io.Discard); err == nil {
		t.Fatal("respaldo sin Respaldar")
	}
	s.Respaldar = func(ctx context.Context, w io.Writer) error { _, err := w.Write([]byte("PGDMP")); return err }
	var copia bytes.Buffer
	if err := s.Respaldo(ctx, usuario, &copia); err != nil || copia.String() != "PGDMP" {
		t.Fatalf("respaldo: %q %v", copia.String(), err)
	}
	// a backup older than an hour does not count
	if _, err := s.ProgramarLimpieza(ctx, lic[0], usuario, time.Now().Add(2*time.Hour)); err == nil {
		t.Fatal("respaldo vencido aceptado")
	}
	l, err := s.ProgramarLimpieza(ctx, lic[0], usuario, time.Now())
	if err != nil || !l.Pendiente() || l.EjecutarEn.Sub(l.Creado) < EsperaLimpieza-time.Minute || l.ProgramadaPor != "DUEÑO" {
		t.Fatalf("%+v %v", l, err)
	}
	if _, err := s.ProgramarLimpieza(ctx, lic[0], usuario, time.Now()); err == nil || !strings.Contains(err.Error(), "ya tiene") {
		t.Fatalf("dos pendientes: %v", err)
	}
	if len(b.msgs) != 1 || b.msgs[0].Para[0] != "uno@x.pe" || !strings.Contains(b.msgs[0].HTML, "se puede cancelar") {
		t.Fatalf("aviso: %+v", b.msgs)
	}

	// cancelled, nothing runs; scheduled again, it runs only when due
	if err := s.CancelarLimpieza(ctx, lic[0], usuario); err != nil {
		t.Fatal(err)
	}
	if err := s.CancelarLimpieza(ctx, lic[0], usuario); err == nil {
		t.Fatal("cancelada dos veces")
	}
	s.EjecutarLimpiezas(ctx, time.Now().Add(13*time.Hour))
	contar := func(tabla string, licencia int) (n int) {
		s.pool.QueryRow(ctx, `SELECT count(*) FROM `+tabla+` WHERE licencia_id = $1`, licencia).Scan(&n)
		return n
	}
	if contar("comprobantes", lic[0]) != 1 {
		t.Fatal("una limpieza cancelada borró datos")
	}
	if _, err := s.ProgramarLimpieza(ctx, lic[0], usuario, time.Now()); err != nil {
		t.Fatal(err)
	}
	s.EjecutarLimpiezas(ctx, time.Now().Add(11*time.Hour))
	if contar("comprobantes", lic[0]) != 1 {
		t.Fatal("se ejecutó antes de las 12 horas")
	}
	s.EjecutarLimpiezas(ctx, time.Now().Add(12*time.Hour+time.Minute))

	for tabla, want := range map[string][2]int{"comprobantes": {0, 1}, "correlativos": {0, 1}, "periodos": {1, 1}, "series": {1, 1},
		"anexos": {1, 1}, "empresas": {1, 1}, "etiqueta_asignaciones": {1, 2}} {
		if got := [2]int{contar(tabla, lic[0]), contar(tabla, lic[1])}; got != want {
			t.Errorf("%s: %v, quiere %v", tabla, got, want)
		}
	}
	var cerrado bool
	var ultimo int
	s.pool.QueryRow(ctx, `SELECT p.cerrado, s.ultimo FROM periodos p, series s WHERE p.licencia_id = $1 AND s.licencia_id = $1`, lic[0]).Scan(&cerrado, &ultimo)
	if cerrado || ultimo != 7 {
		t.Errorf("periodo cerrado %v, serie %d", cerrado, ultimo)
	}
	ls, err := s.Limpiezas(ctx, lic[0])
	if err != nil || len(ls) != 2 || ls[0].Ejecutada == nil || ls[1].Cancelada == nil || ls[1].CanceladaPor != "DUEÑO" {
		t.Fatalf("%+v %v", ls, err)
	}
	if last := b.msgs[len(b.msgs)-1]; !strings.Contains(last.Asunto, "ejecutada") || last.Para[0] != "uno@x.pe" {
		t.Fatalf("aviso final: %+v", last)
	}
}

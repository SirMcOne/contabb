package cumplimiento

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"contabb/internal/compras"
	"contabb/internal/contab"
	"contabb/internal/correo"
	"contabb/internal/db"
	"contabb/internal/facturacion"
	_ "contabb/internal/localization/pe"
	"contabb/internal/password"
)

func day(s string) time.Time { t, _ := time.Parse("2006-01-02", s); return t }

// propietario is the owner's connection of the last setup: it writes what
// the web server only reads (SUNAT's schedule).
var propietario *pgxpool.Pool

// setup returns the service, a company and two users: one who does the
// work and one who approves it (both with password "clave-1234").
func setup(t *testing.T) (*Service, context.Context, int, int, int) {
	t.Helper()
	url := os.Getenv("CONTABB_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("CONTABB_TEST_DATABASE_URL no definido")
	}
	ctx := context.Background()
	owner, err := db.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(owner.Close)
	propietario = owner
	if _, err := owner.Exec(ctx, `DROP SCHEMA public CASCADE; CREATE SCHEMA public;
		DO $$ BEGIN IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = '`+db.AppRole+`') THEN CREATE ROLE `+db.AppRole+` NOLOGIN; END IF; END $$`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx, owner); err != nil {
		t.Fatal(err)
	}
	if err := db.GrantApp(ctx, owner); err != nil {
		t.Fatal(err)
	}
	var lic int
	owner.QueryRow(ctx, `INSERT INTO licencias (codigo, nombre) VALUES ('prueba','PRUEBA') RETURNING id`).Scan(&lic)
	hash, _ := password.Hash("clave-1234")
	var ejecutor, aprobador int
	owner.QueryRow(ctx, `INSERT INTO usuarios (licencia_id, alias, nombre, password_hash) VALUES ($1, 'ANA', 'ANA', $2) RETURNING id`, lic, hash).
		Scan(&ejecutor)
	owner.QueryRow(ctx, `INSERT INTO usuarios (licencia_id, alias, nombre, password_hash) VALUES ($1, 'LUIS', 'LUIS', $2) RETURNING id`, lic, hash).
		Scan(&aprobador)
	pool, err := db.Open(ctx, url, db.AppRole)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	ctx = db.ConLicencia(ctx, lic)
	cs := contab.New(pool)
	emp, err := cs.CrearEmpresaConPlan(ctx, "0001", "EMPRESA", "20101710913", "PE", "completo")
	if err != nil {
		t.Fatal(err)
	}
	fac := facturacion.New(pool, cs, nil)
	fac.CorreoGlobal = correo.Config{Servidor: "smtp.prueba", Puerto: 587, Remitente: "avisos@prueba.pe"}
	return New(pool, cs, fac, compras.New(pool, cs)), ctx, emp, ejecutor, aprobador
}

func extintores(responsable, aprobador int) Obligacion {
	return Obligacion{Codigo: "ext-01", Nombre: "Recarga de extintores", Tipo: "legal", Categoria: "Municipal y Defensa Civil",
		Norma: "NTP 350.043-1", Autoridad: "Municipalidad (ITSE)", Elemento: "Local principal", ResponsableID: responsable,
		AprobadorID: aprobador, Ejecucion: "tercero", Proveedor: "EXTINTORES SAC", SLADias: 5, MultaUIT: "0.5", Impacto: 5, Probabilidad: 4,
		Frecuencia: "anual", Modo: "vencimiento", Anticipacion: 30, Proxima: day("2026-12-10"),
		Checklist: []string{"Retirar los extintores", "Verificar la recarga y la etiqueta", " "}, Evidencia: true, Aprobacion: true,
		Correos: "seguridad@prueba.pe", Activa: true}
}

func TestCumplimientos(t *testing.T) {
	s, ctx, emp, ana, luis := setup(t)
	var enviados []correo.Mensaje
	s.enviar = func(_ context.Context, _ correo.Config, m correo.Mensaje) error {
		enviados = append(enviados, m)
		return nil
	}

	// the register
	mal := extintores(ana, ana)
	mal.Impacto, mal.Area = 9, "NOEXISTE"
	if _, err := s.GuardarObligacion(ctx, emp, mal); err == nil || !strings.Contains(err.Error(), "distinto del responsable") ||
		!strings.Contains(err.Error(), "impacto") || !strings.Contains(err.Error(), "centro de costo") {
		t.Fatalf("invalid obligation: %v", err)
	}
	id, err := s.GuardarObligacion(ctx, emp, extintores(ana, luis))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.GuardarObligacion(ctx, emp, extintores(ana, luis)); err == nil || !strings.Contains(err.Error(), "ya existe") {
		t.Fatalf("duplicate code: %v", err)
	}
	b, _ := s.Obligacion(ctx, emp, id)
	if b.Codigo != "EXT-01" || b.Prioridad() != "critica" || len(b.Checklist) != 2 || b.Responsable != "ANA" || b.MultaUIT != "0.5" {
		t.Fatalf("obligation %+v", b)
	}
	if sem := b.Semaforo(day("2026-11-01"), 7); sem != Vigente {
		t.Errorf("semaphore far ahead: %s", sem)
	}
	if sem := b.Semaforo(day("2026-12-05"), 7); sem != PorVencer {
		t.Errorf("semaphore within notice: %s", sem)
	}

	// the order opens 30 days before the expiry, only once
	if n, _ := s.Generar(ctx, emp, day("2026-11-09")); n != 0 {
		t.Fatalf("opened too early: %d", n)
	}
	if n, err := s.Generar(ctx, emp, day("2026-11-10")); n != 1 || err != nil {
		t.Fatalf("opened %d %v", n, err)
	}
	if n, _ := s.Generar(ctx, emp, day("2026-11-11")); n != 0 {
		t.Fatal("opened twice")
	}
	list, _ := s.Ordenes(ctx, emp, FiltroOrdenes{})
	if len(list) != 1 {
		t.Fatalf("board %+v", list)
	}
	o := list[0]
	if o.Folio() != "CU-000001" || o.Estado != PorIniciar || o.Pasos != 2 || o.Prioridad != "critica" || !o.Vence.Equal(day("2026-12-10")) ||
		o.Titulo != "Recarga de extintores · Local principal" || o.Origen != "auto" {
		t.Fatalf("order %+v", o)
	}

	// it cannot be sent unfinished
	if _, err := s.Enviar(ctx, emp, ana, o.ID); err == nil || !strings.Contains(err.Error(), "faltan 2 pasos") ||
		!strings.Contains(err.Error(), "evidencia") || !strings.Contains(err.Error(), "nuevo vencimiento") {
		t.Fatalf("unfinished: %v", err)
	}
	if err := s.MarcarPaso(ctx, emp, ana, o.ID, 1, true); err != nil {
		t.Fatal(err)
	}
	s.MarcarPaso(ctx, emp, ana, o.ID, 2, true)
	png := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 64)...)
	if err := s.SubirEvidencia(ctx, emp, ana, o.ID, "fotos/antes.png", []byte("MZ\x90\x00")); err == nil {
		t.Error("executable accepted as evidence")
	}
	if err := s.SubirEvidencia(ctx, emp, ana, o.ID, `C:\fotos\despues.png`, png); err != nil {
		t.Fatal(err)
	}
	if err := s.GuardarDatos(ctx, emp, ana, o.ID, Datos{Monto: 45000, Documento: "e001-77", NuevoVence: day("2027-12-10")}); err != nil {
		t.Fatal(err)
	}
	if msg, err := s.Enviar(ctx, emp, ana, o.ID); err != nil || !strings.Contains(msg, "revisión") {
		t.Fatalf("sent %q %v", msg, err)
	}
	if err := s.MarcarPaso(ctx, emp, ana, o.ID, 1, false); err == nil {
		t.Error("checklist changed in review")
	}

	// the reviewer sends it back; then approves with the password, and not as its executor
	if err := s.Observar(ctx, emp, luis, o.ID, ""); err == nil {
		t.Error("sent back without a reason")
	}
	if err := s.Observar(ctx, emp, luis, o.ID, "falta la foto de la etiqueta"); err != nil {
		t.Fatal(err)
	}
	o, _ = s.Orden(ctx, emp, o.ID)
	if o.Estado != EnProceso || o.Observacion != "falta la foto de la etiqueta" {
		t.Fatalf("sent back %+v", o)
	}
	s.SubirEvidencia(ctx, emp, ana, o.ID, "etiqueta.png", png)
	s.Enviar(ctx, emp, ana, o.ID)
	if err := s.Aprobar(ctx, emp, ana, o.ID, "clave-1234", ""); err == nil || !strings.Contains(err.Error(), "distinto") {
		t.Fatalf("approved by its executor: %v", err)
	}
	if err := s.Aprobar(ctx, emp, luis, o.ID, "otra", ""); err == nil || !strings.Contains(err.Error(), "clave") {
		t.Fatalf("wrong password: %v", err)
	}
	if err := s.Aprobar(ctx, emp, luis, o.ID, "clave-1234", "conforme"); err != nil {
		t.Fatal(err)
	}
	o, _ = s.Orden(ctx, emp, o.ID)
	if o.Estado != Finalizada || len(o.Sello) != 64 || o.CerradaPor != "LUIS" || o.Evidencias != 2 {
		t.Fatalf("closed %+v", o)
	}
	// the renewed expiry is the next due date
	if b, _ = s.Obligacion(ctx, emp, id); !b.Proxima.Equal(day("2027-12-10")) || !b.UltimoCierre.Equal(o.Cerrada) {
		t.Fatalf("next due %v", b.Proxima)
	}

	// closed is frozen, even for direct SQL
	if err := s.GuardarDatos(ctx, emp, ana, o.ID, Datos{Notas: "x"}); err == nil {
		t.Error("closed order changed")
	}
	for _, q := range []string{`UPDATE cumplimiento_ordenes SET notas='x' WHERE id=$1`, `DELETE FROM cumplimiento_ordenes WHERE id=$1`,
		`UPDATE cumplimiento_checklist SET hecho=NULL WHERE orden_id=$1`, `DELETE FROM cumplimiento_archivos WHERE orden_id=$1`,
		`INSERT INTO cumplimiento_checklist (orden_id, n, texto) VALUES ($1, 9, 'x')`, `DELETE FROM cumplimiento_historial WHERE orden_id=$1`} {
		if _, err := s.pool.Exec(ctx, q, o.ID); err == nil {
			t.Errorf("the database let through: %s", q)
		}
	}
	hist, _ := s.Historial(ctx, emp, o.ID)
	if len(hist) < 8 || hist[0].Accion != "creada por la programación" || hist[len(hist)-1].Accion != "aprobada y finalizada" {
		t.Fatalf("history %+v", hist)
	}

	// a mistake is fixed with a new order that corrects it
	nuevo, err := s.Corregir(ctx, emp, luis, o.ID, "la factura era otra")
	if err != nil {
		t.Fatal(err)
	}
	c, _ := s.Orden(ctx, emp, nuevo)
	if c.CorrigeID != o.ID || c.Estado != PorIniciar || c.Folio() != "CU-000002" {
		t.Fatalf("correction %+v", c)
	}
	if err := s.MarcarNoAplica(ctx, emp, luis, nuevo, "clave-1234", ""); err == nil {
		t.Error("no aplica without a reason")
	}
	if err := s.MarcarNoAplica(ctx, emp, luis, nuevo, "clave-1234", "se resolvió con nota del proveedor"); err != nil {
		t.Fatal(err)
	}
}

func TestRecurrenciasYAvisos(t *testing.T) {
	s, ctx, emp, ana, luis := setup(t)
	var enviados []correo.Mensaje
	s.enviar = func(_ context.Context, _ correo.Config, m correo.Mensaje) error {
		enviados = append(enviados, m)
		return nil
	}
	if err := s.GuardarConfig(ctx, emp, Config{DiasAviso: 5, Correos: "gerencia@prueba.pe"}); err != nil {
		t.Fatal(err)
	}
	// monthly on fixed dates, behind schedule: one order per missed month
	mensual := Obligacion{Codigo: "PLAME", Nombre: "Declarar la PLAME", Tipo: "legal", Ejecucion: "interno", Impacto: 3, Probabilidad: 2,
		Frecuencia: "mensual", Modo: "calendario", Anticipacion: 0, Proxima: day("2026-09-15"), ResponsableID: ana, Activa: true}
	if _, err := s.GuardarObligacion(ctx, emp, mensual); err != nil {
		t.Fatal(err)
	}
	// every 180 days from the last time, without approval nor evidence
	fumigar := Obligacion{Codigo: "FUM", Nombre: "Fumigación", Tipo: "mantenimiento", Ejecucion: "interno", Impacto: 2, Probabilidad: 2,
		Frecuencia: "dias", CadaDias: 180, Modo: "ultima", Anticipacion: 10, Proxima: day("2026-11-20"), Activa: true}
	fid, _ := s.GuardarObligacion(ctx, emp, fumigar)
	// once
	unica := Obligacion{Codigo: "ITSE", Nombre: "Inspección ITSE", Tipo: "legal", Ejecucion: "interno", Impacto: 4, Probabilidad: 3,
		Frecuencia: "unica", Modo: "ultima", Proxima: day("2027-03-01"), Activa: true}
	uid, _ := s.GuardarObligacion(ctx, emp, unica)

	n, err := s.Generar(ctx, emp, day("2026-11-12"))
	if err != nil || n != 3 { // September, October (November 15 is not due yet) and the fumigation
		t.Fatalf("opened %d %v", n, err)
	}
	var proxima time.Time
	s.pool.QueryRow(ctx, `SELECT proxima FROM cumplimiento_obligaciones WHERE codigo='PLAME'`).Scan(&proxima)
	if !proxima.Equal(day("2026-11-15")) {
		t.Errorf("monthly next %v", proxima)
	}
	if b, _ := s.Obligacion(ctx, emp, uid); !b.Proxima.Equal(day("2027-03-01")) {
		t.Errorf("single obligation lost its date before coming due: %v", b.Proxima)
	}

	// fumigation closes without review, and its next date counts from today
	ords, _ := s.Ordenes(ctx, emp, FiltroOrdenes{Obligacion: fid})
	if msg, err := s.Enviar(ctx, emp, ana, ords[0].ID); err != nil || msg != "Orden finalizada." {
		t.Fatalf("direct close %q %v", msg, err)
	}
	if b, _ := s.Obligacion(ctx, emp, fid); !b.Proxima.Equal(hoy().AddDate(0, 0, 180)) {
		t.Errorf("next fumigation %v", b.Proxima)
	}

	// notices: one digest per address, then quiet until a week later while overdue
	n, err = s.Avisar(ctx, emp, day("2026-11-12"))
	if err != nil || n != 2 || len(enviados) != 1 || enviados[0].Para[0] != "gerencia@prueba.pe" ||
		!strings.Contains(enviados[0].HTML, "Declarar la PLAME") || !strings.Contains(enviados[0].HTML, "vencida") {
		t.Fatalf("notices %d %v %+v", n, err, enviados)
	}
	if n, _ := s.Avisar(ctx, emp, day("2026-11-13")); n != 0 {
		t.Errorf("noticed again the next day: %d", n)
	}
	if n, _ := s.Avisar(ctx, emp, day("2026-11-19")); n != 2 {
		t.Errorf("weekly reminder %d", n)
	}
	_ = luis
}

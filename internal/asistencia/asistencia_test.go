package asistencia

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"contabb/internal/contab"
	"contabb/internal/db"
	_ "contabb/internal/localization/pe"
	"contabb/internal/password"
	"contabb/internal/planilla"
)

func day(s string) time.Time { t, _ := time.Parse("2006-01-02", s); return t }

func at(s string) time.Time { t, _ := time.ParseInLocation("2006-01-02 15:04", s, Peru); return t }

func setup(t *testing.T) (*Service, *pgxpool.Pool, context.Context, int, int, int64) {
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
	var lic, jefe int
	owner.QueryRow(ctx, `INSERT INTO licencias (codigo, nombre) VALUES ('prueba','PRUEBA') RETURNING id`).Scan(&lic)
	hash, _ := password.Hash("clave-1234")
	owner.QueryRow(ctx, `INSERT INTO usuarios (licencia_id, alias, nombre, password_hash) VALUES ($1, 'JEFE', 'JEFE', $2) RETURNING id`, lic, hash).Scan(&jefe)
	owner.Exec(ctx, `INSERT INTO laboral_feriados (pais, fecha, descripcion) VALUES ('PE', '2026-10-08', 'Combate de Angamos')`)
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
	var trab int64
	if err := pool.QueryRow(ctx, `INSERT INTO trabajadores (empresa_id, tipo_doc, numero_doc, fecha_nac, nombres, ap_paterno, sexo, fecha_ingreso,
			regimen_laboral, tipo_trabajador, tipo_contrato, remuneracion, regimen_pensionario)
		VALUES ($1, '01', '40000001', '1990-01-01', 'ROSA', 'PEREZ', '2', '2026-01-01', '01', '21', '01', 1500, '02') RETURNING id`, emp).Scan(&trab); err != nil {
		t.Fatal(err)
	}
	return New(pool, planilla.New(pool, cs, nil)), owner, ctx, emp, jefe, trab
}

func oficina() Horario {
	h := Horario{Codigo: "ofi", Nombre: "Oficina", Refrigerio: 60, Activo: true}
	for i := 0; i < 5; i++ {
		h.Dias[i] = &Turno{Entrada: "8:00", Salida: "17:00"}
	}
	return h
}

func TestMesDeAsistencia(t *testing.T) {
	s, _, ctx, emp, jefe, rosa := setup(t)
	if _, err := s.GuardarHorario(ctx, emp, Horario{Codigo: "X", Nombre: "Vacío"}); err == nil {
		t.Error("schedule without working days")
	}
	hid, err := s.GuardarHorario(ctx, emp, oficina())
	if err != nil {
		t.Fatal(err)
	}
	h, _ := s.Horario(ctx, emp, hid)
	if h.Codigo != "OFI" || h.Dias[0].Entrada != "08:00" || h.Dias[5] != nil || h.Horas() != 40 {
		t.Fatalf("schedule %+v (%v h)", h, h.Horas())
	}
	if err := s.AsignarHorario(ctx, emp, hid, []int64{rosa}); err != nil {
		t.Fatal(err)
	}

	reloj := func(m string, tipo string) {
		t.Helper()
		if _, err := s.Marcar(ctx, emp, rosa, NuevaMarca{Momento: at(m), Tipo: tipo, Origen: Reloj}); err != nil {
			t.Fatalf("%s: %v", m, err)
		}
	}
	reloj("2026-10-01 08:03", "entrada") // within tolerance
	reloj("2026-10-01 17:00", "salida")
	reloj("2026-10-02 08:20", "") // late, alternating types
	reloj("2026-10-02 19:30", "")
	reloj("2026-10-06 08:00", "entrada") // no exit
	reloj("2026-10-08 09:00", "entrada") // a holiday worked
	reloj("2026-10-08 13:00", "salida")
	reloj("2026-10-09 10:00", "entrada") // late, with a permit
	reloj("2026-10-09 17:00", "salida")
	if _, err := s.Marcar(ctx, emp, rosa, NuevaMarca{Momento: at("2026-10-09 17:01"), Tipo: "salida", Origen: Reloj}); err == nil {
		t.Error("the same mark twice")
	}
	if _, err := s.Marcar(ctx, emp, rosa, NuevaMarca{Momento: at("2026-10-20 08:00"), Origen: Manual}); err == nil {
		t.Error("a manual mark without its reason")
	}
	// requests: vacations, a permit, and a forgotten exit
	vac, err := s.NuevaSolicitud(ctx, emp, 0, Solicitud{TrabajadorID: rosa, Tipo: "vacaciones", Desde: day("2026-10-12"), Hasta: day("2026-10-16"),
		Motivo: "vacaciones programadas"}, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.NuevaSolicitud(ctx, emp, 0, Solicitud{TrabajadorID: rosa, Tipo: "con_goce", Desde: day("2026-10-15"), Hasta: day("2026-10-15"),
		Motivo: "x"}, nil, ""); err == nil {
		t.Error("overlapping requests")
	}
	per, _ := s.NuevaSolicitud(ctx, emp, jefe, Solicitud{TrabajadorID: rosa, Tipo: "permiso", Desde: day("2026-10-09"), HoraDesde: "08:00",
		HoraHasta: "10:00", Motivo: "cita médica"}, nil, "")
	omi, err := s.NuevaSolicitud(ctx, emp, 0, Solicitud{TrabajadorID: rosa, Tipo: "omision", Desde: day("2026-10-06"), HoraDesde: "17:05",
		MarcaTipo: "salida", Motivo: "me olvidé de marcar"}, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Revisar(ctx, emp, jefe, vac, false, ""); err == nil {
		t.Error("rejected without a reason")
	}
	for _, id := range []int64{vac, per, omi} {
		if err := s.Revisar(ctx, emp, jefe, id, true, ""); err != nil {
			t.Fatal(err)
		}
	}
	// overtime is paid only once approved
	if err := s.AprobarExtra(ctx, emp, jefe, rosa, day("2026-10-02"), 200, ""); err == nil {
		t.Error("approved more overtime than worked")
	}
	if err := s.AprobarExtra(ctx, emp, jefe, rosa, day("2026-10-02"), 150, "inventario"); err != nil {
		t.Fatal(err)
	}

	dias, err := s.Calcular(ctx, emp, rosa, day("2026-10-01"), day("2026-10-31"))
	if err != nil {
		t.Fatal(err)
	}
	porFecha := map[string]Dia{}
	for _, d := range dias {
		porFecha[d.Fecha.Format("2006-01-02")] = d
	}
	for f, want := range map[string]string{"2026-10-01": Asistio, "2026-10-02": Tardanza, "2026-10-03": Descanso, "2026-10-05": Falta,
		"2026-10-06": Asistio, "2026-10-08": Trabajado, "2026-10-09": Asistio, "2026-10-14": "vacaciones"} {
		if porFecha[f].Estado != want {
			t.Errorf("%s: %s, want %s (%+v)", f, porFecha[f].Estado, want, porFecha[f])
		}
	}
	if d := porFecha["2026-10-02"]; d.TardanzaMin != 20 || d.ExtraMin != 150 || d.TrabajadoMin != 610 || d.EntradaHora() != "08:20" {
		t.Errorf("Oct 2 %+v", d)
	}
	if d := porFecha["2026-10-06"]; d.SalidaHora() != "17:05" {
		t.Errorf("forgotten exit %+v", d)
	}

	r := resumir(Trabajador{}, dias)
	// 22 weekdays, the 8th a holiday: 21 working days; 4 attended, 5 of vacations
	if r.Laborables != 21 || r.Asistidos != 4 || r.Faltas != 12 || r.Vacaciones != 5 || r.Feriados != 1 || r.TardanzaMin != 20 ||
		r.Extra25 != 200 || r.Extra35 != 50 {
		t.Fatalf("summary %+v", r)
	}

	// into the payroll's time sheet
	if n, err := s.PasarAPlanilla(ctx, emp, 2026, 10); err != nil || n != 1 {
		t.Fatalf("to payroll %d %v", n, err)
	}
	var faltas, vacaciones, tardanza, feriados int
	var e25, e35 float64
	s.pool.QueryRow(ctx, `SELECT faltas, vacaciones, tardanza_minutos, feriados, horas_extra_25, horas_extra_35 FROM planilla_tareo
		WHERE trabajador_id=$1 AND anio=2026 AND mes=10`, rosa).Scan(&faltas, &vacaciones, &tardanza, &feriados, &e25, &e35)
	if faltas != 12 || vacaciones != 5 || tardanza != 20 || feriados != 1 || e25 != 2 || e35 != 0.5 {
		t.Fatalf("time sheet %d %d %d %d %v %v", faltas, vacaciones, tardanza, feriados, e25, e35)
	}
}

func TestMarcasPINYPortal(t *testing.T) {
	s, _, ctx, emp, jefe, rosa := setup(t)
	lat, lon := -12.0464, -77.0428
	if err := s.GuardarConfig(ctx, emp, Config{Tolerancia: 5, MarcacionPortal: true, ExigirUbicacion: true, Latitud: &lat, Longitud: &lon,
		Radio: 100}); err != nil {
		t.Fatal(err)
	}
	// from the phone: far from the workplace it is refused
	lejos, cerca := -12.0600, -12.0465
	if _, err := s.Marcar(ctx, emp, rosa, NuevaMarca{Origen: Portal, Latitud: &lejos, Longitud: &lon}); err == nil ||
		!strings.Contains(err.Error(), "del local") {
		t.Fatalf("far mark: %v", err)
	}
	if _, err := s.Marcar(ctx, emp, rosa, NuevaMarca{Origen: Portal}); err == nil {
		t.Error("mark without location")
	}
	m, err := s.Marcar(ctx, emp, rosa, NuevaMarca{Origen: Portal, Latitud: &cerca, Longitud: &lon})
	if err != nil {
		t.Fatal(err)
	}
	if m.Tipo != "entrada" || m.Distancia == nil || *m.Distancia > 20 {
		t.Fatalf("mark %+v", m)
	}
	if s.Siguiente(ctx, emp, rosa, time.Now()) != "salida" {
		t.Error("the next mark is the exit")
	}

	// a mark is only voided, once, with its reason
	if _, err := s.pool.Exec(ctx, `UPDATE asistencia_marcas SET momento = momento - interval '1 hour' WHERE id=$1`, m.ID); err == nil {
		t.Error("a mark's time changed")
	}
	if _, err := s.pool.Exec(ctx, `DELETE FROM asistencia_marcas WHERE id=$1`, m.ID); err == nil {
		t.Error("a mark deleted")
	}
	if err := s.AnularMarca(ctx, emp, jefe, m.ID, ""); err == nil {
		t.Error("voided without a reason")
	}
	if err := s.AnularMarca(ctx, emp, jefe, m.ID, "marcó por error"); err != nil {
		t.Fatal(err)
	}
	if err := s.AnularMarca(ctx, emp, jefe, m.ID, "otra vez"); err == nil {
		t.Error("voided twice")
	}
	ms, _ := s.Marcas(ctx, emp, rosa, hoy(), hoy())
	if len(ms) != 1 || ms[0].Vigente() || ms[0].AnuladaPor != "JEFE" {
		t.Fatalf("voided mark kept %+v", ms)
	}

	// PIN: locked after five wrong ones
	if err := s.FijarPIN(ctx, emp, rosa, "12a4"); err == nil {
		t.Error("a PIN with letters")
	}
	if err := s.FijarPIN(ctx, emp, rosa, "4821"); err != nil {
		t.Fatal(err)
	}
	if tr, e, err := s.VerificarPIN(ctx, 0, "40000001", "4821"); err != nil || tr.ID != rosa || e != emp {
		t.Fatalf("PIN %+v %v", tr, err)
	}
	if _, _, err := s.VerificarPIN(ctx, 0, "99999999", "4821"); err == nil {
		t.Error("unknown document")
	}
	for i := 0; i < 5; i++ {
		s.VerificarPIN(ctx, 0, "40000001", "0000")
	}
	if _, _, err := s.VerificarPIN(ctx, 0, "40000001", "4821"); err == nil || !strings.Contains(err.Error(), "demasiados intentos") {
		t.Fatalf("locked: %v", err)
	}
	s.FijarPIN(ctx, emp, rosa, "4821") // a new PIN unlocks

	// portal session: only the hash of the token is stored
	tok, err := s.IniciarSesion(ctx, 0, rosa)
	if err == nil {
		t.Error("session without licence")
	}
	var lic int
	s.pool.QueryRow(ctx, `SELECT licencia_id FROM trabajadores WHERE id=$1`, rosa).Scan(&lic)
	if tok, err = s.IniciarSesion(ctx, lic, rosa); err != nil {
		t.Fatal(err)
	}
	var guardado int
	s.pool.QueryRow(ctx, `SELECT count(*) FROM trabajador_sesiones WHERE token=$1`, tok).Scan(&guardado)
	if guardado != 0 {
		t.Error("the session token is stored in clear")
	}
	se, err := s.SesionDe(ctx, tok)
	if err != nil || se.Trabajador.ID != rosa || se.CSRF == "" {
		t.Fatalf("session %+v %v", se, err)
	}
	if err := s.CompletarSesion(ctx, &se); err != nil || se.Empresa != emp || se.Trabajador.Nombre == "" {
		t.Fatalf("complete %+v %v", se, err)
	}
	if err := s.CambiarPIN(ctx, emp, rosa, "0000", "5555"); err == nil {
		t.Error("PIN changed without the current one")
	}
	s.CerrarSesion(ctx, tok)
	if _, err := s.SesionDe(ctx, tok); err == nil {
		t.Error("closed session still works")
	}

	// time clock import
	n, rep, err := s.ImportarReloj(ctx, emp, "40000001;2026-11-02 08:01;entrada\n40000001;2026-11-02 17:10\n40000001;2026-11-02 08:01;entrada")
	if err != nil || n != 2 || rep != 1 {
		t.Fatalf("clock %d %d %v", n, rep, err)
	}
	if _, _, err := s.ImportarReloj(ctx, emp, "99;2026-11-02 08:01"); err == nil {
		t.Error("unknown worker imported")
	}
}

package planilla

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"contabb/internal/contab"
	"contabb/internal/db"
	"contabb/internal/money"
	"contabb/internal/secreto"
)

func day(s string) time.Time { t, _ := time.Parse("2006-01-02", s); return t }

// setup migrates a clean database and returns the service on the web
// server's role (row-level security, legislation read-only), the same
// service on the owner's role (the console), the licence context and a
// company with the basic chart of accounts.
func setup(t *testing.T) (*Service, *Service, context.Context, int) {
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
	var lic int
	owner.QueryRow(ctx, `INSERT INTO licencias (codigo, nombre) VALUES ('prueba','PRUEBA') RETURNING id`).Scan(&lic)
	pool, err := db.Open(ctx, url, db.AppRole)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	ctx = db.ConLicencia(ctx, lic)
	emp, err := contab.New(pool).CrearEmpresaConPlan(ctx, "0001", "EMPRESA", "20101710913", "PE", "completo")
	if err != nil {
		t.Fatal(err)
	}
	caja, err := secreto.New(base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")))
	if err != nil {
		t.Fatal(err)
	}
	return New(pool, contab.New(pool), caja), New(owner, nil, nil), ctx, emp
}

func rate(s string) money.Rate { r, _ := money.ParseRate(s); return r }

func TestLegislacion(t *testing.T) {
	s, consola, ctx, _ := setup(t)
	l, err := s.Legislacion(ctx, "PE", day("2026-11-10"))
	if err != nil {
		t.Fatal(err)
	}
	if l.Valor("uit") != rate("5500") || l.Valor("rmv") != rate("1230") || l.Valor("onp") != rate("13") {
		t.Errorf("values in force: uit %v rmv %v onp %v", l.Valor("uit"), l.Valor("rmv"), l.Valor("onp"))
	}
	if len(l.AFP) != 4 || l.AFP[0].Nombre != "SPP INTEGRA" || l.AFP[0].ComisionFlujo != rate("1.55") || l.AFP[0].Tope != 1273270 {
		t.Errorf("AFP: %+v", l.AFP)
	}
	if len(l.Quinta) != 5 || l.Quinta[4].HastaUIT != 0 || l.Quinta[4].Tasa != rate("30") {
		t.Errorf("brackets: %+v", l.Quinta)
	}
	if len(l.Feriados) != 16 {
		t.Errorf("holidays 2026: %d", len(l.Feriados))
	}
	if antes, _ := s.Legislacion(ctx, "PE", day("2026-09-30")); antes.Valor("rmv") != rate("1130") {
		t.Errorf("RMV before October 2026: %v", antes.Valor("rmv"))
	}

	// the companies' role reads the legislation; only the console changes it
	yo := Autor{Nombre: "Dueño <dueno@local.test>"}
	if err := s.GuardarParametro(ctx, yo, "PE", "rmv", day("2027-01-01"), rate("1300")); err == nil {
		t.Error("the web server's role changed the legislation")
	}
	if err := consola.GuardarParametro(ctx, yo, "PE", "rmv", day("2027-01-01"), rate("1300")); err != nil {
		t.Fatal(err)
	}
	if l, _ := s.Legislacion(ctx, "PE", day("2027-02-01")); l.Valor("rmv") != rate("1300") {
		t.Errorf("new RMV: %v", l.Valor("rmv"))
	}
	if err := consola.GuardarParametro(ctx, yo, "PE", "otro", day("2027-01-01"), rate("1")); err == nil {
		t.Error("unknown key accepted")
	}
	if err := consola.GuardarAFP(ctx, yo, "PE", AFP{Codigo: "02", Desde: day("2027-01-01"), Aporte: rate("13"), Tope: 100}); err == nil {
		t.Error("ONP accepted as a fund")
	}
	if err := consola.GuardarAFP(ctx, yo, "PE", AFP{Codigo: "24", Desde: day("2027-01-15"), Aporte: rate("10"), Prima: rate("1.37"),
		ComisionFlujo: rate("1.6"), ComisionSaldo: rate("1.25"), Tope: 1300000}); err != nil {
		t.Fatal(err)
	}
	if l, _ := s.Legislacion(ctx, "PE", day("2027-01-10")); l.AFP[2].Desde != day("2027-01-01") || l.AFP[2].Tope != 1300000 {
		t.Errorf("fund rates start on the first of the month: %+v", l.AFP[2])
	}
	if err := consola.EliminarParametro(ctx, yo, "PE", "uit", day("2025-01-01")); err != nil {
		t.Fatal(err)
	}
	if err := consola.EliminarParametro(ctx, yo, "PE", "uit", day("2026-01-01")); err == nil {
		t.Error("the only value of a key was removed")
	}

	// the change log: saving the same value logs nothing, a correction
	// logs both values, and the companies' role cannot read it
	if err := consola.GuardarParametro(ctx, yo, "PE", "rmv", day("2027-01-01"), rate("1300")); err != nil {
		t.Fatal(err)
	}
	if err := consola.GuardarParametro(ctx, yo, "PE", "rmv", day("2027-01-01"), rate("1350")); err != nil {
		t.Fatal(err)
	}
	if err := consola.GuardarFeriado(ctx, yo, "PE", Feriado{Fecha: day("2027-12-31"), Descripcion: "Prueba"}); err != nil {
		t.Fatal(err)
	}
	if err := consola.EliminarFeriado(ctx, yo, "PE", day("2027-12-31")); err != nil {
		t.Fatal(err)
	}
	log, err := consola.Bitacora(ctx, "PE", 50)
	if err != nil {
		t.Fatal(err)
	}
	type fila struct{ objeto, accion, clave string }
	var got []fila
	for _, g := range log {
		got = append(got, fila{g.Objeto, g.Accion, g.Clave})
	}
	want := []fila{{"feriado", "baja", "Feriado del 31/12/2027"}, {"feriado", "alta", "Feriado del 31/12/2027"},
		{"parametro", "cambio", "Remuneración mínima vital (RMV) desde el 01/01/2027"},
		{"parametro", "baja", "Unidad impositiva tributaria (UIT) desde el 01/01/2025"}, {"afp", "alta", "SPP PRIMA desde 01/2027"},
		{"parametro", "alta", "Remuneración mínima vital (RMV) desde el 01/01/2027"}}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("log:\n got %v\nwant %v", got, want)
	}
	if c := log[2].Cambios; len(c) != 1 || c[0] != (Cambio{"Valor", "1300", "1350"}) || log[2].Usuario != yo.Nombre {
		t.Errorf("correction: %+v", log[2])
	}
	if c := log[3].Cambios; len(c) != 1 || c[0] != (Cambio{"Valor", "5350", ""}) {
		t.Errorf("removal: %+v", c)
	}
	if _, err := s.Bitacora(ctx, "PE", 10); err == nil {
		t.Error("the companies' role read the change log")
	}
	if err := consola.GuardarParametro(ctx, Autor{}, "PE", "rmv", day("2027-01-01"), rate("1400")); err == nil {
		t.Error("a change without author was accepted")
	}
}

func valido() Trabajador {
	return Trabajador{TipoDoc: "01", NumeroDoc: "12345678", FechaNac: day("1990-05-20"), ApPaterno: "Peña", ApMaterno: "Quispe",
		Nombres: "José  María", Sexo: "1", Nacionalidad: "9589", Telefono: "987654321", Correo: "Jose@Correo.pe", ViaTipo: "01",
		ViaNombre: "Los Olivos", ViaNumero: "123", Ubigeo: "150101", FechaIngreso: day("2026-11-02"), RegimenLaboral: "01",
		TipoTrabajador: "21", Ocupacion: "213012", SituacionEducativa: "13", TipoContrato: "01", JornadaMaxima: true,
		SituacionEspecial: "0", Convenio: "0", Periodicidad: "1", Remuneracion: 250000, RegimenPensionario: "02", RegimenSalud: "00",
		SCTRPension: "0", TipoPago: "2", Banco: "002", Cuenta: "19412345678901"}
}

func TestTrabajadores(t *testing.T) {
	s, _, ctx, emp := setup(t)

	// validations
	for nombre, cambia := range map[string]func(*Trabajador){
		"bajo la RMV":            func(w *Trabajador) { w.Remuneracion = 120000 },
		"AFP sin CUSPP":          func(w *Trabajador) { w.RegimenPensionario = "21" },
		"AFP sin tasas":          func(w *Trabajador) { w.RegimenPensionario, w.CUSPP, w.ComisionAFP = "22", "123456ABCDE1", "flujo" },
		"SIS fuera de micro":     func(w *Trabajador) { w.RegimenSalud = "21" },
		"ocupación de empleado":  func(w *Trabajador) { w.TipoTrabajador = "20" },
		"plazo fijo sin fin":     func(w *Trabajador) { w.TipoContrato = "04" },
		"DNI corto":              func(w *Trabajador) { w.NumeroDoc = "1234567" },
		"menor de 14":            func(w *Trabajador) { w.FechaNac = day("2015-01-01") },
		"sin teléfono móvil":     func(w *Trabajador) { w.Telefono = "4441234" },
		"ubigeo inexistente":     func(w *Trabajador) { w.Ubigeo = "159999" },
		"régimen sin beneficios": func(w *Trabajador) { w.RegimenLaboral = "18" },
		"depósito sin cuenta":    func(w *Trabajador) { w.Cuenta = "" },
	} {
		w := valido()
		cambia(&w)
		err := s.GuardarTrabajador(ctx, emp, "PE", &w, time.Time{})
		if _, ok := err.(contab.ValidationError); !ok {
			t.Errorf("%s: %v", nombre, err)
		}
	}
	// a part-time contract may pay less than the minimum wage
	parcial := valido()
	parcial.NumeroDoc, parcial.TipoContrato, parcial.Remuneracion, parcial.TipoPago = "87654321", "02", 60000, "1"
	if err := s.GuardarTrabajador(ctx, emp, "PE", &parcial, time.Time{}); err != nil {
		t.Fatal(err)
	}

	w := valido()
	if err := s.GuardarTrabajador(ctx, emp, "PE", &w, time.Time{}); err != nil {
		t.Fatal(err)
	}
	got, err := s.Trabajador(ctx, emp, w.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.NombreCompleto() != "PEÑA QUISPE, JOSÉ MARÍA" || got.Correo != "jose@correo.pe" || got.CuentaFin != "8901" || !got.PendienteTRegistro() {
		t.Errorf("stored: %+v", got)
	}
	if sueldo, _, err := s.Cuentas(got); err != nil || sueldo != "19412345678901" {
		t.Errorf("account: %q %v", sueldo, err)
	}
	var claro bool
	s.pool.QueryRow(ctx, `SELECT position('19412345678901' in encode(cuenta, 'escape')) > 0 FROM trabajadores WHERE id=$1`, w.ID).Scan(&claro)
	if claro {
		t.Error("the account number is stored in clear")
	}
	var anexo string
	s.pool.QueryRow(ctx, `SELECT descripcion FROM anexos WHERE empresa_id=$1 AND tipo='T' AND codigo='12345678'`, emp).Scan(&anexo)
	if anexo != "PEÑA QUISPE JOSÉ MARÍA" {
		t.Errorf("annex: %q", anexo)
	}
	dup := valido()
	if err := s.GuardarTrabajador(ctx, emp, "PE", &dup, time.Time{}); err == nil || !strings.Contains(err.Error(), "ya existe") {
		t.Errorf("repeated document: %v", err)
	}
	if pers, _ := s.Periodos(ctx, emp, w.ID); len(pers) != 4 || pers[0].Tipo != PeriodoVinculo || pers[3].Valor != "02" {
		t.Errorf("periods: %+v", pers)
	}

	// once reported, a change of pension regime closes the period the day before
	pend, err := s.PendientesTRegistro(ctx, emp)
	if err != nil || len(pend) != 2 {
		t.Fatalf("pending: %d %v", len(pend), err)
	}
	marcar(t, s, ctx, emp, pend)
	if pend, _ := s.PendientesTRegistro(ctx, emp); len(pend) != 0 {
		t.Fatalf("still pending: %+v", pend)
	}
	w.Cuenta = "" // blank keeps the stored account
	w.RegimenPensionario, w.CUSPP, w.ComisionAFP = "21", "123456abcde1", "mixta"
	if err := s.GuardarTrabajador(ctx, emp, "PE", &w, day("2026-12-01")); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Trabajador(ctx, emp, w.ID); got.CuentaFin != "8901" || got.CUSPP != "123456ABCDE1" {
		t.Errorf("after the change: %+v", got)
	}
	// corrected before reporting: the new period changes in place
	w.RegimenPensionario = "24"
	if err := s.GuardarTrabajador(ctx, emp, "PE", &w, day("2026-12-01")); err != nil {
		t.Fatal(err)
	}
	pers, _ := s.Periodos(ctx, emp, w.ID)
	var pension []Periodo
	for _, p := range pers {
		if p.Tipo == PeriodoPension {
			pension = append(pension, p)
		}
	}
	if len(pension) != 2 || pension[0].Fin != day("2026-11-30") || pension[1].Inicio != day("2026-12-01") || pension[1].Valor != "24" ||
		pension[1].Informado || pension[0].Informado {
		t.Errorf("pension periods: %+v", pension)
	}

	// the upload carries the data and the two pension lines
	pend, _ = s.PendientesTRegistro(ctx, emp)
	files, err := s.ArchivosTRegistro(ctx, "20101710913", "0000", day("2026-11-10"), pend)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := files["RP_20101710913.est"]; ok {
		t.Error("workplace sent again for a reported worker")
	}
	per := string(files["RP_20101710913.per"])
	if !strings.Contains(per, "01|12345678||1|4|02/11/2026|30/11/2026|02||\r\n") || !strings.Contains(per, "01|12345678||1|4|01/12/2026||24||\r\n") {
		t.Errorf(".per:\n%s", per)
	}
	if !bytes.Contains(files["RP_20101710913.ide"], []byte("PE\xd1A")) {
		t.Errorf(".ide is not Windows-1252: %q", files["RP_20101710913.ide"])
	}
	marcar(t, s, ctx, emp, pend)

	// dependants
	hijo := Derechohabiente{TrabajadorID: w.ID, TipoDoc: "01", NumeroDoc: "71234567", FechaNac: day("2018-03-01"), ApPaterno: "Peña",
		Nombres: "Lucía", Sexo: "2", Vinculo: "05"}
	if err := s.AgregarDerechohabiente(ctx, emp, "PE", hijo); err != nil {
		t.Fatal(err)
	}
	conyuge := Derechohabiente{TrabajadorID: w.ID, TipoDoc: "01", NumeroDoc: "41234567", FechaNac: day("1991-01-01"), ApPaterno: "Rojas",
		Nombres: "Ana", Sexo: "2", Vinculo: "02"}
	if err := s.AgregarDerechohabiente(ctx, emp, "PE", conyuge); err == nil {
		t.Error("spouse without the marriage certificate")
	}
	conyuge.DocVinculoTipo, conyuge.DocVinculoNum = "05", "123456"
	if err := s.AgregarDerechohabiente(ctx, emp, "PE", conyuge); err != nil {
		t.Fatal(err)
	}
	pend, _ = s.PendientesTRegistro(ctx, emp)
	if len(pend) != 1 || pend[0].Datos || len(pend[0].Derechohabientes) != 2 {
		t.Fatalf("dependants pending: %+v", pend)
	}
	files, _ = s.ArchivosTRegistro(ctx, "20101710913", "0000", day("2026-11-10"), pend)
	alta := string(files["RD_20101710913_10112026_ALTA.TXT"])
	if strings.Count(alta, "\r\n") != 2 || !strings.Contains(alta, "01|12345678|01|71234567||01/03/2018|PE") {
		t.Errorf("dependants file:\n%s", alta)
	}
	// the minor lives with the worker: address 1 is the worker's
	if lineas := strings.Split(alta, "\r\n"); len(strings.Split(lineas[0], "|")) != 47 || !strings.Contains(lineas[0], "|01|LOS OLIVOS|123|") {
		t.Errorf("dependant line: %q", lineas[0])
	}
	marcar(t, s, ctx, emp, pend)
	dhs, _ := s.Derechohabientes(ctx, emp, w.ID)
	if err := s.BajaDerechohabiente(ctx, emp, "PE", w.ID, dhs[1].ID, day("2026-12-31"), "04"); err != nil {
		t.Fatal(err)
	}
	pend, _ = s.PendientesTRegistro(ctx, emp)
	files, _ = s.ArchivosTRegistro(ctx, "20101710913", "0000", day("2027-01-05"), pend)
	if baja := string(files["RD_20101710913_05012027_BAJA.TXT"]); baja != "01|12345678|01|41234567||01/01/1991|ROJAS||ANA|02|31/12/2026|04|\r\n" {
		t.Errorf("removal file: %q", baja)
	}
	marcar(t, s, ctx, emp, pend)

	// termination: undone while not reported, final once reported
	if err := s.Cesar(ctx, emp, "PE", w.ID, day("2027-01-31"), "01"); err != nil {
		t.Fatal(err)
	}
	if err := s.AnularCese(ctx, emp, w.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.Cesar(ctx, emp, "PE", w.ID, day("2027-01-31"), "01"); err != nil {
		t.Fatal(err)
	}
	pend, _ = s.PendientesTRegistro(ctx, emp)
	files, _ = s.ArchivosTRegistro(ctx, "20101710913", "0000", day("2027-02-01"), pend)
	if _, ok := files["RP_20101710913.ide"]; ok {
		t.Error("personal data sent for a termination")
	}
	if per := string(files["RP_20101710913.per"]); !strings.Contains(per, "01|12345678||1|1|02/11/2026|31/01/2027|01||\r\n") {
		t.Errorf("termination period:\n%s", per)
	}
	marcar(t, s, ctx, emp, pend)
	if err := s.AnularCese(ctx, emp, w.ID); err == nil {
		t.Error("a reported termination was undone")
	}
	var activo bool
	s.pool.QueryRow(ctx, `SELECT activo FROM anexos WHERE empresa_id=$1 AND tipo='T' AND codigo='12345678'`, emp).Scan(&activo)
	if !activo {
		t.Error("the annex of a former worker was closed before its settlement")
	}
	if list, _ := s.Trabajadores(ctx, emp, Filtro{Estado: "cesados"}); len(list) != 1 || list[0].ID != w.ID {
		t.Errorf("former workers: %+v", list)
	}
}

func marcar(t *testing.T, s *Service, ctx context.Context, emp int, pend []Pendiente) {
	t.Helper()
	var ts, ps, ds []int64
	for _, p := range pend {
		ts = append(ts, p.ID)
		for _, x := range p.Periodos {
			ps = append(ps, x.ID)
		}
		for _, d := range p.Derechohabientes {
			ds = append(ds, d.ID)
		}
	}
	if err := s.MarcarInformado(ctx, emp, time.Now(), ts, ps, ds); err != nil {
		t.Fatal(err)
	}
}

func TestConfig(t *testing.T) {
	s, _, ctx, emp := setup(t)
	c, err := s.Config(ctx, emp)
	if err != nil {
		t.Fatal(err)
	}
	if c.Guardada || c.CtaRemuneraciones != "621101" || c.CtaCTSPagar != "415101" || c.CtaAFPPagar != "" {
		t.Errorf("suggested: %+v", c)
	}
	c.CtaAFPPagar = "4031"
	if err := s.GuardarConfig(ctx, emp, "PE", c); err == nil || !strings.Contains(err.Error(), "407") {
		t.Errorf("AFP account outside 407: %v", err)
	}
	c.CtaAFPPagar, c.Regimen = "", "99"
	if err := s.GuardarConfig(ctx, emp, "PE", c); err == nil {
		t.Error("regime without benefits accepted")
	}
	c.Regimen = "17"
	if err := s.GuardarConfig(ctx, emp, "PE", c); err != nil {
		t.Fatal(err)
	}
	if c, _ := s.Config(ctx, emp); !c.Guardada || c.Regimen != "17" {
		t.Errorf("saved: %+v", c)
	}
}

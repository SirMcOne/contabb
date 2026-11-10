package planilla

import (
	"testing"
	"time"

	"contabb/internal/money"
)

func amt(s string) money.Amount { a, _ := money.ParseAmount(s); return a }

// leyPrueba holds the values in force in November 2026.
func leyPrueba() Ley {
	return Ley{UIT: amt("5500"), RMV: amt("1230"), EsSalud: rate("9"), ONP: rate("13"), AsigFamiliar: rate("10"), Extra25: rate("25"),
		Extra35: rate("35"), BonifEsSalud: rate("9"), BonifEPS: rate("6.75"), DeduccionUIT: rate("7"),
		AFP: map[string]AFP{"24": {Codigo: "24", Aporte: rate("10"), Prima: rate("1.37"), ComisionFlujo: rate("1.6"), Tope: amt("12732.70")}},
		Quinta: []Tramo{{HastaUIT: rate("5"), Tasa: rate("8")}, {HastaUIT: rate("20"), Tasa: rate("14")}, {HastaUIT: rate("35"), Tasa: rate("17")},
			{HastaUIT: rate("45"), Tasa: rate("20")}, {Tasa: rate("30")}}}
}

var general = Regimen{Codigo: "01", Gratificacion: rate("1"), CTSDias: 30, VacacionesDias: 30, AsignacionFamiliar: true,
	IndemnizacionDias: 45, IndemnizacionTope: 360}

func montos(r Resultado) map[string]string {
	out := map[string]string{}
	for _, l := range r.Lineas {
		out[l.Concepto] = l.Monto.String()
	}
	return out
}

func iguales(t *testing.T, caso string, got, want map[string]string) {
	t.Helper()
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: %s = %q, want %q (all: %v)", caso, k, got[k], v, got)
		}
	}
	for k := range got {
		if _, ok := want[k]; !ok {
			t.Errorf("%s: unexpected %s = %s", caso, k, got[k])
		}
	}
}

func TestDiasDelMes(t *testing.T) {
	for _, c := range []struct {
		ingreso, cese string
		anio, mes, n  int
	}{{"2025-01-10", "", 2026, 11, 30}, {"2025-01-10", "", 2026, 2, 30}, {"2026-11-16", "", 2026, 11, 15}, {"2026-02-15", "", 2026, 2, 14},
		{"2026-01-31", "", 2026, 1, 1}, {"2025-01-10", "2026-11-20", 2026, 11, 20}, {"2026-11-03", "2026-11-20", 2026, 11, 18},
		{"2026-12-01", "", 2026, 11, 0}, {"2025-01-10", "2026-10-31", 2026, 11, 0}} {
		var cese time.Time
		if c.cese != "" {
			cese = day(c.cese)
		}
		if n := DiasDelMes(day(c.ingreso), cese, c.anio, c.mes); n != c.n {
			t.Errorf("%s..%s in %d/%d: %d days, want %d", c.ingreso, c.cese, c.mes, c.anio, n, c.n)
		}
	}
}

func TestMensual(t *testing.T) {
	ley := leyPrueba()
	// AFP Prima on the flow commission, with family allowance; the year so
	// far: January to October and the July bonus with its 9 %
	w := Trabajador{FechaIngreso: day("2026-01-01"), FechaNac: day("1990-01-01"), Remuneracion: amt("2800"), AsignacionFamiliar: true,
		RegimenPensionario: "24", ComisionAFP: "flujo", RegimenSalud: "00", TipoContrato: "01"}
	prev := Acumulado{BaseQuinta: amt("32416.07"), Retenido: amt("176.89"), GratiJulio: true}
	r := CalcularMensual(w, general, ley, Seguros{}, 2026, 11, Tareo{}, prev)
	iguales(t, "AFP", montos(r), map[string]string{CBasico: "2800.00", CAsigFamiliar: "123.00", CAFPAporte: "292.30", CAFPPrima: "40.05",
		CAFPComision: "46.77", CQuinta: "14.74", CEsSalud: "263.07"})
	if r.Neto() != amt("2529.14") || r.Dias != 30 || r.Horas != 240 || r.BasePension != amt("2923") {
		t.Errorf("neto %s, days %d, hours %d, base %s", r.Neto(), r.Dias, r.Horas, r.BasePension)
	}

	// a turning 65 stops paying the premium
	w.FechaNac = day("1961-05-01")
	if r := CalcularMensual(w, general, ley, Seguros{}, 2026, 11, Tareo{}, prev); r.Monto(CAFPPrima) != 0 {
		t.Errorf("premium past 65: %s", r.Monto(CAFPPrima))
	}

	// ONP, with absences, vacations, overtime, lateness and an advance
	o := Trabajador{FechaIngreso: day("2025-01-01"), FechaNac: day("1990-01-01"), Remuneracion: amt("1500"), RegimenPensionario: "02",
		RegimenSalud: "00", TipoContrato: "01"}
	td := Tareo{Faltas: 2, Vacaciones: 5, Extra25: amt("2"), Extra35: amt("1.5"), TardanzaMinutos: 30, Adelanto: amt("100")}
	r = CalcularMensual(o, general, ley, Seguros{}, 2026, 11, td, Acumulado{})
	iguales(t, "ONP", montos(r), map[string]string{CBasico: "1150.00", CVacacional: "250.00", CExtra25: "15.63", CExtra35: "12.66",
		CTardanza: "3.13", CAdelanto: "100.00", CONP: "185.27", CEsSalud: "128.26"})
	if r.Dias != 28 || r.Horas != 184 || r.Suspensiones["07"] != 2 || r.Suspensiones["23"] != 5 {
		t.Errorf("days %d, hours %d, suspensions %v", r.Dias, r.Horas, r.Suspensiones)
	}

	// EsSalud on the minimum wage when a full month pays less; none with SIS
	o.Remuneracion, o.TipoContrato = amt("1000"), "02"
	if r := CalcularMensual(o, general, ley, Seguros{}, 2026, 11, Tareo{}, Acumulado{}); r.Monto(CEsSalud) != amt("90") {
		t.Errorf("part-time EsSalud: %s", r.Monto(CEsSalud))
	}
	o.TipoContrato = "01"
	if r := CalcularMensual(o, general, ley, Seguros{}, 2026, 11, Tareo{}, Acumulado{}); r.Monto(CEsSalud) != amt("110.70") {
		t.Errorf("minimum EsSalud: %s", r.Monto(CEsSalud))
	}
	o.RegimenSalud = "21"
	if r := CalcularMensual(o, general, ley, Seguros{}, 2026, 11, Tareo{}, Acumulado{}); r.Monto(CEsSalud) != 0 {
		t.Errorf("EsSalud with SIS: %s", r.Monto(CEsSalud))
	}

	// a holiday worked pays the day twice more; SCTR, Vida Ley and SENATI
	// fall on the employer, on the month's pay
	riesgo := Trabajador{FechaIngreso: day("2025-01-01"), FechaNac: day("1990-01-01"), Remuneracion: amt("3000"), RegimenPensionario: "02",
		RegimenSalud: "00", TipoContrato: "01", SCTRSalud: "1", SCTRPension: "1"}
	seg := Seguros{SCTRSalud: rate("1.23"), SCTRPension: rate("1.07"), VidaLey: rate("0.53"), Senati: true}
	ley.Senati = rate("0.75")
	iguales(t, "holiday and contributions", montos(CalcularMensual(riesgo, general, ley, seg, 2026, 11, Tareo{Feriados: 1}, Acumulado{})),
		map[string]string{CBasico: "3000.00", CFeriado: "200.00", CONP: "416.00", CSCTRSalud: "39.36", CSCTRPension: "34.24",
			CVidaLey: "16.96", CSenati: "24.00", CEsSalud: "288.00"})
	riesgo.SCTRSalud, riesgo.SCTRPension = "2", "0"
	seg.Senati = false
	iguales(t, "SCTR with an EPS", montos(CalcularMensual(riesgo, general, ley, seg, 2026, 11, Tareo{}, Acumulado{})),
		map[string]string{CBasico: "3000.00", CONP: "390.00", CSCTREPS: "36.90", CVidaLey: "15.90", CEsSalud: "270.00"})
}

func TestQuinta(t *testing.T) {
	ley := leyPrueba()
	if got := Escala(ley, porRate(ley.UIT, rate("50"))); got != amt("47025") {
		t.Errorf("scale on 50 UIT: %s", got)
	}
	// January takes a twelfth; April the rest over 9; December regularises
	fija := amt("10000")
	ene, _ := Quinta(ley, 1, fija, fija, Acumulado{}, amt("21800"))
	// 10000 × 12 + 21800 = 141800; − 38500 = 103300; tax 2200 + 11550 + (103300 − 110000 < 0 → in the 14 % bracket)
	if want := parte(amt("2200")+porc(amt("103300")-amt("27500"), rate("14")), 1, 12); ene != want {
		t.Errorf("January: %s, want %s", ene, want)
	}
	abr, _ := Quinta(ley, 4, fija, fija, Acumulado{BaseQuinta: amt("30000"), Retenido: ene * 3}, amt("21800"))
	imp := amt("2200") + porc(amt("103300")-amt("27500"), rate("14"))
	if want := parte(imp-ene*3, 1, 9); abr != want {
		t.Errorf("April: %s, want %s", abr, want)
	}
	dic, _ := Quinta(ley, 12, fija, fija, Acumulado{BaseQuinta: amt("131800"), Retenido: imp - amt("100"), GratiJulio: true, GratiDic: true}, 0)
	if dic != amt("100") {
		t.Errorf("December: %s", dic)
	}
	if r, _ := Quinta(ley, 6, amt("2000"), amt("2000"), Acumulado{}, 0); r != 0 {
		t.Errorf("under 7 UIT: %s", r)
	}
}

func TestBeneficios(t *testing.T) {
	ley := leyPrueba()
	w := Trabajador{FechaIngreso: day("2026-01-01"), Remuneracion: amt("2800"), AsignacionFamiliar: true, RegimenSalud: "00"}
	iguales(t, "July bonus", montos(CalcularGratificacion(w, general, ley, 2026, 6, 0, false, 12, 0)),
		map[string]string{CGratificacion: "2923.00", CBonifExtra: "263.07"})
	w.RegimenSalud = "01"
	iguales(t, "bonus with EPS", montos(CalcularGratificacion(w, general, ley, 2026, 6, 0, false, 12, 0)),
		map[string]string{CGratificacion: "2923.00", CBonifExtra: "197.30"})
	w.RegimenSalud = "00"
	w.FechaIngreso = day("2026-03-15")
	pequena := Regimen{Gratificacion: rate("0.5"), CTSDias: 15, VacacionesDias: 15}
	iguales(t, "small company, 3 months", montos(CalcularGratificacion(w, pequena, ley, 2026, 6, 0, false, 12, 0)),
		map[string]string{CGratiTrunca: "730.75", CBonifExtraProp: "65.77"})
	if r := CalcularGratificacion(w, Regimen{}, ley, 2026, 6, 0, false, 12, 0); len(r.Lineas) != 0 {
		t.Errorf("micro company bonus: %v", r.Lineas)
	}

	// CTS of November: May to October, a sixth of the July bonus
	w.FechaIngreso = day("2026-01-01")
	desde, hasta := PeriodoCTS(2026, 11)
	iguales(t, "CTS", montos(CalcularCTS(w, general, ley, desde, hasta, amt("2923"), 0, false, 0)), map[string]string{CCTS: "1705.09"})

	// regular variable pay (300 a month on average) enters both
	iguales(t, "bonus with variable pay", montos(CalcularGratificacion(w, general, ley, 2026, 6, 0, false, 12, amt("300"))),
		map[string]string{CGratificacion: "3223.00", CBonifExtra: "290.07"})
	iguales(t, "CTS with variable pay", montos(CalcularCTS(w, general, ley, desde, hasta, amt("2923"), 0, false, amt("300"))),
		map[string]string{CCTS: "1855.09"})
	if d, h := PeriodoCTS(2026, 5); d != day("2025-11-01") || h != day("2026-04-30") {
		t.Errorf("May period: %v %v", d, h)
	}

	// final settlement of an unfair dismissal after two years and five months
	l := Trabajador{FechaIngreso: day("2024-03-01"), FechaCese: day("2026-08-20"), FechaNac: day("1990-01-01"), Remuneracion: amt("3000"),
		RegimenPensionario: "02", RegimenSalud: "00"}
	rec := RecordVacacional(l, general, l.FechaCese, 30)
	if rec.Anios != 2 || rec.Ganados != 60 || rec.Pendientes != 30 || rec.MesesTruncos != 5 || rec.DiasTruncos != 20 {
		t.Errorf("record: %+v", rec)
	}
	ind := Indemnizacion(l, general, ley)
	if ind != amt("11125") {
		t.Errorf("severance: %s", ind)
	}
	iguales(t, "settlement", montos(CalcularLiquidacion(l, general, ley, rec, amt("3000"), 0, 0, ind, Acumulado{}, 0, 0)),
		map[string]string{CCTS: "1069.44", CGratiTrunca: "500.00", CBonifExtraProp: "45.00", CVacacional: "3000.00", CVacTruncas: "1416.67",
			CIndemnizacion: "11125.00", CONP: "574.17", CEsSalud: "397.50"})

	// monthly provisions of a whole month in the general regime
	p := CalcularProvision(w, general, ley, 2026, 11)
	if p.Gratificacion != amt("531.02") || p.CTS != amt("284.18") || p.Vacaciones != amt("243.58") {
		t.Errorf("provision: %+v", p)
	}
}

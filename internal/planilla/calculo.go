package planilla

import (
	"fmt"
	"time"

	"contabb/internal/money"
)

// The calculation is pure: it takes the worker, their regime, the legal
// values in force and what happened in the period, and returns the pay
// slip's lines. Amounts are in soles with 2 decimals, rounded half away
// from zero at each line, as a pay slip shows them.

// Concepts of table 22 the payroll uses.
const (
	CBasico         = "0121"
	CAsigFamiliar   = "0201"
	CExtra25        = "0105"
	CExtra35        = "0106"
	CVacacional     = "0118"
	CVacTruncas     = "0114"
	CBonificacion   = "0306"
	CMovilidad      = "0909"
	CSubsidioMat    = "0915"
	CSubsidioInc    = "0916"
	CGratificacion  = "0401"
	CGratiTrunca    = "0407"
	CBonifExtra     = "0312"
	CBonifExtraProp = "0313"
	CCTS            = "0904"
	CIndemnizacion  = "0501"
	CAdelanto       = "0701"
	CTardanza       = "0704"
	COtrosDesc      = "0706"
	CQuinta         = "0605"
	CONP            = "0607"
	CAFPAporte      = "0608"
	CAFPPrima       = "0606"
	CAFPComision    = "0601"
	CEsSalud        = "0804"
	CFeriado        = "0107"
	CSCTRSalud      = "0806"
	CSCTREPS        = "0810"
	CSCTRPension    = "0805"
	CVidaLey        = "0803"
	CSenati         = "0807"
)

// Line classes.
const (
	Ingreso   = "ingreso"
	Descuento = "descuento"
	Aporte    = "aporte" // the employer's
)

// Linea is a line of a pay slip.
type Linea struct {
	Concepto, Nombre, Clase string
	Monto                   money.Amount
}

// Resultado is a worker's pay slip in a run.
type Resultado struct {
	Dias, Horas  int
	Lineas       []Linea
	BasePension  money.Amount
	BaseEssalud  money.Amount
	BaseQuinta   money.Amount
	Detalle      []string
	Suspensiones map[string]int // table 21 type -> days, for the PLAME
}

func (r *Resultado) add(concepto, nombre, clase string, monto money.Amount) {
	if monto > 0 {
		r.Lineas = append(r.Lineas, Linea{concepto, nombre, clase, monto})
	}
}

func (r *Resultado) nota(format string, a ...any) {
	r.Detalle = append(r.Detalle, fmt.Sprintf(format, a...))
}

// Total sums the lines of a class.
func (r Resultado) Total(clase string) money.Amount {
	var t money.Amount
	for _, l := range r.Lineas {
		if l.Clase == clase {
			t += l.Monto
		}
	}
	return t
}

// Monto is a concept's amount (0 when absent).
func (r Resultado) Monto(concepto string) money.Amount {
	var t money.Amount
	for _, l := range r.Lineas {
		if l.Concepto == concepto {
			t += l.Monto
		}
	}
	return t
}

func (r Resultado) Neto() money.Amount { return r.Total(Ingreso) - r.Total(Descuento) }

// Ley holds the legal values the calculation reads, as of the period.
type Ley struct {
	UIT, RMV                   money.Amount
	EsSalud, ONP, AsigFamiliar money.Rate // %
	Extra25, Extra35           money.Rate // % surcharge
	BonifEsSalud, BonifEPS     money.Rate // % of the bonus
	DeduccionUIT               money.Rate // UIT deducted from employment income
	Senati                     money.Rate // %, industrial activities
	AFP                        map[string]AFP
	Quinta                     []Tramo
}

func leyDe(l Legislacion) Ley {
	monto := func(clave string) money.Amount { return money.Amount(div(int64(l.Valor(clave)), 10_000)) }
	ley := Ley{UIT: monto("uit"), RMV: monto("rmv"), EsSalud: l.Valor("essalud"), ONP: l.Valor("onp"),
		AsigFamiliar: l.Valor("asignacion_familiar"), Extra25: l.Valor("sobretiempo_25"), Extra35: l.Valor("sobretiempo_35"),
		BonifEsSalud: l.Valor("bonificacion_essalud"), BonifEPS: l.Valor("bonificacion_eps"),
		DeduccionUIT: l.Valor("quinta_deduccion_uit"), Senati: l.Valor("senati"), AFP: map[string]AFP{}, Quinta: l.Quinta}
	for _, a := range l.AFP {
		ley.AFP[a.Codigo] = a
	}
	return ley
}

// div divides rounding half away from zero.
func div(n, d int64) int64 {
	if d < 0 {
		n, d = -n, -d
	}
	if n >= 0 {
		return (n + d/2) / d
	}
	return -((-n + d/2) / d)
}

// porc is a times r percent.
func porc(a money.Amount, r money.Rate) money.Amount {
	return money.Amount(div(int64(a)*int64(r), 100_000_000))
}

// parte is a times num / den.
func parte(a money.Amount, num, den int64) money.Amount {
	if den == 0 {
		return 0
	}
	return money.Amount(div(int64(a)*num, den))
}

// porRate is a times r (a plain factor such as 0.5).
func porRate(a money.Amount, r money.Rate) money.Amount {
	return money.Amount(div(int64(a)*int64(r), 1_000_000))
}

func finMes(anio, mes int) time.Time {
	return time.Date(anio, time.Month(mes)+1, 0, 0, 0, 0, 0, time.UTC)
}

// DiasDelMes counts a worker's paid days in a month: a whole month is 30
// days whatever its length; a month the worker joins or leaves counts its
// calendar days from the hiring date to the termination date, at most 30.
func DiasDelMes(ingreso, cese time.Time, anio, mes int) int {
	ini, fin := time.Date(anio, time.Month(mes), 1, 0, 0, 0, 0, time.UTC), finMes(anio, mes)
	if ingreso.After(fin) || !cese.IsZero() && cese.Before(ini) {
		return 0
	}
	desde, hasta := ini, fin
	if ingreso.After(ini) {
		desde = ingreso
	}
	if !cese.IsZero() && cese.Before(fin) {
		hasta = cese
	}
	if desde.Equal(ini) && hasta.Equal(fin) {
		return 30
	}
	return min(int(hasta.Sub(desde).Hours()/24)+1, 30)
}

// Tareo is a worker's month: days not worked by kind and variable amounts.
type Tareo struct {
	TrabajadorID                                        int64
	Faltas, Vacaciones, DescansoMedico                  int
	Incapacidad, Maternidad, SinGoce, ConGoce           int
	Extra25, Extra35                                    money.Amount // hours, 2 decimals
	TardanzaMinutos                                     int
	Feriados                                            int // holidays or rest days worked without a day off in exchange
	Bonificacion, Movilidad, Subsidio, Adelanto, OtrosD money.Amount
}

// Acumulado is a worker's year so far, before the run being calculated.
type Acumulado struct {
	BaseQuinta, Retenido money.Amount
	GratiJulio, GratiDic bool // the bonus of that month was already paid this year
}

func esEPS(t Trabajador) bool {
	return t.RegimenSalud == saludConEPS1 || t.RegimenSalud == saludConEPS2
}

// edad is the worker's age on a date.
func edad(nac, al time.Time) int {
	n := al.Year() - nac.Year()
	if al.YearDay() < nac.YearDay() {
		n--
	}
	return n
}

// asignacion is the family allowance of a month.
func asignacion(t Trabajador, ley Ley) money.Amount {
	if !t.AsignacionFamiliar {
		return 0
	}
	return porc(ley.RMV, ley.AsigFamiliar)
}

// CalcularMensual is a worker's monthly pay: basic pay for the days paid,
// family allowance, overtime, vacation pay, bonus, transport and subsidy;
// pension (ONP or AFP), income tax withheld and the employer's EsSalud.
// Seguros are the company's contributions set by its policies: SCTR
// health and pension rates, Vida Ley rate (in %) and whether it pays SENATI.
type Seguros struct {
	SCTRSalud, SCTRPension, VidaLey money.Rate
	Senati                          bool
}

func CalcularMensual(t Trabajador, g Regimen, ley Ley, seg Seguros, anio, mes int, td Tareo, prev Acumulado) Resultado {
	var r Resultado
	dp := DiasDelMes(t.FechaIngreso, t.FechaCese, anio, mes)
	if dp == 0 {
		return r
	}
	sinPago := min(td.Faltas+td.SinGoce+td.Incapacidad+td.Maternidad, dp)
	vac := min(td.Vacaciones, dp-sinPago)
	dias := dp - sinPago - vac
	r.Dias = dias + vac
	r.Horas = 8 * max(dias-td.DescansoMedico-td.ConGoce, 0)
	r.Suspensiones = map[string]int{}
	for tipo, n := range map[string]int{"07": td.Faltas, "23": vac, "20": td.DescansoMedico, "21": td.Incapacidad, "22": td.Maternidad,
		"05": td.SinGoce, "26": td.ConGoce} {
		if n > 0 {
			r.Suspensiones[tipo] = n
		}
	}

	rem := t.Remuneracion
	basico := parte(rem, int64(dias), 30)
	vacacional := parte(rem, int64(vac), 30)
	asig := asignacion(t, ley)
	hora := parte(rem+asig, 1, 240) // a day of 8 hours, a month of 30 days
	extra25 := money.Amount(div(int64(hora)*int64(td.Extra25)*int64(100_000_000+int64(ley.Extra25)), 100*100_000_000))
	extra35 := money.Amount(div(int64(hora)*int64(td.Extra35)*int64(100_000_000+int64(ley.Extra35)), 100*100_000_000))
	tardanza := parte(hora, int64(td.TardanzaMinutos), 60)

	r.add(CBasico, "Remuneración básica", Ingreso, basico)
	r.add(CAsigFamiliar, "Asignación familiar", Ingreso, asig)
	r.add(CExtra25, "Horas extra al 25 %", Ingreso, extra25)
	r.add(CExtra35, "Horas extra al 35 %", Ingreso, extra35)
	r.add(CVacacional, "Remuneración vacacional", Ingreso, vacacional)
	feriado := parte(rem+asig, 2*int64(td.Feriados), 30) // the day is in the salary; it adds 100 % twice
	r.add(CFeriado, "Trabajo en feriado o día de descanso", Ingreso, feriado)
	r.add(CBonificacion, "Bonificación", Ingreso, td.Bonificacion)
	r.add(CMovilidad, "Movilidad supeditada a la asistencia", Ingreso, td.Movilidad)
	sub := CSubsidioInc
	if td.Maternidad > 0 {
		sub = CSubsidioMat
	}
	r.add(sub, "Subsidio (por cuenta de EsSalud)", Ingreso, td.Subsidio)
	r.nota("%d días pagados de %d: %d por remuneración básica y %d de vacaciones; %d sin pago.", r.Dias, dp, dias, vac, sinPago)

	remunerativo := basico + asig + extra25 + extra35 + feriado + vacacional + td.Bonificacion - tardanza
	r.BasePension, r.BaseQuinta = remunerativo, remunerativo
	r.add(CTardanza, "Tardanzas", Descuento, tardanza)
	r.add(CAdelanto, "Adelanto", Descuento, td.Adelanto)
	r.add(COtrosDesc, "Otros descuentos", Descuento, td.OtrosD)

	pension(&r, t, ley, anio, mes)
	if !t.QuintaExonerada {
		futuras := gratisFuturas(t, g, ley, anio, mes, prev)
		ret, nota := Quinta(ley, mes, rem+asig, remunerativo, prev, futuras)
		r.add(CQuinta, "Renta de quinta categoría", Descuento, ret)
		r.nota("%s", nota)
	}

	aportesSeguros(&r, t, ley, seg, remunerativo)

	// EsSalud: at least the minimum wage for a whole month of full-time work
	if t.RegimenSalud != saludSIS {
		base := remunerativo
		if dp == 30 && sinPago == 0 && t.TipoContrato != contratoParcial && base < ley.RMV {
			base = ley.RMV
			r.nota("EsSalud sobre la remuneración mínima (S/ %s).", ley.RMV.Display())
		}
		r.BaseEssalud = base
		r.add(CEsSalud, "EsSalud (empleador)", Aporte, porc(base, ley.EsSalud))
	}
	return r
}

// aportesSeguros adds the employer's SCTR (for workers in risk
// activities), Vida Ley and SENATI on the month's pay.
func aportesSeguros(r *Resultado, t Trabajador, ley Ley, seg Seguros, base money.Amount) {
	if base <= 0 {
		return
	}
	switch t.SCTRSalud {
	case "1":
		r.add(CSCTRSalud, "SCTR salud (EsSalud)", Aporte, porc(base, seg.SCTRSalud))
	case "2":
		r.add(CSCTREPS, "SCTR salud (EPS)", Aporte, porc(base, seg.SCTRSalud))
	}
	if t.SCTRPension == "1" || t.SCTRPension == "2" {
		r.add(CSCTRPension, "SCTR pensión", Aporte, porc(base, seg.SCTRPension))
	}
	r.add(CVidaLey, "Seguro Vida Ley", Aporte, porc(base, seg.VidaLey))
	if seg.Senati {
		r.add(CSenati, "SENATI", Aporte, porc(base, ley.Senati))
	}
}

// pension withholds the worker's pension contribution on r.BasePension.
func pension(r *Resultado, t Trabajador, ley Ley, anio, mes int) {
	base := r.BasePension
	switch {
	case base <= 0:
	case t.RegimenPensionario == "02":
		r.add(CONP, "ONP", Descuento, porc(base, ley.ONP))
	case EsAFP(t.RegimenPensionario):
		a, ok := ley.AFP[t.RegimenPensionario]
		if !ok {
			r.nota("Sin tasas vigentes de la AFP %s: no se calculó el aporte.", t.RegimenPensionario)
			return
		}
		r.add(CAFPAporte, "AFP aporte obligatorio", Descuento, porc(base, a.Aporte))
		if edad(t.FechaNac, finMes(anio, mes)) < 65 {
			r.add(CAFPPrima, "AFP prima de seguro", Descuento, porc(min(base, a.Tope), a.Prima))
		}
		comision := a.ComisionFlujo
		if t.ComisionAFP == "mixta" {
			comision = a.ComisionMixta
		}
		r.add(CAFPComision, "AFP comisión", Descuento, porc(base, comision))
	}
}

// mesesSemestre counts the whole months a worker is employed in the
// semester ending in month hasta (6 or 12), up to the end of month tope.
func mesesSemestre(t Trabajador, anio, hasta, tope int) int {
	n := 0
	for m := hasta - 5; m <= min(hasta, tope); m++ {
		ini, fin := time.Date(anio, time.Month(m), 1, 0, 0, 0, 0, time.UTC), finMes(anio, m)
		if !t.FechaIngreso.After(ini) && (t.FechaCese.IsZero() || !t.FechaCese.Before(fin)) {
			n++
		}
	}
	return n
}

// gratisFuturas estimates the bonuses still to be paid this year, for the
// income tax projection.
func gratisFuturas(t Trabajador, g Regimen, ley Ley, anio, mes int, prev Acumulado) money.Amount {
	if g.Gratificacion == 0 {
		return 0
	}
	rc := t.Remuneracion + asignacion(t, ley)
	bonif := ley.BonifEsSalud
	if esEPS(t) {
		bonif = ley.BonifEPS
	}
	var total money.Amount
	for _, x := range []struct {
		hasta  int
		pagada bool
	}{{6, prev.GratiJulio}, {12, prev.GratiDic}} {
		if x.pagada || mes > x.hasta+1 {
			continue
		}
		n := mesesSemestre(t, anio, x.hasta, 12)
		gr := parte(porRate(rc, g.Gratificacion), int64(n), 6)
		total += gr + porc(gr, bonif)
	}
	return total
}

// Quinta is the income tax to withhold in month mes (art. 40 of the
// regulation): the year's income is projected (paid so far, this month,
// the fixed pay for the months left and the bonuses to come), less the
// deduction in UIT; the scale gives the year's tax, and the month takes
// its share of what has not been withheld yet.
func Quinta(ley Ley, mes int, fija, delMes money.Amount, prev Acumulado, futuras money.Amount) (money.Amount, string) {
	bruta := prev.BaseQuinta + delMes + fija*money.Amount(12-mes) + futuras
	deduccion := porRate(ley.UIT, ley.DeduccionUIT)
	neta := bruta - deduccion
	if neta <= 0 {
		return 0, fmt.Sprintf("Quinta categoría: renta anual proyectada S/ %s, no supera la deducción de S/ %s.", bruta.Display(),
			deduccion.Display())
	}
	impuesto := Escala(ley, neta)
	var ret money.Amount
	switch {
	case mes <= 3:
		ret = parte(impuesto, 1, 12)
	case mes == 4:
		ret = parte(impuesto-prev.Retenido, 1, 9)
	case mes <= 7:
		ret = parte(impuesto-prev.Retenido, 1, 8)
	case mes == 8:
		ret = parte(impuesto-prev.Retenido, 1, 5)
	case mes <= 11:
		ret = parte(impuesto-prev.Retenido, 1, 4)
	default:
		ret = impuesto - prev.Retenido
	}
	ret = max(ret, 0)
	return ret, fmt.Sprintf("Quinta categoría: renta anual proyectada S/ %s, renta neta S/ %s, impuesto anual S/ %s, ya retenido S/ %s.",
		bruta.Display(), neta.Display(), impuesto.Display(), prev.Retenido.Display())
}

// Escala applies the income tax brackets (in UIT) to a net income.
func Escala(ley Ley, neta money.Amount) money.Amount {
	var impuesto, desde money.Amount
	for _, t := range ley.Quinta {
		hasta := porRate(ley.UIT, t.HastaUIT)
		if t.HastaUIT == 0 || neta < hasta {
			return impuesto + porc(neta-desde, t.Tasa)
		}
		impuesto += porc(hasta-desde, t.Tasa)
		desde = hasta
	}
	return impuesto
}

// CalcularGratificacion is the July (hasta 6) or December (hasta 12)
// bonus: a salary times the regime's factor for each whole month of the
// semester, less 1/180 of it for each unjustified absence, plus the
// extraordinary bonus of Ley 30334 (EsSalud's rate, or EPS's). It bears no
// pension, EsSalud or tax withholding.
// variables is the average of the regular variable pay of the semester.
func CalcularGratificacion(t Trabajador, g Regimen, ley Ley, anio, hasta, faltas int, trunca bool, tope int, variables money.Amount) Resultado {
	var r Resultado
	if g.Gratificacion == 0 {
		return r
	}
	n := mesesSemestre(t, anio, hasta, tope)
	if n == 0 {
		return r
	}
	rc := t.Remuneracion + asignacion(t, ley) + variables
	completa := porRate(rc, g.Gratificacion)
	gr := parte(completa, int64(n), 6) - parte(completa, int64(faltas), 180)
	if gr <= 0 {
		return r
	}
	bonif, nombreBonif := ley.BonifEsSalud, "Bonificación extraordinaria Ley 30334 (9 %)"
	if esEPS(t) {
		bonif, nombreBonif = ley.BonifEPS, "Bonificación extraordinaria Ley 30334 (6.75 %)"
	}
	cg, cb := CGratificacion, CBonifExtra
	if trunca || n < 6 {
		cg, cb = CGratiTrunca, CBonifExtraProp
	}
	r.add(cg, "Gratificación", Ingreso, gr)
	r.add(cb, nombreBonif, Ingreso, porc(gr, bonif))
	r.BaseQuinta = r.Total(Ingreso)
	r.nota("Gratificación: remuneración computable S/ %s%s × %s × %d/6 meses%s.", rc.Display(), promedioTexto(variables), tasaTexto(g.Gratificacion), n,
		map[bool]string{true: fmt.Sprintf(", menos %d faltas", faltas)}[faltas > 0])
	return r
}

// promedioTexto mentions the variable pay included, if any.
func promedioTexto(v money.Amount) string {
	if v == 0 {
		return ""
	}
	return fmt.Sprintf(" y promedio de remuneraciones variables S/ %s", v.Display())
}

func tasaTexto(r money.Rate) string {
	s := r.String()
	for s[len(s)-1] == '0' {
		s = s[:len(s)-1]
	}
	if s[len(s)-1] == '.' {
		s = s[:len(s)-1]
	}
	return s
}

// PeriodoCTS is the six-month period a CTS deposit covers: November to
// April (deposit in May) or May to October (deposit in November).
func PeriodoCTS(anio, mesDeposito int) (desde, hasta time.Time) {
	if mesDeposito == 5 {
		return time.Date(anio-1, 11, 1, 0, 0, 0, 0, time.UTC), finMes(anio, 4)
	}
	return time.Date(anio, 5, 1, 0, 0, 0, 0, time.UTC), finMes(anio, 10)
}

// tiempo counts whole months and remaining days from desde to hasta, both
// included (30-day months).
func tiempo(desde, hasta time.Time) (meses, dias int) {
	if hasta.Before(desde) {
		return 0, 0
	}
	fin := hasta.AddDate(0, 0, 1)
	meses = (fin.Year()-desde.Year())*12 + int(fin.Month()) - int(desde.Month())
	if fin.Day() < desde.Day() {
		meses--
	}
	ancla := desde.AddDate(0, meses, 0)
	dias = int(fin.Sub(ancla).Hours() / 24)
	return meses, min(dias, 29)
}

// CalcularCTS is the CTS for the period desde..hasta (cut at the hiring
// and termination dates): the computable pay (salary, family allowance and
// a sixth of the bonus received in the period) times the regime's days a
// year over 360 for each month, less unjustified absences.
func CalcularCTS(t Trabajador, g Regimen, ley Ley, desde, hasta time.Time, grati money.Amount, faltas int, trunca bool,
	variables money.Amount) Resultado {
	var r Resultado
	if g.CTSDias == 0 {
		return r
	}
	if t.FechaIngreso.After(desde) {
		desde = t.FechaIngreso
	}
	if !t.FechaCese.IsZero() && t.FechaCese.Before(hasta) {
		hasta = t.FechaCese
	}
	meses, dias := tiempo(desde, hasta)
	total := max(meses*30+dias-faltas, 0)
	if total == 0 {
		return r
	}
	rc := t.Remuneracion + asignacion(t, ley) + parte(grati, 1, 6) + variables
	cts := parte(rc, int64(g.CTSDias)*int64(total), 360*30)
	nombre := "Compensación por tiempo de servicios"
	if trunca {
		nombre = "CTS trunca"
	}
	r.add(CCTS, nombre, Ingreso, cts)
	r.nota("CTS: remuneración computable S/ %s (incluye 1/6 de gratificación S/ %s%s) × %d días/año ÷ 360 × %d meses y %d días%s.",
		rc.Display(), parte(grati, 1, 6).Display(), promedioTexto(variables), g.CTSDias, meses, dias,
		map[bool]string{true: fmt.Sprintf(", menos %d faltas", faltas)}[faltas > 0])
	return r
}

// Record is a worker's vacation record at a date.
type Record struct {
	Anios, Ganados, Gozados, Pendientes int
	MesesTruncos, DiasTruncos           int // since the last anniversary
}

// RecordVacacional counts the vacation days earned (regime days for each
// whole year of service), taken (before contabb and since) and pending,
// and the time since the last anniversary.
func RecordVacacional(t Trabajador, g Regimen, al time.Time, gozados int) Record {
	var r Record
	if al.Before(t.FechaIngreso) {
		return r
	}
	r.Anios = al.Year() - t.FechaIngreso.Year()
	aniv := t.FechaIngreso.AddDate(r.Anios, 0, 0)
	if aniv.After(al) {
		r.Anios--
		aniv = t.FechaIngreso.AddDate(r.Anios, 0, 0)
	}
	r.Ganados = r.Anios * g.VacacionesDias
	r.Gozados = gozados + t.VacacionesPrevias
	r.Pendientes = max(r.Ganados-r.Gozados, 0)
	r.MesesTruncos, r.DiasTruncos = tiempo(aniv, al)
	if r.MesesTruncos >= 12 {
		r.MesesTruncos, r.DiasTruncos = 0, 0
	}
	return r
}

// CalcularLiquidacion is the final settlement at termination: CTS since
// the last deposit period began, the semester's bonus, pending and
// truncated vacations and, for an unfair dismissal, the severance pay.
// Vacations bear pension and EsSalud; the rest does not.
func CalcularLiquidacion(t Trabajador, g Regimen, ley Ley, rec Record, gratiCTS money.Amount, faltasCTS, faltasSem int,
	indemnizacion money.Amount, prev Acumulado, varCTS, varSem money.Amount) Resultado {
	var r Resultado
	cese := t.FechaCese
	rc := t.Remuneracion + asignacion(t, ley)

	// CTS: from the start of the deposit period the termination falls in
	mesDep, anioDep := 11, cese.Year()
	if cese.Month() >= 11 {
		mesDep, anioDep = 5, cese.Year()+1
	} else if cese.Month() <= 4 {
		mesDep = 5
	}
	desde, hasta := PeriodoCTS(anioDep, mesDep)
	cts := CalcularCTS(t, g, ley, desde, hasta, gratiCTS, faltasCTS, true, varCTS)

	// bonus: the whole months of the semester up to the termination
	semFin := 6
	if cese.Month() > 6 {
		semFin = 12
	}
	topeMes := int(cese.Month())
	if cese.Before(finMes(cese.Year(), topeMes)) {
		topeMes--
	}
	grati := CalcularGratificacion(t, g, ley, cese.Year(), semFin, faltasSem, true, topeMes, varSem)

	r.Lineas = append(r.Lineas, cts.Lineas...)
	r.Lineas = append(r.Lineas, grati.Lineas...)
	r.Detalle = append(append(r.Detalle, cts.Detalle...), grati.Detalle...)

	diaVac := parte(rc, 1, 30)
	pendientes := parte(rc, int64(rec.Pendientes), 30)
	truncas := parte(rc, int64(g.VacacionesDias)*int64(rec.MesesTruncos*30+rec.DiasTruncos), 360*30)
	r.add(CVacacional, "Vacaciones pendientes", Ingreso, pendientes)
	r.add(CVacTruncas, "Vacaciones truncas", Ingreso, truncas)
	r.nota("Vacaciones: %d días pendientes y %d meses %d días truncos, con remuneración diaria S/ %s.", rec.Pendientes,
		rec.MesesTruncos, rec.DiasTruncos, diaVac.Display())
	r.add(CIndemnizacion, "Indemnización por despido", Ingreso, indemnizacion)

	r.BasePension = pendientes + truncas
	r.BaseEssalud = r.BasePension
	r.BaseQuinta = r.Total(Ingreso) - r.Monto(CCTS) - indemnizacion
	pension(&r, t, ley, cese.Year(), int(cese.Month()))
	if t.RegimenSalud != saludSIS {
		r.add(CEsSalud, "EsSalud (empleador)", Aporte, porc(r.BaseEssalud, ley.EsSalud))
	}
	return r
}

// Indemnizacion is the severance pay for an unfair dismissal: the regime's
// days of pay for each year of service (months and days in proportion),
// up to its cap.
func Indemnizacion(t Trabajador, g Regimen, ley Ley) money.Amount {
	if g.IndemnizacionDias == 0 {
		return 0
	}
	meses, dias := tiempo(t.FechaIngreso, t.FechaCese)
	diasPago := int64(g.IndemnizacionDias) * int64(meses*30+dias)
	monto := parte(t.Remuneracion+asignacion(t, ley), diasPago, 360*30)
	if g.IndemnizacionTope > 0 {
		monto = min(monto, parte(t.Remuneracion+asignacion(t, ley), int64(g.IndemnizacionTope), 30))
	}
	return monto
}

// Provision is a worker's monthly accrual of bonus (with its
// extraordinary bonus), CTS and vacations for the days of the month.
type Provision struct{ Gratificacion, CTS, Vacaciones money.Amount }

func CalcularProvision(t Trabajador, g Regimen, ley Ley, anio, mes int) Provision {
	dp := int64(DiasDelMes(t.FechaIngreso, t.FechaCese, anio, mes))
	rc := t.Remuneracion + asignacion(t, ley)
	grati := parte(porRate(rc, g.Gratificacion), dp, 6*30)
	bonif := ley.BonifEsSalud
	if esEPS(t) {
		bonif = ley.BonifEPS
	}
	return Provision{
		Gratificacion: grati + porc(grati, bonif),
		CTS:           parte(rc+parte(porRate(rc, g.Gratificacion), 1, 6), int64(g.CTSDias)*dp, 360*30),
		Vacaciones:    parte(rc, int64(g.VacacionesDias)*dp, 360*30),
	}
}

package asistencia

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"contabb/internal/money"
	"contabb/internal/planilla"
)

// States of a day.
const (
	Asistio    = "asistio"
	Tardanza   = "tardanza"
	Incompleto = "incompleto" // an entry without exit, or the other way
	Falta      = "falta"
	Descanso   = "descanso"
	Feriado    = "feriado"
	Trabajado  = "descanso_trabajado" // a rest day or holiday worked
	Fuera      = "fuera"              // not employed yet, or anymore
	SinHorario = "sin_horario"
)

var EstadosDia = []Opcion{{Asistio, "Asistió"}, {Tardanza, "Tardanza"}, {Incompleto, "Marcación incompleta"}, {Falta, "Falta"},
	{Descanso, "Descanso"}, {Feriado, "Feriado"}, {Trabajado, "Descanso o feriado trabajado"}, {Fuera, "—"}, {SinHorario, "Sin horario"},
	{"vacaciones", "Vacaciones"}, {"descanso_medico", "Descanso médico"}, {"maternidad", "Maternidad"}, {"con_goce", "Licencia con goce"},
	{"sin_goce", "Licencia sin goce"}}

func NombreEstadoDia(c string) string { return nombre(EstadosDia, c) }

// Dia is a worker's day worked out.
type Dia struct {
	Fecha            time.Time
	Turno            *Turno // expected hours; nil: not a working day
	Feriado          string // the holiday's name
	Entrada, Salida  time.Time
	Marcas           int
	Estado           string
	TardanzaMin      int
	TrabajadoMin     int
	ExtraMin         int // past the end of the shift, not approved yet
	ExtraAprobadaMin int
	Permiso          bool   // an approved permit excuses lateness and leaving early
	Justificacion    string // the approved request's motive
}

// EntradaHora and SalidaHora show the marks in Peru's time.
func (d Dia) EntradaHora() string { return hora(d.Entrada) }
func (d Dia) SalidaHora() string  { return hora(d.Salida) }

func hora(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.In(Peru).Format("15:04")
}

// Laborable tells a working day of the schedule, not a holiday.
func (d Dia) Laborable() bool { return d.Turno != nil && d.Feriado == "" }

// solicitud is an approved request, for the calculation.
type solicitud struct {
	tipo   string
	desde  time.Time
	hasta  time.Time
	motivo string
}

// Calcular works out a worker's days between two dates.
func (s *Service) Calcular(ctx context.Context, empresa int, trabajador int64, desde, hasta time.Time) ([]Dia, error) {
	t, err := s.Trabajador(ctx, empresa, trabajador)
	if err != nil {
		return nil, err
	}
	cfg, err := s.Config(ctx, empresa)
	if err != nil {
		return nil, err
	}
	var h *Horario
	if t.HorarioID != 0 {
		hh, err := s.Horario(ctx, empresa, t.HorarioID)
		if err != nil {
			return nil, err
		}
		h = &hh
	}
	feriados := map[time.Time]string{}
	rows, err := s.pool.Query(ctx, `SELECT fecha, descripcion FROM laboral_feriados WHERE pais='PE' AND fecha BETWEEN $1 AND $2`, desde, hasta)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var f time.Time
		var d string
		rows.Scan(&f, &d)
		feriados[f] = d
	}
	rows.Close()
	rows, err = s.pool.Query(ctx, `SELECT tipo, desde, hasta, motivo FROM asistencia_solicitudes WHERE empresa_id=$1 AND trabajador_id=$2
		AND estado='aprobada' AND tipo <> 'omision' AND desde <= $4 AND hasta >= $3 ORDER BY desde`, empresa, trabajador, desde, hasta)
	if err != nil {
		return nil, err
	}
	sols, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (solicitud, error) {
		var x solicitud
		return x, r.Scan(&x.tipo, &x.desde, &x.hasta, &x.motivo)
	})
	if err != nil {
		return nil, err
	}
	extras := map[time.Time]int{}
	rows, err = s.pool.Query(ctx, `SELECT fecha, minutos FROM asistencia_extras WHERE trabajador_id=$1 AND fecha BETWEEN $2 AND $3`,
		trabajador, desde, hasta)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var f time.Time
		var m int
		rows.Scan(&f, &m)
		extras[f] = m
	}
	rows.Close()
	marcas, err := s.Marcas(ctx, empresa, trabajador, desde, hasta)
	if err != nil {
		return nil, err
	}
	porDia := map[time.Time][]Marca{}
	for _, m := range marcas {
		if m.Vigente() {
			f := fechaLocal(m.Momento)
			porDia[f] = append(porDia[f], m)
		}
	}

	var dias []Dia
	for f := desde; !f.After(hasta); f = f.AddDate(0, 0, 1) {
		d := Dia{Fecha: f, Feriado: feriados[f], ExtraAprobadaMin: extras[f]}
		if h != nil {
			d.Turno = h.turnoDe(f)
		}
		ms := porDia[f]
		d.Marcas = len(ms)
		for _, m := range ms {
			if m.Tipo == "entrada" && d.Entrada.IsZero() {
				d.Entrada = m.Momento
			}
			if m.Tipo == "salida" {
				d.Salida = m.Momento
			}
		}
		if !d.Entrada.IsZero() && !d.Salida.IsZero() && d.Salida.After(d.Entrada) {
			d.TrabajadoMin = int(d.Salida.Sub(d.Entrada).Minutes())
			if h != nil && d.TrabajadoMin > 6*60 {
				d.TrabajadoMin -= h.Refrigerio
			}
		}
		var sol *solicitud
		for i := range sols {
			if !f.Before(sols[i].desde) && !f.After(sols[i].hasta) {
				sol = &sols[i]
				if sol.tipo != "permiso" {
					break
				}
			}
		}
		switch {
		case f.Before(t.Ingreso) || (t.Cese.Year() > 1 && f.After(t.Cese)):
			d.Estado = Fuera
		case sol != nil && sol.tipo != "permiso":
			d.Estado, d.Justificacion = sol.tipo, sol.motivo
		case h == nil:
			d.Estado = SinHorario
			if d.Marcas > 0 {
				d.Estado = Asistio
			}
		case !d.Laborable():
			d.Estado = Descanso
			if d.Feriado != "" {
				d.Estado = Feriado
			}
			if d.Marcas > 0 {
				d.Estado = Trabajado
			}
		case d.Marcas == 0:
			d.Estado = Falta
		default:
			d.Estado = Asistio
			if d.Entrada.IsZero() || d.Salida.IsZero() {
				d.Estado = Incompleto
			}
			d.Permiso = sol != nil
			if sol != nil {
				d.Justificacion = sol.motivo
			}
			ent, _ := minutos(d.Turno.Entrada)
			sal, _ := minutos(d.Turno.Salida)
			if !d.Entrada.IsZero() && !d.Permiso {
				l := d.Entrada.In(Peru)
				if tarde := l.Hour()*60 + l.Minute() - ent; tarde > cfg.Tolerancia {
					d.TardanzaMin = tarde
					if d.Estado == Asistio {
						d.Estado = Tardanza
					}
				}
			}
			if !d.Salida.IsZero() && sal > ent { // overtime of day shifts
				l := d.Salida.In(Peru)
				if extra := l.Hour()*60 + l.Minute() - sal; extra > 0 && fechaLocal(d.Salida).Equal(f) {
					d.ExtraMin = extra
				}
			}
		}
		dias = append(dias, d)
	}
	return dias, nil
}

// Resumen sums up a worker's month as the payroll's time sheet needs it.
type Resumen struct {
	Trabajador
	Laborables, Asistidos, Faltas, Tardanzas, TardanzaMin, Incompletos int
	Vacaciones, DescansoMedico, Maternidad, ConGoce, SinGoce           int
	Feriados                                                           int // rest days or holidays worked
	ExtraPendienteMin                                                  int // overtime not approved
	Extra25, Extra35                                                   money.Amount
}

// resumir adds up the days of a month; overtime approved on a day counts its
// first two hours at 25 % and the rest at 35 %.
func resumir(t Trabajador, dias []Dia) Resumen {
	r := Resumen{Trabajador: t}
	var e25, e35 int
	for _, d := range dias {
		switch d.Estado {
		case Asistio, Tardanza, Incompleto:
			r.Asistidos++
		case Falta:
			r.Faltas++
		case Trabajado:
			r.Feriados++
		case "vacaciones":
			r.Vacaciones++
		case "descanso_medico":
			r.DescansoMedico++
		case "maternidad":
			r.Maternidad++
		case "con_goce":
			r.ConGoce++
		case "sin_goce":
			r.SinGoce++
		}
		if d.Laborable() && d.Estado != Fuera {
			r.Laborables++
		}
		if d.Estado == Tardanza {
			r.Tardanzas++
			r.TardanzaMin += d.TardanzaMin
		}
		if d.Estado == Incompleto {
			r.Incompletos++
		}
		aprob := d.ExtraAprobadaMin
		if d.ExtraMin > aprob && aprob == 0 {
			r.ExtraPendienteMin += d.ExtraMin
		}
		if aprob > 120 {
			e25, e35 = e25+120, e35+aprob-120
		} else {
			e25 += aprob
		}
	}
	r.Extra25, r.Extra35 = money.Amount(e25*100/60), money.Amount(e35*100/60)
	return r
}

// periodo is the first and last day of a month.
func periodo(anio, mes int) (time.Time, time.Time) {
	desde := time.Date(anio, time.Month(mes), 1, 0, 0, 0, 0, time.UTC)
	return desde, desde.AddDate(0, 1, -1)
}

// ResumenMes sums up the month of every worker employed in it.
func (s *Service) ResumenMes(ctx context.Context, empresa, anio, mes int) ([]Resumen, error) {
	desde, hasta := periodo(anio, mes)
	rows, err := s.pool.Query(ctx, trabajadorSelect+` WHERE t.empresa_id=$1 AND t.fecha_ingreso <= $3 AND (t.fecha_cese IS NULL OR t.fecha_cese >= $2)
		ORDER BY 3`, empresa, desde, hasta)
	if err != nil {
		return nil, err
	}
	ts, err := pgx.CollectRows(rows, scanTrabajador)
	if err != nil {
		return nil, err
	}
	out := make([]Resumen, 0, len(ts))
	for _, t := range ts {
		dias, err := s.Calcular(ctx, empresa, t.ID, desde, hasta)
		if err != nil {
			return nil, err
		}
		out = append(out, resumir(t, dias))
	}
	return out, nil
}

// PasarAPlanilla writes the month into the payroll's time sheet: absences,
// vacations, leave, lateness, overtime approved and rest days worked. The
// employer pays the first 20 days of sick leave of the year; the rest are
// EsSalud's. The amounts of the sheet (bonuses, advances…) are kept.
// Workers without schedule are left as they are.
func (s *Service) PasarAPlanilla(ctx context.Context, empresa, anio, mes int) (int, error) {
	resumen, err := s.ResumenMes(ctx, empresa, anio, mes)
	if err != nil {
		return 0, err
	}
	filas, err := s.pln.Tareos(ctx, empresa, anio, mes)
	if err != nil {
		return 0, err
	}
	actual := map[int64]planilla.Tareo{}
	for _, f := range filas {
		actual[f.TrabajadorID] = f.Tareo
	}
	var tareos []planilla.Tareo
	for _, r := range resumen {
		if r.HorarioID == 0 {
			continue
		}
		t, ok := actual[r.ID]
		if !ok {
			continue // not employed in the month for the payroll
		}
		t.TrabajadorID = r.ID
		var usados int
		s.pool.QueryRow(ctx, `SELECT COALESCE(sum(descanso_medico), 0) FROM planilla_tareo WHERE trabajador_id=$1 AND anio=$2 AND mes < $3`,
			r.ID, anio, mes).Scan(&usados)
		cargo := r.DescansoMedico
		if resto := 20 - usados; cargo > resto {
			cargo = max(resto, 0)
		}
		t.Faltas, t.Vacaciones, t.DescansoMedico, t.Incapacidad = r.Faltas, r.Vacaciones, cargo, r.DescansoMedico-cargo
		t.Maternidad, t.ConGoce, t.SinGoce = r.Maternidad, r.ConGoce, r.SinGoce
		t.TardanzaMinutos, t.Extra25, t.Extra35, t.Feriados = r.TardanzaMin, r.Extra25, r.Extra35, r.Feriados
		tareos = append(tareos, t)
	}
	if len(tareos) == 0 {
		return 0, fmt.Errorf("ningún trabajador del mes tiene horario")
	}
	return len(tareos), s.pln.GuardarTareos(ctx, empresa, anio, mes, tareos)
}

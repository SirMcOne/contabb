package planilla

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"contabb/internal/contab"
	"contabb/internal/money"
)

// Kinds of payroll run.
const (
	TipoMensual       = "mensual"
	TipoGratificacion = "gratificacion"
	TipoCTS           = "cts"
	TipoLiquidacion   = "liquidacion"
)

var nombresTipo = map[string]string{TipoMensual: "Planilla de remuneraciones", TipoGratificacion: "Gratificación",
	TipoCTS: "Depósito de CTS", TipoLiquidacion: "Liquidación de beneficios sociales"}

// NombreTipo is a kind of run in words.
func NombreTipo(t string) string { return nombresTipo[t] }

// ---- cuadro de horas ----

// FilaTareo is a worker's line of the month's time sheet.
type FilaTareo struct {
	Tareo
	Nombre, Documento string
	Dias              int // days of the month the worker is employed
}

// Tareos lists the month's time sheet: every worker employed in the month,
// with what was recorded for them.
func (s *Service) Tareos(ctx context.Context, empresa, anio, mes int) ([]FilaTareo, error) {
	list, err := s.Trabajadores(ctx, empresa, Filtro{Estado: "todos"})
	if err != nil {
		return nil, err
	}
	guardados, err := s.tareosMes(ctx, empresa, anio, mes)
	if err != nil {
		return nil, err
	}
	var out []FilaTareo
	for _, t := range list {
		d := DiasDelMes(t.FechaIngreso, t.FechaCese, anio, mes)
		if d == 0 {
			continue
		}
		f := FilaTareo{Tareo: guardados[t.ID], Nombre: t.NombreCompleto(), Documento: t.NumeroDoc, Dias: d}
		f.TrabajadorID = t.ID
		out = append(out, f)
	}
	return out, nil
}

func (s *Service) tareosMes(ctx context.Context, empresa, anio, mes int) (map[int64]Tareo, error) {
	rows, err := s.pool.Query(ctx, `SELECT trabajador_id, faltas, vacaciones, descanso_medico, incapacidad, maternidad, sin_goce, con_goce,
			horas_extra_25, horas_extra_35, tardanza_minutos, bonificacion, movilidad, subsidio, adelanto, otros_descuentos, feriados
		FROM planilla_tareo WHERE empresa_id=$1 AND anio=$2 AND mes=$3`, empresa, anio, mes)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Tareo, error) {
		var t Tareo
		err := r.Scan(&t.TrabajadorID, &t.Faltas, &t.Vacaciones, &t.DescansoMedico, &t.Incapacidad, &t.Maternidad, &t.SinGoce, &t.ConGoce,
			&t.Extra25, &t.Extra35, &t.TardanzaMinutos, &t.Bonificacion, &t.Movilidad, &t.Subsidio, &t.Adelanto, &t.OtrosD, &t.Feriados)
		return t, err
	})
	out := map[int64]Tareo{}
	for _, t := range list {
		out[t.TrabajadorID] = t
	}
	return out, err
}

// GuardarTareos stores the month's time sheet. The days a worker is away
// cannot exceed the days they are employed, and a month whose payroll is
// already posted cannot change.
func (s *Service) GuardarTareos(ctx context.Context, empresa, anio, mes int, filas []Tareo) error {
	if p, err := s.procesoPeriodo(ctx, empresa, TipoMensual, anio, mes); err != nil {
		return err
	} else if p != nil && !p.Contabilizado.IsZero() {
		return contab.ValidationError{"la planilla del mes ya está contabilizada: anule su asiento para cambiar el cuadro de horas"}
	}
	empleados := map[int64]Trabajador{}
	list, err := s.Trabajadores(ctx, empresa, Filtro{Estado: "todos"})
	if err != nil {
		return err
	}
	for _, t := range list {
		empleados[t.ID] = t
	}
	var errs contab.ValidationError
	for _, f := range filas {
		t, ok := empleados[f.TrabajadorID]
		dias := DiasDelMes(t.FechaIngreso, t.FechaCese, anio, mes)
		switch {
		case !ok || dias == 0:
			errs = append(errs, "un trabajador del cuadro no labora en el mes")
		case f.Faltas+f.Vacaciones+f.DescansoMedico+f.Incapacidad+f.Maternidad+f.SinGoce+f.ConGoce > dias:
			errs = append(errs, fmt.Sprintf("%s: los días de ausencia suman más que los %d días del mes", t.NombreCompleto(), dias))
		case f.Faltas < 0 || f.Vacaciones < 0 || f.DescansoMedico < 0 || f.Incapacidad < 0 || f.Maternidad < 0 || f.SinGoce < 0 ||
			f.ConGoce < 0 || f.Extra25 < 0 || f.Extra35 < 0 || f.TardanzaMinutos < 0 || f.Bonificacion < 0 || f.Movilidad < 0 ||
			f.Subsidio < 0 || f.Adelanto < 0 || f.OtrosD < 0 || f.Feriados < 0:
			errs = append(errs, t.NombreCompleto()+": los valores no pueden ser negativos")
		case f.Feriados > dias:
			errs = append(errs, t.NombreCompleto()+": los feriados trabajados no pueden ser más que los días del mes")
		case f.DescansoMedico > 20:
			errs = append(errs, t.NombreCompleto()+": el descanso médico a cargo del empleador es de hasta 20 días; los demás son de incapacidad")
		}
	}
	if len(errs) > 0 {
		return errs
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	for _, f := range filas {
		if _, err := tx.Exec(ctx, `INSERT INTO planilla_tareo (empresa_id, trabajador_id, anio, mes, faltas, vacaciones, descanso_medico,
				incapacidad, maternidad, sin_goce, con_goce, horas_extra_25, horas_extra_35, tardanza_minutos, bonificacion, movilidad,
				subsidio, adelanto, otros_descuentos, feriados)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20)
			ON CONFLICT (trabajador_id, anio, mes) DO UPDATE SET faltas=EXCLUDED.faltas, vacaciones=EXCLUDED.vacaciones,
				descanso_medico=EXCLUDED.descanso_medico, incapacidad=EXCLUDED.incapacidad, maternidad=EXCLUDED.maternidad,
				sin_goce=EXCLUDED.sin_goce, con_goce=EXCLUDED.con_goce, horas_extra_25=EXCLUDED.horas_extra_25,
				horas_extra_35=EXCLUDED.horas_extra_35, tardanza_minutos=EXCLUDED.tardanza_minutos, bonificacion=EXCLUDED.bonificacion,
				movilidad=EXCLUDED.movilidad, subsidio=EXCLUDED.subsidio, adelanto=EXCLUDED.adelanto, otros_descuentos=EXCLUDED.otros_descuentos, feriados=EXCLUDED.feriados`,
			empresa, f.TrabajadorID, anio, mes, f.Faltas, f.Vacaciones, f.DescansoMedico, f.Incapacidad, f.Maternidad, f.SinGoce, f.ConGoce,
			f.Extra25, f.Extra35, f.TardanzaMinutos, f.Bonificacion, f.Movilidad, f.Subsidio, f.Adelanto, f.OtrosD, f.Feriados); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// ---- procesos ----

// Proceso is a payroll run.
type Proceso struct {
	ID                         int64
	Tipo                       string
	Anio, Mes                  int
	TrabajadorID               int64
	Trabajador                 string
	Indemnizacion              money.Amount
	ComprobanteID, ProvisionID int64
	Calculado, Contabilizado   time.Time
	Boletas                    int
	Neto, Aportes              money.Amount
}

func (p Proceso) Nombre() string {
	switch p.Tipo {
	case TipoGratificacion:
		return fmt.Sprintf("Gratificación de %s %d", map[int]string{7: "julio", 12: "diciembre"}[p.Mes], p.Anio)
	case TipoCTS:
		return fmt.Sprintf("CTS de %s %d", map[int]string{5: "mayo", 11: "noviembre"}[p.Mes], p.Anio)
	case TipoLiquidacion:
		return "Liquidación de " + p.Trabajador
	}
	return fmt.Sprintf("Planilla de %02d/%d", p.Mes, p.Anio)
}

const columnasProceso = `p.id, p.tipo, p.anio, p.mes, COALESCE(p.trabajador_id, 0),
	COALESCE((SELECT ap_paterno || ' ' || ap_materno || ', ' || nombres FROM trabajadores WHERE id = p.trabajador_id), ''),
	p.indemnizacion, COALESCE(p.comprobante_id, 0), COALESCE(p.provision_id, 0), p.calculado, p.contabilizado,
	(SELECT count(*) FROM planilla_boletas b WHERE b.proceso_id = p.id),
	(SELECT COALESCE(sum(neto), 0) FROM planilla_boletas b WHERE b.proceso_id = p.id),
	(SELECT COALESCE(sum(aportes), 0) FROM planilla_boletas b WHERE b.proceso_id = p.id)`

func scanProceso(r pgx.Row) (Proceso, error) {
	var p Proceso
	var cont *time.Time
	err := r.Scan(&p.ID, &p.Tipo, &p.Anio, &p.Mes, &p.TrabajadorID, &p.Trabajador, &p.Indemnizacion, &p.ComprobanteID, &p.ProvisionID,
		&p.Calculado, &cont, &p.Boletas, &p.Neto, &p.Aportes)
	if cont != nil {
		p.Contabilizado = *cont
	}
	return p, err
}

// Procesos lists a year's runs, newest first.
func (s *Service) Procesos(ctx context.Context, empresa, anio int) ([]Proceso, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+columnasProceso+` FROM planilla_procesos p WHERE p.empresa_id=$1 AND p.anio=$2
		ORDER BY p.mes DESC, p.tipo, p.id DESC`, empresa, anio)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Proceso, error) { return scanProceso(r) })
}

var ErrProcesoNoEncontrado = errors.New("proceso de planilla no encontrado")

func (s *Service) Proceso(ctx context.Context, empresa int, id int64) (Proceso, error) {
	p, err := scanProceso(s.pool.QueryRow(ctx, `SELECT `+columnasProceso+` FROM planilla_procesos p WHERE p.empresa_id=$1 AND p.id=$2`,
		empresa, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return p, ErrProcesoNoEncontrado
	}
	return p, err
}

func (s *Service) procesoPeriodo(ctx context.Context, empresa int, tipo string, anio, mes int) (*Proceso, error) {
	p, err := scanProceso(s.pool.QueryRow(ctx, `SELECT `+columnasProceso+` FROM planilla_procesos p
		WHERE p.empresa_id=$1 AND p.tipo=$2 AND p.anio=$3 AND p.mes=$4`, empresa, tipo, anio, mes))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &p, err
}

// Boleta is a worker's pay slip in a run.
type Boleta struct {
	ID, ProcesoID, TrabajadorID         int64
	Trabajador                          Trabajador
	Dias, Horas                         int
	Ingresos, Descuentos, Aportes, Neto money.Amount
	BasePension, BaseEssalud            money.Amount
	BaseQuinta                          money.Amount
	Detalle                             string
	Lineas                              []Linea
	EnviadaA                            string
	Enviada                             time.Time
}

// Clase lists the lines of a class.
func (b Boleta) Clase(clase string) []Linea {
	var out []Linea
	for _, l := range b.Lineas {
		if l.Clase == clase {
			out = append(out, l)
		}
	}
	return out
}

// Monto is a concept's amount on the slip.
func (b Boleta) Monto(concepto string) money.Amount {
	var t money.Amount
	for _, l := range b.Lineas {
		if l.Concepto == concepto {
			t += l.Monto
		}
	}
	return t
}

// Boletas lists a run's pay slips (all workers, or one), with their lines.
func (s *Service) Boletas(ctx context.Context, empresa int, proceso, trabajador int64) ([]Boleta, error) {
	rows, err := s.pool.Query(ctx, `SELECT b.id, b.proceso_id, b.trabajador_id, b.dias, b.horas, b.ingresos, b.descuentos, b.aportes, b.neto,
			b.base_pension, b.base_essalud, b.base_quinta, b.detalle, b.enviada_a, b.enviada
		FROM planilla_boletas b JOIN trabajadores t ON t.id = b.trabajador_id
		WHERE b.empresa_id=$1 AND b.proceso_id=$2 AND ($3 = 0 OR b.trabajador_id=$3) ORDER BY t.ap_paterno, t.ap_materno, t.nombres`,
		empresa, proceso, trabajador)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Boleta, error) {
		var b Boleta
		var env *time.Time
		err := r.Scan(&b.ID, &b.ProcesoID, &b.TrabajadorID, &b.Dias, &b.Horas, &b.Ingresos, &b.Descuentos, &b.Aportes, &b.Neto,
			&b.BasePension, &b.BaseEssalud, &b.BaseQuinta, &b.Detalle, &b.EnviadaA, &env)
		if env != nil {
			b.Enviada = *env
		}
		return b, err
	})
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].Trabajador, err = s.Trabajador(ctx, empresa, list[i].TrabajadorID); err != nil {
			return nil, err
		}
		rows, err := s.pool.Query(ctx, `SELECT concepto, nombre, clase, monto FROM planilla_boleta_lineas WHERE boleta_id=$1 ORDER BY orden`,
			list[i].ID)
		if err != nil {
			return nil, err
		}
		if list[i].Lineas, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Linea, error) {
			var l Linea
			err := r.Scan(&l.Concepto, &l.Nombre, &l.Clase, &l.Monto)
			return l, err
		}); err != nil {
			return nil, err
		}
	}
	return list, nil
}

// acumulado is a worker's year before the run: income subject to tax and
// tax withheld in earlier months (and other runs of this month), and the
// bonuses already paid.
func (s *Service) acumulado(ctx context.Context, trabajador int64, anio, mes int, excepto int64) (Acumulado, error) {
	var a Acumulado
	err := s.pool.QueryRow(ctx, `SELECT COALESCE(sum(b.base_quinta), 0),
			COALESCE(sum((SELECT COALESCE(sum(monto), 0) FROM planilla_boleta_lineas l WHERE l.boleta_id = b.id AND l.concepto = $5)), 0),
			bool_or(p.tipo = 'gratificacion' AND p.mes = 7) IS TRUE, bool_or(p.tipo = 'gratificacion' AND p.mes = 12) IS TRUE
		FROM planilla_boletas b JOIN planilla_procesos p ON p.id = b.proceso_id
		WHERE b.trabajador_id=$1 AND p.anio=$2 AND (p.mes < $3 OR p.mes = $3 AND p.tipo <> 'mensual') AND p.id <> $4`,
		trabajador, anio, mes, excepto, CQuinta).Scan(&a.BaseQuinta, &a.Retenido, &a.GratiJulio, &a.GratiDic)
	return a, err
}

// faltas sums a worker's unjustified absences from desde to hasta (months).
func (s *Service) faltas(ctx context.Context, trabajador int64, desde, hasta time.Time) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `SELECT COALESCE(sum(faltas), 0) FROM planilla_tareo WHERE trabajador_id=$1
		AND make_date(anio, mes, 1) BETWEEN $2 AND $3`, trabajador, time.Date(desde.Year(), desde.Month(), 1, 0, 0, 0, 0, time.UTC),
		hasta).Scan(&n)
	return n, err
}

// gratiPagada is the bonus (without the extraordinary bonus) paid to a
// worker in the July or December run of a year.
func (s *Service) gratiPagada(ctx context.Context, trabajador int64, anio, mes int) (money.Amount, error) {
	var g money.Amount
	err := s.pool.QueryRow(ctx, `SELECT COALESCE(sum(l.monto), 0) FROM planilla_boleta_lineas l
		JOIN planilla_boletas b ON b.id = l.boleta_id JOIN planilla_procesos p ON p.id = b.proceso_id
		WHERE b.trabajador_id=$1 AND p.tipo='gratificacion' AND p.anio=$2 AND p.mes=$3 AND l.concepto IN ($4, $5)`,
		trabajador, anio, mes, CGratificacion, CGratiTrunca).Scan(&g)
	return g, err
}

// variables is the average regular variable pay (overtime, holidays
// worked, regular bonuses) of a worker's monthly payrolls from desde to
// hasta: it counts only when paid in at least 3 of those months, and is
// their total over the months of the window (D.S. 001-97-TR, art. 19;
// D.S. 005-2002-TR, art. 3).
func (s *Service) variables(ctx context.Context, trabajador int64, desde, hasta time.Time) (money.Amount, error) {
	desde = time.Date(desde.Year(), desde.Month(), 1, 0, 0, 0, 0, time.UTC)
	meses := (hasta.Year()-desde.Year())*12 + int(hasta.Month()) - int(desde.Month()) + 1
	if meses <= 0 {
		return 0, nil
	}
	var total money.Amount
	var conPago int
	err := s.pool.QueryRow(ctx, `SELECT COALESCE(sum(m), 0), count(*) FILTER (WHERE m > 0) FROM (
			SELECT p.anio, p.mes, sum(l.monto) AS m FROM planilla_boleta_lineas l
			JOIN planilla_boletas b ON b.id = l.boleta_id JOIN planilla_procesos p ON p.id = b.proceso_id
			WHERE b.trabajador_id=$1 AND p.tipo='mensual' AND make_date(p.anio, p.mes, 1) BETWEEN $2 AND $3 AND l.concepto = ANY($4)
			GROUP BY p.anio, p.mes) x`, trabajador, desde, hasta, []string{CExtra25, CExtra35, CFeriado, CBonificacion}).Scan(&total, &conPago)
	if err != nil || conPago < 3 {
		return 0, err
	}
	return parte(total, 1, int64(meses)), nil
}

// VacacionesGozadas sums the vacation days a worker took in contabb.
func (s *Service) VacacionesGozadas(ctx context.Context, trabajador int64) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `SELECT COALESCE(sum(vacaciones), 0) FROM planilla_tareo WHERE trabajador_id=$1`, trabajador).Scan(&n)
	return n, err
}

// Calcular runs (or reruns) the month's payroll, the July or December
// bonus or the May or November CTS for every worker it applies to. A run
// already posted must be unposted first.
func (s *Service) Calcular(ctx context.Context, empresa int, pais string, usuario int, tipo string, anio, mes int) (int64, error) {
	switch {
	case tipo == TipoMensual && (mes < 1 || mes > 12),
		tipo == TipoGratificacion && mes != 7 && mes != 12,
		tipo == TipoCTS && mes != 5 && mes != 11:
		return 0, contab.ValidationError{"la gratificación se calcula en julio o diciembre y la CTS en mayo o noviembre"}
	case tipo != TipoMensual && tipo != TipoGratificacion && tipo != TipoCTS:
		return 0, contab.ValidationError{"tipo de planilla desconocido"}
	}
	prev, err := s.procesoPeriodo(ctx, empresa, tipo, anio, mes)
	if err != nil {
		return 0, err
	}
	if prev != nil && !prev.Contabilizado.IsZero() {
		return 0, contab.ValidationError{"el proceso ya está contabilizado: anule su asiento para recalcularlo"}
	}
	fecha := finMes(anio, mes)
	leg, err := s.Legislacion(ctx, pais, fecha)
	if err != nil {
		return 0, err
	}
	ley := leyDe(leg)
	if ley.UIT == 0 || ley.RMV == 0 {
		return 0, contab.ValidationError{"faltan la UIT o la remuneración mínima vigentes en la legislación"}
	}
	regs := map[string]Regimen{}
	for _, g := range leg.Regimenes {
		regs[g.Codigo] = g
	}
	trabs, err := s.Trabajadores(ctx, empresa, Filtro{Estado: "todos"})
	if err != nil {
		return 0, err
	}
	var id int64
	if prev != nil {
		id = prev.ID
	}
	tareos, err := s.tareosMes(ctx, empresa, anio, mes)
	if err != nil {
		return 0, err
	}

	type calc struct {
		t Trabajador
		r Resultado
	}
	cfg, err := s.Config(ctx, empresa)
	if err != nil {
		return 0, err
	}
	seg := Seguros{SCTRSalud: cfg.SCTRSaludTasa, SCTRPension: cfg.SCTRPensionTasa, VidaLey: cfg.VidaLeyTasa, Senati: cfg.Senati}
	var res []calc
	var sinTasas []string
	for _, t := range trabs {
		g, ok := regs[t.RegimenLaboral]
		if !ok {
			continue
		}
		var r Resultado
		switch tipo {
		case TipoMensual:
			if DiasDelMes(t.FechaIngreso, t.FechaCese, anio, mes) == 0 {
				continue
			}
			if _, ok := ley.AFP[t.RegimenPensionario]; EsAFP(t.RegimenPensionario) && !ok {
				sinTasas = append(sinTasas, t.NombreCompleto())
				continue
			}
			ac, err := s.acumulado(ctx, t.ID, anio, mes, id)
			if err != nil {
				return 0, err
			}
			r = CalcularMensual(t, g, ley, seg, anio, mes, tareos[t.ID], ac)
		case TipoGratificacion:
			if t.FechaIngreso.After(fecha) || !t.FechaCese.IsZero() && t.FechaCese.Before(finMes(anio, mes-1)) {
				continue
			}
			semIni := time.Date(anio, time.Month(mes-5), 1, 0, 0, 0, 0, time.UTC) // July for December
			if mes == 7 {
				semIni = time.Date(anio, 1, 1, 0, 0, 0, 0, time.UTC)
			}
			f, err := s.faltas(ctx, t.ID, semIni, finMes(anio, mes-1))
			if err != nil {
				return 0, err
			}
			hasta := 6
			if mes == 12 {
				hasta = 12
			}
			v, err := s.variables(ctx, t.ID, semIni, finMes(anio, mes-1))
			if err != nil {
				return 0, err
			}
			r = CalcularGratificacion(t, g, ley, anio, hasta, f, false, hasta, v)
		case TipoCTS:
			desde, hasta := PeriodoCTS(anio, mes)
			if t.FechaIngreso.After(hasta) || !t.FechaCese.IsZero() && t.FechaCese.Before(hasta) {
				continue
			}
			ga, gm := anio, 7
			if mes == 5 {
				ga, gm = anio-1, 12
			}
			grati, err := s.gratiPagada(ctx, t.ID, ga, gm)
			if err != nil {
				return 0, err
			}
			f, err := s.faltas(ctx, t.ID, desde, hasta)
			if err != nil {
				return 0, err
			}
			v, err := s.variables(ctx, t.ID, desde, hasta)
			if err != nil {
				return 0, err
			}
			r = CalcularCTS(t, g, ley, desde, hasta, grati, f, false, v)
		}
		if g.CalculoEspecial {
			r.nota("El régimen %s tiene reglas propias de beneficios: revise los importes.", g.Nombre)
		}
		if len(r.Lineas) > 0 {
			res = append(res, calc{t, r})
		}
	}
	if len(sinTasas) > 0 {
		return 0, contab.ValidationError{fmt.Sprintf("la legislación no tiene tasas de AFP vigentes a %02d/%d para la AFP de %s", mes, anio,
			strings.Join(sinTasas, ", "))}
	}
	if len(res) == 0 {
		return 0, contab.ValidationError{"no hay trabajadores a los que corresponda este proceso"}
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	if id == 0 {
		err = tx.QueryRow(ctx, `INSERT INTO planilla_procesos (empresa_id, tipo, anio, mes, usuario_id) VALUES ($1,$2,$3,$4,$5) RETURNING id`,
			empresa, tipo, anio, mes, nullUsuario(usuario)).Scan(&id)
	} else {
		_, err = tx.Exec(ctx, `UPDATE planilla_procesos SET calculado=now(), usuario_id=$3 WHERE empresa_id=$1 AND id=$2`,
			empresa, id, nullUsuario(usuario))
		if err == nil {
			_, err = tx.Exec(ctx, `DELETE FROM planilla_boletas WHERE empresa_id=$1 AND proceso_id=$2`, empresa, id)
		}
	}
	if err != nil {
		return 0, err
	}
	for _, c := range res {
		if err := guardarBoleta(ctx, tx, empresa, id, c.t.ID, c.r); err != nil {
			return 0, err
		}
	}
	return id, tx.Commit(ctx)
}

func nullUsuario(u int) *int {
	if u <= 0 {
		return nil
	}
	return &u
}

func guardarBoleta(ctx context.Context, tx pgx.Tx, empresa int, proceso, trabajador int64, r Resultado) error {
	var id int64
	if err := tx.QueryRow(ctx, `INSERT INTO planilla_boletas (empresa_id, proceso_id, trabajador_id, dias, horas, ingresos, descuentos,
			aportes, neto, base_pension, base_essalud, base_quinta, detalle)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13) RETURNING id`,
		empresa, proceso, trabajador, r.Dias, r.Horas, r.Total(Ingreso), r.Total(Descuento), r.Total(Aporte), r.Neto(), r.BasePension,
		r.BaseEssalud, r.BaseQuinta, strings.Join(r.Detalle, "\n")).Scan(&id); err != nil {
		return err
	}
	for i, l := range r.Lineas {
		if _, err := tx.Exec(ctx, `INSERT INTO planilla_boleta_lineas (boleta_id, orden, concepto, nombre, clase, monto)
			VALUES ($1,$2,$3,$4,$5,$6)`, id, i, l.Concepto, l.Nombre, l.Clase, l.Monto); err != nil {
			return err
		}
	}
	return nil
}

// Liquidar calculates a former worker's final settlement. Severance pay
// is included for an unfair dismissal (end reason 03 of table 17).
func (s *Service) Liquidar(ctx context.Context, empresa int, pais string, usuario int, trabajador int64) (int64, error) {
	t, err := s.Trabajador(ctx, empresa, trabajador)
	if err != nil {
		return 0, err
	}
	if t.Activo() {
		return 0, contab.ValidationError{"registre primero el cese del trabajador"}
	}
	var prevID int64
	var cont *time.Time
	err = s.pool.QueryRow(ctx, `SELECT id, contabilizado FROM planilla_procesos WHERE empresa_id=$1 AND tipo='liquidacion' AND trabajador_id=$2`,
		empresa, trabajador).Scan(&prevID, &cont)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return 0, err
	}
	if cont != nil {
		return 0, contab.ValidationError{"la liquidación ya está contabilizada: anule su asiento para recalcularla"}
	}
	leg, err := s.Legislacion(ctx, pais, t.FechaCese)
	if err != nil {
		return 0, err
	}
	ley := leyDe(leg)
	if _, ok := ley.AFP[t.RegimenPensionario]; EsAFP(t.RegimenPensionario) && !ok {
		return 0, contab.ValidationError{fmt.Sprintf("la legislación no tiene tasas de la AFP del trabajador vigentes al %s",
			t.FechaCese.Format("02/01/2006"))}
	}
	g, ok, err := s.regimen(ctx, pais, t.RegimenLaboral)
	if err != nil {
		return 0, err
	}
	if !ok {
		return 0, contab.ValidationError{"el régimen laboral del trabajador no tiene beneficios configurados"}
	}
	gozados, err := s.VacacionesGozadas(ctx, t.ID)
	if err != nil {
		return 0, err
	}
	rec := RecordVacacional(t, g, t.FechaCese, gozados)

	// the bonus that enters the CTS: the last one paid before the termination
	ga, gm := t.FechaCese.Year(), 7
	if t.FechaCese.Month() <= 4 || t.FechaCese.Month() >= 11 {
		ga, gm = t.FechaCese.Year(), 12
		if t.FechaCese.Month() <= 4 {
			ga--
		}
	}
	gratiCTS, err := s.gratiPagada(ctx, t.ID, ga, gm)
	if err != nil {
		return 0, err
	}
	mesDep, anioDep := 11, t.FechaCese.Year()
	if t.FechaCese.Month() >= 11 {
		mesDep, anioDep = 5, t.FechaCese.Year()+1
	} else if t.FechaCese.Month() <= 4 {
		mesDep = 5
	}
	desde, _ := PeriodoCTS(anioDep, mesDep)
	faltasCTS, err := s.faltas(ctx, t.ID, desde, t.FechaCese)
	if err != nil {
		return 0, err
	}
	semIni := time.Date(t.FechaCese.Year(), 1, 1, 0, 0, 0, 0, time.UTC)
	if t.FechaCese.Month() > 6 {
		semIni = time.Date(t.FechaCese.Year(), 7, 1, 0, 0, 0, 0, time.UTC)
	}
	faltasSem, err := s.faltas(ctx, t.ID, semIni, t.FechaCese)
	if err != nil {
		return 0, err
	}
	var ind money.Amount
	if t.MotivoCese == "03" {
		ind = Indemnizacion(t, g, ley)
	}
	ac, err := s.acumulado(ctx, t.ID, t.FechaCese.Year(), int(t.FechaCese.Month()), prevID)
	if err != nil {
		return 0, err
	}
	varCTS, err := s.variables(ctx, t.ID, desde, t.FechaCese)
	if err != nil {
		return 0, err
	}
	varSem, err := s.variables(ctx, t.ID, semIni, t.FechaCese)
	if err != nil {
		return 0, err
	}
	r := CalcularLiquidacion(t, g, ley, rec, gratiCTS, faltasCTS, faltasSem, ind, ac, varCTS, varSem)
	if len(r.Lineas) == 0 {
		return 0, contab.ValidationError{"no hay beneficios que liquidar"}
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	id := prevID
	if id == 0 {
		err = tx.QueryRow(ctx, `INSERT INTO planilla_procesos (empresa_id, tipo, anio, mes, trabajador_id, indemnizacion, usuario_id)
			VALUES ($1,'liquidacion',$2,$3,$4,$5,$6) RETURNING id`, empresa, t.FechaCese.Year(), int(t.FechaCese.Month()), t.ID, ind,
			nullUsuario(usuario)).Scan(&id)
	} else {
		_, err = tx.Exec(ctx, `UPDATE planilla_procesos SET anio=$3, mes=$4, indemnizacion=$5, calculado=now(), usuario_id=$6
			WHERE empresa_id=$1 AND id=$2`, empresa, id, t.FechaCese.Year(), int(t.FechaCese.Month()), ind, nullUsuario(usuario))
		if err == nil {
			_, err = tx.Exec(ctx, `DELETE FROM planilla_boletas WHERE empresa_id=$1 AND proceso_id=$2`, empresa, id)
		}
	}
	if err != nil {
		return 0, err
	}
	if err := guardarBoleta(ctx, tx, empresa, id, t.ID, r); err != nil {
		return 0, err
	}
	return id, tx.Commit(ctx)
}

// Eliminar removes a run that is not posted.
func (s *Service) Eliminar(ctx context.Context, empresa int, id int64) error {
	p, err := s.Proceso(ctx, empresa, id)
	if err != nil {
		return err
	}
	if !p.Contabilizado.IsZero() {
		return contab.ValidationError{"anule primero el asiento del proceso"}
	}
	_, err = s.pool.Exec(ctx, `DELETE FROM planilla_procesos WHERE empresa_id=$1 AND id=$2`, empresa, id)
	return err
}

// MarcarEnviada records that a pay slip was mailed.
func (s *Service) MarcarEnviada(ctx context.Context, empresa int, boleta int64, para string) error {
	_, err := s.pool.Exec(ctx, `UPDATE planilla_boletas SET enviada=now(), enviada_a=$3 WHERE empresa_id=$1 AND id=$2`, empresa, boleta, para)
	return err
}

// Package asistencia keeps the attendance of the workers: their schedules,
// the register of entry and exit marks the law requires (D.S. 004-2006-TR),
// requests for leave, vacations and permits, and the overtime a supervisor
// approves. Each day is worked out from the schedule, the marks, the
// holidays and the approved requests; the month goes into the payroll's
// time sheet. A mark is never changed or deleted: it is voided with its
// reason and the right one is registered.
package asistencia

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"contabb/internal/contab"
	"contabb/internal/planilla"
)

type Service struct {
	pool *pgxpool.Pool
	pln  *planilla.Service
}

func New(pool *pgxpool.Pool, pln *planilla.Service) *Service { return &Service{pool: pool, pln: pln} }

// Peru is the time zone of the marks.
var Peru = time.FixedZone("PET", -5*3600)

// hoy is today's date in Peru, as a calendar date comparable with date columns.
func hoy() time.Time {
	t := time.Now().In(Peru)
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

// fechaLocal is the calendar date of an instant in Peru.
func fechaLocal(t time.Time) time.Time {
	l := t.In(Peru)
	return time.Date(l.Year(), l.Month(), l.Day(), 0, 0, 0, 0, time.UTC)
}

// Opcion is a code with its name.
type Opcion struct{ Codigo, Nombre string }

func nombre(l []Opcion, c string) string {
	for _, o := range l {
		if o.Codigo == c {
			return o.Nombre
		}
	}
	return c
}

func valido(l []Opcion, c string) bool {
	for _, o := range l {
		if o.Codigo == c {
			return true
		}
	}
	return false
}

func nullUsuario(id int) *int {
	if id == 0 {
		return nil
	}
	return &id
}

// ---- configuración ----

type Config struct {
	Tolerancia      int  // minutes late not counted
	MarcacionPortal bool // workers mark from their phone
	ExigirUbicacion bool
	Latitud         *float64 // the workplace
	Longitud        *float64
	Radio           int // metres around it
	ExigirFoto      bool
}

func (s *Service) Config(ctx context.Context, empresa int) (Config, error) {
	c := Config{Tolerancia: 5, MarcacionPortal: true, Radio: 150}
	err := s.pool.QueryRow(ctx, `SELECT tolerancia, marcacion_portal, exigir_ubicacion, latitud, longitud, radio, exigir_foto
		FROM asistencia_config WHERE empresa_id=$1`, empresa).
		Scan(&c.Tolerancia, &c.MarcacionPortal, &c.ExigirUbicacion, &c.Latitud, &c.Longitud, &c.Radio, &c.ExigirFoto)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, nil
	}
	return c, err
}

func (s *Service) GuardarConfig(ctx context.Context, empresa int, c Config) error {
	var errs contab.ValidationError
	if c.Tolerancia < 0 || c.Tolerancia > 60 {
		errs = append(errs, "la tolerancia va de 0 a 60 minutos")
	}
	if c.Radio < 20 || c.Radio > 5000 {
		errs = append(errs, "el radio va de 20 a 5000 metros")
	}
	if (c.Latitud == nil) != (c.Longitud == nil) ||
		c.Latitud != nil && (*c.Latitud < -90 || *c.Latitud > 90 || *c.Longitud < -180 || *c.Longitud > 180) {
		errs = append(errs, "indique la latitud y la longitud del local, o ninguna")
	}
	if c.ExigirUbicacion && c.Latitud == nil {
		errs = append(errs, "para exigir la ubicación, indique dónde está el local")
	}
	if len(errs) > 0 {
		return errs
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO asistencia_config (empresa_id, tolerancia, marcacion_portal, exigir_ubicacion, latitud, longitud,
			radio, exigir_foto) VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
		ON CONFLICT (empresa_id) DO UPDATE SET tolerancia=EXCLUDED.tolerancia, marcacion_portal=EXCLUDED.marcacion_portal,
			exigir_ubicacion=EXCLUDED.exigir_ubicacion, latitud=EXCLUDED.latitud, longitud=EXCLUDED.longitud, radio=EXCLUDED.radio,
			exigir_foto=EXCLUDED.exigir_foto`,
		empresa, c.Tolerancia, c.MarcacionPortal, c.ExigirUbicacion, c.Latitud, c.Longitud, c.Radio, c.ExigirFoto)
	return err
}

// ---- horarios ----

// Turno is the working hours of a day of the week.
type Turno struct {
	Entrada string `json:"entrada"` // HH:MM
	Salida  string `json:"salida"`
}

// Horario is a weekly schedule: Monday (0) to Sunday (6); nil is a rest day.
type Horario struct {
	ID             int64
	Codigo, Nombre string
	Dias           [7]*Turno
	Refrigerio     int // minutes, not worked
	Activo         bool
	Trabajadores   int // workers on it
}

// DiasSemana are the names of the days, from Monday.
var DiasSemana = [7]string{"Lunes", "Martes", "Miércoles", "Jueves", "Viernes", "Sábado", "Domingo"}

// minutos reads HH:MM as minutes from midnight.
func minutos(h string) (int, bool) {
	t, err := time.Parse("15:04", strings.TrimSpace(h))
	if err != nil {
		return 0, false
	}
	return t.Hour()*60 + t.Minute(), true
}

// Horas is the weekly hours of the schedule, less the breaks.
func (h Horario) Horas() float64 {
	total := 0
	for _, t := range h.Dias {
		if t == nil {
			continue
		}
		e, _ := minutos(t.Entrada)
		s, _ := minutos(t.Salida)
		if s <= e {
			s += 24 * 60 // a night shift
		}
		total += s - e - h.Refrigerio
	}
	return float64(total) / 60
}

// turnoDe is the shift of a date (nil: rest day).
func (h Horario) turnoDe(f time.Time) *Turno {
	return h.Dias[(int(f.Weekday())+6)%7]
}

func scanHorario(r pgx.CollectableRow) (Horario, error) {
	var h Horario
	var dias []byte
	if err := r.Scan(&h.ID, &h.Codigo, &h.Nombre, &dias, &h.Refrigerio, &h.Activo, &h.Trabajadores); err != nil {
		return h, err
	}
	var l []*Turno
	if err := json.Unmarshal(dias, &l); err != nil {
		return h, err
	}
	copy(h.Dias[:], l)
	return h, nil
}

const horarioSelect = `SELECT h.id, h.codigo, h.nombre, h.dias, h.refrigerio, h.activo,
		(SELECT count(*) FROM trabajadores t WHERE t.horario_id = h.id AND t.fecha_cese IS NULL)::int
	FROM asistencia_horarios h`

func (s *Service) Horarios(ctx context.Context, empresa int) ([]Horario, error) {
	rows, err := s.pool.Query(ctx, horarioSelect+` WHERE h.empresa_id=$1 ORDER BY h.codigo`, empresa)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanHorario)
}

func (s *Service) Horario(ctx context.Context, empresa int, id int64) (Horario, error) {
	rows, err := s.pool.Query(ctx, horarioSelect+` WHERE h.empresa_id=$1 AND h.id=$2`, empresa, id)
	if err != nil {
		return Horario{}, err
	}
	h, err := pgx.CollectExactlyOneRow(rows, scanHorario)
	if errors.Is(err, pgx.ErrNoRows) {
		return h, contab.ValidationError{"el horario no existe"}
	}
	return h, err
}

// GuardarHorario creates (ID 0) or changes a schedule.
func (s *Service) GuardarHorario(ctx context.Context, empresa int, h Horario) (int64, error) {
	h.Codigo, h.Nombre = strings.ToUpper(strings.TrimSpace(h.Codigo)), strings.TrimSpace(h.Nombre)
	var errs contab.ValidationError
	if h.Codigo == "" || len(h.Codigo) > 10 {
		errs = append(errs, "indique un código de hasta 10 caracteres")
	}
	if h.Nombre == "" {
		errs = append(errs, "indique el nombre del horario")
	}
	if h.Refrigerio < 0 || h.Refrigerio > 180 {
		errs = append(errs, "el refrigerio va de 0 a 180 minutos")
	}
	laborables := 0
	for i, t := range h.Dias {
		if t == nil {
			continue
		}
		e, ok1 := minutos(t.Entrada)
		sal, ok2 := minutos(t.Salida)
		if !ok1 || !ok2 || e == sal {
			errs = append(errs, fmt.Sprintf("%s: indique la entrada y la salida (HH:MM)", DiasSemana[i]))
			continue
		}
		t.Entrada, t.Salida = fmt.Sprintf("%02d:%02d", e/60, e%60), fmt.Sprintf("%02d:%02d", sal/60, sal%60)
		laborables++
	}
	if laborables == 0 {
		errs = append(errs, "el horario necesita al menos un día laborable")
	}
	if len(errs) > 0 {
		return 0, errs
	}
	dias, _ := json.Marshal(h.Dias)
	var err error
	if h.ID == 0 {
		err = s.pool.QueryRow(ctx, `INSERT INTO asistencia_horarios (empresa_id, codigo, nombre, dias, refrigerio, activo)
			VALUES ($1,$2,$3,$4,$5,$6) RETURNING id`, empresa, h.Codigo, h.Nombre, dias, h.Refrigerio, h.Activo).Scan(&h.ID)
	} else {
		var t interface{ RowsAffected() int64 }
		t, err = s.pool.Exec(ctx, `UPDATE asistencia_horarios SET codigo=$3, nombre=$4, dias=$5, refrigerio=$6, activo=$7
			WHERE id=$1 AND empresa_id=$2`, h.ID, empresa, h.Codigo, h.Nombre, dias, h.Refrigerio, h.Activo)
		if err == nil && t.RowsAffected() == 0 {
			return 0, contab.ValidationError{"el horario no existe"}
		}
	}
	if err != nil && strings.Contains(err.Error(), "asistencia_horarios_empresa_id_codigo_key") {
		return 0, contab.ValidationError{"ya existe un horario con el código " + h.Codigo}
	}
	return h.ID, err
}

// AsignarHorario sets the schedule of workers (0: none).
func (s *Service) AsignarHorario(ctx context.Context, empresa int, horario int64, trabajadores []int64) error {
	if horario != 0 {
		if _, err := s.Horario(ctx, empresa, horario); err != nil {
			return err
		}
	}
	var h *int64
	if horario != 0 {
		h = &horario
	}
	_, err := s.pool.Exec(ctx, `UPDATE trabajadores SET horario_id=$3 WHERE empresa_id=$1 AND id = ANY($2)`, empresa, trabajadores, h)
	return err
}

// ---- trabajadores ----

// Trabajador is a worker as attendance sees it.
type Trabajador struct {
	ID                int64
	Doc, Nombre, Area string
	HorarioID         int64
	Horario           string
	Ingreso, Cese     time.Time
	TienePIN          bool
}

const trabajadorSelect = `SELECT t.id, t.numero_doc, trim(t.ap_paterno || ' ' || t.ap_materno || ', ' || t.nombres), t.centro_costo,
		COALESCE(t.horario_id, 0), COALESCE(h.codigo || ' · ' || h.nombre, ''), t.fecha_ingreso, COALESCE(t.fecha_cese, '0001-01-01'),
		t.pin_hash <> ''
	FROM trabajadores t LEFT JOIN asistencia_horarios h ON h.id = t.horario_id`

func scanTrabajador(r pgx.CollectableRow) (Trabajador, error) {
	var t Trabajador
	err := r.Scan(&t.ID, &t.Doc, &t.Nombre, &t.Area, &t.HorarioID, &t.Horario, &t.Ingreso, &t.Cese, &t.TienePIN)
	return t, err
}

// Trabajadores lists the workers employed on a date, of an area (all when empty).
func (s *Service) Trabajadores(ctx context.Context, empresa int, fecha time.Time, area string) ([]Trabajador, error) {
	rows, err := s.pool.Query(ctx, trabajadorSelect+` WHERE t.empresa_id=$1 AND t.fecha_ingreso <= $2 AND (t.fecha_cese IS NULL OR t.fecha_cese >= $2)
		AND ($3 = '' OR t.centro_costo = $3) ORDER BY 3`, empresa, fecha, area)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanTrabajador)
}

func (s *Service) Trabajador(ctx context.Context, empresa int, id int64) (Trabajador, error) {
	rows, err := s.pool.Query(ctx, trabajadorSelect+` WHERE t.empresa_id=$1 AND t.id=$2`, empresa, id)
	if err != nil {
		return Trabajador{}, err
	}
	t, err := pgx.CollectExactlyOneRow(rows, scanTrabajador)
	if errors.Is(err, pgx.ErrNoRows) {
		return t, contab.ValidationError{"el trabajador no existe"}
	}
	return t, err
}

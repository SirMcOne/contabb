package asistencia

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"contabb/internal/contab"
)

// ---- solicitudes ----

var TiposSolicitud = []Opcion{{"vacaciones", "Vacaciones"}, {"descanso_medico", "Descanso médico"}, {"maternidad", "Descanso por maternidad"},
	{"con_goce", "Licencia con goce"}, {"sin_goce", "Licencia sin goce"}, {"permiso", "Permiso por horas"},
	{"omision", "Olvidé marcar"}}

func NombreTipoSolicitud(c string) string { return nombre(TiposSolicitud, c) }

// Solicitud is a worker's request.
type Solicitud struct {
	ID                   int64
	TrabajadorID         int64
	Trabajador, Doc      string
	Tipo                 string
	Desde, Hasta         time.Time
	HoraDesde, HoraHasta string
	MarcaTipo            string // the mark forgotten
	Motivo               string
	ArchivoNombre        string
	Estado               string // pendiente, aprobada, rechazada, anulada
	Nota                 string
	RevisadoPor          string
	Revisado             time.Time
	PorPortal            bool // the worker asked from the portal
	Creado               time.Time
}

// Dias is the calendar days it covers.
func (s Solicitud) Dias() int { return int(s.Hasta.Sub(s.Desde).Hours()/24) + 1 }

const solicitudSelect = `SELECT s.id, s.trabajador_id, trim(t.ap_paterno || ' ' || t.ap_materno || ', ' || t.nombres), t.numero_doc, s.tipo,
		s.desde, s.hasta, s.hora_desde, s.hora_hasta, s.marca_tipo, s.motivo, s.archivo_nombre, s.estado, s.nota, COALESCE(u.nombre, ''),
		s.revisado, s.registrada_por IS NULL, s.creado
	FROM asistencia_solicitudes s JOIN trabajadores t ON t.id = s.trabajador_id LEFT JOIN usuarios u ON u.id = s.revisado_por`

func scanSolicitud(r pgx.CollectableRow) (Solicitud, error) {
	var x Solicitud
	var rev *time.Time
	err := r.Scan(&x.ID, &x.TrabajadorID, &x.Trabajador, &x.Doc, &x.Tipo, &x.Desde, &x.Hasta, &x.HoraDesde, &x.HoraHasta, &x.MarcaTipo,
		&x.Motivo, &x.ArchivoNombre, &x.Estado, &x.Nota, &x.RevisadoPor, &rev, &x.PorPortal, &x.Creado)
	if rev != nil {
		x.Revisado = *rev
	}
	return x, err
}

// Solicitudes lists the company's requests in a state (all when empty),
// of a worker (all with 0), newest first.
func (s *Service) Solicitudes(ctx context.Context, empresa int, estado string, trabajador int64) ([]Solicitud, error) {
	rows, err := s.pool.Query(ctx, solicitudSelect+` WHERE s.empresa_id=$1 AND ($2 = '' OR s.estado=$2) AND ($3 = 0 OR s.trabajador_id=$3)
		ORDER BY s.estado <> 'pendiente', s.creado DESC LIMIT 300`, empresa, estado, trabajador)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanSolicitud)
}

func (s *Service) Solicitud(ctx context.Context, empresa int, id int64) (Solicitud, error) {
	rows, err := s.pool.Query(ctx, solicitudSelect+` WHERE s.empresa_id=$1 AND s.id=$2`, empresa, id)
	if err != nil {
		return Solicitud{}, err
	}
	x, err := pgx.CollectExactlyOneRow(rows, scanSolicitud)
	if errors.Is(err, pgx.ErrNoRows) {
		return x, contab.ValidationError{"la solicitud no existe"}
	}
	return x, err
}

// NuevaSolicitud registers a request, by the worker (usuario 0) or by a
// user on their behalf, with its support (a medical certificate…).
func (s *Service) NuevaSolicitud(ctx context.Context, empresa, usuario int, x Solicitud, archivo []byte, archivoNombre string) (int64, error) {
	x.Motivo = strings.TrimSpace(x.Motivo)
	var errs contab.ValidationError
	if !valido(TiposSolicitud, x.Tipo) {
		errs = append(errs, "elija el tipo de solicitud")
	}
	if x.Desde.IsZero() {
		errs = append(errs, "indique la fecha")
	}
	if x.Tipo == "permiso" || x.Tipo == "omision" || x.Hasta.IsZero() {
		x.Hasta = x.Desde
	}
	if x.Hasta.Before(x.Desde) {
		errs = append(errs, "la fecha final es anterior a la inicial")
	}
	if x.Hasta.Sub(x.Desde) > 366*24*time.Hour {
		errs = append(errs, "una solicitud cubre hasta un año")
	}
	switch x.Tipo {
	case "permiso":
		d, ok1 := minutos(x.HoraDesde)
		h, ok2 := minutos(x.HoraHasta)
		if !ok1 || !ok2 || h <= d {
			errs = append(errs, "indique desde y hasta qué hora es el permiso")
		}
	case "omision":
		if _, ok := minutos(x.HoraDesde); !ok {
			errs = append(errs, "indique a qué hora debió marcar")
		}
		if x.MarcaTipo != "entrada" && x.MarcaTipo != "salida" {
			errs = append(errs, "indique si olvidó la entrada o la salida")
		}
		if x.Desde.After(hoy()) {
			errs = append(errs, "solo se regulariza una marcación pasada")
		}
	default:
		x.HoraDesde, x.HoraHasta, x.MarcaTipo = "", "", ""
	}
	if x.Motivo == "" {
		errs = append(errs, "indique el motivo")
	}
	tipoArchivo := ""
	if len(archivo) > 0 {
		tipoArchivo = http.DetectContentType(archivo)
		if len(archivo) > 5<<20 {
			errs = append(errs, "el archivo supera los 5 MB")
		} else if tipoArchivo != "image/jpeg" && tipoArchivo != "image/png" && tipoArchivo != "image/webp" && tipoArchivo != "application/pdf" {
			errs = append(errs, "el sustento debe ser una imagen o un PDF")
		}
	}
	if len(errs) > 0 {
		return 0, errs
	}
	if _, err := s.Trabajador(ctx, empresa, x.TrabajadorID); err != nil {
		return 0, err
	}
	var traslape bool
	s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM asistencia_solicitudes WHERE trabajador_id=$1 AND estado IN ('pendiente', 'aprobada')
		AND tipo NOT IN ('permiso', 'omision') AND $2 NOT IN ('permiso', 'omision') AND desde <= $4 AND hasta >= $3)`,
		x.TrabajadorID, x.Tipo, x.Desde, x.Hasta).Scan(&traslape)
	if traslape {
		return 0, contab.ValidationError{"ya hay otra solicitud de esas fechas"}
	}
	if i := strings.LastIndexAny(archivoNombre, `/\`); i >= 0 {
		archivoNombre = archivoNombre[i+1:]
	}
	var datos []byte
	if len(archivo) > 0 {
		datos = archivo
	}
	var id int64
	err := s.pool.QueryRow(ctx, `INSERT INTO asistencia_solicitudes (empresa_id, trabajador_id, tipo, desde, hasta, hora_desde, hora_hasta, marca_tipo,
			motivo, archivo, archivo_nombre, archivo_tipo, registrada_por) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13) RETURNING id`,
		empresa, x.TrabajadorID, x.Tipo, x.Desde, x.Hasta, x.HoraDesde, x.HoraHasta, x.MarcaTipo, x.Motivo, datos, archivoNombre, tipoArchivo,
		nullUsuario(usuario)).Scan(&id)
	return id, err
}

// Revisar approves or rejects a pending request; a rejection needs its
// reason. Approving a forgotten mark registers it by hand.
func (s *Service) Revisar(ctx context.Context, empresa, usuario int, id int64, aprobar bool, nota string) error {
	nota = strings.TrimSpace(nota)
	x, err := s.Solicitud(ctx, empresa, id)
	if err != nil {
		return err
	}
	if x.Estado != "pendiente" {
		return contab.ValidationError{"la solicitud ya fue revisada"}
	}
	estado := "aprobada"
	if !aprobar {
		estado = "rechazada"
		if nota == "" {
			return contab.ValidationError{"indique el motivo del rechazo"}
		}
	}
	if aprobar && x.Tipo == "omision" {
		h, _ := minutos(x.HoraDesde)
		momento := time.Date(x.Desde.Year(), x.Desde.Month(), x.Desde.Day(), h/60, h%60, 0, 0, Peru)
		if _, err := s.Marcar(ctx, empresa, x.TrabajadorID, NuevaMarca{Momento: momento, Tipo: x.MarcaTipo, Origen: Manual, Usuario: usuario,
			Motivo: fmt.Sprintf("Solicitud %d: %s", x.ID, x.Motivo)}); err != nil {
			return err
		}
	}
	_, err = s.pool.Exec(ctx, `UPDATE asistencia_solicitudes SET estado=$3, nota=$4, revisado_por=$5, revisado=now()
		WHERE id=$1 AND empresa_id=$2 AND estado='pendiente'`, id, empresa, estado, nota, nullUsuario(usuario))
	return err
}

// AnularSolicitud withdraws a pending request (the worker's own, from the
// portal, with trabajador set).
func (s *Service) AnularSolicitud(ctx context.Context, empresa int, id, trabajador int64) error {
	t, err := s.pool.Exec(ctx, `UPDATE asistencia_solicitudes SET estado='anulada' WHERE id=$1 AND empresa_id=$2 AND estado='pendiente'
		AND ($3 = 0 OR trabajador_id=$3)`, id, empresa, trabajador)
	if err == nil && t.RowsAffected() == 0 {
		return contab.ValidationError{"solo se anula una solicitud pendiente"}
	}
	return err
}

// ArchivoSolicitud returns a request's support (of the worker, with trabajador set).
func (s *Service) ArchivoSolicitud(ctx context.Context, empresa int, id, trabajador int64) ([]byte, string, string, error) {
	var b []byte
	var n, t string
	err := s.pool.QueryRow(ctx, `SELECT archivo, archivo_nombre, archivo_tipo FROM asistencia_solicitudes WHERE id=$1 AND empresa_id=$2
		AND archivo IS NOT NULL AND ($3 = 0 OR trabajador_id=$3)`, id, empresa, trabajador).Scan(&b, &n, &t)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, "", "", contab.ValidationError{"la solicitud no tiene sustento"}
	}
	return b, n, t, err
}

// ---- horas extra ----

// Extra is a day with overtime to approve.
type Extra struct {
	TrabajadorID      int64
	Trabajador        string
	Fecha             time.Time
	Turno             string // the shift's end
	Salida            string
	Minutos, Aprobado int
}

// ExtrasDelMes lists the days of a month with overtime worked, approved or not.
func (s *Service) ExtrasDelMes(ctx context.Context, empresa, anio, mes int) ([]Extra, error) {
	resumen, err := s.ResumenMes(ctx, empresa, anio, mes)
	if err != nil {
		return nil, err
	}
	desde, hasta := periodo(anio, mes)
	var out []Extra
	for _, r := range resumen {
		if r.HorarioID == 0 {
			continue
		}
		dias, err := s.Calcular(ctx, empresa, r.ID, desde, hasta)
		if err != nil {
			return nil, err
		}
		for _, d := range dias {
			if d.ExtraMin > 0 || d.ExtraAprobadaMin > 0 {
				e := Extra{TrabajadorID: r.ID, Trabajador: r.Nombre, Fecha: d.Fecha, Salida: d.SalidaHora(), Minutos: d.ExtraMin,
					Aprobado: d.ExtraAprobadaMin}
				if d.Turno != nil {
					e.Turno = d.Turno.Salida
				}
				out = append(out, e)
			}
		}
	}
	return out, nil
}

// AprobarExtra approves (or with 0, rejects) the overtime of a day, up to
// what was worked past the shift.
func (s *Service) AprobarExtra(ctx context.Context, empresa, usuario int, trabajador int64, fecha time.Time, minutos int, nota string) error {
	dias, err := s.Calcular(ctx, empresa, trabajador, fecha, fecha)
	if err != nil {
		return err
	}
	if minutos < 0 || minutos > dias[0].ExtraMin {
		return contab.ValidationError{fmt.Sprintf("se aprueban hasta %d minutos: los que se trabajó después del turno", dias[0].ExtraMin)}
	}
	_, err = s.pool.Exec(ctx, `INSERT INTO asistencia_extras (trabajador_id, fecha, minutos, aprobado_por, nota) VALUES ($1,$2,$3,$4,$5)
		ON CONFLICT (trabajador_id, fecha) DO UPDATE SET minutos=EXCLUDED.minutos, aprobado_por=EXCLUDED.aprobado_por, aprobado=now(),
			nota=EXCLUDED.nota`, trabajador, fecha, minutos, nullUsuario(usuario), strings.TrimSpace(nota))
	return err
}

// ---- portal del trabajador ----

// Sesion is a worker signed in to the portal.
type Sesion struct {
	Licencia, Empresa int
	Trabajador        Trabajador
	CSRF              string
}

func azar() string {
	b := make([]byte, 32)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func huella(token string) string {
	h := sha256.Sum256([]byte(token))
	return hex.EncodeToString(h[:])
}

// DuracionSesion is how long a portal session lasts.
const DuracionSesion = 12 * time.Hour

// IniciarSesion opens a portal session for a worker whose PIN was checked;
// it returns the cookie's token (only its hash is stored).
func (s *Service) IniciarSesion(ctx context.Context, licencia int, trabajador int64) (string, error) {
	token := azar()
	_, err := s.pool.Exec(ctx, `INSERT INTO trabajador_sesiones (token, licencia_id, trabajador_id, csrf, expira) VALUES ($1,$2,$3,$4,$5)`,
		huella(token), licencia, trabajador, azar(), time.Now().Add(DuracionSesion))
	return token, err
}

// SesionDe finds a portal session; the context then needs its licence.
func (s *Service) SesionDe(ctx context.Context, token string) (Sesion, error) {
	var se Sesion
	var trabajador int64
	err := s.pool.QueryRow(ctx, `SELECT x.licencia_id, x.trabajador_id, x.csrf FROM trabajador_sesiones x JOIN licencias l ON l.id = x.licencia_id
		WHERE x.token=$1 AND x.expira > now() AND l.activo`, huella(token)).Scan(&se.Licencia, &trabajador, &se.CSRF)
	if err != nil {
		return se, err
	}
	se.Trabajador.ID = trabajador
	return se, nil
}

// CompletarSesion reads the worker of a session, in its licence's context.
func (s *Service) CompletarSesion(ctx context.Context, se *Sesion) error {
	var empresa int
	if err := s.pool.QueryRow(ctx, `SELECT empresa_id FROM trabajadores WHERE id=$1 AND (fecha_cese IS NULL OR fecha_cese >= CURRENT_DATE)`,
		se.Trabajador.ID).Scan(&empresa); err != nil {
		return err
	}
	t, err := s.Trabajador(ctx, empresa, se.Trabajador.ID)
	se.Empresa, se.Trabajador = empresa, t
	return err
}

// CerrarSesion ends a portal session.
func (s *Service) CerrarSesion(ctx context.Context, token string) {
	s.pool.Exec(ctx, `DELETE FROM trabajador_sesiones WHERE token=$1 OR expira < now()`, huella(token))
}

// CambiarPIN lets a worker change their PIN, knowing the current one.
func (s *Service) CambiarPIN(ctx context.Context, empresa int, trabajador int64, actual, nuevo string) error {
	t, err := s.Trabajador(ctx, empresa, trabajador)
	if err != nil {
		return err
	}
	if _, _, err := s.VerificarPIN(ctx, empresa, t.Doc, actual); err != nil {
		return contab.ValidationError{"el PIN actual no es correcto"}
	}
	return s.FijarPIN(ctx, empresa, trabajador, nuevo)
}

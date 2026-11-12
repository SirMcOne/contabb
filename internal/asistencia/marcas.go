package asistencia

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"

	"contabb/internal/contab"
)

// Origins of a mark.
const (
	Portal  = "portal"  // the worker's phone
	Quiosco = "quiosco" // a shared device at the workplace
	Reloj   = "reloj"   // imported from a time clock
	Manual  = "manual"  // registered by hand, with its reason
)

var Origenes = []Opcion{{Portal, "Celular del trabajador"}, {Quiosco, "Quiosco"}, {Reloj, "Reloj de marcación"}, {Manual, "Registro manual"}}

func NombreOrigen(c string) string { return nombre(Origenes, c) }

// ---- PIN ----

// intentosPIN wrong PINs in a row lock the worker for bloqueoPIN.
const (
	intentosPIN = 5
	bloqueoPIN  = 15 * time.Minute
)

// FijarPIN sets the PIN a worker marks and enters the portal with: 4 to 8 digits.
func (s *Service) FijarPIN(ctx context.Context, empresa int, trabajador int64, pin string) error {
	pin = strings.TrimSpace(pin)
	if len(pin) < 4 || len(pin) > 8 || strings.Trim(pin, "0123456789") != "" {
		return contab.ValidationError{"el PIN tiene de 4 a 8 dígitos"}
	}
	h, err := bcrypt.GenerateFromPassword([]byte(pin), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	t, err := s.pool.Exec(ctx, `UPDATE trabajadores SET pin_hash=$3, pin_fallos=0, pin_bloqueo=NULL WHERE id=$1 AND empresa_id=$2`,
		trabajador, empresa, string(h))
	if err == nil && t.RowsAffected() == 0 {
		return contab.ValidationError{"el trabajador no existe"}
	}
	return err
}

// hashFalso makes an unknown document take as long as a wrong PIN.
var hashFalso, _ = bcrypt.GenerateFromPassword([]byte("contabb"), bcrypt.DefaultCost)

// errPIN is the same answer for an unknown document and a wrong PIN.
var errPIN = contab.ValidationError{"documento o PIN incorrecto"}

// VerificarPIN finds the worker of a document with its PIN, among the
// companies of the context's licence (empresa 0) or of one. After too
// many wrong PINs the worker is locked for a while.
func (s *Service) VerificarPIN(ctx context.Context, empresa int, doc, pin string) (Trabajador, int, error) {
	var id int64
	var emp int
	var hash string
	var bloqueo *time.Time
	err := s.pool.QueryRow(ctx, `SELECT id, empresa_id, pin_hash, pin_bloqueo FROM trabajadores
		WHERE numero_doc=$1 AND ($2 = 0 OR empresa_id=$2) AND fecha_ingreso <= CURRENT_DATE AND (fecha_cese IS NULL OR fecha_cese >= CURRENT_DATE)
		ORDER BY fecha_ingreso DESC LIMIT 1`, strings.TrimSpace(doc), empresa).Scan(&id, &emp, &hash, &bloqueo)
	if errors.Is(err, pgx.ErrNoRows) {
		bcrypt.CompareHashAndPassword(hashFalso, []byte(pin)) // takes as long as a wrong PIN
		return Trabajador{}, 0, errPIN
	}
	if err != nil {
		return Trabajador{}, 0, err
	}
	if bloqueo != nil && bloqueo.After(time.Now()) {
		return Trabajador{}, 0, contab.ValidationError{fmt.Sprintf("demasiados intentos: espere hasta las %s", bloqueo.In(Peru).Format("15:04"))}
	}
	if hash == "" || bcrypt.CompareHashAndPassword([]byte(hash), []byte(strings.TrimSpace(pin))) != nil {
		s.pool.Exec(ctx, `UPDATE trabajadores SET pin_fallos = pin_fallos + 1,
			pin_bloqueo = CASE WHEN pin_fallos + 1 >= $2 THEN now() + $3::interval END WHERE id=$1`,
			id, intentosPIN, fmt.Sprintf("%d minutes", int(bloqueoPIN.Minutes())))
		return Trabajador{}, 0, errPIN
	}
	s.pool.Exec(ctx, `UPDATE trabajadores SET pin_fallos=0, pin_bloqueo=NULL WHERE id=$1`, id)
	t, err := s.Trabajador(ctx, emp, id)
	return t, emp, err
}

// ---- marcaciones ----

// Marca is an entry or exit mark.
type Marca struct {
	ID            int64
	TrabajadorID  int64
	Momento       time.Time
	Tipo, Origen  string
	Latitud       *float64
	Longitud      *float64
	Distancia     *int
	TieneFoto     bool
	Motivo        string
	RegistradoPor string
	Anulada       time.Time
	AnuladaPor    string
	MotivoAnulada string
}

// Hora is the mark's time in Peru.
func (m Marca) Hora() string { return m.Momento.In(Peru).Format("15:04") }

// Vigente tells a mark not voided.
func (m Marca) Vigente() bool { return m.Anulada.IsZero() }

// NuevaMarca is a mark to register.
type NuevaMarca struct {
	Momento   time.Time // zero: now
	Tipo      string    // entrada or salida; empty: the one that follows
	Origen    string
	Latitud   *float64
	Longitud  *float64
	Precision *float64
	Foto      []byte
	IP        string
	Motivo    string // required by hand
	Usuario   int    // who registered it by hand
}

// distanciaM is the distance in metres between two points (haversine).
func distanciaM(lat1, lon1, lat2, lon2 float64) int {
	const r = 6371000.0
	rad := math.Pi / 180
	dLat, dLon := (lat2-lat1)*rad, (lon2-lon1)*rad
	a := math.Sin(dLat/2)*math.Sin(dLat/2) + math.Cos(lat1*rad)*math.Cos(lat2*rad)*math.Sin(dLon/2)*math.Sin(dLon/2)
	return int(math.Round(2 * r * math.Asin(math.Sqrt(a))))
}

// Siguiente is the type of a worker's next mark of the day: entrada when
// the last valid mark of the day was a salida, or there was none.
func (s *Service) Siguiente(ctx context.Context, empresa int, trabajador int64, cuando time.Time) string {
	dia := fechaLocal(cuando)
	var tipo string
	s.pool.QueryRow(ctx, `SELECT tipo FROM asistencia_marcas WHERE empresa_id=$1 AND trabajador_id=$2 AND anulada IS NULL
		AND momento >= $3 AND momento < $4 AND momento <= $5 ORDER BY momento DESC LIMIT 1`,
		empresa, trabajador, dia.Add(5*time.Hour), dia.Add(29*time.Hour), cuando).Scan(&tipo)
	if tipo == "entrada" {
		return "salida"
	}
	return "entrada"
}

// Marcar registers a mark. From the portal it follows the company's rules
// on location and photo; by hand it needs its reason. The same mark twice
// within two minutes is refused.
func (s *Service) Marcar(ctx context.Context, empresa int, trabajador int64, m NuevaMarca) (Marca, error) {
	t, err := s.Trabajador(ctx, empresa, trabajador)
	if err != nil {
		return Marca{}, err
	}
	cfg, err := s.Config(ctx, empresa)
	if err != nil {
		return Marca{}, err
	}
	if m.Momento.IsZero() {
		m.Momento = time.Now()
	}
	var errs contab.ValidationError
	dia := fechaLocal(m.Momento)
	if dia.Before(t.Ingreso) || (!t.Cese.IsZero() && t.Cese.Year() > 1 && dia.After(t.Cese)) {
		errs = append(errs, "el trabajador no labora en esa fecha")
	}
	if m.Momento.After(time.Now().Add(5 * time.Minute)) {
		errs = append(errs, "no se marca a futuro")
	}
	if m.Tipo == "" {
		m.Tipo = s.Siguiente(ctx, empresa, trabajador, m.Momento)
	}
	if m.Tipo != "entrada" && m.Tipo != "salida" {
		errs = append(errs, "la marcación es de entrada o de salida")
	}
	var distancia *int
	switch m.Origen {
	case Portal:
		if !cfg.MarcacionPortal {
			errs = append(errs, "la empresa no permite marcar desde el celular: use el quiosco")
		}
		if m.Latitud != nil && m.Longitud != nil && cfg.Latitud != nil {
			d := distanciaM(*cfg.Latitud, *cfg.Longitud, *m.Latitud, *m.Longitud)
			distancia = &d
		}
		if cfg.ExigirUbicacion {
			switch {
			case distancia == nil:
				errs = append(errs, "active la ubicación del celular para marcar")
			case *distancia > cfg.Radio+precisionTolerada(m.Precision):
				errs = append(errs, fmt.Sprintf("está a %d m del local: marque desde el lugar de trabajo", *distancia))
			}
		}
		if cfg.ExigirFoto && len(m.Foto) == 0 {
			errs = append(errs, "tome la foto para marcar")
		}
	case Quiosco, Reloj:
	case Manual:
		if strings.TrimSpace(m.Motivo) == "" {
			errs = append(errs, "indique el motivo de la marcación manual")
		}
	default:
		errs = append(errs, "origen de la marcación desconocido")
	}
	if len(m.Foto) > 0 {
		if len(m.Foto) > 3<<20 {
			errs = append(errs, "la foto supera los 3 MB")
		} else if tipo := http.DetectContentType(m.Foto); tipo != "image/jpeg" && tipo != "image/png" && tipo != "image/webp" {
			errs = append(errs, "la foto debe ser una imagen")
		}
	}
	if len(errs) > 0 {
		return Marca{}, errs
	}
	var repetida bool
	s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM asistencia_marcas WHERE trabajador_id=$1 AND tipo=$2 AND anulada IS NULL
		AND momento BETWEEN $3::timestamptz - interval '2 minutes' AND $3::timestamptz + interval '2 minutes')`, trabajador, m.Tipo, m.Momento).
		Scan(&repetida)
	if repetida {
		return Marca{}, contab.ValidationError{fmt.Sprintf("ya marcó su %s hace un momento", m.Tipo)}
	}
	var foto []byte
	if len(m.Foto) > 0 {
		foto = m.Foto
	}
	var id int64
	if err := s.pool.QueryRow(ctx, `INSERT INTO asistencia_marcas (empresa_id, trabajador_id, momento, tipo, origen, latitud, longitud, precision_m,
			distancia, foto, ip, motivo, registrado_por) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13) RETURNING id`,
		empresa, trabajador, m.Momento, m.Tipo, m.Origen, m.Latitud, m.Longitud, m.Precision, distancia, foto, m.IP,
		strings.TrimSpace(m.Motivo), nullUsuario(m.Usuario)).Scan(&id); err != nil {
		return Marca{}, err
	}
	return Marca{ID: id, TrabajadorID: trabajador, Momento: m.Momento, Tipo: m.Tipo, Origen: m.Origen, Distancia: distancia}, nil
}

// precisionTolerada is the GPS error accepted beyond the radius, up to 100 m.
func precisionTolerada(p *float64) int {
	if p == nil || *p <= 0 {
		return 0
	}
	return int(math.Min(*p, 100))
}

// AnularMarca voids a mark with its reason; the register keeps it.
func (s *Service) AnularMarca(ctx context.Context, empresa, usuario int, id int64, motivo string) error {
	motivo = strings.TrimSpace(motivo)
	if motivo == "" {
		return contab.ValidationError{"indique el motivo de la anulación"}
	}
	t, err := s.pool.Exec(ctx, `UPDATE asistencia_marcas SET anulada=now(), anulada_por=$3, motivo_anulada=$4
		WHERE id=$1 AND empresa_id=$2 AND anulada IS NULL`, id, empresa, nullUsuario(usuario), motivo)
	if err == nil && t.RowsAffected() == 0 {
		return contab.ValidationError{"la marcación no existe o ya está anulada"}
	}
	return err
}

// Marcas lists a worker's marks (or every worker's, with trabajador 0)
// between two dates, voided ones included.
func (s *Service) Marcas(ctx context.Context, empresa int, trabajador int64, desde, hasta time.Time) ([]Marca, error) {
	rows, err := s.pool.Query(ctx, `SELECT m.id, m.trabajador_id, m.momento, m.tipo, m.origen, m.latitud, m.longitud, m.distancia,
			m.foto IS NOT NULL, m.motivo, COALESCE(ur.nombre, ''), m.anulada, COALESCE(ua.nombre, ''), m.motivo_anulada
		FROM asistencia_marcas m LEFT JOIN usuarios ur ON ur.id = m.registrado_por LEFT JOIN usuarios ua ON ua.id = m.anulada_por
		WHERE m.empresa_id=$1 AND ($2 = 0 OR m.trabajador_id=$2) AND m.momento >= $3 AND m.momento < $4 ORDER BY m.momento`,
		empresa, trabajador, desde.Add(5*time.Hour), hasta.Add(29*time.Hour))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Marca, error) {
		var m Marca
		var anulada *time.Time
		err := r.Scan(&m.ID, &m.TrabajadorID, &m.Momento, &m.Tipo, &m.Origen, &m.Latitud, &m.Longitud, &m.Distancia, &m.TieneFoto, &m.Motivo,
			&m.RegistradoPor, &anulada, &m.AnuladaPor, &m.MotivoAnulada)
		if anulada != nil {
			m.Anulada = *anulada
		}
		return m, err
	})
}

// Foto returns the photo of a mark.
func (s *Service) Foto(ctx context.Context, empresa int, id int64) ([]byte, error) {
	var b []byte
	err := s.pool.QueryRow(ctx, `SELECT foto FROM asistencia_marcas WHERE id=$1 AND empresa_id=$2 AND foto IS NOT NULL`, id, empresa).Scan(&b)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, contab.ValidationError{"la marcación no tiene foto"}
	}
	return b, err
}

// ImportarReloj registers the marks of a time clock: lines "documento;
// AAAA-MM-DD HH:MM[;entrada|salida]" (without the type, marks alternate).
// Every line is checked first: with any error nothing is saved. Marks
// already registered (same worker and minute) are skipped.
func (s *Service) ImportarReloj(ctx context.Context, empresa int, texto string) (int, int, error) {
	type fila struct {
		trabajador int64
		momento    time.Time
		tipo       string
	}
	docs := map[string]int64{}
	rows, err := s.pool.Query(ctx, `SELECT numero_doc, id FROM trabajadores WHERE empresa_id=$1`, empresa)
	if err != nil {
		return 0, 0, err
	}
	for rows.Next() {
		var d string
		var id int64
		rows.Scan(&d, &id)
		docs[d] = id
	}
	rows.Close()
	var filas []fila
	var errs contab.ValidationError
	for n, linea := range strings.Split(texto, "\n") {
		linea = strings.TrimSpace(strings.ReplaceAll(linea, ",", ";"))
		if linea == "" || strings.HasPrefix(linea, "#") {
			continue
		}
		p := strings.Split(linea, ";")
		if len(p) < 2 || len(p) > 3 {
			errs = append(errs, fmt.Sprintf("línea %d: use documento;AAAA-MM-DD HH:MM;tipo", n+1))
			continue
		}
		id, ok := docs[strings.TrimSpace(p[0])]
		if !ok {
			errs = append(errs, fmt.Sprintf("línea %d: no hay un trabajador con el documento %s", n+1, strings.TrimSpace(p[0])))
			continue
		}
		mom, err := time.ParseInLocation("2006-01-02 15:04", strings.TrimSpace(p[1]), Peru)
		if err != nil {
			errs = append(errs, fmt.Sprintf("línea %d: la fecha y hora es AAAA-MM-DD HH:MM", n+1))
			continue
		}
		tipo := ""
		if len(p) == 3 {
			tipo = strings.ToLower(strings.TrimSpace(p[2]))
			if tipo != "entrada" && tipo != "salida" && tipo != "" {
				errs = append(errs, fmt.Sprintf("línea %d: el tipo es entrada o salida", n+1))
				continue
			}
		}
		filas = append(filas, fila{id, mom, tipo})
	}
	if len(errs) > 0 {
		return 0, 0, errs
	}
	nuevas, repetidas := 0, 0
	for _, f := range filas {
		var existe bool
		s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM asistencia_marcas WHERE trabajador_id=$1 AND anulada IS NULL
			AND date_trunc('minute', momento) = date_trunc('minute', $2::timestamptz))`, f.trabajador, f.momento).Scan(&existe)
		if existe {
			repetidas++
			continue
		}
		if _, err := s.Marcar(ctx, empresa, f.trabajador, NuevaMarca{Momento: f.momento, Tipo: f.tipo, Origen: Reloj}); err != nil {
			return nuevas, repetidas, fmt.Errorf("%s: %w", f.momento.Format("02/01/2006 15:04"), err)
		}
		nuevas++
	}
	return nuevas, repetidas, nil
}

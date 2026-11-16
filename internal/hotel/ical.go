package hotel

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"
	"syscall"
	"time"

	"contabb/internal/contab"
	"contabb/internal/db"

	"github.com/jackc/pgx/v5"
)

// CanalICal is an OTA listing synced by iCal with a room: contabb reads the
// OTA's calendar (Importar) and gives the OTA the room's under Token.
type CanalICal struct {
	ID           int
	HabitacionID int
	Habitacion   string // its number
	Nombre       string // Airbnb, Booking.com
	Importar     string // the OTA's calendar address; "" exports only
	Token        string
	Activo       bool
	Leido        *time.Time
	Resultado    string // of the last read
	Eventos      int
}

// DiasICal is how far the room's calendar goes.
const DiasICal = 400

// cadaICal is how often the OTAs' calendars are read.
const cadaICal = 15 * time.Minute

const canalICalSelect = `SELECT c.id, c.habitacion_id, h.numero, c.nombre, c.importar, c.token, c.activo, c.leido, c.resultado, c.eventos
	FROM hot_calendarios c JOIN hot_habitaciones h ON h.id = c.habitacion_id`

// Calendarios lists the synced listings by room and name.
func (s *Service) CanalesICal(ctx context.Context, empresa int) ([]CanalICal, error) {
	rows, err := s.pool.Query(ctx, canalICalSelect+` WHERE c.empresa_id=$1 ORDER BY h.numero, c.nombre`, empresa)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[CanalICal])
}

func (s *Service) canalICal(ctx context.Context, empresa, id int) (CanalICal, error) {
	rows, err := s.pool.Query(ctx, canalICalSelect+` WHERE c.empresa_id=$1 AND c.id=$2`, empresa, id)
	if err != nil {
		return CanalICal{}, err
	}
	c, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[CanalICal])
	if errors.Is(err, pgx.ErrNoRows) {
		return c, contab.ValidationError{"el calendario no existe"}
	}
	return c, err
}

// GuardarCanalICal creates a listing (ID 0), with its token, or changes
// its name, calendar address and whether it is synced; the room stays.
func (s *Service) GuardarCanalICal(ctx context.Context, empresa int, c CanalICal) (int, error) {
	c.Nombre, c.Importar = strings.TrimSpace(c.Nombre), strings.TrimSpace(c.Importar)
	var errs contab.ValidationError
	if c.Nombre == "" {
		errs = append(errs, "indique el nombre del canal (Airbnb, Booking.com)")
	}
	if u, err := url.Parse(c.Importar); c.Importar != "" && (err != nil || u.Scheme != "https" || u.Host == "") {
		errs = append(errs, "la dirección del calendario de la OTA empieza con https://")
	}
	if c.ID == 0 {
		var ok bool
		if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM hot_habitaciones WHERE id=$1 AND empresa_id=$2 AND activo)`,
			c.HabitacionID, empresa).Scan(&ok); err != nil {
			return 0, err
		}
		if !ok {
			errs = append(errs, "elija una habitación activa")
		}
	}
	if len(errs) > 0 {
		return 0, errs
	}
	var err error
	if c.ID == 0 {
		if c.Token, err = token(24); err != nil {
			return 0, err
		}
		err = s.pool.QueryRow(ctx, `INSERT INTO hot_calendarios (empresa_id, habitacion_id, nombre, importar, token, activo)
			VALUES ($1,$2,$3,$4,$5,$6) RETURNING id`, empresa, c.HabitacionID, c.Nombre, c.Importar, c.Token, c.Activo).Scan(&c.ID)
	} else {
		t, e := s.pool.Exec(ctx, `UPDATE hot_calendarios SET nombre=$3, importar=$4, activo=$5 WHERE id=$1 AND empresa_id=$2`,
			c.ID, empresa, c.Nombre, c.Importar, c.Activo)
		err = e
		if err == nil && t.RowsAffected() == 0 {
			return 0, contab.ValidationError{"el calendario no existe"}
		}
	}
	if err != nil && strings.Contains(err.Error(), "hot_calendarios_empresa_id_habitacion_id_nombre_key") {
		return 0, contab.ValidationError{"la habitación ya tiene un calendario con ese nombre"}
	}
	return c.ID, err
}

// EliminarCanalICal deletes a listing: its bookings stay, no longer synced.
func (s *Service) EliminarCanalICal(ctx context.Context, empresa, id int) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM hot_calendarios WHERE id=$1 AND empresa_id=$2`, id, empresa)
	return err
}

// ---- exportar ----

// ExportarICal is the room's calendar of an active listing, by its
// token: the nights it cannot be sold from today on, with no guest data.
// A night is closed when the room is out of order, held by a booking or a
// stay, or kept for the bookings of its type with no room assigned yet
// (the type's free rooms, in their order, take those first). The bookings
// brought from this same calendar are left out: the OTA has them. The
// context must carry the address's licence.
func (s *Service) ExportarICal(ctx context.Context, tok string) ([]byte, error) {
	var empresa, cal, habitacion, tipo int
	var activa bool
	if len(tok) < 16 {
		return nil, pgx.ErrNoRows
	}
	err := s.pool.QueryRow(ctx, `SELECT c.empresa_id, c.id, h.id, h.tipo_id, h.activo FROM hot_calendarios c
			JOIN hot_habitaciones h ON h.id = c.habitacion_id JOIN licencias l ON l.id = c.licencia_id
		WHERE c.token=$1 AND c.activo AND l.activo`, tok).Scan(&empresa, &cal, &habitacion, &tipo, &activa)
	if err != nil {
		return nil, err
	}
	desde := Hoy()
	hasta := desde.AddDate(0, 0, DiasICal)
	cerradas := make([]bool, DiasICal)
	if !activa {
		for i := range cerradas {
			cerradas[i] = true
		}
	} else if cerradas, err = s.nochesCerradas(ctx, empresa, cal, habitacion, tipo, desde, hasta); err != nil {
		return nil, err
	}
	var b bytes.Buffer
	b.WriteString("BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//contabb//Hotel//ES\r\nCALSCALE:GREGORIAN\r\nMETHOD:PUBLISH\r\n")
	sello := time.Now().UTC().Format("20060102T150405Z")
	for i := 0; i < len(cerradas); i++ {
		if !cerradas[i] {
			continue
		}
		j := i
		for j < len(cerradas) && cerradas[j] {
			j++
		}
		inicio, fin := desde.AddDate(0, 0, i), desde.AddDate(0, 0, j)
		fmt.Fprintf(&b, "BEGIN:VEVENT\r\nUID:%s-%d-%d@contabb\r\nDTSTAMP:%s\r\nDTSTART;VALUE=DATE:%s\r\nDTEND;VALUE=DATE:%s\r\n"+
			"SUMMARY:No disponible\r\nEND:VEVENT\r\n", inicio.Format("20060102"), habitacion, cal, sello, inicio.Format("20060102"),
			fin.Format("20060102"))
		i = j
	}
	b.WriteString("END:VCALENDAR\r\n")
	return b.Bytes(), nil
}

// nochesCerradas tells, night by night from desde, whether the room cannot
// be sold.
func (s *Service) nochesCerradas(ctx context.Context, empresa, cal, habitacion, tipo int, desde, hasta time.Time) ([]bool, error) {
	n := int(hasta.Sub(desde).Hours() / 24)
	noche := func(d time.Time) int { return int(d.Sub(desde).Hours() / 24) }
	// the type's rooms, in the order the free ones take the bookings with no room
	todas, err := s.Habitaciones(ctx, empresa, true)
	if err != nil {
		return nil, err
	}
	var habs []Habitacion
	ocupada := map[int][]bool{}
	for _, h := range todas {
		if h.TipoID != tipo {
			continue
		}
		habs = append(habs, h)
		o := make([]bool, n)
		for i := range o {
			o[i] = h.Bloqueada(desde.AddDate(0, 0, i))
		}
		ocupada[h.ID] = o
	}
	marcar := func(hab int, llegada, salida time.Time) {
		o := ocupada[hab]
		if o == nil {
			return
		}
		for d := llegada; d.Before(salida); d = d.AddDate(0, 0, 1) {
			if i := noche(d); i >= 0 && i < n {
				o[i] = true
			}
		}
	}
	sinAsignar := make([]int, n)
	rows, err := s.pool.Query(ctx, `SELECT COALESCE(l.habitacion_id, 0), r.llegada, r.salida FROM hot_reserva_habitaciones l
			JOIN hot_reservas r ON r.id = l.reserva_id
		WHERE r.empresa_id=$1 AND l.tipo_id=$2 AND r.estado IN `+ocupa+` AND r.llegada < $4 AND r.salida > $3
			AND r.calendario_id IS DISTINCT FROM $5
		UNION ALL
		SELECT e.habitacion_id, e.llegada, greatest(e.salida_prevista, $3::date + 1) FROM hot_estadias e JOIN hot_habitaciones h ON h.id = e.habitacion_id
		WHERE e.empresa_id=$1 AND h.tipo_id=$2 AND e.estado = 'en_casa'`, empresa, tipo, desde, hasta, cal)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var hab int
		var llegada, salida time.Time
		if err := rows.Scan(&hab, &llegada, &salida); err != nil {
			rows.Close()
			return nil, err
		}
		if hab != 0 {
			marcar(hab, llegada, salida)
			continue
		}
		for d := llegada; d.Before(salida); d = d.AddDate(0, 0, 1) {
			if i := noche(d); i >= 0 && i < n {
				sinAsignar[i]++
			}
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	cerradas := make([]bool, n)
	for i := range cerradas {
		if ocupada[habitacion][i] {
			cerradas[i] = true
			continue
		}
		// the free rooms before this one take the bookings with no room first
		antes := 0
		for _, h := range habs {
			if h.ID == habitacion {
				break
			}
			if !ocupada[h.ID][i] {
				antes++
			}
		}
		cerradas[i] = sinAsignar[i] > antes
	}
	return cerradas, nil
}

// ---- importar ----

// eventoICal is a VEVENT of an OTA's calendar: the nights from Desde to
// Hasta (not included).
type eventoICal struct {
	UID, Resumen, Detalle string
	Desde, Hasta          time.Time
}

// leerICal reads the events of a calendar, leaving out the cancelled ones.
func leerICal(datos []byte) ([]eventoICal, error) {
	texto := strings.ReplaceAll(string(datos), "\r\n", "\n")
	texto = strings.NewReplacer("\n ", "", "\n\t", "").Replace(texto) // unfold
	if !strings.Contains(texto, "BEGIN:VCALENDAR") {
		return nil, contab.ValidationError{"la dirección no devuelve un calendario iCal"}
	}
	var lista []eventoICal
	var ev *eventoICal
	cancelado := false
	for _, linea := range strings.Split(texto, "\n") {
		linea = strings.TrimRight(linea, "\r")
		nombre, valor, ok := strings.Cut(linea, ":")
		if !ok {
			continue
		}
		nombre, params, _ := strings.Cut(strings.ToUpper(nombre), ";")
		switch {
		case nombre == "BEGIN" && valor == "VEVENT":
			ev, cancelado = &eventoICal{}, false
		case ev == nil:
		case nombre == "END" && valor == "VEVENT":
			if ev.Hasta.IsZero() && !ev.Desde.IsZero() {
				ev.Hasta = ev.Desde.AddDate(0, 0, 1)
			}
			if !cancelado && !ev.Desde.IsZero() && ev.Desde.Before(ev.Hasta) {
				if ev.UID == "" {
					ev.UID = "sin-uid-" + ev.Desde.Format("20060102") + "-" + ev.Hasta.Format("20060102")
				}
				lista = append(lista, *ev)
			}
			ev = nil
		case nombre == "UID":
			ev.UID = strings.TrimSpace(valor)
		case nombre == "SUMMARY":
			ev.Resumen = textoICal(valor)
		case nombre == "DESCRIPTION":
			ev.Detalle = textoICal(valor)
		case nombre == "STATUS":
			cancelado = strings.EqualFold(strings.TrimSpace(valor), "CANCELLED")
		case nombre == "DTSTART", nombre == "DTEND":
			d, err := fechaICal(valor, params)
			if err != nil {
				return nil, contab.ValidationError{"fecha no válida en el calendario: " + valor}
			}
			if nombre == "DTSTART" {
				ev.Desde = d
			} else {
				ev.Hasta = d
			}
		}
	}
	return lista, nil
}

// fechaICal is the date of a DTSTART or DTEND: a date, or a time (in UTC
// when it ends in Z, taken in Peru).
func fechaICal(valor, params string) (time.Time, error) {
	valor = strings.TrimSpace(valor)
	if strings.HasSuffix(valor, "Z") {
		t, err := time.Parse("20060102T150405Z", valor)
		if err != nil {
			return t, err
		}
		t = t.In(peru)
		return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC), nil
	}
	if len(valor) < 8 {
		return time.Time{}, errors.New("fecha corta")
	}
	return time.Parse("20060102", valor[:8])
}

func textoICal(v string) string {
	v = strings.NewReplacer(`\n`, " ", `\N`, " ", `\,`, ",", `\;`, ";", `\\`, `\`).Replace(v)
	return strings.TrimSpace(v)
}

// soloPublicas refuses to connect to an address that is not public, so a
// calendar address cannot reach the server's own network.
func soloPublicas(network, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	ip := net.ParseIP(host)
	if ip == nil || ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() ||
		ip.IsMulticast() || ip.IsInterfaceLocalMulticast() || (ip.To4() != nil && ip.To4()[0] == 100 && ip.To4()[1]&0xc0 == 64) {
		return errors.New("la dirección no es pública")
	}
	return nil
}

var clienteICal = &http.Client{
	Timeout: 30 * time.Second,
	Transport: &http.Transport{
		DialContext:         (&net.Dialer{Timeout: 10 * time.Second, Control: soloPublicas}).DialContext,
		TLSHandshakeTimeout: 10 * time.Second,
		MaxIdleConns:        10,
		IdleConnTimeout:     time.Minute,
	},
	CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) >= 5 || r.URL.Scheme != "https" {
			return errors.New("redirección no permitida")
		}
		return nil
	},
}

// maxICal is the largest calendar read.
const maxICal = 4 << 20

// descargar gets a calendar; the tests replace it.
var descargar = func(ctx context.Context, direccion string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, direccion, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "contabb-ical/1.0")
	res, err := clienteICal.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("la OTA respondió %s", res.Status)
	}
	datos, err := io.ReadAll(io.LimitReader(res.Body, maxICal+1))
	if err == nil && len(datos) > maxICal {
		err = errors.New("el calendario es demasiado grande")
	}
	return datos, err
}

// SincronizarCanalICal reads the OTA's calendar of a listing and brings
// its events to the room as confirmed bookings in the OTA channel, with no
// price (the front desk completes the customer and the rate): a new event
// from today on is a new booking, an event whose dates changed moves its
// booking, and a booking whose event left the calendar is cancelled with
// no penalty while not checked in. An event that collides with a booking
// or a block of the room is not brought: the result tells it, so the front
// desk solves the overbooking. The result of the read is kept.
func (s *Service) SincronizarCanalICal(ctx context.Context, empresa, id int) error {
	c, err := s.canalICal(ctx, empresa, id)
	if err != nil {
		return err
	}
	if c.Importar == "" {
		return contab.ValidationError{"el calendario no tiene la dirección de la OTA: solo se exporta"}
	}
	resultado, eventos, err := s.sincronizar(ctx, empresa, c)
	if err != nil {
		resultado = "No se pudo leer: " + mensaje(err)
	}
	if _, e := s.pool.Exec(ctx, `UPDATE hot_calendarios SET leido=now(), resultado=$3, eventos=$4 WHERE id=$1 AND empresa_id=$2`,
		id, empresa, resultado, eventos); e != nil {
		return e
	}
	if err != nil { // the OTA's calendar, not contabb: tell it as such
		return contab.ValidationError{resultado}
	}
	return nil
}

func (s *Service) sincronizar(ctx context.Context, empresa int, c CanalICal) (string, int, error) {
	pctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	datos, err := descargar(pctx, c.Importar)
	cancel()
	if err != nil {
		return "", 0, err
	}
	eventos, err := leerICal(datos)
	if err != nil {
		return "", 0, err
	}
	var hab Habitacion
	habs, err := s.Habitaciones(ctx, empresa, false)
	if err != nil {
		return "", 0, err
	}
	for _, h := range habs {
		if h.ID == c.HabitacionID {
			hab = h
		}
	}
	type traida struct {
		id              int64
		estado          string
		llegada, salida time.Time
	}
	tenia := map[string]traida{}
	rows, err := s.pool.Query(ctx, `SELECT id, uid, estado, llegada, salida FROM hot_reservas WHERE empresa_id=$1 AND calendario_id=$2`, empresa, c.ID)
	if err != nil {
		return "", 0, err
	}
	for rows.Next() {
		var t traida
		var uid string
		if err := rows.Scan(&t.id, &uid, &t.estado, &t.llegada, &t.salida); err != nil {
			rows.Close()
			return "", 0, err
		}
		tenia[uid] = t
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return "", 0, err
	}
	hoy := Hoy()
	var nuevas, movidas, canceladas int
	var avisos []string
	enCalendario := map[string]bool{}
	for _, ev := range eventos {
		enCalendario[ev.UID] = true
		if !ev.Hasta.After(hoy) {
			continue // past
		}
		noches := fmt.Sprintf("del %s al %s", fecha(ev.Desde), fecha(ev.Hasta))
		t, ok := tenia[ev.UID]
		switch {
		case ok && (t.estado == Tentativa || t.estado == Confirmada) && (!t.llegada.Equal(ev.Desde) || !t.salida.Equal(ev.Hasta)):
			r, err := s.Reserva(ctx, empresa, t.id)
			if err != nil {
				return "", 0, err
			}
			r.Llegada, r.Salida, r.calendario = ev.Desde, ev.Hasta, c.ID
			if _, err := s.GuardarReserva(ctx, empresa, 0, r, true); err != nil {
				avisos = append(avisos, fmt.Sprintf("%s no pasa a %s: %s", r.Codigo(), noches, mensaje(err)))
				continue
			}
			movidas++
			avisos = append(avisos, s.avisoSobreventa(ctx, empresa, hab, ev.Desde, ev.Hasta)...)
		case ok:
		case ev.Desde.Before(hoy):
			// already begun and not here: the front desk took it some other way
		default:
			detalle := strings.TrimSpace(ev.Resumen + ". " + ev.Detalle)
			if len([]rune(detalle)) > 500 {
				detalle = string([]rune(detalle)[:500])
			}
			r := Reserva{ClienteNombre: strings.ToUpper(c.Nombre) + " (POR COMPLETAR)", Llegada: ev.Desde, Salida: ev.Hasta, Canal: "ota",
				Observaciones: "Del calendario iCal de " + c.Nombre + ": " + strings.Trim(detalle, ". "),
				Lineas:        []LineaReserva{{TipoID: hab.TipoID, HabitacionID: hab.ID, Adultos: 1, Plan: c.Nombre}},
				calendario:    c.ID, uid: ev.UID}
			if _, err := s.GuardarReserva(ctx, empresa, 0, r, true); err != nil {
				avisos = append(avisos, fmt.Sprintf("la reserva %s no entra: %s", noches, mensaje(err)))
				continue
			}
			nuevas++
			avisos = append(avisos, s.avisoSobreventa(ctx, empresa, hab, ev.Desde, ev.Hasta)...)
		}
	}
	for uid, t := range tenia {
		if enCalendario[uid] || (t.estado != Tentativa && t.estado != Confirmada) || !t.salida.After(hoy) {
			continue
		}
		if _, err := s.pool.Exec(ctx, `UPDATE hot_reservas SET estado='cancelada', motivo=$3, penalidad=0, modificado=now()
			WHERE id=$1 AND empresa_id=$2 AND estado IN ('tentativa', 'confirmada')`, t.id, empresa,
			"Ya no figura en el calendario de "+c.Nombre); err != nil {
			return "", 0, err
		}
		canceladas++
	}
	r := fmt.Sprintf("%d eventos; %d nuevas, %d cambiadas, %d canceladas", len(eventos), nuevas, movidas, canceladas)
	if len(avisos) > 0 {
		r += ". Revise: " + strings.Join(avisos, "; ")
	}
	return r, len(eventos), nil
}

// avisoSobreventa tells the nights a booking brought from an OTA left its
// type with fewer rooms than it sold.
func (s *Service) avisoSobreventa(ctx context.Context, empresa int, h Habitacion, llegada, salida time.Time) []string {
	d, err := s.disponibles(ctx, s.pool, empresa, llegada, salida, 0)
	if err != nil {
		return nil
	}
	for i, libres := range d[h.TipoID] {
		if libres < 0 {
			return []string{fmt.Sprintf("el tipo %s queda sobrevendido la noche del %s (faltan %d)", h.Tipo, fecha(llegada.AddDate(0, 0, i)), -libres)}
		}
	}
	return nil
}

func mensaje(err error) string {
	var v contab.ValidationError
	if errors.As(err, &v) {
		return v.Error()
	}
	return err.Error()
}

// SincronizarCanalesICal reads, licence by licence, the active calendars
// not read in the last minutes.
func (s *Service) SincronizarCanalesICal(ctx context.Context) {
	rows, err := s.pool.Query(ctx, `SELECT id FROM licencias WHERE activo`)
	if err != nil {
		log.Printf("calendarios iCal: %v", err)
		return
	}
	var licencias []int
	for rows.Next() {
		var id int
		rows.Scan(&id)
		licencias = append(licencias, id)
	}
	rows.Close()
	for _, lic := range licencias {
		lctx := db.ConLicencia(ctx, lic)
		rows, err := s.pool.Query(lctx, `SELECT empresa_id, id FROM hot_calendarios
			WHERE activo AND importar <> '' AND (leido IS NULL OR leido < now() - make_interval(secs => $1)) ORDER BY leido NULLS FIRST`,
			(cadaICal - time.Minute).Seconds())
		if err != nil {
			log.Printf("calendarios iCal de la licencia %d: %v", lic, err)
			continue
		}
		var due [][2]int
		for rows.Next() {
			var e, id int
			rows.Scan(&e, &id)
			due = append(due, [2]int{e, id})
		}
		rows.Close()
		for _, x := range due {
			if ctx.Err() != nil {
				return
			}
			if err := s.SincronizarCanalICal(lctx, x[0], x[1]); err != nil {
				log.Printf("calendario iCal %d: %v", x[1], err)
			}
		}
	}
}

// Sincronizador runs SincronizarCanalesICal every few minutes until ctx ends.
func (s *Service) Sincronizador(ctx context.Context) {
	t := time.NewTicker(5 * time.Minute)
	defer t.Stop()
	for {
		s.SincronizarCanalesICal(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

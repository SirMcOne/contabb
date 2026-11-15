package hotel

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"contabb/internal/contab"
	"contabb/internal/facturacion"
	"contabb/internal/money"
)

// ---- motor de reservas web ----
//
// The public booking page shows, for some dates and people, the room types
// with room for them and the rates the hotel sells on it, each at its total
// with IGV (the server prices it; the browser never sends a price), and
// takes the booking as tentative under the guest's private link. A booking
// that asks a deposit holds its rooms only for a short while unless the
// guest uploads the payment evidence on that link; the front desk reviews
// it and takes the deposit with its voucher.

// Web is a hotel's public booking page setup.
type Web struct {
	Activo    bool
	Codigo    string // public, in the page's address
	Rack      bool   // the rack rate is sold on the page
	Retencion int    // minutes a booking that asks a deposit is held with no payment evidence
	LibroURL  string // the complaints book (Libro de Reclamaciones)
	Terminos  string // the booking's terms
	Pago      string // how to pay the deposit: accounts, wallets
}

// MaxNochesWeb and MaxHabitacionesWeb bound what the page books at once.
const (
	MaxNochesWeb       = 30
	MaxHabitacionesWeb = 5
	maxConstancias     = 10
)

// ConfigWeb reads a company's booking page setup.
func (s *Service) ConfigWeb(ctx context.Context, empresa int) (Web, error) {
	w := Web{Retencion: 30}
	err := s.pool.QueryRow(ctx, `SELECT web_activo, COALESCE(web_codigo, ''), web_rack, web_retencion, web_libro_url, web_terminos, web_pago
		FROM hot_config WHERE empresa_id=$1`, empresa).Scan(&w.Activo, &w.Codigo, &w.Rack, &w.Retencion, &w.LibroURL, &w.Terminos, &w.Pago)
	if errors.Is(err, pgx.ErrNoRows) {
		return w, nil
	}
	return w, err
}

// GuardarWeb saves the booking page setup; the first time, it gives the page
// its public code. An enabled page needs the complaints book and how to pay.
func (s *Service) GuardarWeb(ctx context.Context, empresa int, w Web) error {
	w.LibroURL, w.Terminos, w.Pago = strings.TrimSpace(w.LibroURL), strings.TrimSpace(w.Terminos), strings.TrimSpace(w.Pago)
	var errs contab.ValidationError
	if w.Retencion == 0 {
		w.Retencion = 30
	}
	if w.Retencion < 5 || w.Retencion > 1440 {
		errs = append(errs, "la retención de una reserva web va de 5 a 1440 minutos")
	}
	if u, err := url.Parse(w.LibroURL); w.LibroURL != "" && (err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "") {
		errs = append(errs, "la dirección del libro de reclamaciones empieza con https://")
	}
	if w.Activo {
		if w.LibroURL == "" {
			errs = append(errs, "indique la dirección del libro de reclamaciones virtual: es obligatorio para vender por internet")
		}
		if w.Pago == "" {
			errs = append(errs, "indique cómo se paga el adelanto (cuentas, Yape o Plin)")
		}
		cfg, err := s.Config(ctx, empresa)
		if err != nil {
			return err
		}
		if cfg.ProductoAlojamiento == "" {
			errs = append(errs, "indique el producto del alojamiento antes de activar la web")
		}
	}
	if len(errs) > 0 {
		return errs
	}
	actual, err := s.ConfigWeb(ctx, empresa)
	if err != nil {
		return err
	}
	if actual.Codigo == "" {
		if actual.Codigo, err = token(9); err != nil {
			return err
		}
	}
	t, err := s.pool.Exec(ctx, `UPDATE hot_config SET web_activo=$2, web_codigo=$3, web_rack=$4, web_retencion=$5, web_libro_url=$6, web_terminos=$7,
			web_pago=$8
		WHERE empresa_id=$1`, empresa, w.Activo, actual.Codigo, w.Rack, w.Retencion, w.LibroURL, w.Terminos, w.Pago)
	if err == nil && t.RowsAffected() == 0 {
		return contab.ValidationError{"guarde primero la configuración del hotel"}
	}
	return err
}

// token is a random code of n bytes, safe in an address.
func token(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// HotelWeb finds the company of an enabled booking page by its code. The
// context must carry the address's licence.
func (s *Service) HotelWeb(ctx context.Context, codigo string) (int, Web, error) {
	var empresa int
	if len(codigo) < 8 {
		return 0, Web{}, pgx.ErrNoRows
	}
	err := s.pool.QueryRow(ctx, `SELECT c.empresa_id FROM hot_config c JOIN licencias l ON l.id = c.licencia_id
		WHERE c.web_codigo=$1 AND c.web_activo AND l.activo`, codigo).Scan(&empresa)
	if err != nil {
		return 0, Web{}, err
	}
	w, err := s.ConfigWeb(ctx, empresa)
	return empresa, w, err
}

// HabitacionBuscada is a room asked for on the page: its adults and the
// ages of its minors.
type HabitacionBuscada struct {
	Adultos int
	Edades  string
}

// Busqueda is what the page searches: dates, the currency of the rates, a
// promotional code and the rooms.
type Busqueda struct {
	Llegada, Salida time.Time
	Moneda          string
	Codigo          string
	Habitaciones    []HabitacionBuscada
}

// Noches is how many nights it searches.
func (b Busqueda) Noches() int { return int(b.Salida.Sub(b.Llegada).Hours() / 24) }

// OpcionWeb is a way to book a room on the page: a room type in a rate (the
// rack, a plan or a package), at its quote, with the rooms of the type
// still free those nights.
type OpcionWeb struct {
	Clave      string // type:plan:package, what the guest chooses
	Tipo       Tipo
	Plan       Plan
	Paquete    *Paquete
	Cotizacion Cotizacion
	Quedan     int
	Soles      money.Amount // a total in dollars in soles, at the hotel's selling rate of today
}

// Nombre is the rate's name on the page.
func (o OpcionWeb) Nombre() string {
	if o.Paquete != nil {
		return o.Paquete.Nombre
	}
	return o.Plan.Nombre
}

// clave is an option's key.
func clave(tipo, plan, paquete int) string { return fmt.Sprintf("%d:%d:%d", tipo, plan, paquete) }

// normalizar checks a search and gives each room its people, classified by age.
func (s *Service) normalizarBusqueda(b *Busqueda, cfg Config) ([]Ocupantes, error) {
	var errs contab.ValidationError
	if b.Moneda == "" {
		b.Moneda = "PEN"
	}
	b.Codigo = strings.ToUpper(strings.TrimSpace(b.Codigo))
	switch {
	case b.Llegada.IsZero() || b.Salida.IsZero() || !b.Llegada.Before(b.Salida):
		errs = append(errs, "indique la llegada y la salida, después de la llegada")
	case b.Llegada.Before(Hoy()):
		errs = append(errs, "la llegada no puede ser antes de hoy")
	case b.Noches() > MaxNochesWeb:
		errs = append(errs, fmt.Sprintf("la web reserva hasta %d noches; para más, contáctenos", MaxNochesWeb))
	}
	if SimboloMoneda[b.Moneda] == "" {
		errs = append(errs, "elija soles o dólares")
	}
	if len(b.Habitaciones) == 0 || len(b.Habitaciones) > MaxHabitacionesWeb {
		errs = append(errs, fmt.Sprintf("indique de 1 a %d habitaciones", MaxHabitacionesWeb))
	}
	var out []Ocupantes
	for i, h := range b.Habitaciones {
		if h.Adultos < 1 || h.Adultos > 10 {
			errs = append(errs, fmt.Sprintf("habitación %d: indique de 1 a 10 adultos", i+1))
			continue
		}
		edades, err := LeerEdades(h.Edades)
		if err != nil {
			errs = append(errs, fmt.Sprintf("habitación %d: %s", i+1, err.Error()))
			continue
		}
		out = append(out, cfg.Clasificar(h.Adultos, edades))
	}
	if len(errs) > 0 {
		return nil, errs
	}
	return out, nil
}

// tarifaWeb is a rate sold on the page: a plan (0: the rack) and maybe a package.
type tarifaWeb struct {
	plan    int
	paquete *Paquete
}

// tarifasWeb are the rates the page sells in a currency: the rack (in soles)
// if the setup says so, the plans marked for the web and the packages
// marked for it, in the currency of their plan (the rack's, without one).
func (s *Service) tarifasWeb(ctx context.Context, empresa int, w Web, moneda string) ([]tarifaWeb, error) {
	planes, err := s.Planes(ctx, empresa, true)
	if err != nil {
		return nil, err
	}
	monedaPlan := map[int]string{0: "PEN"}
	var out []tarifaWeb
	if w.Rack && moneda == "PEN" {
		out = append(out, tarifaWeb{})
	}
	for _, p := range planes {
		monedaPlan[p.ID] = p.Moneda
		if p.Web && p.Moneda == moneda {
			out = append(out, tarifaWeb{plan: p.ID})
		}
	}
	paquetes, err := s.Paquetes(ctx, empresa, true)
	if err != nil {
		return nil, err
	}
	for i := range paquetes {
		q := paquetes[i]
		if m, ok := monedaPlan[q.PlanID]; q.Web && ok && m == moneda {
			out = append(out, tarifaWeb{plan: q.PlanID, paquete: &q})
		}
	}
	return out, nil
}

// BuscarWeb lists, for each room searched, the ways to book it: the room
// types free every night with room for its people and no restriction those
// days, in each rate the page sells in the search's currency, cheapest
// first. A rate that cannot price the stay (no season of a plan in dollars,
// a minimum stay) is left out.
func (s *Service) BuscarWeb(ctx context.Context, empresa int, b *Busqueda) ([][]OpcionWeb, error) {
	w, err := s.ConfigWeb(ctx, empresa)
	if err != nil {
		return nil, err
	}
	cfg, err := s.Config(ctx, empresa)
	if err != nil {
		return nil, err
	}
	ocupantes, err := s.normalizarBusqueda(b, cfg)
	if err != nil {
		return nil, err
	}
	if err := s.vencerTentativas(ctx, empresa); err != nil {
		return nil, err
	}
	libres, err := s.disponibles(ctx, s.pool, empresa, b.Llegada, b.Salida, 0)
	if err != nil {
		return nil, err
	}
	tipos, err := s.Tipos(ctx, empresa, true)
	if err != nil {
		return nil, err
	}
	tarifas, err := s.tarifasWeb(ctx, empresa, w, b.Moneda)
	if err != nil {
		return nil, err
	}
	var tc *TipoCambio
	if b.Moneda == "USD" {
		if x, err := s.TipoCambioHotel(ctx, empresa, Hoy()); err == nil {
			tc = &x
		}
	}
	out := make([][]OpcionWeb, len(ocupantes))
	for i, o := range ocupantes {
		for _, t := range tipos {
			quedan := -1
			for _, n := range libres[t.ID] {
				if quedan < 0 || n < quedan {
					quedan = n
				}
			}
			if quedan <= 0 {
				continue
			}
			if _, err := t.Acomodar(cfg, o); err != nil {
				continue
			}
			if s.RevisarRestricciones(ctx, empresa, t.ID, b.Llegada, b.Salida) != nil {
				continue
			}
			for _, x := range tarifas {
				p := Pedido{Tipo: t.ID, Plan: x.plan, Llegada: b.Llegada, Salida: b.Salida, Ocupantes: &o, Codigo: b.Codigo, Salvo: -1}
				paquete := 0
				if x.paquete != nil {
					p.Paquete, paquete = x.paquete.ID, x.paquete.ID
				}
				c, err := s.CotizarPedido(ctx, empresa, p)
				if err != nil {
					continue
				}
				op := OpcionWeb{Clave: clave(t.ID, x.plan, paquete), Tipo: t, Plan: c.Plan, Paquete: x.paquete, Cotizacion: c, Quedan: quedan}
				if tc != nil {
					op.Soles = tc.ASoles(c.Total)
				}
				out[i] = append(out[i], op)
			}
		}
		sort.SliceStable(out[i], func(a, z int) bool { return out[i][a].Cotizacion.Total < out[i][z].Cotizacion.Total })
	}
	return out, nil
}

// ReservaWeb is a booking made on the page: the search, the option chosen
// for each room and who books it.
type ReservaWeb struct {
	Busqueda
	Elegidas       []string // per room, an option's key
	ClienteDoc     string   // DNI, RUC, passport or foreigner's card
	ClienteNombre  string
	Correo         string
	Telefono       string
	Observaciones  string
	Consentimiento bool // the processing of personal data and the terms
}

// ReservarWeb books on the page: each room in the option chosen, checked
// to be a rate the page sells and priced by the server, as a tentative
// booking of the web channel with the guest's private link. One that asks a
// deposit holds its rooms for the setup's minutes, until the payment
// evidence comes.
func (s *Service) ReservarWeb(ctx context.Context, empresa int, rw ReservaWeb) (int64, string, error) {
	w, err := s.ConfigWeb(ctx, empresa)
	if err != nil {
		return 0, "", err
	}
	if !w.Activo {
		return 0, "", contab.ValidationError{"el hotel no recibe reservas por internet"}
	}
	cfg, err := s.Config(ctx, empresa)
	if err != nil {
		return 0, "", err
	}
	ocupantes, err := s.normalizarBusqueda(&rw.Busqueda, cfg)
	if err != nil {
		return 0, "", err
	}
	rw.ClienteDoc, rw.ClienteNombre = strings.ToUpper(strings.TrimSpace(rw.ClienteDoc)), strings.ToUpper(strings.TrimSpace(rw.ClienteNombre))
	rw.Correo, rw.Telefono = strings.TrimSpace(rw.Correo), strings.TrimSpace(rw.Telefono)
	var errs contab.ValidationError
	if rw.ClienteNombre == "" || rw.ClienteDoc == "" {
		errs = append(errs, "indique su nombre y su documento (DNI, RUC, pasaporte o carné de extranjería)")
	}
	if !strings.Contains(rw.Correo, "@") || strings.ContainsAny(rw.Correo, " ,;") {
		errs = append(errs, "indique un correo válido: allí le enviamos la reserva")
	}
	if rw.Telefono == "" {
		errs = append(errs, "indique su teléfono")
	}
	if !rw.Consentimiento {
		errs = append(errs, "acepte los términos de la reserva y el tratamiento de sus datos personales")
	}
	if len(rw.Elegidas) != len(ocupantes) {
		errs = append(errs, "elija una opción para cada habitación")
	}
	if len(errs) > 0 {
		return 0, "", errs
	}
	tarifas, err := s.tarifasWeb(ctx, empresa, w, rw.Moneda)
	if err != nil {
		return 0, "", err
	}
	vende := map[string]bool{}
	for _, x := range tarifas {
		paquete := 0
		if x.paquete != nil {
			paquete = x.paquete.ID
		}
		vende[fmt.Sprintf("%d:%d", x.plan, paquete)] = true
	}
	r := Reserva{ClienteDoc: rw.ClienteDoc, ClienteNombre: rw.ClienteNombre, Correo: rw.Correo, Telefono: rw.Telefono, Llegada: rw.Llegada,
		Salida: rw.Salida, Canal: "web", Observaciones: strings.TrimSpace(rw.Observaciones), CodigoPromocional: rw.Codigo, Moneda: rw.Moneda}
	for i, k := range rw.Elegidas {
		partes := strings.Split(k, ":")
		var n [3]int
		ok := len(partes) == 3
		for j := 0; ok && j < 3; j++ {
			n[j], err = strconv.Atoi(partes[j])
			ok = err == nil
		}
		if !ok || !vende[fmt.Sprintf("%d:%d", n[1], n[2])] {
			return 0, "", contab.ValidationError{fmt.Sprintf("habitación %d: la tarifa elegida ya no se vende en la web; busque de nuevo", i+1)}
		}
		h := rw.Habitaciones[i]
		r.Lineas = append(r.Lineas, LineaReserva{TipoID: n[0], PlanID: n[1], PaqueteID: n[2], Adultos: h.Adultos, Edades: h.Edades})
	}
	id, err := s.GuardarReserva(ctx, empresa, 0, r, false)
	if err != nil {
		var ve contab.ValidationError
		if errors.As(err, &ve) && strings.Contains(err.Error(), " libres la noche") {
			return 0, "", contab.ValidationError{"ya no quedan habitaciones de ese tipo para esas fechas: busque de nuevo"}
		}
		return 0, "", err
	}
	enlace, err := token(24)
	if err != nil {
		return id, "", err
	}
	nueva, err := s.Reserva(ctx, empresa, id)
	if err != nil {
		return id, "", err
	}
	var hasta *time.Time
	if nueva.Adelanto() > 0 {
		x := time.Now().Add(time.Duration(w.Retencion) * time.Minute)
		hasta = &x
	}
	_, err = s.pool.Exec(ctx, `UPDATE hot_reservas SET enlace=$2, retenida_hasta=$3, consentimiento=now() WHERE id=$1`, id, enlace, hasta)
	return id, enlace, err
}

// ReservaWebPorEnlace finds a booking by its private link, with its company
// and when its hold ends (nil: not held). The context must carry the
// address's licence.
func (s *Service) ReservaWebPorEnlace(ctx context.Context, enlace string) (Reserva, int, *time.Time, error) {
	var empresa int
	var id int64
	var hasta *time.Time
	if len(enlace) < 20 {
		return Reserva{}, 0, nil, pgx.ErrNoRows
	}
	err := s.pool.QueryRow(ctx, `SELECT r.empresa_id, r.id FROM hot_reservas r JOIN licencias l ON l.id = r.licencia_id
		WHERE r.enlace=$1 AND l.activo`, enlace).Scan(&empresa, &id)
	if err != nil {
		return Reserva{}, 0, nil, err
	}
	if err := s.vencerTentativas(ctx, empresa); err != nil {
		return Reserva{}, 0, nil, err
	}
	s.pool.QueryRow(ctx, `SELECT retenida_hasta FROM hot_reservas WHERE id=$1`, id).Scan(&hasta)
	r, err := s.Reserva(ctx, empresa, id)
	return r, empresa, hasta, err
}

// EnlaceReserva is a booking's private link token, if it has one.
func (s *Service) EnlaceReserva(ctx context.Context, empresa int, id int64) string {
	var enlace string
	s.pool.QueryRow(ctx, `SELECT COALESCE(enlace, '') FROM hot_reservas WHERE id=$1 AND empresa_id=$2`, id, empresa).Scan(&enlace)
	return enlace
}

// Constancia is payment evidence of a booking, uploaded on its link.
type Constancia struct {
	ID            int64
	Fecha         time.Time
	Importe       money.Amount
	Moneda        string
	Medio         string
	Operacion     string
	Comentario    string
	ArchivoNombre string
	Estado        string // pendiente, aceptado, rechazado
	Nota          string // the reviewer's
	Revisor       string
	Creado        time.Time
}

// RegistrarConstancia stores payment evidence the guest uploaded for a live
// booking: the booking stops being held for minutes and waits for the
// front desk as any tentative one.
func (s *Service) RegistrarConstancia(ctx context.Context, empresa int, reserva int64, c Constancia, archivo []byte) error {
	r, err := s.Reserva(ctx, empresa, reserva)
	if err != nil {
		return err
	}
	if r.Estado != Tentativa && r.Estado != Confirmada {
		return contab.ValidationError{"la reserva está " + strings.ToLower(NombreEstado[r.Estado]) + ": ya no recibe pagos"}
	}
	var errs contab.ValidationError
	if c.Fecha.IsZero() || c.Fecha.After(time.Now().AddDate(0, 0, 1)) {
		errs = append(errs, "indique la fecha del pago")
	}
	if c.Importe <= 0 {
		errs = append(errs, "indique el importe pagado")
	}
	if c.Moneda == "" {
		c.Moneda = r.Moneda
	}
	if SimboloMoneda[c.Moneda] == "" {
		errs = append(errs, "el pago es en soles o en dólares")
	}
	medio := ""
	for _, m := range facturacion.MediosPago {
		if m == c.Medio {
			medio = m
		}
	}
	if medio == "" {
		errs = append(errs, "elija cómo pagó")
	}
	tipo := http.DetectContentType(archivo)
	switch _, ok := facturacion.TiposEvidencia[tipo]; {
	case len(archivo) == 0:
		errs = append(errs, "adjunte la constancia del pago (imagen o PDF)")
	case len(archivo) > facturacion.MaxEvidencia:
		errs = append(errs, fmt.Sprintf("el archivo supera los %d MB", facturacion.MaxEvidencia>>20))
	case !ok:
		errs = append(errs, "el archivo debe ser una imagen (JPG, PNG o WEBP) o un PDF")
	}
	var n int
	s.pool.QueryRow(ctx, `SELECT count(*) FROM hot_reserva_pagos WHERE reserva_id=$1`, reserva).Scan(&n)
	if n >= maxConstancias {
		errs = append(errs, "la reserva ya tiene demasiadas constancias: comuníquese con el hotel")
	}
	if len(errs) > 0 {
		return errs
	}
	nombre := strings.TrimSpace(c.ArchivoNombre)
	if nombre == "" || len(nombre) > 120 {
		nombre = "constancia" + facturacion.TiposEvidencia[tipo]
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `INSERT INTO hot_reserva_pagos (empresa_id, reserva_id, fecha, importe, moneda, medio, operacion, comentario, archivo,
			archivo_nombre, archivo_tipo)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`, empresa, reserva, c.Fecha, c.Importe, c.Moneda, medio, recorte(c.Operacion, 60),
		recorte(c.Comentario, 500), archivo, nombre, tipo); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE hot_reservas SET retenida_hasta=NULL WHERE id=$1`, reserva); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func recorte(s string, n int) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// Constancias lists a booking's payment evidence, newest first.
func (s *Service) Constancias(ctx context.Context, empresa int, reserva int64) ([]Constancia, error) {
	rows, err := s.pool.Query(ctx, `SELECT p.id, p.fecha, p.importe, p.moneda, p.medio, p.operacion, p.comentario, p.archivo_nombre, p.estado, p.nota,
			COALESCE(u.alias, ''), p.creado
		FROM hot_reserva_pagos p LEFT JOIN usuarios u ON u.id = p.revisado_por
		WHERE p.empresa_id=$1 AND p.reserva_id=$2 ORDER BY p.id DESC`, empresa, reserva)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Constancia])
}

// ArchivoConstancia is the file of a booking's payment evidence.
func (s *Service) ArchivoConstancia(ctx context.Context, empresa int, reserva, id int64) (string, string, []byte, error) {
	var nombre, tipo string
	var datos []byte
	err := s.pool.QueryRow(ctx, `SELECT archivo_nombre, archivo_tipo, archivo FROM hot_reserva_pagos WHERE id=$1 AND reserva_id=$2 AND empresa_id=$3`,
		id, reserva, empresa).Scan(&nombre, &tipo, &datos)
	return nombre, tipo, datos, err
}

// RevisarConstancia accepts or rejects (with a note the guest sees) a
// booking's payment evidence still pending.
func (s *Service) RevisarConstancia(ctx context.Context, empresa, usuario int, reserva, id int64, aceptar bool, nota string) error {
	estado := "rechazado"
	if aceptar {
		estado = "aceptado"
	}
	nota = recorte(nota, 300)
	if !aceptar && nota == "" {
		return contab.ValidationError{"indique el motivo del rechazo: el huésped lo verá"}
	}
	t, err := s.pool.Exec(ctx, `UPDATE hot_reserva_pagos SET estado=$4, nota=$5, revisado_por=NULLIF($6, 0), revisado=now()
		WHERE id=$1 AND reserva_id=$2 AND empresa_id=$3 AND estado='pendiente'`, id, reserva, empresa, estado, nota, usuario)
	if err == nil && t.RowsAffected() == 0 {
		return contab.ValidationError{"la constancia ya fue revisada"}
	}
	return err
}

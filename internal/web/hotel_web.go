package web

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"contabb/internal/correo"
	"contabb/internal/db"
	"contabb/internal/facturacion"
	"contabb/internal/hotel"
	"contabb/internal/money"
)

// ---- hotel: motor de reservas web (páginas públicas) ----

// bookings made per visitor address, to keep the page from being flooded
var (
	reservaWebMu     sync.Mutex
	reservasWebPorIP = map[string][]time.Time{}
)

func reservaWebPermitida(ip string) bool {
	reservaWebMu.Lock()
	defer reservaWebMu.Unlock()
	cut := time.Now().Add(-time.Hour)
	var recent []time.Time
	for _, t := range reservasWebPorIP[ip] {
		if t.After(cut) {
			recent = append(recent, t)
		}
	}
	if len(recent) >= 5 {
		reservasWebPorIP[ip] = recent
		return false
	}
	reservasWebPorIP[ip] = append(recent, time.Now())
	return true
}

// busquedaWeb reads a search of the page from the address or the form:
// llegada, salida, moneda, codigo and, for each room i, a<i> adults and
// e<i> the ages of its minors.
func busquedaWeb(r *http.Request) (hotel.Busqueda, bool) {
	b := hotel.Busqueda{Llegada: parseDate(r.FormValue("llegada")), Salida: parseDate(r.FormValue("salida")), Moneda: r.FormValue("moneda"),
		Codigo: r.FormValue("codigo")}
	n := min(max(atoi(r.FormValue("habitaciones"), 1), 1), hotel.MaxHabitacionesWeb)
	for i := 1; i <= n; i++ {
		b.Habitaciones = append(b.Habitaciones, hotel.HabitacionBuscada{Adultos: atoi(r.FormValue(fmt.Sprintf("a%d", i)), 2),
			Edades: r.FormValue(fmt.Sprintf("e%d", i))})
	}
	return b, r.FormValue("llegada") != ""
}

// hotelPublico is what the public pages show of the company.
func (s *Server) hotelPublico(ctx context.Context, empresa int) facturacion.Config {
	cfg, _ := s.fac.Config(ctx, empresa)
	return cfg
}

// hotWeb is the hotel's public booking page: the search, the options for
// each room and the guest's data; the booking goes to its private link.
// hotICal gives an OTA the calendar of a synced room, with no guest data.
func (s *Server) hotICal(w http.ResponseWriter, r *http.Request) {
	licencia, err := strconv.Atoi(r.PathValue("lic"))
	tok, ok := strings.CutSuffix(r.PathValue("archivo"), ".ics")
	if err != nil || licencia <= 0 || !ok {
		http.NotFound(w, r)
		return
	}
	datos, err := s.hot.ExportarICal(db.ConLicencia(r.Context(), licencia), tok)
	if errors.Is(err, pgx.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		s.serverError(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/calendar; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Write(datos)
}

func (s *Server) hotWeb(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "same-origin") // "no-referrer" would post Origin: null
	licencia, err := strconv.Atoi(r.PathValue("lic"))
	if err != nil || licencia <= 0 {
		http.NotFound(w, r)
		return
	}
	ctx := db.ConLicencia(r.Context(), licencia)
	empresa, web, err := s.hot.HotelWeb(ctx, r.PathValue("codigo"))
	if errors.Is(err, pgx.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		s.serverError(w, err)
		return
	}
	r.ParseForm()
	b, buscar := busquedaWeb(r)
	var errs []string
	rw := hotel.ReservaWeb{Busqueda: b, ClienteDoc: r.FormValue("doc"), ClienteNombre: r.FormValue("nombre"), Correo: r.FormValue("correo"),
		Telefono: r.FormValue("telefono"), Observaciones: r.FormValue("observaciones"), Consentimiento: r.FormValue("acepto") == "on"}
	if r.Method == http.MethodPost {
		for i := range b.Habitaciones {
			rw.Elegidas = append(rw.Elegidas, r.FormValue(fmt.Sprintf("opcion%d", i+1)))
		}
		switch {
		case !mismoOrigen(r):
			http.Error(w, "origen no permitido", http.StatusForbidden)
			return
		case r.FormValue("sitio") != "": // the trap field: only a robot fills it
			errs = []string{"no se pudo registrar la reserva"}
		case !reservaWebPermitida(clienteIP(r)):
			errs = []string{"demasiadas reservas desde su conexión: inténtelo en una hora o comuníquese con el hotel"}
		default:
			id, enlace, err := s.hot.ReservarWeb(ctx, empresa, rw)
			if err == nil {
				link := enlacePublico(r, licencia, "hr", enlace)
				nueva := "1" // mailed; 2: not
				if res, err := s.hot.Reserva(ctx, empresa, id); err == nil {
					if err := s.correoReservaWeb(ctx, empresa, res, link); err != nil {
						log.Printf("hotel web: correo de la reserva %d: %v", id, err)
						nueva = "2"
					}
				}
				http.Redirect(w, r, link+"?nueva="+nueva, http.StatusSeeOther)
				return
			}
			m, ok := msgError(err)
			if !ok {
				s.serverError(w, err)
				return
			}
			errs = strings.Split(m, "; ")
		}
	}
	var opciones [][]hotel.OpcionWeb
	if buscar {
		if opciones, err = s.hot.BuscarWeb(ctx, empresa, &b); err != nil {
			m, ok := msgError(err)
			if !ok {
				s.serverError(w, err)
				return
			}
			errs, opciones = append(errs, strings.Split(m, "; ")...), nil
		}
	}
	if b.Llegada.IsZero() {
		b.Llegada, b.Salida = hotel.Hoy(), hotel.Hoy().AddDate(0, 0, 1)
	}
	// the guest books once every room has an option
	completa := len(opciones) > 0
	for _, ops := range opciones {
		completa = completa && len(ops) > 0
	}
	elegidas := map[int]string{}
	for i, k := range rw.Elegidas {
		elegidas[i] = k
	}
	// every room's row of the form, the ones not searched with two adults
	filas := append([]hotel.HabitacionBuscada(nil), b.Habitaciones...)
	for len(filas) < hotel.MaxHabitacionesWeb {
		filas = append(filas, hotel.HabitacionBuscada{Adultos: 2})
	}
	cfg, _ := s.hot.Config(ctx, empresa)
	s.render(w, r, "hot_web", page{Title: "Reservas", Errors: errs, Data: map[string]any{
		"C": s.hotelPublico(ctx, empresa), "W": web, "B": b, "Buscar": buscar, "Opciones": opciones, "RW": rw, "Elegidas": elegidas,
		"Cfg": cfg, "Simbolo": hotel.SimboloMoneda, "Hoy": hotel.Hoy(), "Max": hotel.MaxHabitacionesWeb,
		"Filas": filas, "N": len(b.Habitaciones), "Completa": completa,
	}})
}

// hotWebReserva is a booking's private page: what was booked, its policy,
// the deposit asked and how to pay it, and the payment evidence the guest
// uploads.
func (s *Server) hotWebReserva(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	w.Header().Set("Referrer-Policy", "same-origin") // "no-referrer" would post Origin: null
	licencia, err := strconv.Atoi(r.PathValue("lic"))
	if err != nil || licencia <= 0 {
		http.NotFound(w, r)
		return
	}
	ctx := db.ConLicencia(r.Context(), licencia)
	res, empresa, hasta, err := s.hot.ReservaWebPorEnlace(ctx, r.PathValue("token"))
	if errors.Is(err, pgx.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		s.serverError(w, err)
		return
	}
	var errs []string
	c := hotel.Constancia{Fecha: hotel.Hoy(), Medio: "Transferencia", Moneda: res.Moneda, Importe: res.Adelanto()}
	if r.Method == http.MethodPost {
		r.Body = http.MaxBytesReader(w, r.Body, facturacion.MaxEvidencia+(1<<20))
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			errs = []string{fmt.Sprintf("el archivo supera los %d MB", facturacion.MaxEvidencia>>20)}
		} else if !mismoOrigen(r) {
			http.Error(w, "origen no permitido", http.StatusForbidden)
			return
		} else {
			c.Fecha = parseDate(r.FormValue("fecha"))
			c.Importe, c.Moneda = parseMonto(r.FormValue("importe")), r.FormValue("moneda")
			c.Medio, c.Operacion, c.Comentario = r.FormValue("medio"), r.FormValue("operacion"), r.FormValue("comentario")
			var archivo []byte
			if f, h, err := r.FormFile("archivo"); err == nil {
				archivo, _ = io.ReadAll(io.LimitReader(f, facturacion.MaxEvidencia+1))
				f.Close()
				c.ArchivoNombre = h.Filename
			}
			err := s.hot.RegistrarConstancia(ctx, empresa, res.ID, c, archivo)
			if err == nil {
				http.Redirect(w, r, r.URL.Path+"?enviado=1", http.StatusSeeOther)
				return
			}
			m, ok := msgError(err)
			if !ok {
				s.serverError(w, err)
				return
			}
			errs = strings.Split(m, "; ")
		}
	}
	web, _ := s.hot.ConfigWeb(ctx, empresa)
	constancias, _ := s.hot.Constancias(ctx, empresa, res.ID)
	flash := ""
	switch {
	case len(errs) > 0:
	case r.URL.Query().Get("enviado") == "1":
		flash = "Recibimos su constancia de pago. El hotel la revisará y verá aquí el resultado."
	case r.URL.Query().Get("nueva") != "":
		flash = "Reserva registrada. Guarde este enlace para ver su reserva"
		if res.Adelanto() > 0 {
			flash += " y enviar la constancia de pago"
		}
		flash += "."
		if r.URL.Query().Get("nueva") == "1" {
			flash += " También se lo enviamos a su correo."
		}
	}
	s.render(w, r, "hot_web_reserva", page{Title: "Reserva " + res.Codigo(), Flash: flash, Errors: errs, Data: map[string]any{
		"C": s.hotelPublico(ctx, empresa), "W": web, "R": res, "Hasta": hasta, "Constancias": constancias, "P": c,
		"Medios": facturacion.MediosPago, "NombreEstado": hotel.NombreEstado, "MaxMB": facturacion.MaxEvidencia >> 20,
		"Simbolo": hotel.SimboloMoneda,
	}})
}

var correoReservaWeb = template.Must(template.New("reserva").Funcs(template.FuncMap{"fecha": func(t time.Time) string { return t.Format("02/01/2006") },
	"amt": func(a money.Amount) string { return a.Display() }}).Parse(`<!doctype html>
<html lang="es"><body style="font-family:Arial,Helvetica,sans-serif;color:#1f2933;max-width:560px;margin:0 auto;padding:16px">
<p>Estimado(a) {{.R.ClienteNombre}}:</p>
<p>{{.Hotel}} registró su reserva <strong>{{.R.Codigo}}</strong>.</p>
<table style="border-collapse:collapse;margin:12px 0;font-size:14px">
<tr><td style="padding:4px 12px 4px 0;color:#52606d">Llegada</td><td>{{fecha .R.Llegada}}</td></tr>
<tr><td style="padding:4px 12px 4px 0;color:#52606d">Salida</td><td>{{fecha .R.Salida}}</td></tr>
<tr><td style="padding:4px 12px 4px 0;color:#52606d">Habitaciones</td><td>{{len .R.Lineas}}</td></tr>
<tr><td style="padding:4px 12px 4px 0;color:#52606d">Total</td><td><strong>{{.Simbolo}} {{amt .R.Total}}</strong> (impuestos incluidos)</td></tr>
{{if .R.Adelanto}}<tr><td style="padding:4px 12px 4px 0;color:#52606d">Adelanto para confirmarla</td><td>{{.Simbolo}} {{amt .R.Adelanto}}</td></tr>{{end}}
</table>
{{if .R.Adelanto}}<p>La reserva queda <strong>pendiente</strong> hasta que envíe la constancia del adelanto en su enlace{{if .Hasta}}, antes de las {{.Hasta}}; si no, se cancela y las habitaciones se liberan{{end}}.</p>{{end}}
<p><a href="{{.Enlace}}">Ver mi reserva y enviar la constancia de pago</a></p>
<p style="color:#52606d;font-size:12px">Este correo se generó automáticamente; puede responderlo para comunicarse con {{.Hotel}}.</p>
</body></html>`))

// correoReservaWeb mails the guest the booking's private link.
func (s *Server) correoReservaWeb(ctx context.Context, empresa int, res hotel.Reserva, enlace string) error {
	cuenta, err := s.fac.CuentaCorreo(ctx, empresa)
	if err != nil {
		return err
	}
	cfg := s.hotelPublico(ctx, empresa)
	nombre := cfg.NombreComercial
	if nombre == "" {
		nombre = cfg.RazonSocial()
	}
	hasta := ""
	var h *time.Time
	s.pool.QueryRow(ctx, `SELECT retenida_hasta FROM hot_reservas WHERE id=$1`, res.ID).Scan(&h)
	if h != nil {
		hasta = h.In(time.FixedZone("PET", -5*3600)).Format("15:04")
	}
	var buf bytes.Buffer
	if err := correoReservaWeb.Execute(&buf, map[string]any{"R": res, "Hotel": nombre, "Simbolo": res.Simbolo(), "Enlace": enlace, "Hasta": hasta}); err != nil {
		return err
	}
	return correo.Enviar(ctx, cuenta, correo.Mensaje{Para: []string{res.Correo}, Asunto: "Reserva " + res.Codigo() + " · " + nombre, HTML: buf.String()})
}

// hotConstanciaArchivo serves the file of a booking's payment evidence.
func (s *Server) hotConstanciaArchivo(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	cid, _ := strconv.ParseInt(r.PathValue("cid"), 10, 64)
	nombre, tipo, datos, err := s.hot.ArchivoConstancia(r.Context(), sess(r).EmpresaID, id, cid)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", tipo)
	w.Header().Set("Content-Disposition", "inline; filename=\""+strings.ReplaceAll(nombre, "\"", "")+"\"")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; img-src 'self'; style-src 'unsafe-inline'; sandbox")
	w.Write(datos)
}

// hotConstanciaRevisar accepts or rejects a booking's payment evidence.
func (s *Server) hotConstanciaRevisar(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	cid, _ := strconv.ParseInt(r.PathValue("cid"), 10, 64)
	aceptar := r.FormValue("decision") == "aceptar"
	msg := "Constancia rechazada; el huésped verá el motivo."
	if aceptar {
		msg = "Constancia aceptada. Cobre el adelanto con su comprobante (Adelantos → Cobrar un adelanto) y confirme la reserva."
	}
	if err := s.hot.RevisarConstancia(r.Context(), se.EmpresaID, se.UsuarioID, id, cid, aceptar, r.FormValue("nota")); err != nil {
		if s.flashError(w, err) {
			return
		}
	} else {
		setFlash(w, msg)
	}
	http.Redirect(w, r, fmt.Sprintf("/hotel/reservas/%d#constancias", id), http.StatusSeeOther)
}

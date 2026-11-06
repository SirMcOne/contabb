package web

import (
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"contabb/internal/plataforma"
)

type sitioData struct {
	Paises  []plataforma.Pais
	C       plataforma.Contacto
	Error   string
	Enviado bool
}

// sitio is the public home page shown to visitors of the main domain.
func (s *Server) sitio(w http.ResponseWriter, r *http.Request) {
	s.renderSitio(w, http.StatusOK, sitioData{Enviado: r.URL.Query().Get("contacto") == "ok"})
}

func (s *Server) renderSitio(w http.ResponseWriter, status int, d sitioData) {
	d.Paises = plataforma.Paises
	if r, n := utf8.DecodeRuneInString(d.Error); n > 0 {
		d.Error = string(unicode.ToUpper(r)) + d.Error[n:]
	}
	if d.C.Pais == "" {
		d.C.Pais = "PE"
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if err := s.pages["sitio"].ExecuteTemplate(w, "sitio", d); err != nil {
		log.Printf("sitio: %v", err)
	}
}

// demo requests per client address, to keep the form from being flooded
var (
	contactoMu     sync.Mutex
	contactosPorIP = map[string][]time.Time{}
)

func contactoPermitido(ip string) bool {
	contactoMu.Lock()
	defer contactoMu.Unlock()
	cut := time.Now().Add(-time.Hour)
	var recent []time.Time
	for _, t := range contactosPorIP[ip] {
		if t.After(cut) {
			recent = append(recent, t)
		}
	}
	if len(recent) >= 5 {
		contactosPorIP[ip] = recent
		return false
	}
	contactosPorIP[ip] = append(recent, time.Now())
	return true
}

// clienteIP is the visitor's address; behind the local proxy it is the last
// one the proxy added to X-Forwarded-For.
func clienteIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		if f := r.Header.Get("X-Forwarded-For"); f != "" {
			partes := strings.Split(f, ",")
			return strings.TrimSpace(partes[len(partes)-1])
		}
	}
	return host
}

// mismoOrigen rejects posts sent from other sites (the form has no session
// to carry a CSRF token).
func mismoOrigen(r *http.Request) bool {
	o := r.Header.Get("Origin")
	if o == "" {
		o = r.Header.Get("Referer")
	}
	if o == "" {
		return true
	}
	u, err := url.Parse(o)
	return err == nil && strings.EqualFold(u.Host, r.Host)
}

// contacto saves a demo request from the public site.
func (s *Server) contacto(w http.ResponseWriter, r *http.Request) {
	if !mismoOrigen(r) {
		http.Error(w, "origen no permitido", http.StatusForbidden)
		return
	}
	c := plataforma.Contacto{Nombre: r.FormValue("nombre"), Correo: r.FormValue("correo"), Pais: r.FormValue("pais"),
		Telefono: r.FormValue("telefono"), Mensaje: r.FormValue("mensaje"), IP: clienteIP(r)}
	// a field hidden from people: only bots fill it in
	if r.FormValue("web") != "" {
		http.Redirect(w, r, "/?contacto=ok#gracias", http.StatusSeeOther)
		return
	}
	if err := c.Normalizar(); err != nil {
		s.renderSitio(w, http.StatusUnprocessableEntity, sitioData{C: c, Error: err.Error()})
		return
	}
	if !contactoPermitido(c.IP) {
		s.renderSitio(w, http.StatusTooManyRequests, sitioData{C: c, Error: "Recibimos varias solicitudes desde su conexión; inténtelo más tarde."})
		return
	}
	id, err := s.pla.RegistrarContacto(r.Context(), c)
	if err != nil {
		log.Printf("contacto: %v", err)
		s.renderSitio(w, http.StatusInternalServerError, sitioData{C: c, Error: "No pudimos registrar su solicitud; inténtelo nuevamente."})
		return
	}
	// the demo data and the owner's notice go out in the background
	go s.pla.Atender(id)
	http.Redirect(w, r, "/?contacto=ok#gracias", http.StatusSeeOther)
}

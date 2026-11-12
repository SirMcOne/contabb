package web

import (
	"context"
	"crypto/subtle"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"contabb/internal/asistencia"
	"contabb/internal/db"
)

// ---- portal del trabajador ----

// The workers enter /t with their document and PIN (on the licence's
// subdomain, or giving its code) to mark, see their attendance and send
// requests. Their session is apart from the users'.

const cookieTrabajador = "contabb_trabajador"

type tsesKey struct{}

func tses(r *http.Request) *asistencia.Sesion {
	return r.Context().Value(tsesKey{}).(*asistencia.Sesion)
}

func (s *Server) rutasPortal() {
	s.mux.HandleFunc("GET /t/ingreso", s.tIngresoForm)
	s.mux.HandleFunc("POST /t/ingreso", s.tIngreso)
	t := func(pattern string, h http.HandlerFunc) { s.mux.HandleFunc(pattern, s.tAutenticado(h)) }
	t("GET /t", s.tInicio)
	t("POST /t/marcar", s.tMarcar)
	t("GET /t/solicitudes", s.tSolicitudes)
	t("POST /t/solicitudes", s.tSolicitudCrear)
	t("POST /t/solicitudes/{id}/anular", s.tSolicitudAnular)
	t("GET /t/solicitudes/{id}/archivo", s.tSolicitudArchivo)
	t("POST /t/pin", s.tPIN)
	t("POST /t/salir", s.tSalir)
}

// tAutenticado loads the worker's session into the context (with its
// licence for the database) and checks the form token of a POST.
func (s *Server) tAutenticado(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		c, err := r.Cookie(cookieTrabajador)
		if err != nil {
			http.Redirect(w, r, "/t/ingreso", http.StatusSeeOther)
			return
		}
		se, err := s.asi.SesionDe(r.Context(), c.Value)
		if err != nil {
			http.SetCookie(w, &http.Cookie{Name: cookieTrabajador, Value: "", Path: "/t", MaxAge: -1})
			http.Redirect(w, r, "/t/ingreso", http.StatusSeeOther)
			return
		}
		if id, _, ok := s.licenciaDeHost(r); ok && id != se.Licencia {
			http.Redirect(w, r, "/t/ingreso", http.StatusSeeOther)
			return
		}
		ctx := db.ConLicencia(r.Context(), se.Licencia)
		if err := s.asi.CompletarSesion(ctx, &se); err != nil {
			http.Redirect(w, r, "/t/ingreso", http.StatusSeeOther)
			return
		}
		if r.Method == http.MethodPost && subtle.ConstantTimeCompare([]byte(r.FormValue("csrf")), []byte(se.CSRF)) != 1 {
			http.Error(w, "La página venció: vuelva a cargarla.", http.StatusForbidden)
			return
		}
		h(w, r.WithContext(context.WithValue(ctx, tsesKey{}, &se)))
	}
}

func (s *Server) tIngresoForm(w http.ResponseWriter, r *http.Request) {
	s.renderTIngreso(w, r, "", nil)
}

func (s *Server) renderTIngreso(w http.ResponseWriter, r *http.Request, licencia string, errs []string) {
	_, nombre, sub := s.licenciaDeHost(r)
	s.render(w, r, "t_ingreso", page{Title: "Portal del trabajador", Errors: errs, Data: map[string]any{
		"Subdominio": sub, "NombreLicencia": nombre, "Licencia": licencia}})
}

func (s *Server) tIngreso(w http.ResponseWriter, r *http.Request) {
	codigo := strings.ToLower(strings.TrimSpace(r.FormValue("licencia")))
	licencia, _, ok := s.licenciaDeHost(r)
	if !ok {
		if err := s.pool.QueryRow(r.Context(), `SELECT id FROM licencias WHERE codigo=$1 AND activo`, codigo).Scan(&licencia); err != nil {
			s.renderTIngreso(w, r, codigo, []string{"documento o PIN incorrecto"})
			return
		}
	}
	ctx := db.ConLicencia(r.Context(), licencia)
	t, _, err := s.asi.VerificarPIN(ctx, 0, r.FormValue("documento"), r.FormValue("pin"))
	if err != nil {
		m, ok := msgError(err)
		if !ok {
			s.serverError(w, err)
			return
		}
		s.renderTIngreso(w, r, codigo, []string{m})
		return
	}
	token, err := s.asi.IniciarSesion(ctx, licencia, t.ID)
	if err != nil {
		s.serverError(w, err)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: cookieTrabajador, Value: token, Path: "/t", HttpOnly: true, Secure: SecureCookies, SameSite: http.SameSiteLaxMode, MaxAge: int(asistencia.DuracionSesion.Seconds())})
	http.Redirect(w, r, "/t", http.StatusSeeOther)
}

func (s *Server) tSalir(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(cookieTrabajador); err == nil {
		s.asi.CerrarSesion(r.Context(), c.Value)
	}
	http.SetCookie(w, &http.Cookie{Name: cookieTrabajador, Value: "", Path: "/t", MaxAge: -1})
	http.Redirect(w, r, "/t/ingreso", http.StatusSeeOther)
}

// tInicio shows the worker's mark button, today and the month.
func (s *Server) tInicio(w http.ResponseWriter, r *http.Request) {
	se := tses(r)
	ctx := r.Context()
	hoy := hoyAsistencia()
	desde := time.Date(hoy.Year(), hoy.Month(), 1, 0, 0, 0, 0, time.UTC)
	dias, err := s.asi.Calcular(ctx, se.Empresa, se.Trabajador.ID, desde, hoy)
	if err != nil {
		s.serverError(w, err)
		return
	}
	marcas, _ := s.asi.Marcas(ctx, se.Empresa, se.Trabajador.ID, hoy, hoy)
	cfg, _ := s.asi.Config(ctx, se.Empresa)
	var nombre string
	s.pool.QueryRow(ctx, `SELECT nombre FROM empresas WHERE id=$1`, se.Empresa).Scan(&nombre)
	flash := popFlash(w, r)
	s.render(w, r, "t_inicio", page{Title: "Mi asistencia", Flash: flash, Data: map[string]any{
		"T": se.Trabajador, "Empresa": nombre, "CSRF": se.CSRF, "Siguiente": s.asi.Siguiente(ctx, se.Empresa, se.Trabajador.ID, time.Now()),
		"Marcas": marcas, "Dias": dias, "C": cfg, "Ahora": time.Now().In(asistencia.Peru)}})
}

func (s *Server) tMarcar(w http.ResponseWriter, r *http.Request) {
	se := tses(r)
	r.ParseMultipartForm(4 << 20)
	m := asistencia.NuevaMarca{Origen: asistencia.Portal, IP: ipCliente(r)}
	leer := func(k string) *float64 {
		if v, err := strconv.ParseFloat(strings.TrimSpace(r.FormValue(k)), 64); err == nil {
			return &v
		}
		return nil
	}
	m.Latitud, m.Longitud, m.Precision = leer("latitud"), leer("longitud"), leer("precision")
	if f, _, err := r.FormFile("foto"); err == nil {
		m.Foto, _ = io.ReadAll(io.LimitReader(f, 3<<20+1))
		f.Close()
	}
	marca, err := s.asi.Marcar(r.Context(), se.Empresa, se.Trabajador.ID, m)
	if err != nil {
		if s.flashError(w, err) {
			return
		}
	} else {
		setFlash(w, "Su "+marca.Tipo+" quedó registrada a las "+marca.Hora()+".")
	}
	http.Redirect(w, r, "/t", http.StatusSeeOther)
}

func (s *Server) tSolicitudes(w http.ResponseWriter, r *http.Request) {
	se := tses(r)
	list, err := s.asi.Solicitudes(r.Context(), se.Empresa, "", se.Trabajador.ID)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "t_solicitudes", page{Title: "Mis solicitudes", Flash: popFlash(w, r), Data: map[string]any{
		"T": se.Trabajador, "CSRF": se.CSRF, "Lista": list, "Tipos": asistencia.TiposSolicitud, "Hoy": hoyAsistencia()}})
}

func (s *Server) tSolicitudCrear(w http.ResponseWriter, r *http.Request) {
	se := tses(r)
	r.ParseMultipartForm(6 << 20)
	x := asistencia.Solicitud{TrabajadorID: se.Trabajador.ID, Tipo: r.FormValue("tipo"), Desde: fechaDe(r, "desde"), Hasta: fechaDe(r, "hasta"),
		HoraDesde: r.FormValue("hora_desde"), HoraHasta: r.FormValue("hora_hasta"), MarcaTipo: r.FormValue("marca_tipo"), Motivo: r.FormValue("motivo")}
	var archivo []byte
	nombre := ""
	if f, h, err := r.FormFile("archivo"); err == nil {
		archivo, _ = io.ReadAll(io.LimitReader(f, 5<<20+1))
		f.Close()
		nombre = h.Filename
	}
	if _, err := s.asi.NuevaSolicitud(r.Context(), se.Empresa, 0, x, archivo, nombre); err != nil {
		if s.flashError(w, err) {
			return
		}
	} else {
		setFlash(w, "Solicitud enviada: verá aquí cuando la revisen.")
	}
	http.Redirect(w, r, "/t/solicitudes", http.StatusSeeOther)
}

func (s *Server) tSolicitudAnular(w http.ResponseWriter, r *http.Request) {
	se := tses(r)
	if err := s.asi.AnularSolicitud(r.Context(), se.Empresa, idDe(r, "id"), se.Trabajador.ID); err != nil {
		if s.flashError(w, err) {
			return
		}
	} else {
		setFlash(w, "Solicitud anulada.")
	}
	http.Redirect(w, r, "/t/solicitudes", http.StatusSeeOther)
}

func (s *Server) tSolicitudArchivo(w http.ResponseWriter, r *http.Request) {
	se := tses(r)
	b, nombre, tipo, err := s.asi.ArchivoSolicitud(r.Context(), se.Empresa, idDe(r, "id"), se.Trabajador.ID)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	servirArchivo(w, b, nombre, tipo)
}

func (s *Server) tPIN(w http.ResponseWriter, r *http.Request) {
	se := tses(r)
	if r.FormValue("nuevo") != r.FormValue("repetir") {
		setFlash(w, "Los PIN nuevos no coinciden.")
	} else if err := s.asi.CambiarPIN(r.Context(), se.Empresa, se.Trabajador.ID, r.FormValue("actual"), r.FormValue("nuevo")); err != nil {
		if s.flashError(w, err) {
			return
		}
	} else {
		setFlash(w, "PIN cambiado.")
	}
	http.Redirect(w, r, "/t", http.StatusSeeOther)
}

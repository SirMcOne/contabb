package web

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"contabb/internal/cumplimiento"
	"contabb/internal/money"
	"contabb/internal/planilla"
	"contabb/internal/plataforma"

	"github.com/jackc/pgx/v5"
)

// The platform console is the owner's: licences, payments, demo requests
// and the platform's mail account. It has its own users and sessions and
// only answers on the main domain.

const plataformaCookie = "contabb_plataforma"

type plaKey struct{}

func psess(r *http.Request) *plataforma.Sesion {
	return r.Context().Value(plaKey{}).(*plataforma.Sesion)
}

// UsarPlataforma gives the console the owner's connection.
func (s *Server) UsarPlataforma(p *plataforma.Service) { s.pla = p }

// UsarLegislacion lets the console change the labour legislation, which
// the web server's own role can only read.
func (s *Server) UsarLegislacion(p *planilla.Service) { s.leg = p }

// UsarCronograma installs the owner's connection to load SUNAT's schedule.
func (s *Server) UsarCronograma(c *cumplimiento.Cronograma) { s.cron = c }

// plaCronograma loads SUNAT's due dates by last digit of the RUC.
func (s *Server) plaCronograma(w http.ResponseWriter, r *http.Request) {
	var errs []string
	texto := ""
	if r.Method == http.MethodPost {
		texto = r.FormValue("lineas")
		n, err := s.cron.Cargar(r.Context(), texto)
		if err == nil {
			setFlash(w, fmt.Sprintf("Cronograma cargado: %d vencimientos.", n))
			http.Redirect(w, r, "/plataforma/cronograma", http.StatusSeeOther)
			return
		}
		m, ok := msgError(err)
		if !ok {
			s.serverError(w, err)
			return
		}
		errs = strings.Split(m, "; ")
	}
	resumen, err := s.cron.Resumen(r.Context())
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.plaRender(w, r, "plataforma_cronograma", "Cronograma de SUNAT", "cronograma", map[string]any{"Resumen": resumen, "Texto": texto}, errs...)
}

func (s *Server) rutasPlataforma() {
	s.mux.HandleFunc("GET /plataforma/ingreso", s.soloDominio(s.plaIngresoForm))
	s.mux.HandleFunc("POST /plataforma/ingreso", s.soloDominio(s.plaIngreso))
	p := func(pattern string, h http.HandlerFunc) {
		s.mux.HandleFunc(pattern, s.soloDominio(s.plaAutenticado(h)))
	}
	p("POST /plataforma/salir", s.plaSalir)
	p("GET /plataforma", s.plaInicio)
	p("GET /plataforma/licencias", s.plaLicencias)
	p("GET /plataforma/licencias/nueva", s.plaLicencia)
	p("GET /plataforma/licencias/{id}", s.plaLicencia)
	p("POST /plataforma/licencias", s.plaLicenciaGuardar)
	p("POST /plataforma/licencias/{id}/admin", s.plaAdmin)
	p("POST /plataforma/licencias/{id}/pagos", s.plaPago)
	p("POST /plataforma/pagos/{id}/eliminar", s.plaPagoEliminar)
	p("POST /plataforma/respaldo", s.plaRespaldo)
	p("POST /plataforma/licencias/{id}/limpieza", s.plaLimpieza)
	p("POST /plataforma/licencias/{id}/limpieza/cancelar", s.plaLimpiezaCancelar)
	p("GET /plataforma/pagos", s.plaPagos)
	p("GET /plataforma/contactos", s.plaContactos)
	p("GET /plataforma/contactos/{id}", s.plaContacto)
	p("POST /plataforma/contactos/{id}", s.plaContactoGuardar)
	p("POST /plataforma/contactos/{id}/demo", s.plaContactoDemo)
	p("GET /plataforma/correo", s.plaCorreo)
	p("POST /plataforma/correo", s.plaCorreoGuardar)
	p("POST /plataforma/correo/prueba", s.plaCorreoPrueba)
	p("GET /plataforma/legislacion", s.plaLegislacion)
	p("POST /plataforma/legislacion/{que}", s.plaLegislacionGuardar)
	p("GET /plataforma/cronograma", s.plaCronograma)
	p("POST /plataforma/cronograma", s.plaCronograma)
}

// soloDominio hides the console on licence subdomains.
func (s *Server) soloDominio(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, _, ok := s.licenciaDeHost(r); ok {
			http.NotFound(w, r)
			return
		}
		h(w, r)
	}
}

func (s *Server) plaAutenticado(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var se plataforma.Sesion
		c, err := r.Cookie(plataformaCookie)
		if err == nil {
			se, err = s.pla.Sesion(r.Context(), c.Value)
		}
		if err != nil {
			if r.Method == http.MethodGet {
				http.Redirect(w, r, "/plataforma/ingreso", http.StatusSeeOther)
			} else {
				http.Error(w, "sesión expirada", http.StatusUnauthorized)
			}
			return
		}
		if r.Method == http.MethodPost && subtle.ConstantTimeCompare([]byte(r.FormValue("csrf")), []byte(se.CSRF)) != 1 {
			http.Error(w, "Formulario vencido. Recargue la página.", http.StatusForbidden)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		h(w, r.WithContext(context.WithValue(r.Context(), plaKey{}, &se)))
	}
}

func (s *Server) plaRender(w http.ResponseWriter, r *http.Request, name, title, active string, data any, errs ...string) {
	var se *plataforma.Sesion
	if v, ok := r.Context().Value(plaKey{}).(*plataforma.Sesion); ok {
		se = v
	}
	s.render(w, r, name, page{Title: title, P: se, Active: active, Data: data, Errors: errs})
}

func (s *Server) plaIngresoForm(w http.ResponseWriter, r *http.Request) {
	s.plaRender(w, r, "plataforma_ingreso", "Consola de la plataforma", "", map[string]any{})
}

func (s *Server) plaIngreso(w http.ResponseWriter, r *http.Request) {
	correo := strings.ToLower(strings.TrimSpace(r.FormValue("correo")))
	fail := func(msg string) {
		s.plaRender(w, r, "plataforma_ingreso", "Consola de la plataforma", "", map[string]any{"Correo": correo}, msg)
	}
	key, ipKey := "plataforma/"+correo, "plataforma-ip/"+clienteIP(r)
	if tooManyFailures(key) || tooManyFailures(ipKey) {
		fail("Demasiados intentos fallidos. Espere 15 minutos.")
		return
	}
	se, err := s.pla.Ingresar(r.Context(), correo, r.FormValue("clave"))
	if errors.Is(err, plataforma.ErrCredenciales) {
		recordFailure(key)
		recordFailure(ipKey)
		fail("Correo o clave incorrectos.")
		return
	}
	if err != nil {
		s.serverError(w, err)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: plataformaCookie, Value: se.Token, Path: "/plataforma", HttpOnly: true, Secure: SecureCookies,
		SameSite: http.SameSiteStrictMode, Expires: time.Now().Add(plataforma.SesionTTL)})
	http.Redirect(w, r, "/plataforma", http.StatusSeeOther)
}

func (s *Server) plaSalir(w http.ResponseWriter, r *http.Request) {
	s.pla.Salir(r.Context(), psess(r).Token)
	http.SetCookie(w, &http.Cookie{Name: plataformaCookie, Path: "/plataforma", MaxAge: -1, Secure: SecureCookies})
	http.Redirect(w, r, "/plataforma/ingreso", http.StatusSeeOther)
}

func (s *Server) plaInicio(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	res, err := s.pla.Resumen(ctx, time.Now())
	if err != nil {
		s.serverError(w, err)
		return
	}
	lics, err := s.pla.Licencias(ctx)
	if err != nil {
		s.serverError(w, err)
		return
	}
	// licences that need attention: overdue or about to be
	var atencion []plataforma.Licencia
	for _, l := range lics {
		if sit := l.Situacion(time.Now()); l.Activo && (sit == "vencida" || sit == "por-vencer") {
			atencion = append(atencion, l)
		}
	}
	nuevos, err := s.pla.Contactos(ctx, "nuevo")
	if err != nil {
		s.serverError(w, err)
		return
	}
	cfg, err := s.pla.Config(ctx)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.plaRender(w, r, "plataforma_inicio", "Consola de la plataforma", "inicio", map[string]any{
		"R": res, "Atencion": atencion, "Nuevos": nuevos, "Hoy": time.Now(), "Correo": cfg.SMTPServidor != "", "Demo": cfg.DemoActivo})
}

func (s *Server) plaLicencias(w http.ResponseWriter, r *http.Request) {
	lics, err := s.pla.Licencias(r.Context())
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.plaRender(w, r, "plataforma_licencias", "Licencias", "licencias", map[string]any{"Lista": lics, "Hoy": time.Now(), "Dominio": s.Dominio})
}

// plaLicencia shows a licence with its users and payments, or the form of
// a new one (prefilled from a demo request with ?contacto=).
func (s *Server) plaLicencia(w http.ResponseWriter, r *http.Request) {
	l := plataforma.Licencia{Activo: true, Plan: "mype", Moneda: "PEN", Periodicidad: "mensual"}
	contacto := 0
	if id := r.PathValue("id"); id != "" {
		var err error
		if l, err = s.pla.Licencia(r.Context(), atoi(id, 0)); errors.Is(err, pgx.ErrNoRows) {
			http.NotFound(w, r)
			return
		} else if err != nil {
			s.serverError(w, err)
			return
		}
	} else if c, err := s.pla.Contacto(r.Context(), atoi(r.URL.Query().Get("contacto"), 0)); err == nil {
		contacto = c.ID
		l.ContactoNombre, l.ContactoCorreo, l.ContactoFono, l.Notas = c.Nombre, c.Correo, c.Telefono, c.Mensaje
	}
	s.licenciaForm(w, r, l, contacto)
}

func (s *Server) licenciaForm(w http.ResponseWriter, r *http.Request, l plataforma.Licencia, contacto int, errs ...string) {
	data := map[string]any{"L": l, "Contacto": contacto, "Planes": plataforma.Planes, "Periodicidades": plataforma.Periodicidades,
		"Monedas": plataforma.Monedas, "Hoy": time.Now(), "Dominio": s.Dominio}
	if l.ID != 0 {
		var err error
		if data["Usuarios"], err = s.pla.Usuarios(r.Context(), l.ID); err != nil {
			s.serverError(w, err)
			return
		}
		if data["Pagos"], err = s.pla.Pagos(r.Context(), l.ID); err != nil {
			s.serverError(w, err)
			return
		}
		data["Pago"] = pagoSugerido(l, time.Now())
		if data["Limpiezas"], err = s.pla.Limpiezas(r.Context(), l.ID); err != nil {
			s.serverError(w, err)
			return
		}
		ultimo, err := s.pla.UltimoRespaldo(r.Context())
		if err != nil {
			s.serverError(w, err)
			return
		}
		data["Respaldo"], data["RespaldoVigente"] = ultimo, ultimo != nil && time.Since(*ultimo) < plataforma.VigenciaRespaldo
	}
	title := "Nueva licencia"
	if l.ID != 0 {
		title = "Licencia " + l.Codigo
	}
	s.plaRender(w, r, "plataforma_licencia", title, "licencias", data, errs...)
}

// pagoSugerido prefills the next payment: the fee, from the day after the
// due date for one billing period.
func pagoSugerido(l plataforma.Licencia, hoy time.Time) plataforma.Pago {
	desde := time.Date(hoy.Year(), hoy.Month(), hoy.Day(), 0, 0, 0, 0, time.UTC)
	if l.Vence != nil {
		desde = l.Vence.AddDate(0, 0, 1)
	}
	meses := map[string]int{"mensual": 1, "trimestral": 3, "semestral": 6, "anual": 12}[l.Periodicidad]
	hoy = time.Date(hoy.Year(), hoy.Month(), hoy.Day(), 0, 0, 0, 0, time.UTC)
	return plataforma.Pago{Fecha: hoy, Desde: desde, Hasta: desde.AddDate(0, meses, -1), Importe: l.Cuota, Moneda: l.Moneda}
}

func fechaForm(r *http.Request, campo string) *time.Time {
	t, err := time.Parse("2006-01-02", r.FormValue(campo))
	if err != nil {
		return nil
	}
	return &t
}

func (s *Server) plaLicenciaGuardar(w http.ResponseWriter, r *http.Request) {
	f := r.FormValue
	cuota, errCuota := money.ParseAmount(strings.TrimSpace(f("cuota")))
	if strings.TrimSpace(f("cuota")) == "" {
		cuota, errCuota = 0, nil
	}
	l := plataforma.Licencia{ID: atoi(f("id"), 0), Codigo: f("codigo"), Nombre: f("nombre"), Subdominio: f("subdominio"), Plan: f("plan"),
		Activo: f("activo") != "", RUC: f("ruc"), ContactoNombre: f("contacto_nombre"), ContactoCorreo: f("contacto_correo"),
		ContactoFono: f("contacto_telefono"), Cuota: cuota, Moneda: f("moneda"), Periodicidad: f("periodicidad"), Vence: fechaForm(r, "vence"),
		Notas: f("notas")}
	contacto := atoi(f("contacto"), 0)
	if errCuota != nil {
		s.licenciaForm(w, r, l, contacto, "Cuota inválida.")
		return
	}
	id, err := s.pla.GuardarLicencia(r.Context(), l, contacto)
	if err != nil {
		if l.ID != 0 {
			if old, e := s.pla.Licencia(r.Context(), l.ID); e == nil {
				l.Empresas, l.Usuarios, l.Creado = old.Empresas, old.Usuarios, old.Creado
			}
		}
		s.licenciaForm(w, r, l, contacto, err.Error())
		return
	}
	if l.ID == 0 {
		setFlash(w, "Licencia creada. Cree ahora su administrador.")
	} else {
		setFlash(w, "Licencia guardada.")
	}
	http.Redirect(w, r, "/plataforma/licencias/"+strconv.Itoa(id), http.StatusSeeOther)
}

func (s *Server) plaAdmin(w http.ResponseWriter, r *http.Request) {
	id := atoi(r.PathValue("id"), 0)
	if err := s.pla.GuardarAdmin(r.Context(), id, r.FormValue("alias"), r.FormValue("nombre"), r.FormValue("clave")); err != nil {
		setFlash(w, "No se guardó el administrador: "+err.Error())
	} else {
		setFlash(w, "Administrador guardado. Puede ingresar con la licencia, su alias y la clave indicada.")
	}
	http.Redirect(w, r, "/plataforma/licencias/"+strconv.Itoa(id), http.StatusSeeOther)
}

func (s *Server) plaPago(w http.ResponseWriter, r *http.Request) {
	id := atoi(r.PathValue("id"), 0)
	importe, err := money.ParseAmount(strings.TrimSpace(r.FormValue("importe")))
	if err != nil {
		setFlash(w, "Importe inválido.")
		http.Redirect(w, r, "/plataforma/licencias/"+strconv.Itoa(id)+"#pagos", http.StatusSeeOther)
		return
	}
	p := plataforma.Pago{LicenciaID: id, Importe: importe, Moneda: r.FormValue("moneda"), Medio: r.FormValue("medio"),
		Referencia: r.FormValue("referencia"), Notas: r.FormValue("notas")}
	for campo, dst := range map[string]*time.Time{"fecha": &p.Fecha, "desde": &p.Desde, "hasta": &p.Hasta} {
		if t := fechaForm(r, campo); t != nil {
			*dst = *t
		}
	}
	if err := s.pla.RegistrarPago(r.Context(), psess(r).UsuarioID, p); err != nil {
		setFlash(w, "No se registró el pago: "+err.Error())
	} else {
		setFlash(w, "Pago registrado.")
	}
	http.Redirect(w, r, "/plataforma/licencias/"+strconv.Itoa(id)+"#pagos", http.StatusSeeOther)
}

// plaRespaldo downloads a full copy of the database, which enables the
// clean-ups for an hour.
func (s *Server) plaRespaldo(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="contabb-`+time.Now().UTC().Format("20060102-150405")+`.dump"`)
	if err := s.pla.Respaldo(r.Context(), psess(r).UsuarioID, w); err != nil {
		// the headers may be gone: the browser gets a broken file and nothing is recorded
		log.Printf("respaldo: %v", err)
		http.Error(w, "No se pudo generar el respaldo.", http.StatusInternalServerError)
	}
}

func (s *Server) plaLimpieza(w http.ResponseWriter, r *http.Request) {
	id := atoi(r.PathValue("id"), 0)
	if r.FormValue("confirmar") != strconv.Itoa(id) {
		setFlash(w, "Escriba el número de la licencia para confirmar.")
	} else if l, err := s.pla.ProgramarLimpieza(r.Context(), id, psess(r).UsuarioID, time.Now()); err != nil {
		setFlash(w, "No se programó la limpieza: "+err.Error())
	} else {
		setFlash(w, "Limpieza programada para el "+l.EjecutarEn.In(time.FixedZone("PET", -5*3600)).Format("02/01/2006 15:04")+".")
	}
	http.Redirect(w, r, "/plataforma/licencias/"+strconv.Itoa(id)+"#limpieza", http.StatusSeeOther)
}

func (s *Server) plaLimpiezaCancelar(w http.ResponseWriter, r *http.Request) {
	id := atoi(r.PathValue("id"), 0)
	if err := s.pla.CancelarLimpieza(r.Context(), id, psess(r).UsuarioID); err != nil {
		setFlash(w, err.Error())
	} else {
		setFlash(w, "Limpieza cancelada.")
	}
	http.Redirect(w, r, "/plataforma/licencias/"+strconv.Itoa(id)+"#limpieza", http.StatusSeeOther)
}

func (s *Server) plaPagoEliminar(w http.ResponseWriter, r *http.Request) {
	lic, err := s.pla.EliminarPago(r.Context(), atoi(r.PathValue("id"), 0))
	if err != nil {
		setFlash(w, err.Error())
		http.Redirect(w, r, "/plataforma/pagos", http.StatusSeeOther)
		return
	}
	setFlash(w, "Pago eliminado.")
	http.Redirect(w, r, "/plataforma/licencias/"+strconv.Itoa(lic)+"#pagos", http.StatusSeeOther)
}

func (s *Server) plaPagos(w http.ResponseWriter, r *http.Request) {
	pagos, err := s.pla.Pagos(r.Context(), 0)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.plaRender(w, r, "plataforma_pagos", "Pagos", "pagos", map[string]any{"Lista": pagos})
}

func (s *Server) plaContactos(w http.ResponseWriter, r *http.Request) {
	estado := r.URL.Query().Get("estado")
	lista, err := s.pla.Contactos(r.Context(), estado)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.plaRender(w, r, "plataforma_contactos", "Solicitudes de demo", "contactos", map[string]any{"Lista": lista, "Estado": estado,
		"Estados": plataforma.EstadosContacto})
}

func (s *Server) plaContacto(w http.ResponseWriter, r *http.Request) {
	c, err := s.pla.Contacto(r.Context(), atoi(r.PathValue("id"), 0))
	if errors.Is(err, pgx.ErrNoRows) {
		http.NotFound(w, r)
		return
	} else if err != nil {
		s.serverError(w, err)
		return
	}
	cfg, err := s.pla.Config(r.Context())
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.plaRender(w, r, "plataforma_contacto", "Solicitud de "+c.Nombre, "contactos", map[string]any{"C": c,
		"Estados": plataforma.EstadosContacto, "PuedeDemo": cfg.SMTPServidor != "" && cfg.TieneDemoClave})
}

func (s *Server) plaContactoGuardar(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.pla.SeguirContacto(r.Context(), atoi(id, 0), r.FormValue("estado"), r.FormValue("notas")); err != nil {
		setFlash(w, err.Error())
	} else {
		setFlash(w, "Solicitud guardada.")
	}
	http.Redirect(w, r, "/plataforma/contactos/"+id, http.StatusSeeOther)
}

func (s *Server) plaContactoDemo(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.pla.EnviarDemo(r.Context(), atoi(id, 0)); err != nil {
		setFlash(w, "No se envió el correo: "+err.Error())
	} else {
		setFlash(w, "Datos de la demo enviados.")
	}
	http.Redirect(w, r, "/plataforma/contactos/"+id, http.StatusSeeOther)
}

func (s *Server) plaCorreo(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.pla.Config(r.Context())
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.correoForm(w, r, cfg)
}

func (s *Server) correoForm(w http.ResponseWriter, r *http.Request, cfg plataforma.Config, errs ...string) {
	s.plaRender(w, r, "plataforma_correo", "Correo de la plataforma", "correo", map[string]any{"C": cfg, "Caja": s.pla.CajaLista()}, errs...)
}

func (s *Server) plaCorreoGuardar(w http.ResponseWriter, r *http.Request) {
	f := r.FormValue
	cfg := plataforma.Config{SMTPServidor: f("smtp_servidor"), SMTPPuerto: atoi(f("smtp_puerto"), 0), SMTPUsuario: f("smtp_usuario"),
		SMTPRemitente: f("smtp_remitente"), SMTPNombre: f("smtp_nombre"), AvisoCorreo: f("aviso_correo"), DemoActivo: f("demo_activo") != "",
		DemoLicencia: f("demo_licencia"), DemoUsuario: f("demo_usuario"), DemoURL: f("demo_url"), DemoAsunto: f("demo_asunto"),
		DemoMensaje: f("demo_mensaje")}
	if err := s.pla.GuardarConfig(r.Context(), cfg, f("smtp_clave"), f("demo_clave")); err != nil {
		if old, e := s.pla.Config(r.Context()); e == nil {
			cfg.TieneSMTPClave, cfg.TieneDemoClave = old.TieneSMTPClave, old.TieneDemoClave
		}
		s.correoForm(w, r, cfg, err.Error())
		return
	}
	setFlash(w, "Configuración guardada.")
	http.Redirect(w, r, "/plataforma/correo", http.StatusSeeOther)
}

func (s *Server) plaCorreoPrueba(w http.ResponseWriter, r *http.Request) {
	para, err := s.pla.Probar(r.Context())
	if err != nil {
		log.Printf("prueba de correo: %v", err)
		setFlash(w, "No se envió la prueba: "+err.Error())
	} else {
		setFlash(w, "Correo de prueba enviado a "+para+".")
	}
	http.Redirect(w, r, "/plataforma/correo", http.StatusSeeOther)
}

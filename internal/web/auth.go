package web

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"

	"contabb/internal/db"
	L "contabb/internal/localization"
)

const (
	sessionCookie  = "contabb_sesion"
	licenciaCookie = "contabb_licencia" // last licence code typed, to prefill the login
	sessionTTL     = 12 * time.Hour
)

// Route access: any signed-in user with the company, a licence
// administrator, or a user holding a given permission.
const (
	accesoLibre = ""
	accesoAdmin = "admin"
)

// Permisos are the actions a licence administrator can grant to a user.
// Viewing books, registers and reports only requires access to the company.
var Permisos = []struct{ Clave, Descripcion string }{
	{"comprobantes", "Registrar y modificar comprobantes"},
	{"anular", "Anular comprobantes"},
	{"documentos", "Corregir documentos de compras y ventas"},
	{"anexos", "Crear y modificar anexos"},
	{"plan", "Plan de cuentas y tablas generales"},
	{"tipo_cambio", "Registrar el tipo de cambio"},
	{"periodos", "Cerrar y reabrir periodos"},
	{"empresa", "Datos de la empresa"},
	{"facturar", "Emitir comprobantes electrónicos"},
	{"facturacion", "Configurar facturación, series y productos"},
	{"requerimientos", "Registrar requerimientos de compra"},
	{"compras", "Compras: cotizaciones, órdenes de compra, recepciones, registrar las compras, programar y pagar, y configurar compras"},
	{"compras_aprobar", "Aprobar requerimientos, órdenes de compra y programaciones de pago"},
	{"inventario", "Inventarios: almacenes, movimientos, tomas de inventario, costeo y configuración"},
	{"crm", "Ventas y CRM: prospectos, oportunidades, actividades y cotizaciones"},
	{"cobranza", "Cobranza: gestiones de cobranza y registrar cobros"},
	{"ventas_config", "Configurar ventas: vendedores, comisiones y líneas de crédito"},
	{"cumplimiento", "Cumplimientos: ejecutar órdenes (checklist, evidencias) y crearlas"},
	{"cumplimiento_aprobar", "Cumplimientos: aprobar u observar órdenes, marcarlas «no aplica» y corregirlas"},
	{"cumplimiento_config", "Cumplimientos: matriz de obligaciones y configuración"},
	{"asistencia", "Asistencia: horarios, marcaciones, correcciones, solicitudes e importación"},
	{"asistencia_aprobar", "Asistencia: aprobar o rechazar solicitudes y horas extra"},
	{"asistencia_quiosco", "Asistencia: usar el quiosco de marcación (para el equipo del local)"},
	{"tesoreria", "Tesorería: extractos bancarios, conciliación, flujo de caja y su configuración"},
	{"pos", "Punto de venta: abrir turnos, vender, registrar ingresos y retiros de efectivo, y cerrar con el arqueo"},
	{"pos_config", "Punto de venta: cajas, áreas, cuentas de los medios de pago y de la diferencia de caja, y control de stock"},
	{"pos_almacen", "Punto de venta: elegir al vender el almacén del que sale cada producto"},
	{"pos_precios", "Punto de venta: elegir al vender otra lista de precios que la de la caja"},
	{"pos_credito", "Punto de venta: vender al crédito y dejar notas de venta por pagar (con la línea de crédito del cliente)"},
	{"pos_pedidos", "Punto de venta: tomar pedidos de mesas, para llevar y delivery, enviarlos a cocina y dar la precuenta, sin cobrar (mozos)"},
	{"pos_anular", "Punto de venta: anular productos de un pedido ya enviados a cocina"},
	{"hotel", "Hotel: reservas, calendario de habitaciones y disponibilidad"},
	{"hotel_config", "Hotel: tipos de habitación, habitaciones, tarifas y configuración"},
	{"hotel_anular", "Hotel: anular cargos de la cuenta de una habitación"},
	{"hotel_limpieza", "Hotel: tablero de limpieza (estado de las habitaciones y camarera)"},
	{"hotel_reportes", "Hotel: reportes de ocupación, ingresos, registro de huéspedes y estadística mensual"},
	{"hotel_sobreventa", "Hotel: reservar aunque el tipo de habitación no tenga disponibilidad (sobreventa)"},
	{"produccion", "Producción: recetas y órdenes de producción (consumo de materiales e ingreso del producto terminado)"},
	{"presupuestos", "Presupuestos: crearlos, cambiar los borradores y ver la ejecución presupuestal"},
	{"presupuestos_aprobar", "Presupuestos: aprobar y reabrir"},
	{"activos", "Activos fijos: registrar, calcular la depreciación y dar de baja"},
	{"letras", "Letras de cambio: canjear, cobrar, pagar, descontar, renovar y devengar intereses"},
	{"alquileres", "Alquileres: contratos, cronogramas, garantías y adelantos"},
	{"planilla_ver", "Ver trabajadores, sus remuneraciones y la configuración de planillas"},
	{"planilla", "Registrar trabajadores, derechohabientes y ceses, y configurar planillas"},
	{"ia", "Consultar con IA (las respuestas se envían a Gemini)"},
}

func permisoValido(p string) bool {
	for _, x := range Permisos {
		if x.Clave == p {
			return true
		}
	}
	return false
}

type session struct {
	Token      string
	LicenciaID int
	Licencia   string // licence name
	Plan       string // mype or enterprise
	UsuarioID  int
	Alias      string
	Nombre     string
	EsAdmin    bool
	Permisos   []string
	EmpresaID  int
	Empresa    string
	Pais       string // country of the company (localization)
	Anio, Mes  int
	CSRF       string
}

// Localizacion returns the rules of the company's country.
func (s *session) Localizacion() L.Pais {
	p, err := L.Obtener(s.Pais)
	if err != nil {
		p, _ = L.Obtener(L.Defecto)
	}
	return p
}

// EsPeru tells whether the SUNAT features (PLE, SIRE, RUC lookup) apply.
func (s *session) EsPeru() bool { return s.Pais == "" || s.Pais == "PE" }

// Puede reports whether the user may perform an action.
func (s *session) Puede(permiso string) bool {
	// whoever manages the payroll also sees it
	if permiso == "planilla_ver" && slices.Contains(s.Permisos, "planilla") {
		return true
	}
	return s.EsAdmin || slices.Contains(s.Permisos, permiso)
}

func (s *session) IsAdmin() bool { return s.EsAdmin }

type ctxKey struct{}

func sess(r *http.Request) *session { return r.Context().Value(ctxKey{}).(*session) }

func randomToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

// handle registers an authenticated route. acceso is accesoLibre,
// accesoAdmin or a permission from Permisos. Every POST must carry the
// session's CSRF token. The request context carries the session's licence,
// so the database only returns that licence's rows.
func (s *Server) handle(pattern string, h http.HandlerFunc, acceso string) {
	s.mux.HandleFunc(pattern, s.autenticado(h, acceso))
}

// autenticado wraps a handler with the session, permission and CSRF checks
// of handle.
func (s *Server) autenticado(h http.HandlerFunc, acceso string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		se, err := s.loadSession(r)
		if err != nil {
			if r.Method == http.MethodGet && !strings.HasPrefix(r.URL.Path, "/api/") {
				http.Redirect(w, r, "/login", http.StatusSeeOther)
			} else {
				http.Error(w, "sesión expirada", http.StatusUnauthorized)
			}
			return
		}
		switch {
		case acceso == accesoAdmin && !se.EsAdmin, acceso != accesoLibre && acceso != accesoAdmin && !se.Puede(acceso):
			http.Error(w, "No tiene permiso para esta opción.", http.StatusForbidden)
			return
		}
		if r.Method == http.MethodPost {
			if subtle.ConstantTimeCompare([]byte(r.FormValue("csrf")), []byte(se.CSRF)) != 1 {
				http.Error(w, "Formulario vencido. Recargue la página.", http.StatusForbidden)
				return
			}
		}
		// pages that work on a company need one selected
		if se.EmpresaID == 0 && r.URL.Path != "/" && r.URL.Path != "/contexto" && r.URL.Path != "/logout" &&
			!strings.HasPrefix(r.URL.Path, "/tipos-cambio") && !strings.HasPrefix(r.URL.Path, "/usuarios") &&
			!strings.HasPrefix(r.URL.Path, "/empresas") && !strings.HasPrefix(r.URL.Path, "/ayuda") {
			setFlash(w, "Seleccione una empresa.")
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		ctx := context.WithValue(db.ConLicencia(r.Context(), se.LicenciaID), ctxKey{}, se)
		h(w, r.WithContext(ctx))
	}
}

// licenciaDeHost resolves the licence of a corporate subdomain
// (acme.contabb.com); ok is false on the main domain.
func (s *Server) licenciaDeHost(r *http.Request) (id int, nombre string, ok bool) {
	if s.Dominio == "" {
		return 0, "", false
	}
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	sub, found := strings.CutSuffix(strings.ToLower(host), "."+s.Dominio)
	if !found || sub == "" || sub == "www" || strings.Contains(sub, ".") {
		return 0, "", false
	}
	err := s.pool.QueryRow(r.Context(), `SELECT id, nombre FROM licencias WHERE subdominio=$1 AND activo`, sub).Scan(&id, &nombre)
	return id, nombre, err == nil
}

func (s *Server) loadSession(r *http.Request) (*session, error) {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return nil, err
	}
	se := &session{Token: c.Value}
	var empresa *int
	if err := s.pool.QueryRow(r.Context(), `SELECT s.licencia_id, l.nombre, l.plan, s.usuario_id, s.empresa_id, s.anio, s.mes, s.csrf
		FROM sesiones s JOIN licencias l ON l.id = s.licencia_id
		WHERE s.token = $1 AND s.expira > now() AND l.activo`, c.Value).Scan(&se.LicenciaID, &se.Licencia, &se.Plan, &se.UsuarioID, &empresa,
		&se.Anio, &se.Mes, &se.CSRF); err != nil {
		return nil, err
	}
	// a corporate subdomain only accepts its own licence's sessions
	if id, _, ok := s.licenciaDeHost(r); ok && id != se.LicenciaID {
		return nil, errors.New("la sesión es de otra licencia")
	}
	ctx := db.ConLicencia(r.Context(), se.LicenciaID)
	if err := s.pool.QueryRow(ctx, `SELECT alias, nombre, es_admin, permisos FROM usuarios WHERE id = $1 AND activo`, se.UsuarioID).
		Scan(&se.Alias, &se.Nombre, &se.EsAdmin, &se.Permisos); err != nil {
		return nil, err
	}
	if empresa != nil {
		// the company must still exist and be assigned to the user
		err := s.pool.QueryRow(ctx, `SELECT e.id, e.codigo || ' ' || e.nombre, e.pais FROM empresas e
			WHERE e.id = $1 AND e.activo AND ($2 OR EXISTS (SELECT 1 FROM usuario_empresas ue WHERE ue.usuario_id = $3 AND ue.empresa_id = e.id))`,
			*empresa, se.EsAdmin, se.UsuarioID).Scan(&se.EmpresaID, &se.Empresa, &se.Pais)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
	}
	return se, nil
}

// failed login attempts per licence and alias, to slow down guessing
var (
	failMu sync.Mutex
	fails  = map[string][]time.Time{}
)

func tooManyFailures(key string) bool {
	failMu.Lock()
	defer failMu.Unlock()
	cut := time.Now().Add(-15 * time.Minute)
	var recent []time.Time
	for _, t := range fails[key] {
		if t.After(cut) {
			recent = append(recent, t)
		}
	}
	fails[key] = recent
	return len(recent) >= 5
}

func recordFailure(key string) {
	failMu.Lock()
	fails[key] = append(fails[key], time.Now())
	failMu.Unlock()
}

type loginData struct {
	Licencia    string // code typed or remembered
	Alias       string
	Subdominio  bool   // the licence comes from the subdomain
	NombreLicen string // licence name, on a subdomain
}

func (s *Server) loginForm(w http.ResponseWriter, r *http.Request) {
	d := loginData{}
	if _, nombre, ok := s.licenciaDeHost(r); ok {
		d.Subdominio, d.NombreLicen = true, nombre
	} else if c, err := r.Cookie(licenciaCookie); err == nil {
		d.Licencia = c.Value
	}
	s.render(w, r, "login", page{Title: "Ingreso", Data: d})
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	d := loginData{
		Licencia: strings.ToLower(strings.TrimSpace(r.FormValue("licencia"))),
		Alias:    strings.ToUpper(strings.TrimSpace(r.FormValue("alias"))),
	}
	pw := r.FormValue("clave")
	fail := func(msg string) {
		s.render(w, r, "login", page{Title: "Ingreso", Errors: []string{msg}, Data: d})
	}
	var licencia int
	if id, nombre, ok := s.licenciaDeHost(r); ok {
		licencia, d.Subdominio, d.NombreLicen, d.Licencia = id, true, nombre, ""
	} else if err := s.pool.QueryRow(r.Context(), `SELECT id FROM licencias WHERE codigo=$1 AND activo`, d.Licencia).Scan(&licencia); err != nil &&
		!errors.Is(err, pgx.ErrNoRows) {
		s.serverError(w, err)
		return
	}
	key := d.Licencia + "/" + d.Alias
	if d.Subdominio {
		key = d.NombreLicen + "/" + d.Alias
	}
	if tooManyFailures(key) {
		fail("Demasiados intentos fallidos. Espere 15 minutos.")
		return
	}
	ctx := db.ConLicencia(r.Context(), licencia)
	var id int
	var hash string
	err := pgx.ErrNoRows
	if licencia != 0 {
		err = s.pool.QueryRow(ctx, `SELECT id, password_hash FROM usuarios WHERE alias=$1 AND activo`, d.Alias).Scan(&id, &hash)
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		s.serverError(w, err)
		return
	}
	if err != nil || bcrypt.CompareHashAndPassword([]byte(hash), []byte(pw)) != nil {
		recordFailure(key)
		fail("Licencia, usuario o clave incorrectos.")
		return
	}
	token := randomToken()
	// start on the first company the user can see
	var empresa *int
	var eid int
	if err := s.pool.QueryRow(ctx, `SELECT e.id FROM empresas e JOIN usuarios u ON u.id = $1
		WHERE e.activo AND (u.es_admin OR EXISTS (SELECT 1 FROM usuario_empresas ue WHERE ue.usuario_id = u.id AND ue.empresa_id = e.id))
		ORDER BY e.codigo LIMIT 1`, id).Scan(&eid); err == nil {
		empresa = &eid
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO sesiones (token, licencia_id, usuario_id, empresa_id, csrf, expira) VALUES ($1,$2,$3,$4,$5,$6)`,
		token, licencia, id, empresa, randomToken(), time.Now().Add(sessionTTL)); err != nil {
		s.serverError(w, err)
		return
	}
	s.pool.Exec(ctx, `DELETE FROM sesiones WHERE expira < now()`)
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: token, Path: "/", HttpOnly: true, Secure: SecureCookies, SameSite: http.SameSiteLaxMode,
		Expires: time.Now().Add(sessionTTL)})
	if !d.Subdominio {
		http.SetCookie(w, &http.Cookie{Name: licenciaCookie, Value: d.Licencia, Path: "/login", HttpOnly: true, Secure: SecureCookies,
			SameSite: http.SameSiteLaxMode, MaxAge: 90 * 24 * 3600})
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	s.pool.Exec(r.Context(), `DELETE FROM sesiones WHERE token=$1`, sess(r).Token)
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Path: "/", MaxAge: -1, Secure: SecureCookies})
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

func (s *Server) cambiarContexto(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	empresa := atoi(r.FormValue("empresa"), se.EmpresaID)
	anio := atoi(r.FormValue("anio"), se.Anio)
	mes := atoi(r.FormValue("mes"), se.Mes)
	if mes < 0 || mes > 12 || anio < 1990 || anio > 2100 {
		setFlash(w, "Periodo inválido.")
	} else if _, err := s.pool.Exec(r.Context(), `UPDATE sesiones SET anio=$3, mes=$4,
			empresa_id = (SELECT e.id FROM empresas e WHERE e.id=$2 AND ($5 OR EXISTS
				(SELECT 1 FROM usuario_empresas ue WHERE ue.usuario_id=$6 AND ue.empresa_id=e.id)))
			WHERE token=$1`, se.Token, empresa, anio, mes, se.EsAdmin, se.UsuarioID); err != nil {
		s.serverError(w, err)
		return
	}
	back := r.FormValue("volver")
	if !strings.HasPrefix(back, "/") || strings.HasPrefix(back, "//") {
		back = "/"
	}
	http.Redirect(w, r, back, http.StatusSeeOther)
}

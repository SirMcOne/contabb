// Package web serves the contabb user interface: server-rendered pages with
// a little JavaScript for voucher entry.
package web

import (
	"context"
	"embed"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"html/template"
	"io/fs"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"contabb/internal/activos"
	"contabb/internal/alquileres"
	"contabb/internal/asistencia"
	"contabb/internal/ayuda"
	"contabb/internal/compras"
	"contabb/internal/contab"
	"contabb/internal/correo"
	"contabb/internal/crm"
	"contabb/internal/cumplimiento"
	"contabb/internal/decolecta"
	"contabb/internal/etiquetas"
	"contabb/internal/facturacion"
	"contabb/internal/hotel"
	"contabb/internal/ia"
	"contabb/internal/inventario"
	"contabb/internal/letras"
	"contabb/internal/localization/pe"
	"contabb/internal/localization/pe/gre"
	"contabb/internal/money"
	"contabb/internal/planilla"
	"contabb/internal/plataforma"
	"contabb/internal/pos"
	"contabb/internal/presupuesto"
	"contabb/internal/produccion"
	"contabb/internal/tesoreria"
)

//go:embed templates/*.html
var templateFS embed.FS

//go:embed static
var staticFS embed.FS

type Server struct {
	pool  *pgxpool.Pool
	svc   *contab.Service
	pages map[string]*template.Template
	mux   *http.ServeMux
	dec   *decolecta.Client // optional: RUC/DNI lookups and SUNAT rates
	fac   *facturacion.Service
	act   *activos.Service
	let   *letras.Service
	etq   *etiquetas.Service
	alq   *alquileres.Service
	pln   *planilla.Service
	cmp   *compras.Service
	inv   *inventario.Service
	crm   *crm.Service
	cu    *cumplimiento.Service
	asi   *asistencia.Service
	tes   *tesoreria.Service
	pre   *presupuesto.Service
	pos   *pos.Service
	prod  *produccion.Service
	hot   *hotel.Service
	cron  *cumplimiento.Cronograma // SUNAT's schedule, loaded from the console
	ia    *ia.Service              // optional: questions in natural language

	pla *plataforma.Service // the owner's console and the demo requests
	leg *planilla.Service   // the labour legislation, kept from the console

	ayuda       *ayuda.Biblioteca // user manuals
	ayudaModelo ayuda.Modelo      // optional: the help assistant's model
	// cajaLista tells whether credentials can be stored (master key set).
	cajaLista bool
	// correoGlobal is the server's mail account (CONTABB_SMTP_*).
	correoGlobal correo.Config

	// Dominio is the main domain (contabb.com); a licence with a subdomain
	// is reached at <subdominio>.<Dominio> and needs no licence code.
	Dominio string
}

// UsarDecolecta enables the lookups and the automatic exchange rates.
func (s *Server) UsarDecolecta(c *decolecta.Client) {
	s.dec = c
	s.svc.Tasas = c
	// the till looks up the customers not registered yet
	s.pos.UsarConsulta(func(ctx context.Context, doc string) (string, string, error) {
		var p decolecta.Persona
		var err error
		switch {
		case len(doc) == 11 && pe.ValidRUC(doc):
			p, err = c.RUC(ctx, doc)
		case len(doc) == 8 && strings.Trim(doc, "0123456789") == "":
			p, err = c.DNI(ctx, doc)
		default:
			return "", "", errors.New("documento inválido")
		}
		return p.Nombre, p.Direccion, err
	})
}

var meses = []string{"Apertura", "Enero", "Febrero", "Marzo", "Abril", "Mayo", "Junio", "Julio", "Agosto", "Septiembre",
	"Octubre", "Noviembre", "Diciembre"}

var funcs = template.FuncMap{
	"amt": func(a money.Amount) string {
		if a == 0 {
			return ""
		}
		return a.Display()
	},
	"amt0": func(a money.Amount) string { return a.Display() },
	// prec shows a four-decimal amount rounded to cents, blank when zero
	"prec": func(p money.Precise) string {
		if p == 0 {
			return ""
		}
		return p.Display()
	},
	"prec0": func(p money.Precise) string { return p.Display() },
	"rate":  func(r money.Rate) string { return r.Display() },
	// tasa shows a rate or a legal value without trailing zeros (5500, 1.37)
	"tasa": func(r money.Rate) string { return strings.TrimSuffix(strings.TrimRight(r.String(), "0"), ".") },
	// opcion names a code of a payroll table
	"opcion": func(list []planilla.Opcion, clave string) string {
		for _, o := range list {
			if o.Clave == clave {
				return o.Descripcion
			}
		}
		return clave
	},
	"periodo": planilla.NombrePeriodo,
	"objeto":  planilla.NombreObjeto,
	"fechahora": func(t time.Time) string {
		return t.In(time.FixedZone("PET", -5*3600)).Format("02/01/2006 15:04")
	},
	"hora": func(t time.Time) string {
		return t.In(time.FixedZone("PET", -5*3600)).Format("15:04")
	},
	"deref": func(s *string) string { return *s },
	"sumar": func(a ...money.Amount) money.Amount {
		var t money.Amount
		for _, x := range a {
			t += x
		}
		return t
	},
	"fecha": func(t time.Time) string { return fmtDate(t) },
	// fechap and isop take an optional date
	"fechap": func(t *time.Time) string {
		if t == nil {
			return ""
		}
		return fmtDate(*t)
	},
	"isop": func(t *time.Time) string {
		if t == nil {
			return ""
		}
		return t.Format("2006-01-02")
	},
	"iso": func(t time.Time) string {
		if t.IsZero() {
			return ""
		}
		return t.Format("2006-01-02")
	},
	"mes": func(m int) string {
		if m >= 0 && m < len(meses) {
			return meses[m]
		}
		return strconv.Itoa(m)
	},
	"meses": func() []string { return meses },
	"list":  func(v ...string) []string { return v },
	// decimas shows tenths as a decimal: 1234 is 123.4
	"decimas": func(n int) string {
		signo := ""
		if n < 0 {
			signo, n = "-", -n
		}
		return fmt.Sprintf("%s%d.%d", signo, n/10, n%10)
	},
	"unir": func(v []string) string { return strings.Join(v, ", ") },
	// split separates "code:label" option pairs
	"split": func(s string) []string { k, v, _ := strings.Cut(s, ":"); return []string{k, v} },
	// catalogo names a code of a SUNAT catalogue
	"catalogo": func(cat []gre.Opcion, codigo string) string { return gre.Nombre(cat, codigo) },
	"add":      func(a, b int) int { return a + b },
	// cant shows a quantity with up to four decimals, cu a unit cost with two to four
	"cant": func(f float64) string {
		return strings.TrimSuffix(strings.TrimRight(strconv.FormatFloat(f, 'f', 4, 64), "0"), ".")
	},
	"deref64":         func(f *float64) float64 { return *f },
	"nombreOperacion": inventario.NombreOperacion,
	"nombreEtapa":     crm.NombreEtapa,
	"cuEstado":        cumplimiento.NombreEstado,
	"cuTipo":          cumplimiento.NombreTipo,
	"cuFrecuencia":    cumplimiento.NombreFrecuencia,
	"cuModo":          cumplimiento.NombreModo,
	"cuEstadoH":       cumplimiento.NombreEstadoHallazgo,
	"asEstado":        asistencia.NombreEstadoDia,
	"asTipo":          asistencia.NombreTipoSolicitud,
	"asOrigen":        asistencia.NombreOrigen,
	"diaSemana":       func(t time.Time) string { return asistencia.DiasSemana[(int(t.Weekday())+6)%7] },
	"minHoras": func(m int) string {
		if m == 0 {
			return ""
		}
		return fmt.Sprintf("%d:%02d", m/60, m%60)
	},
	"cuOrigen":        cumplimiento.NombreOrigen,
	"cuTipoH":         cumplimiento.NombreTipoHallazgo,
	"cuTipoAccion":    cumplimiento.NombreTipoAccion,
	"nombreActividad": crm.NombreActividad,
	"cu": func(f float64) string {
		s := strings.TrimRight(strconv.FormatFloat(f, 'f', 4, 64), "0")
		if i := strings.IndexByte(s, '.'); i >= 0 && len(s)-i < 3 {
			s += strings.Repeat("0", 3-(len(s)-i))
		}
		return s
	},
	// dict builds the data of a sub-template from key, value pairs
	"dict": func(kv ...any) map[string]any {
		m := map[string]any{}
		for i := 0; i+1 < len(kv); i += 2 {
			if k, ok := kv[i].(string); ok {
				m[k] = kv[i+1]
			}
		}
		return m
	},
	// limiteEnvio is the last day to send a voucher issued on a YYYY-MM-DD date
	"limiteEnvio": func(fecha string) time.Time {
		t, _ := time.Parse("2006-01-02", fecha)
		return facturacion.LimiteEnvio(t)
	},
	// texto renders the model's light Markdown (bold, bullets, paragraphs)
	// after escaping every HTML character it may contain.
	"texto": func(s string) template.HTML {
		var out strings.Builder
		for _, linea := range strings.Split(strings.TrimSpace(s), "\n") {
			l := html.EscapeString(strings.TrimSpace(linea))
			if strings.HasPrefix(l, "* ") || strings.HasPrefix(l, "- ") {
				l = "• " + l[2:]
			}
			for strings.Count(l, "**") >= 2 {
				l = strings.Replace(strings.Replace(l, "**", "<strong>", 1), "**", "</strong>", 1)
			}
			if l == "" {
				out.WriteString("<br>")
				continue
			}
			out.WriteString(l + "<br>")
		}
		return template.HTML(out.String())
	},
	"neg": func(a money.Amount) bool { return a < 0 },
	// usdMedio tells whether a means of payment of the till is in dollars
	"usdMedio": func(medio string) bool { return pos.MonedaMedio[medio] == "USD" },
	"abs": func(a money.Amount) money.Amount {
		if a < 0 {
			return -a
		}
		return a
	},
	"estadoAlq": alquileres.NombreEstado,
	"seq": func(n int) []int {
		s := make([]int, n)
		for i := range s {
			s[i] = i
		}
		return s
	},
}

func fmtDate(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format("02/01/2006")
}

func New(pool *pgxpool.Pool) (*Server, error) {
	s := &Server{pool: pool, svc: contab.New(pool), pages: map[string]*template.Template{}, mux: http.NewServeMux()}
	s.fac = facturacion.New(pool, s.svc, nil)
	s.act = activos.New(pool, s.svc)
	s.let = letras.New(pool, s.svc)
	s.etq = etiquetas.New(pool)
	s.alq = alquileres.New(pool, s.svc)
	s.pln = planilla.New(pool, s.svc, nil)
	s.cmp = compras.New(pool, s.svc)
	s.inv = inventario.New(pool, s.svc)
	s.crm = crm.New(pool, s.svc, s.fac)
	s.cu = cumplimiento.New(pool, s.svc, s.fac, s.cmp)
	s.cron = cumplimiento.NuevoCronograma(pool)
	s.asi = asistencia.New(pool, s.pln)
	s.tes = tesoreria.New(pool, s.svc, s.cmp, s.crm)
	s.pre = presupuesto.New(pool)
	s.pos = pos.New(pool, s.svc, s.fac, s.crm, s.inv)
	s.prod = produccion.New(pool, s.inv)
	s.hot = hotel.New(pool, s.fac, s.pos)
	s.pos.UsarHabitaciones(s.hot)
	// the server installs the owner's connection with UsarPlataforma
	s.pla = plataforma.New(pool, nil)
	s.leg = planilla.New(pool, nil, nil)
	s.prepararFacturacion()
	var err error
	if s.ayuda, err = ayuda.Cargar(); err != nil {
		return nil, fmt.Errorf("manuales: %w", err)
	}
	names, err := fs.Glob(templateFS, "templates/*.html")
	if err != nil {
		return nil, err
	}
	for _, n := range names {
		base := strings.TrimPrefix(n, "templates/")
		if base == "layout.html" || strings.HasPrefix(base, "_") {
			continue
		}
		// templates/_*.html hold pieces shared by several pages
		t, err := template.New("layout.html").Funcs(funcs).ParseFS(templateFS, "templates/layout.html", "templates/_*.html", n)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", base, err)
		}
		s.pages[strings.TrimSuffix(base, ".html")] = t
	}
	s.routes()
	return s, nil
}

func (s *Server) routes() {
	static, _ := fs.Sub(staticFS, "static")
	s.mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(static)))
	s.mux.HandleFunc("GET /login", s.loginForm)
	s.mux.HandleFunc("POST /login", s.login)
	s.mux.HandleFunc("POST /contacto", s.contacto)
	s.rutasPlataforma()
	s.rutasPortal()

	s.handle("POST /logout", s.logout, accesoLibre)
	// the root is the public site for visitors on the main domain, the
	// login on a licence's subdomain and the dashboard once signed in
	panel := s.autenticado(s.inicio, accesoLibre)
	s.mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		if _, err := s.loadSession(r); err == nil {
			panel(w, r)
			return
		}
		if _, _, ok := s.licenciaDeHost(r); ok {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		s.sitio(w, r)
	})
	s.handle("POST /contexto", s.cambiarContexto, accesoLibre)

	s.handle("GET /cuentas", s.cuentas, accesoLibre)
	s.handle("GET /cuentas/nueva", s.cuentaForm, "plan")
	s.handle("GET /cuentas/{codigo}", s.cuentaForm, "plan")
	s.handle("POST /cuentas", s.cuentaGuardar, "plan")
	s.handle("GET /cuentas/exportar", s.planExportar, accesoLibre)
	s.handle("POST /cuentas/importar", s.planImportar, "plan")

	s.handle("GET /anexos", s.anexos, accesoLibre)
	s.handle("GET /anexos/nuevo", s.anexoForm, "anexos")
	s.handle("GET /anexos/{tipo}/{codigo}", s.anexoForm, "anexos")
	s.handle("POST /anexos", s.anexoGuardar, "anexos")

	s.handle("GET /tablas", s.tablas, accesoLibre)
	s.handle("GET /centros-costo", s.centrosCosto, accesoLibre)
	s.handle("GET /etiquetas", s.etiquetasPagina, accesoLibre)
	s.handle("POST /etiquetas", s.etiquetaGuardar, "plan")
	s.handle("POST /etiquetas/asignar", s.etiquetasAsignar, accesoLibre)
	s.handle("POST /centros-costo", s.centroGuardar, "plan")
	s.handle("POST /tablas", s.tablaGuardar, "plan")
	s.handle("GET /tipos-cambio", s.tiposCambio, accesoLibre)
	s.handle("POST /tipos-cambio", s.tipoCambioGuardar, "tipo_cambio")
	s.handle("POST /tipos-cambio/sunat", s.tipoCambioSunat, "tipo_cambio")
	s.handle("GET /periodos", s.periodos, accesoLibre)
	s.handle("POST /periodos", s.periodoCambiar, "periodos")

	s.handle("GET /comprobantes", s.comprobantes, accesoLibre)
	s.handle("GET /comprobantes/nuevo", s.comprobanteForm, "comprobantes")
	s.handle("GET /comprobantes/{id}", s.comprobanteVer, accesoLibre)
	s.handle("GET /comprobantes/{id}/editar", s.comprobanteForm, "comprobantes")
	s.handle("POST /comprobantes", s.comprobanteGuardar, "comprobantes")
	s.handle("POST /comprobantes/{id}/anular", s.comprobanteAnular, "anular")

	s.handle("GET /reportes/diario", s.reporteDiario, accesoLibre)
	s.handle("GET /reportes/mayor", s.reporteMayor, accesoLibre)
	s.handle("GET /reportes/balance", s.reporteBalance, accesoLibre)

	s.handle("GET /registros/{libro}", s.registros, accesoLibre)
	s.handle("GET /registros/{libro}/ple", s.registrosPLE, accesoLibre)
	s.handle("GET /registros/{libro}/csv", s.registrosCSV, accesoLibre)
	s.handle("GET /registros/{libro}/sire", s.registrosSIRE, accesoLibre)
	s.handle("POST /registros/{libro}/sire", s.registrosSIRE, accesoLibre)
	s.handle("POST /registros/{libro}/validar", s.registrosValidar, "documentos")
	s.handle("GET /documentos/{id}", s.registroForm, "documentos")
	s.handle("POST /documentos/{id}", s.registroGuardar, "documentos")
	s.handle("GET /empresa", s.empresaForm, "empresa")
	s.handle("POST /empresa", s.empresaGuardar, "empresa")

	s.handle("GET /api/cuentas", s.apiCuentas, accesoLibre)
	s.handle("GET /api/anexos", s.apiAnexos, accesoLibre)
	s.handle("POST /api/anexos", s.apiAnexoCrear, "anexos")
	s.handle("GET /personas", s.personas, accesoLibre)
	s.handle("GET /personas/{id}", s.persona, accesoLibre)
	s.handle("POST /personas/{id}", s.personaGuardar, "anexos")
	s.handle("GET /api/ubigeos", s.apiUbigeos, accesoLibre)
	s.handle("GET /api/tipo-cambio", s.apiTipoCambio, accesoLibre)
	s.handle("GET /api/documento", s.apiDocumento, accesoLibre)

	s.handle("GET /facturacion/config", s.facturacionConfig, "facturacion")
	s.handle("POST /facturacion/config", s.facturacionConfigGuardar, "facturacion")
	s.handle("POST /facturacion/series", s.facturacionSerie, "facturacion")
	s.handle("POST /facturacion/tasas", s.facturacionTasa, "facturacion")
	s.handle("POST /facturacion/tasas/{id}/eliminar", s.facturacionTasaEliminar, "facturacion")
	s.handle("GET /facturacion/tasas/recalcular", s.facturacionRecalcular, "facturacion")
	s.handle("POST /facturacion/tasas/recalcular", s.facturacionRecalcular, "facturacion")
	s.handle("GET /productos", s.productos, accesoLibre)
	s.handle("GET /productos/nuevo", s.productoForm, "facturacion")
	s.handle("GET /productos/csv", s.productosCSV, accesoLibre)
	s.handle("GET /productos/plantilla", s.productosPlantilla, accesoLibre)
	s.handle("GET /productos/importar", s.productosImportarForm, "facturacion")
	s.handle("POST /productos/importar", s.productosImportar, "facturacion")
	s.handle("GET /productos/categorias", s.categoriasProducto, accesoLibre)
	s.handle("POST /productos/categorias", s.categoriaProductoGuardar, "facturacion")
	s.handle("POST /productos/categorias/{codigo}/eliminar", s.categoriaProductoEliminar, "facturacion")
	s.handle("GET /productos/listas", s.listasPrecios, accesoLibre)
	s.handle("POST /productos/listas", s.listaPreciosGuardar, "facturacion")
	s.handle("GET /productos/listas/{codigo}", s.listaPrecios, accesoLibre)
	s.handle("POST /productos/listas/{codigo}", s.listaPreciosValores, "facturacion")
	s.handle("POST /productos/listas/{codigo}/eliminar", s.listaPreciosEliminar, "facturacion")
	s.handle("GET /productos/{codigo}", s.productoForm, "facturacion")
	s.handle("POST /productos", s.productoGuardar, "facturacion")
	s.handle("GET /api/productos", s.apiProductos, accesoLibre)

	// órdenes de compra
	s.handle("GET /compras/ordenes", s.comprasOrdenes, accesoLibre)
	s.handle("GET /compras/ordenes/nueva", s.compraForm, "compras")
	s.handle("GET /compras/ordenes/{id}", s.compraVer, accesoLibre)
	s.handle("GET /compras/ordenes/{id}/editar", s.compraForm, "compras")
	s.handle("GET /compras/ordenes/{id}/impresion", s.compraImpresion, accesoLibre)
	s.handle("POST /compras/ordenes", s.compraGuardar, "compras")
	s.handle("POST /compras/ordenes/{id}/anular", s.compraAnular, "compras")
	s.handle("POST /compras/ordenes/{id}/registrar", s.compraRegistrar, "compras")
	s.handle("POST /compras/ordenes/{id}/correo", s.compraCorreo, "compras")
	s.handle("POST /compras/ordenes/{id}/aprobar", s.compraAprobar, "compras_aprobar")
	s.handle("POST /compras/ordenes/{id}/recibir", s.compraRecibir, "compras")
	s.handle("POST /compras/ordenes/{id}/recepciones/{rec}/anular", s.recepcionAnular, "compras")
	s.handle("GET /compras/requerimientos", s.requerimientos, accesoLibre)
	s.handle("GET /compras/requerimientos/nuevo", s.requerimientoForm, "requerimientos")
	s.handle("GET /compras/requerimientos/{id}", s.requerimientoVer, accesoLibre)
	s.handle("GET /compras/requerimientos/{id}/editar", s.requerimientoForm, "requerimientos")
	s.handle("POST /compras/requerimientos", s.requerimientoGuardar, "requerimientos")
	s.handle("POST /compras/requerimientos/{id}/revisar", s.requerimientoRevisar, "compras_aprobar")
	s.handle("POST /compras/requerimientos/{id}/anular", s.requerimientoAnular, "requerimientos")
	s.handle("GET /compras/requerimientos/{id}/cotizacion", s.cotizacionForm, "compras")
	s.handle("GET /compras/cotizaciones/{cot}/editar", s.cotizacionForm, "compras")
	s.handle("POST /compras/cotizaciones", s.cotizacionGuardar, "compras")
	s.handle("POST /compras/cotizaciones/{cot}/eliminar", s.cotizacionEliminar, "compras")
	s.handle("POST /compras/cotizaciones/{cot}/orden", s.cotizacionOrden, "compras")
	s.handle("GET /compras/por-pagar", s.porPagar, accesoLibre)
	s.handle("GET /compras/pagos", s.pagos, accesoLibre)
	s.handle("GET /compras/pagos/nueva", s.pagoForm, "compras")
	s.handle("POST /compras/pagos", s.pagoGuardar, "compras")
	s.handle("GET /compras/pagos/{id}", s.pagoVer, accesoLibre)
	s.handle("POST /compras/pagos/{id}/aprobar", s.pagoAprobar, "compras_aprobar")
	s.handle("POST /compras/pagos/{id}/pagar", s.pagoPagar, "compras")
	s.handle("POST /compras/pagos/{id}/anular", s.pagoAnular, "compras")
	s.handle("POST /compras/pagos/{id}/retenciones", s.pagoRetenciones, "compras")
	s.handle("POST /compras/pagos/{id}/detracciones", s.pagoDetracciones, "compras")
	s.handle("GET /retenciones", s.retencionesLista, accesoLibre)
	s.handle("GET /retenciones/{id}", s.retencionVer, accesoLibre)
	s.handle("GET /retenciones/{id}/archivo/{cual}", s.retencionArchivo, accesoLibre)
	s.handle("POST /retenciones/{id}/{accion}", s.retencionAccion, "compras")
	s.handle("GET /compras/proveedores", s.proveedores, accesoLibre)
	s.handle("GET /compras/proveedores/{doc}", s.proveedorVer, accesoLibre)
	s.handle("POST /compras/proveedores/{doc}/evaluar", s.proveedorEvaluar, "compras")
	s.handle("POST /compras/proveedores/{doc}/cuentas", s.proveedorCuenta, "compras")
	s.handle("POST /compras/proveedores/{doc}/cuentas/{id}/eliminar", s.proveedorCuentaEliminar, "compras")
	s.handle("POST /compras/evaluaciones/{id}/eliminar", s.evaluacionEliminar, "compras")
	s.handle("GET /inventario", s.inventarioStock, accesoLibre)
	s.handle("GET /inventario/kardex", s.inventarioKardex, accesoLibre)
	s.handle("GET /inventario/series", s.inventarioSeries, accesoLibre)
	s.handle("GET /inventario/ple/{libro}", s.inventarioPLE, accesoLibre)
	s.handle("GET /inventario/movimientos", s.inventarioMovimientos, accesoLibre)
	s.handle("GET /inventario/movimientos/nuevo", s.inventarioMovimientoForm, "inventario")
	s.handle("GET /inventario/movimientos/{id}", s.inventarioMovimientoVer, accesoLibre)
	s.handle("POST /inventario/movimientos", s.inventarioMovimientoGuardar, "inventario")
	s.handle("POST /inventario/movimientos/{id}/anular", s.inventarioMovimientoAnular, "inventario")
	s.handle("GET /inventario/tomas", s.inventarioTomas, accesoLibre)
	s.handle("POST /inventario/tomas", s.inventarioTomaNueva, "inventario")
	s.handle("GET /inventario/tomas/{id}", s.inventarioToma, accesoLibre)
	s.handle("POST /inventario/tomas/{id}/conteo", s.inventarioTomaConteo, "inventario")
	s.handle("POST /inventario/tomas/{id}/anular", s.inventarioTomaAnular, "inventario")
	s.handle("GET /inventario/costeo", s.inventarioCosteo, accesoLibre)
	s.handle("POST /inventario/costeo", s.inventarioContabilizar, "inventario")
	s.handle("GET /inventario/almacenes", s.inventarioAlmacenes, accesoLibre)
	s.handle("POST /inventario/almacenes", s.inventarioAlmacenGuardar, "inventario")
	s.handle("GET /inventario/config", s.inventarioConfig, accesoLibre)
	s.handle("POST /inventario/config", s.inventarioConfigGuardar, "inventario")
	s.handle("GET /crm/prospectos", s.crmProspectos, accesoLibre)
	s.handle("GET /crm/prospectos/nuevo", s.crmProspecto, "crm")
	s.handle("GET /crm/prospectos/{id}", s.crmProspecto, accesoLibre)
	s.handle("POST /crm/prospectos", s.crmProspectoGuardar, "crm")
	s.handle("POST /crm/prospectos/{id}/convertir", s.crmProspectoConvertir, "crm")
	s.handle("GET /crm/oportunidades", s.crmOportunidades, accesoLibre)
	s.handle("GET /crm/oportunidades/nueva", s.crmOportunidad, "crm")
	s.handle("GET /crm/oportunidades/{id}", s.crmOportunidad, accesoLibre)
	s.handle("POST /crm/oportunidades", s.crmOportunidadGuardar, "crm")
	s.handle("POST /crm/oportunidades/{id}/etapa", s.crmOportunidadEtapa, "crm")
	s.handle("GET /crm/actividades", s.crmActividades, accesoLibre)
	s.handle("POST /crm/actividades", s.crmActividadGuardar, "crm")
	s.handle("POST /crm/actividades/{id}/hecha", s.crmActividadHecha, "crm")
	s.handle("POST /crm/actividades/{id}/eliminar", s.crmActividadEliminar, "crm")
	s.handle("GET /crm/cotizaciones", s.crmCotizaciones, accesoLibre)
	s.handle("GET /crm/cotizaciones/nueva", s.crmCotizacionForm, "crm")
	s.handle("GET /crm/cotizaciones/{id}", s.crmCotizacion, accesoLibre)
	s.handle("GET /crm/cotizaciones/{id}/editar", s.crmCotizacionForm, "crm")
	s.handle("GET /crm/cotizaciones/{id}/impresion", s.crmCotizacionImpresion, accesoLibre)
	s.handle("POST /crm/cotizaciones", s.crmCotizacionGuardar, "crm")
	s.handle("POST /crm/cotizaciones/{id}/responder", s.crmCotizacionResponder, "crm")
	s.handle("POST /crm/cotizaciones/{id}/anular", s.crmCotizacionAnular, "crm")
	s.handle("POST /crm/cotizaciones/{id}/orden", s.crmCotizacionOrden, "facturar")
	s.handle("GET /crm/por-cobrar", s.crmPorCobrar, accesoLibre)
	s.handle("GET /crm/clientes/{doc}", s.crmCliente, accesoLibre)
	s.handle("POST /crm/gestiones", s.crmGestionGuardar, "cobranza")
	s.handle("GET /crm/cobranzas", s.crmCobranzas, accesoLibre)
	s.handle("GET /crm/cobranzas/nueva", s.crmCobranzaForm, "cobranza")
	s.handle("POST /crm/cobranzas", s.crmCobranzaGuardar, "cobranza")
	s.handle("GET /crm/cobranzas/{id}", s.crmCobranzaVer, accesoLibre)
	s.handle("GET /crm/comisiones", s.crmComisiones, "ventas_config")
	s.handle("GET /crm/vendedores", s.crmVendedores, "ventas_config")
	s.handle("POST /crm/vendedores", s.crmVendedorGuardar, "ventas_config")
	s.handle("GET /crm/clientes", s.crmClientes, accesoLibre)
	s.handle("POST /crm/clientes", s.crmClienteGuardar, "ventas_config")
	s.handle("GET /crm/config", s.crmConfig, accesoLibre)
	s.handle("POST /crm/config", s.crmConfigGuardar, "ventas_config")
	s.handle("GET /compras/config", s.comprasConfig, accesoLibre)
	s.handle("POST /compras/config", s.comprasConfigGuardar, "compras")
	s.handle("POST /compras/config/cuentas", s.comprasCuenta, "compras")
	s.handle("POST /compras/config/cuentas/eliminar", s.comprasCuentaEliminar, "compras")
	s.handle("GET /cpe", s.cpeLista, accesoLibre)
	s.handle("GET /cpe/nuevo", s.cpeForm, "facturar")
	s.handle("GET /ayuda", s.ayudaIndice, accesoLibre)
	s.handle("POST /ayuda", s.ayudaIndice, accesoLibre)
	s.handle("GET /ayuda/{manual}", s.ayudaManual, accesoLibre)
	s.handle("GET /ordenes", s.ordenesLista, accesoLibre)
	s.handle("GET /ordenes/nueva", s.ordenForm, "facturar")
	s.handle("GET /ordenes/{id}", s.ordenVer, accesoLibre)
	s.handle("GET /ordenes/{id}/editar", s.ordenForm, "facturar")
	s.handle("GET /ordenes/{id}/impresion", s.ordenImpresion, accesoLibre)
	s.handle("POST /ordenes", s.ordenGuardar, "facturar")
	s.handle("POST /ordenes/canjear", s.ordenesCanjear, "facturar")
	s.handle("POST /ordenes/{id}/anular", s.ordenAnular, "facturar")
	s.handle("POST /ordenes/{id}/facturar", s.ordenFacturarParcial, "facturar")
	s.handle("POST /ordenes/{id}/accion/{accion}", s.ordenAccion, "facturar")
	s.handle("GET /ordenes/{id}/pagos/{pago}", s.ordenPagoArchivo, accesoLibre)
	s.handle("POST /ordenes/{id}/pagos/{pago}", s.ordenPagoRevisar, "facturar")
	// the customer's link to an order: no session, the token is the key
	s.mux.HandleFunc("GET /p/ov/{lic}/{token}", s.ordenPublica)
	s.mux.HandleFunc("POST /p/ov/{lic}/{token}", s.ordenPublica)
	s.handle("GET /plantillas", s.plantillasLista, accesoLibre)
	s.handle("GET /plantillas/nueva", s.plantillaForm, "facturar")
	s.handle("GET /plantillas/{id}", s.plantillaForm, "facturar")
	s.handle("POST /plantillas", s.plantillaGuardar, "facturar")
	s.handle("POST /plantillas/{id}/eliminar", s.plantillaEliminar, "facturar")
	s.handle("GET /api/plantillas/{id}", s.apiPlantilla, "facturar")
	s.handle("GET /cpe/por-enviar", s.cpePorEnviar, accesoLibre)
	s.handle("POST /cpe/por-enviar", s.cpeEnviarLote, "facturar")
	s.handle("GET /cpe/{id}", s.cpeVer, accesoLibre)
	s.handle("GET /cpe/{id}/editar", s.cpeForm, "facturar")
	s.handle("POST /cpe", s.cpeGuardar, "facturar")
	s.handle("GET /cpe/{id}/impresion", s.cpeImpresion, accesoLibre)
	s.handle("GET /cpe/{id}/archivo/{cual}", s.cpeArchivo, accesoLibre)
	s.handle("POST /cpe/{id}/{accion}", s.cpeOperacion, "facturar")
	s.handle("POST /api/cpe/calcular", s.apiCPECalcular, accesoLibre)
	s.handle("GET /guias", s.guiasLista, accesoLibre)
	s.handle("GET /guias/nuevo", s.guiaForm, "facturar")
	s.handle("GET /guias/{id}", s.guiaVer, accesoLibre)
	s.handle("GET /guias/{id}/editar", s.guiaForm, "facturar")
	s.handle("POST /guias", s.guiaGuardar, "facturar")
	s.handle("GET /guias/{id}/impresion", s.guiaImpresion, accesoLibre)
	s.handle("GET /guias/{id}/archivo/{cual}", s.guiaArchivo, accesoLibre)
	s.handle("POST /guias/{id}/{accion}", s.guiaOperacion, "facturar")

	s.handle("GET /activos", s.activosLista, accesoLibre)
	s.handle("GET /activos/nuevo", s.activoForm, "activos")
	s.handle("GET /activos/{id}", s.activoForm, accesoLibre)
	s.handle("POST /activos", s.activoGuardar, "activos")
	s.handle("POST /activos/{id}/{accion}", s.activoOperacion, "activos")
	s.handle("GET /activos/categorias", s.activosCategorias, accesoLibre)
	s.handle("POST /activos/categorias", s.activosCategoriaGuardar, "activos")
	s.handle("POST /activos/config", s.activosConfigGuardar, "activos")
	s.handle("GET /activos/depreciacion", s.activosDepreciacion, accesoLibre)
	s.handle("POST /activos/depreciacion", s.activosCalcular, "activos")
	s.handle("GET /activos/reportes/{cual}", s.activosReporte, accesoLibre)
	s.handle("GET /activos/ple", s.activosPLE, accesoLibre)
	s.handle("GET /activos/inmuebles", s.inmueblesLista, accesoLibre)
	s.handle("POST /activos/inmuebles", s.inmuebleGuardar, "activos")
	s.handle("GET /activos/inmuebles/{id}", s.inmuebleVer, accesoLibre)
	s.handle("GET /activos/inmuebles/{id}/matriz", s.inmuebleMatriz, accesoLibre)
	s.handle("POST /activos/inmuebles/{id}/niveles", s.nivelGuardar, "activos")
	s.handle("POST /activos/inmuebles/{id}/cuotas", s.inmuebleCuotas, "activos")
	s.handle("POST /activos/inmuebles/{id}/niveles/{nivel}/{accion}", s.nivelGuardar, "activos")
	s.handle("GET /activos/unidades/nueva", s.unidadForm, "activos")
	s.handle("GET /activos/unidades/{id}", s.unidadForm, accesoLibre)
	s.handle("POST /activos/unidades", s.unidadGuardar, "activos")
	s.handle("POST /activos/unidades/{id}/{accion}", s.unidadOperacion, "activos")
	s.handle("GET /letras", s.letrasLista, accesoLibre)
	s.handle("GET /letras/canje", s.letraCanjeForm, "letras")
	s.handle("POST /letras/canje", s.letraCanjeGuardar, "letras")
	s.handle("GET /letras/canjes/{id}", s.letraCanjeVer, accesoLibre)
	s.handle("POST /letras/canjes/{id}/anular", s.letraCanjeAnular, "letras")
	s.handle("GET /letras/devengo", s.letrasDevengo, accesoLibre)
	s.handle("POST /letras/devengo", s.letrasDevengar, "letras")
	s.handle("GET /letras/reportes/{cual}", s.letrasReporte, accesoLibre)
	s.handle("GET /letras/config", s.letrasConfig, accesoLibre)
	s.handle("POST /letras/config", s.letrasConfigGuardar, "letras")
	s.handle("GET /letras/{id}", s.letraVer, accesoLibre)
	s.handle("POST /letras/{id}/{accion}", s.letraOperacion, "letras")
	s.handle("GET /alquileres", s.contratosLista, accesoLibre)
	s.handle("GET /alquileres/nuevo", s.contratoForm, "alquileres")
	s.handle("GET /alquileres/config", s.alquileresConfig, accesoLibre)
	s.handle("GET /alquileres/facturar", s.alquileresFacturar, accesoLibre)
	s.handle("POST /alquileres/facturar", s.alquileresFacturarGuardar, "alquileres")
	s.handle("POST /alquileres/config", s.alquileresConfigGuardar, "alquileres")
	s.handle("POST /alquileres", s.contratoGuardar, "alquileres")
	s.handle("GET /alquileres/{id}", s.contratoForm, accesoLibre)
	s.handle("POST /alquileres/{id}/{accion}", s.contratoOperacion, "alquileres")

	s.handle("GET /trabajadores", s.trabajadoresLista, permPlanillaVer)
	s.handle("GET /trabajadores/nuevo", s.trabajadorForm, permPlanilla)
	s.handle("GET /trabajadores/importar", s.trabajadoresImportarForm, permPlanilla)
	s.handle("POST /trabajadores/importar", s.trabajadoresImportar, permPlanilla)
	s.handle("GET /trabajadores/importar/plantilla", s.trabajadoresPlantilla, permPlanillaVer)
	s.handle("GET /planilla/tareo/csv", s.tareoCSV, permPlanillaVer)
	s.handle("POST /planilla/tareo/importar", s.tareoImportar, permPlanilla)
	s.handle("POST /trabajadores", s.trabajadorGuardar, permPlanilla)
	s.handle("GET /trabajadores/{id}", s.trabajadorForm, permPlanillaVer)
	s.handle("POST /trabajadores/{id}/cese", s.trabajadorCese, permPlanilla)
	s.handle("POST /trabajadores/{id}/cese/anular", s.trabajadorCeseAnular, permPlanilla)
	s.handle("POST /trabajadores/{id}/derechohabientes", s.derechohabienteAgregar, permPlanilla)
	s.handle("POST /trabajadores/{id}/derechohabientes/{dh}/baja", s.derechohabienteBaja, permPlanilla)
	s.handle("GET /planilla/config", s.planillaConfig, permPlanillaVer)
	s.handle("POST /planilla/config", s.planillaConfigGuardar, permPlanilla)
	s.handle("GET /planilla/legislacion", s.planillaLegislacion, accesoLibre)
	s.handle("GET /planilla/t-registro", s.tregistro, permPlanillaVer)
	s.handle("GET /planilla/t-registro/archivo", s.tregistroArchivo, permPlanilla)
	s.handle("POST /planilla/t-registro/informado", s.tregistroInformado, permPlanilla)
	s.handle("GET /api/ocupaciones", s.apiOcupaciones, accesoLibre)
	s.handle("POST /trabajadores/{id}/liquidacion", s.liquidacionCalcular, permPlanilla)
	s.handle("GET /trabajadores/{id}/certificado/{cual}", s.certificado, permPlanillaVer)
	s.handle("GET /planilla/tareo", s.tareo, permPlanillaVer)
	s.handle("POST /planilla/tareo", s.tareoGuardar, permPlanilla)
	s.handle("GET /planilla/procesos", s.procesos, permPlanillaVer)
	s.handle("POST /planilla/procesos", s.procesoCalcular, permPlanilla)
	s.handle("GET /planilla/procesos/{id}", s.proceso, permPlanillaVer)
	s.handle("GET /planilla/procesos/{id}/boletas", s.boletasImpresion, permPlanillaVer)
	s.handle("GET /planilla/procesos/{id}/abono", s.procesoAbono, permPlanilla)
	s.handle("POST /planilla/procesos/{id}/{accion}", s.procesoAccion, permPlanilla)
	s.handle("GET /planilla/declaraciones", s.declaraciones, permPlanillaVer)
	s.handle("GET /planilla/declaraciones/{cual}", s.declaracionArchivo, permPlanilla)
	s.handle("GET /planilla/reportes/{cual}", s.planillaReportes, permPlanillaVer)

	s.handle("GET /cumplimiento", s.cuTablero, accesoLibre)
	s.handle("GET /cumplimiento/programacion", s.cuProgramacion, accesoLibre)
	s.handle("GET /cumplimiento/obligaciones", s.cuObligaciones, accesoLibre)
	s.handle("GET /cumplimiento/obligaciones/nueva", s.cuObligacion, "cumplimiento_config")
	s.handle("GET /cumplimiento/obligaciones/{id}", s.cuObligacion, accesoLibre)
	s.handle("POST /cumplimiento/obligaciones", s.cuObligacionGuardar, "cumplimiento_config")
	s.handle("POST /cumplimiento/obligaciones/{id}", s.cuObligacionGuardar, "cumplimiento_config")
	s.handle("POST /cumplimiento/obligaciones/{id}/documentos", s.cuDocumento, "cumplimiento_config")
	s.handle("POST /cumplimiento/obligaciones/{id}/documentos/{doc}/quitar", s.cuDocumento, "cumplimiento_config")
	s.handle("POST /cumplimiento/obligaciones/{id}/orden", s.cuNuevaOrden, "cumplimiento")
	s.handle("GET /cumplimiento/ordenes/{id}", s.cuOrden, accesoLibre)
	s.handle("POST /cumplimiento/ordenes/{id}/{grupo}/{accion}", s.cuOrdenAccionPermiso, accesoLibre)
	s.handle("GET /cumplimiento/archivos/{id}", s.cuArchivo, accesoLibre)
	s.handle("GET /cumplimiento/config", s.cuConfig, accesoLibre)
	s.handle("GET /cumplimiento/hallazgos", s.cuHallazgos, accesoLibre)
	s.handle("GET /cumplimiento/hallazgos/nuevo", s.cuHallazgoNuevo, "cumplimiento")
	s.handle("POST /cumplimiento/hallazgos", s.cuHallazgoCrear, "cumplimiento")
	s.handle("GET /cumplimiento/hallazgos/{id}", s.cuHallazgo, accesoLibre)
	s.handle("POST /cumplimiento/hallazgos/{id}/{accion}", s.cuHallazgoAccion, accesoLibre)
	s.handle("GET /cumplimiento/plantillas", s.cuPlantillas, accesoLibre)
	s.handle("POST /cumplimiento/plantillas", s.cuPlantillasImportar, "cumplimiento_config")
	s.handle("GET /cumplimiento/indicadores", s.cuIndicadores, accesoLibre)
	// the contractor's link to an order: no session, the token is the key
	s.mux.HandleFunc("GET /p/cu/{lic}/{token}", s.cuPublica)
	s.mux.HandleFunc("POST /p/cu/{lic}/{token}", s.cuPublica)
	s.mux.HandleFunc("GET /p/cu/{lic}/{token}/archivos/{id}", s.cuPublicaArchivo)
	s.handle("POST /cumplimiento/config", s.cuConfig, "cumplimiento_config")

	s.handle("GET /asistencia", s.asPanel, "asistencia")
	s.handle("GET /asistencia/trabajadores/{id}", s.asTrabajador, "asistencia")
	s.handle("POST /asistencia/trabajadores/{id}/{accion}", s.asTrabajadorAccion, "asistencia")
	s.handle("GET /asistencia/marcas/{id}/foto", s.asFoto, "asistencia")
	s.handle("GET /asistencia/horarios", s.asHorarios, "asistencia")
	s.handle("GET /asistencia/horarios/nuevo", s.asHorario, "asistencia")
	s.handle("GET /asistencia/horarios/{id}", s.asHorario, "asistencia")
	s.handle("POST /asistencia/horarios", s.asHorarioGuardar, "asistencia")
	s.handle("GET /asistencia/solicitudes", s.asSolicitudes, "asistencia")
	s.handle("POST /asistencia/solicitudes", s.asSolicitudCrear, "asistencia")
	s.handle("POST /asistencia/solicitudes/{id}/revisar", s.asSolicitudRevisar, "asistencia_aprobar")
	s.handle("GET /asistencia/solicitudes/{id}/archivo", s.asSolicitudArchivo, "asistencia")
	s.handle("GET /asistencia/extras", s.asExtras, "asistencia")
	s.handle("POST /asistencia/extras", s.asExtraAprobar, "asistencia_aprobar")
	s.handle("GET /asistencia/mes", s.asMes, "asistencia")
	s.handle("POST /asistencia/mes/planilla", s.asMesPlanilla, permPlanilla)
	s.handle("GET /asistencia/importar", s.asImportar, "asistencia")
	s.handle("POST /asistencia/importar", s.asImportar, "asistencia")
	s.handle("GET /asistencia/config", s.asConfig, "asistencia")
	s.handle("POST /asistencia/config", s.asConfig, "asistencia")
	s.handle("GET /asistencia/quiosco", s.asQuiosco, "asistencia_quiosco")
	s.handle("POST /asistencia/quiosco", s.asQuiosco, "asistencia_quiosco")

	s.handle("GET /tesoreria", s.teBancos, "tesoreria")
	s.handle("GET /tesoreria/extractos/nuevo", s.teImportar, "tesoreria")
	s.handle("POST /tesoreria/extractos", s.teImportar, "tesoreria")
	s.handle("GET /tesoreria/extractos/{id}", s.teExtracto, "tesoreria")
	s.handle("GET /tesoreria/extractos/{id}/conciliacion", s.teConciliacion, "tesoreria")
	s.handle("POST /tesoreria/extractos/{id}/{accion}", s.teExtractoAccion, "tesoreria")
	s.handle("GET /tesoreria/flujo", s.teFlujo, "tesoreria")
	s.handle("GET /tesoreria/partidas", s.tePartidas, "tesoreria")
	s.handle("POST /tesoreria/partidas", s.tePartidas, "tesoreria")
	s.handle("POST /tesoreria/partidas/{id}/eliminar", s.tePartidaEliminar, "tesoreria")
	s.handle("GET /tesoreria/config", s.teConfig, "tesoreria")
	s.handle("POST /tesoreria/config", s.teConfig, "tesoreria")

	s.handle("GET /presupuestos", s.prLista, "presupuestos")
	s.handle("POST /presupuestos", s.prCrear, "presupuestos")
	s.handle("GET /presupuestos/ejecucion", s.prEjecucion, "presupuestos")
	s.handle("GET /presupuestos/{id}", s.prVer, "presupuestos")
	s.handle("POST /presupuestos/{id}/{accion}", s.prAccion, "presupuestos")

	s.handle("GET /pos", s.poInicio, accesoLibre) // cashiers and waiters
	s.handle("POST /pos/cajas/{id}/abrir", s.poAbrir, "pos")
	s.handle("GET /pos/turnos", s.poTurnos, "pos")
	s.handle("GET /pos/turnos/{id}", s.poTurno, "pos")
	s.handle("GET /pos/turnos/{id}/vender", s.poVender, "pos")
	s.handle("POST /pos/turnos/{id}/vender", s.poVender, "pos")
	s.handle("POST /pos/turnos/{id}/{accion}", s.poTurnoAccion, "pos")
	s.handle("GET /pos/config", s.poConfig, "pos_config")
	s.handle("POST /pos/config", s.poConfig, "pos_config")
	s.handle("GET /pos/reportes/areas", s.poReporteAreas, "pos")
	s.handle("GET /pos/ventas/{id}/ticket", s.poTicket, "pos")
	s.handle("GET /api/pos/cliente", s.apiPosCliente, "pos")
	s.handle("GET /hotel", s.hotRecepcion, "hotel")
	s.handle("GET /hotel/recepcion", s.hotRecepcion, "hotel")
	s.handle("GET /hotel/checkin", s.hotCheckin, "hotel")
	s.handle("POST /hotel/checkin", s.hotCheckinGuardar, "hotel")
	s.handle("GET /hotel/estadias/{id}", s.hotEstadia, "hotel")
	s.handle("POST /hotel/estadias/{id}/{accion}", s.hotEstadiaAccion, "hotel")
	s.handle("GET /hotel/estadias/{id}/salida", s.hotSalida, "hotel")
	s.handle("POST /hotel/estadias/{id}/salida", s.hotSalidaGuardar, "hotel")
	s.handle("POST /hotel/dia", s.hotCerrarDia, "hotel")
	s.handle("GET /hotel/limpieza", s.hotLimpieza, "hotel_limpieza")
	s.handle("GET /hotel/reportes", s.hotReportes, "hotel_reportes")
	s.handle("POST /hotel/limpieza", s.hotLimpiezaGuardar, "hotel_limpieza")
	s.handle("GET /api/hotel/huesped", s.apiHotHuesped, "hotel")
	s.handle("GET /hotel/calendario", s.hotCalendario, "hotel")
	s.handle("GET /hotel/reservas", s.hotReservas, "hotel")
	s.handle("GET /hotel/reservas/nueva", s.hotReserva, "hotel")
	s.handle("GET /hotel/reservas/{id}", s.hotReserva, "hotel")
	s.handle("POST /hotel/reservas", s.hotReservaGuardar, "hotel")
	s.handle("POST /hotel/reservas/{id}/{accion}", s.hotReservaAccion, "hotel")
	s.handle("GET /hotel/reservas/{id}/constancias/{cid}", s.hotConstanciaArchivo, "hotel")
	s.handle("POST /hotel/reservas/{id}/constancias/{cid}", s.hotConstanciaRevisar, "hotel")
	// the public booking page and a booking's private page, without a session
	s.mux.HandleFunc("GET /p/hotel/{lic}/{codigo}", s.hotWeb)
	s.mux.HandleFunc("POST /p/hotel/{lic}/{codigo}", s.hotWeb)
	s.mux.HandleFunc("GET /p/ical/{lic}/{archivo}", s.hotICal)
	s.mux.HandleFunc("GET /p/hr/{lic}/{token}", s.hotWebReserva)
	s.mux.HandleFunc("POST /p/hr/{lic}/{token}", s.hotWebReserva)
	s.handle("GET /api/hotel/cotizar", s.apiHotCotizar, "hotel")
	s.handle("GET /api/hotel/cliente", s.apiHotCliente, "hotel")
	s.handle("GET /hotel/config", s.hotConfig, "hotel_config")
	s.handle("POST /hotel/config", s.hotConfig, "hotel_config")
	// the dining room: waiters (pos_pedidos) and cashiers; each handler checks
	s.handle("GET /pos/turnos/{id}/salon", s.poSalon, accesoLibre)
	s.handle("POST /pos/turnos/{id}/pedidos", s.poNuevoPedido, accesoLibre)
	s.handle("GET /pos/pedidos/{pid}", s.poPedido, accesoLibre)
	s.handle("POST /pos/pedidos/{pid}/{accion}", s.poPedidoAccion, accesoLibre)
	s.handle("GET /pos/pedidos/{pid}/precuenta", s.poPrecuenta, accesoLibre)
	s.handle("GET /pos/pedidos/{pid}/comandas", s.poComandas, accesoLibre)
	s.handle("GET /pos/cocina", s.poCocina, accesoLibre)
	s.handle("POST /pos/comandas/{cid}/lista", s.poCocina, accesoLibre)

	s.handle("GET /produccion", s.prodOrdenes, "produccion")
	s.handle("POST /produccion/ordenes", s.prodOrdenCrear, "produccion")
	s.handle("GET /produccion/ordenes/{id}", s.prodOrden, "produccion")
	s.handle("POST /produccion/ordenes/{id}/{accion}", s.prodOrdenAccion, "produccion")
	s.handle("GET /produccion/recetas", s.prodRecetas, "produccion")
	s.handle("GET /produccion/recetas/nueva", s.prodReceta, "produccion")
	s.handle("GET /produccion/recetas/{id}", s.prodReceta, "produccion")
	s.handle("POST /produccion/recetas", s.prodRecetaGuardar, "produccion")

	s.handle("GET /ia", s.iaForm, "ia")
	s.handle("POST /ia", s.iaPreguntar, "ia")

	s.handle("GET /usuarios", s.usuarios, accesoAdmin)
	s.handle("POST /usuarios", s.usuarioGuardar, accesoAdmin)
	s.handle("GET /empresas", s.empresasLista, accesoAdmin)
	s.handle("POST /empresas", s.empresaCrear, accesoAdmin)
}

func (s *Server) ListenAndServe(ctx context.Context, addr string) error {
	srv := &http.Server{
		Addr:              addr,
		Handler:           securityHeaders(s.mux),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go s.fac.Programador(ctx)   // scheduled sending of electronic vouchers
	go s.cu.Programador(ctx)    // compliance orders and notices
	go s.hot.Sincronizador(ctx) // the OTAs' iCal calendars
	go s.pla.Limpiador(ctx)     // the licences' scheduled clean-ups
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Shutdown(shutdown)
	}()
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func securityHeaders(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self'; script-src 'self'; img-src 'self' data:")
		h.ServeHTTP(w, r)
	})
}

type page struct {
	Title    string
	S        *session
	P        *plataforma.Sesion // signed in to the platform console
	Flash    string
	Errors   []string
	Data     any
	Active   string
	Empresas []empresaOpt
	Consulta bool // RUC/DNI lookup available
	IA       bool // natural-language questions available
}

type empresaOpt struct {
	ID             int
	Codigo, Nombre string
}

func (s *Server) render(w http.ResponseWriter, r *http.Request, name string, p page) {
	t, ok := s.pages[name]
	if !ok {
		http.Error(w, "plantilla no encontrada: "+name, http.StatusInternalServerError)
		return
	}
	p.Consulta = s.dec != nil && (p.S == nil || p.S.EsPeru()) // Decolecta covers SUNAT and RENIEC
	p.IA = s.ia != nil
	if p.S != nil {
		p.Empresas, _ = s.empresas(r.Context(), p.S)
	}
	if (p.S != nil || p.P != nil) && p.Flash == "" {
		p.Flash = popFlash(w, r)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if len(p.Errors) > 0 {
		w.WriteHeader(http.StatusUnprocessableEntity)
	}
	if err := t.Execute(w, p); err != nil {
		log.Printf("render %s: %v", name, err)
	}
}

// empresas lists the companies the signed-in user may open.
func (s *Server) empresas(ctx context.Context, se *session) ([]empresaOpt, error) {
	rows, err := s.pool.Query(ctx, `SELECT e.id, e.codigo, e.nombre FROM empresas e WHERE e.activo
		AND ($1 OR EXISTS (SELECT 1 FROM usuario_empresas ue WHERE ue.usuario_id = $2 AND ue.empresa_id = e.id))
		ORDER BY e.codigo`, se.EsAdmin, se.UsuarioID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []empresaOpt
	for rows.Next() {
		var e empresaOpt
		if err := rows.Scan(&e.ID, &e.Codigo, &e.Nombre); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *Server) serverError(w http.ResponseWriter, err error) {
	log.Printf("error: %v", err)
	http.Error(w, "Error interno. Revise el registro del servidor.", http.StatusInternalServerError)
}

// SecureCookies marks the cookies Secure; set it when the site is served
// over HTTPS (usually behind a reverse proxy).
var SecureCookies bool

// The flash message is base64 encoded because cookie values cannot carry
// accented characters.
func setFlash(w http.ResponseWriter, msg string) {
	http.SetCookie(w, &http.Cookie{Name: "flash", Value: base64.RawURLEncoding.EncodeToString([]byte(msg)), Path: "/",
		HttpOnly: true, Secure: SecureCookies, SameSite: http.SameSiteLaxMode})
}

func popFlash(w http.ResponseWriter, r *http.Request) string {
	c, err := r.Cookie("flash")
	if err != nil {
		return ""
	}
	http.SetCookie(w, &http.Cookie{Name: "flash", Path: "/", MaxAge: -1, Secure: SecureCookies})
	b, err := base64.RawURLEncoding.DecodeString(c.Value)
	if err != nil {
		return ""
	}
	return string(b)
}

func atoi(s string, def int) int {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil {
		return def
	}
	return n
}

func parseDate(s string) time.Time {
	s = strings.TrimSpace(s)
	for _, layout := range []string{"2006-01-02", "02/01/2006"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t
		}
	}
	return time.Time{}
}

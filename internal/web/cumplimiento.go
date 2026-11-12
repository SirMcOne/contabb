package web

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"contabb/internal/contab"
	"contabb/internal/cumplimiento"
	"contabb/internal/db"
)

// ---- cumplimientos ----

// cuDatos are the lists the compliance pages share.
func (s *Server) cuDatos(r *http.Request) map[string]any {
	se := sess(r)
	usuarios, _ := s.usuariosEmpresa(r)
	centros, _ := s.svc.CentrosCosto(r.Context(), se.EmpresaID)
	cfg, _ := s.cu.Config(r.Context(), se.EmpresaID)
	return map[string]any{"Usuarios": usuarios, "Areas": centros, "Cfg": cfg, "Hoy": time.Now().Format("2006-01-02")}
}

// cuColumna is a column of the board.
type cuColumna struct {
	Clave, Nombre string
	Ordenes       []cumplimiento.Orden
}

func (s *Server) cuTablero(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	q := r.URL.Query()
	f := cumplimiento.FiltroOrdenes{Area: q.Get("area"), Responsable: atoi(q.Get("responsable"), 0)}
	if q.Get("mias") == "1" {
		f.Responsable = se.UsuarioID
	}
	list, err := s.cu.Ordenes(r.Context(), se.EmpresaID, f)
	if err != nil {
		s.serverError(w, err)
		return
	}
	cols := []cuColumna{{Clave: cumplimiento.PorIniciar, Nombre: "Por iniciar"}, {Clave: cumplimiento.EnProceso, Nombre: "En proceso"},
		{Clave: cumplimiento.EnRevision, Nombre: "En revisión"}, {Clave: cumplimiento.Finalizada, Nombre: "Finalizadas (30 días)"}}
	vencidas := 0
	for _, o := range list {
		i := map[string]int{cumplimiento.PorIniciar: 0, cumplimiento.EnProceso: 1, cumplimiento.EnRevision: 2}[o.Estado]
		if !o.Abierta() {
			i = 3
		}
		cols[i].Ordenes = append(cols[i].Ordenes, o)
		if o.Vencida() {
			vencidas++
		}
	}
	d := s.cuDatos(r)
	d["Columnas"], d["F"], d["Mias"], d["Vencidas"] = cols, f, q.Get("mias") == "1", vencidas
	s.render(w, r, "cu_tablero", page{Title: "Cumplimientos", S: se, Active: "cu-tablero", Data: d})
}

// cuDia is a day of the calendar.
type cuDia struct {
	Fecha    time.Time
	EnMes    bool
	Ordenes  []cumplimiento.Orden
	Proximas []cumplimiento.Obligacion
}

func (s *Server) cuProgramacion(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	q := r.URL.Query()
	d := s.cuDatos(r)
	cfg := d["Cfg"].(cumplimiento.Config)
	list, err := s.cu.Obligaciones(r.Context(), se.EmpresaID, cumplimiento.FiltroObligaciones{Area: q.Get("area"), SoloActivas: true})
	if err != nil {
		s.serverError(w, err)
		return
	}
	hoy := time.Now().In(time.FixedZone("PET", -5*3600))
	hoyFecha := time.Date(hoy.Year(), hoy.Month(), hoy.Day(), 0, 0, 0, 0, time.UTC)
	estado := q.Get("estado")
	type fila struct {
		cumplimiento.Obligacion
		Semaforo string
	}
	var filas []fila
	cuenta := map[string]int{}
	for _, o := range list {
		sem := o.Semaforo(hoyFecha, cfg.DiasAviso)
		cuenta[sem]++
		if estado == "" || estado == sem {
			filas = append(filas, fila{o, sem})
		}
	}
	// the calendar of the session's month (this month when the whole year is chosen)
	mes := time.Month(se.Mes)
	if se.Mes == 0 {
		mes = hoy.Month()
	}
	inicio := time.Date(se.Anio, mes, 1, 0, 0, 0, 0, time.UTC)
	fin := inicio.AddDate(0, 1, -1)
	ordenes, err := s.cu.OrdenesDelMes(r.Context(), se.EmpresaID, inicio, fin)
	if err != nil {
		s.serverError(w, err)
		return
	}
	desde := inicio.AddDate(0, 0, -((int(inicio.Weekday()) + 6) % 7)) // from Monday
	var semanas [][]cuDia
	for dia := desde; !dia.After(fin) || dia.Weekday() != time.Monday; dia = dia.AddDate(0, 0, 1) {
		if dia.Weekday() == time.Monday {
			semanas = append(semanas, nil)
		}
		c := cuDia{Fecha: dia, EnMes: dia.Month() == mes}
		for _, o := range ordenes {
			if o.Vence.Equal(dia) {
				c.Ordenes = append(c.Ordenes, o)
			}
		}
		for _, o := range list {
			if o.Proxima.Equal(dia) && o.Abiertas == 0 {
				c.Proximas = append(c.Proximas, o)
			}
		}
		semanas[len(semanas)-1] = append(semanas[len(semanas)-1], c)
	}
	d["Filas"], d["Cuenta"], d["Estado"], d["Area"], d["Semanas"], d["Mes"], d["HoyFecha"] = filas, cuenta, estado, q.Get("area"),
		semanas, inicio, hoyFecha
	d["MesNum"] = int(mes)
	s.render(w, r, "cu_programacion", page{Title: "Programación de cumplimientos", S: se, Active: "cu-prog", Data: d})
}

func (s *Server) cuObligaciones(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	q := r.URL.Query()
	f := cumplimiento.FiltroObligaciones{Texto: q.Get("q"), Area: q.Get("area"), Categoria: q.Get("categoria")}
	list, err := s.cu.Obligaciones(r.Context(), se.EmpresaID, f)
	if err != nil {
		s.serverError(w, err)
		return
	}
	d := s.cuDatos(r)
	d["Lista"], d["F"], d["Categorias"] = list, f, cumplimiento.Categorias
	s.render(w, r, "cu_obligaciones", page{Title: "Obligaciones", S: se, Active: "cu-obl", Data: d})
}

func (s *Server) cuObligacion(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	o := cumplimiento.Obligacion{Tipo: "legal", Ejecucion: "interno", Impacto: 3, Probabilidad: 3, Frecuencia: "anual", Modo: "calendario",
		Anticipacion: 15, Evidencia: true, Aprobacion: true, Activa: true, MultaUIT: "0"}
	var ordenes []cumplimiento.Orden
	var docs []cumplimiento.Archivo
	if id := idDe(r, "id"); id != 0 {
		var err error
		if o, err = s.cu.Obligacion(r.Context(), se.EmpresaID, id); err != nil {
			http.NotFound(w, r)
			return
		}
		ordenes, _ = s.cu.OrdenesDe(r.Context(), se.EmpresaID, id)
		docs, _ = s.cu.Archivos(r.Context(), se.EmpresaID, 0, id)
	}
	s.renderCuObligacion(w, r, o, ordenes, docs, nil)
}

func (s *Server) renderCuObligacion(w http.ResponseWriter, r *http.Request, o cumplimiento.Obligacion, ordenes []cumplimiento.Orden,
	docs []cumplimiento.Archivo, errs []string) {
	d := s.cuDatos(r)
	d["Activos"], _ = s.cu.ActivosOpciones(r.Context(), sess(r).EmpresaID)
	d["Unidades"], _ = s.cu.UnidadesOpciones(r.Context())
	if o.ProveedorDoc != "" {
		d["Plazo"], _ = s.cu.PlazoContratista(r.Context(), sess(r).EmpresaID, o.ProveedorDoc)
	}
	d["O"], d["Ordenes"], d["Docs"], d["Tipos"], d["Frecuencias"], d["Modos"], d["Categorias"] = o, ordenes, docs, cumplimiento.Tipos,
		cumplimiento.Frecuencias, cumplimiento.Modos, cumplimiento.Categorias
	d["Cronogramas"] = cumplimiento.Cronogramas
	s.render(w, r, "cu_obligacion", page{Title: "Obligación", S: sess(r), Active: "cu-obl", Errors: errs, Data: d, Consulta: s.dec != nil})
}

func (s *Server) cuObligacionGuardar(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	f := func(k string) string { return strings.TrimSpace(r.FormValue(k)) }
	o := cumplimiento.Obligacion{ID: idDe(r, "id"), Codigo: f("codigo"), Nombre: f("nombre"), Descripcion: f("descripcion"), Tipo: f("tipo"),
		Categoria: f("categoria"), Norma: f("norma"), Autoridad: f("autoridad"), Elemento: f("elemento"), Area: f("area"),
		ResponsableID: atoi(f("responsable"), 0), AprobadorID: atoi(f("aprobador"), 0), Ejecucion: f("ejecucion"),
		Proveedor: f("proveedor"), Contrato: f("contrato"), SLADias: atoi(f("sla_dias"), 0), Costo: parseMonto(f("costo")),
		MultaUIT: f("multa_uit"), Impacto: atoi(f("impacto"), 0), Probabilidad: atoi(f("probabilidad"), 0), Frecuencia: f("frecuencia"),
		CadaDias: atoi(f("cada_dias"), 0), Modo: f("modo"), Anticipacion: atoi(f("anticipacion"), 0), Proxima: fechaDe(r, "proxima"),
		Checklist: strings.Split(r.FormValue("checklist"), "\n"), Evidencia: f("evidencia") == "on", Aprobacion: f("aprobacion") == "on",
		Correos: f("correos"), Activa: f("activa") == "on", ProveedorDoc: f("proveedor_doc"),
		ActivoID: int64(atoi(f("activo"), 0)), UnidadID: int64(atoi(f("unidad"), 0)), PorTrabajador: f("por_trabajador") == "on",
		Cronograma: f("cronograma")}
	id, err := s.cu.GuardarObligacion(r.Context(), se.EmpresaID, o)
	if err != nil {
		if m, ok := msgError(err); ok {
			s.renderCuObligacion(w, r, o, nil, nil, strings.Split(m, "; "))
			return
		}
		s.serverError(w, err)
		return
	}
	setFlash(w, "Obligación guardada.")
	http.Redirect(w, r, "/cumplimiento/obligaciones/"+strconv.FormatInt(id, 10), http.StatusSeeOther)
}

// leerArchivo reads the uploaded file of a form.
func leerArchivo(r *http.Request) (string, []byte, error) {
	f, h, err := r.FormFile("archivo")
	if err != nil {
		return "", nil, contab.ValidationError{"elija un archivo"}
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, cumplimiento.MaxArchivo+1))
	return h.Filename, b, err
}

func (s *Server) cuDocumento(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	id := idDe(r, "id")
	var err error
	msg := "Documento agregado."
	if doc := idDe(r, "doc"); doc != 0 {
		err, msg = s.cu.QuitarDocumento(r.Context(), se.EmpresaID, id, doc), "Documento quitado."
	} else {
		var nombre string
		var b []byte
		if nombre, b, err = leerArchivo(r); err == nil {
			err = s.cu.SubirDocumento(r.Context(), se.EmpresaID, se.UsuarioID, id, nombre, b)
		}
	}
	if err != nil && s.flashError(w, err) {
		return
	}
	if err == nil {
		setFlash(w, msg)
	}
	http.Redirect(w, r, "/cumplimiento/obligaciones/"+strconv.FormatInt(id, 10)+"#documentos", http.StatusSeeOther)
}

func (s *Server) cuNuevaOrden(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	id := idDe(r, "id")
	oid, err := s.cu.NuevaOrden(r.Context(), se.EmpresaID, se.UsuarioID, id, fechaDe(r, "vence"))
	if err != nil {
		if s.flashError(w, err) {
			return
		}
		http.Redirect(w, r, "/cumplimiento/obligaciones/"+strconv.FormatInt(id, 10), http.StatusSeeOther)
		return
	}
	setFlash(w, "Orden creada.")
	http.Redirect(w, r, "/cumplimiento/ordenes/"+strconv.FormatInt(oid, 10), http.StatusSeeOther)
}

func (s *Server) cuOrden(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	id := idDe(r, "id")
	o, err := s.cu.Orden(r.Context(), se.EmpresaID, id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	pasos, _ := s.cu.Checklist(r.Context(), se.EmpresaID, id)
	archivos, _ := s.cu.Archivos(r.Context(), se.EmpresaID, id, 0)
	hist, _ := s.cu.Historial(r.Context(), se.EmpresaID, id)
	b, _ := s.cu.Obligacion(r.Context(), se.EmpresaID, o.ObligacionID)
	d := map[string]any{"O": o, "B": b, "Pasos": pasos, "Archivos": archivos, "Historial": hist, "MaxMB": cumplimiento.MaxArchivo >> 20,
		"Ejecutor": o.EnviadaPorID == se.UsuarioID}
	if oc, ok := s.cu.OrdenCompra(r.Context(), se.EmpresaID, o); ok {
		d["OC"], d["Conformidad"] = oc, cumplimiento.PendienteDeConformidad(o, oc)
	}
	if o.Asistentes > 0 || b.PorTrabajador {
		d["Asistentes"], _ = s.cu.Asistentes(r.Context(), se.EmpresaID, id)
		d["Trabajadores"], _ = s.cu.TrabajadoresActivos(r.Context(), se.EmpresaID)
	}
	if o.Enlace != "" {
		d["Enlace"] = enlacePublico(r, se.LicenciaID, "cu", o.Enlace)
	}
	d["Hallazgos"], _ = s.cu.Hallazgos(r.Context(), se.EmpresaID, cumplimiento.FiltroHallazgos{Orden: id})
	s.render(w, r, "cu_orden", page{Title: "Orden de cumplimiento " + o.Folio(), S: se, Active: "cu-tablero", Data: d})
}

// cuOrdenAccionPermiso checks the permission of the group: recording work
// (trabajo) or reviewing (revision).
func (s *Server) cuOrdenAccionPermiso(w http.ResponseWriter, r *http.Request) {
	perm := map[string]string{"trabajo": "cumplimiento", "revision": "cumplimiento_aprobar"}[r.PathValue("grupo")]
	if perm == "" {
		http.NotFound(w, r)
		return
	}
	if !sess(r).Puede(perm) {
		http.Error(w, "No tiene permiso para esta acción.", http.StatusForbidden)
		return
	}
	s.cuOrdenAccion(w, r)
}

// cuOrdenAccion records the work on an order (trabajo) or reviews it (revision).
func (s *Server) cuOrdenAccion(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	id := idDe(r, "id")
	ctx := r.Context()
	volver := "/cumplimiento/ordenes/" + strconv.FormatInt(id, 10)
	var err error
	msg := ""
	switch r.PathValue("grupo") + "/" + r.PathValue("accion") {
	case "trabajo/iniciar":
		err, msg = s.cu.Iniciar(ctx, se.EmpresaID, se.UsuarioID, id), "Orden iniciada."
	case "trabajo/paso":
		err = s.cu.MarcarPaso(ctx, se.EmpresaID, se.UsuarioID, id, atoi(r.FormValue("n"), 0), r.FormValue("hecho") == "1")
		volver += "#checklist"
	case "trabajo/datos":
		err, msg = s.cu.GuardarDatos(ctx, se.EmpresaID, se.UsuarioID, id, cumplimiento.Datos{Notas: r.FormValue("notas"),
			Monto: parseMonto(r.FormValue("monto")), Documento: r.FormValue("documento"), NuevoVence: fechaDe(r, "nuevo_vence")}), "Datos guardados."
	case "trabajo/evidencia":
		var nombre string
		var b []byte
		if nombre, b, err = leerArchivo(r); err == nil {
			err, msg = s.cu.SubirEvidencia(ctx, se.EmpresaID, se.UsuarioID, id, nombre, b), "Evidencia agregada."
		}
		volver += "#evidencias"
	case "trabajo/quitar":
		err, msg = s.cu.QuitarEvidencia(ctx, se.EmpresaID, se.UsuarioID, id, int64(atoi(r.FormValue("archivo"), 0))), "Evidencia quitada."
		volver += "#evidencias"
	case "trabajo/enviar":
		if msg, err = s.cu.Enviar(ctx, se.EmpresaID, se.UsuarioID, id); err == nil {
			msg += s.conformidad(r, id)
		}
	case "trabajo/compartir":
		_, err = s.cu.CompartirOrden(ctx, se.EmpresaID, se.UsuarioID, id)
		msg, volver = "Enlace creado: cópielo y envíelo al contratista.", volver+"#contratista"
	case "trabajo/revocar":
		err, msg = s.cu.RevocarEnlace(ctx, se.EmpresaID, se.UsuarioID, id), "Enlace del contratista desactivado."
	case "trabajo/asistencia":
		asistio, notas := map[int64]bool{}, map[int64]string{}
		for _, v := range r.PostForm["trabajador"] {
			t := int64(atoi(v, 0))
			asistio[t] = r.FormValue("asistio_"+v) == "on"
			notas[t] = r.FormValue("nota_" + v)
		}
		if nuevo := int64(atoi(r.FormValue("agregar"), 0)); nuevo != 0 {
			asistio[nuevo] = true
		}
		err, msg = s.cu.MarcarAsistencia(ctx, se.EmpresaID, se.UsuarioID, id, asistio, notas), "Asistencia guardada."
		volver += "#asistentes"
	case "trabajo/quitar_asistente":
		err = s.cu.QuitarAsistente(ctx, se.EmpresaID, se.UsuarioID, id, int64(atoi(r.FormValue("trabajador"), 0)))
		volver += "#asistentes"
	case "trabajo/orden_compra":
		if !se.Puede("compras") {
			http.Error(w, "Generar la orden de compra requiere el permiso de compras.", http.StatusForbidden)
			return
		}
		var oc int64
		if oc, err = s.cu.GenerarOrdenCompra(ctx, se.EmpresaID, se.UsuarioID, id); err == nil {
			msg = "Orden de compra generada: revísela, apruébela si corresponde y envíela al contratista."
			volver = "/compras/ordenes/" + strconv.FormatInt(oc, 10)
		}
	case "revision/conformidad":
		if !se.Puede("compras") {
			http.Error(w, "Registrar la conformidad requiere el permiso de compras.", http.StatusForbidden)
			return
		}
		if msg, err = s.cu.RegistrarConformidad(ctx, se.EmpresaID, se.UsuarioID, id); err == nil && msg == "" {
			msg = "No hay nada pendiente de conformidad."
		}
	case "revision/aprobar":
		if err = s.cu.Aprobar(ctx, se.EmpresaID, se.UsuarioID, id, r.FormValue("clave"), r.FormValue("nota")); err == nil {
			msg = "Orden aprobada y cerrada." + s.conformidad(r, id)
		}
	case "revision/observar":
		err, msg = s.cu.Observar(ctx, se.EmpresaID, se.UsuarioID, id, r.FormValue("nota")), "Orden devuelta para corregir."
	case "revision/noaplica":
		err, msg = s.cu.MarcarNoAplica(ctx, se.EmpresaID, se.UsuarioID, id, r.FormValue("clave"), r.FormValue("justificacion")),
			"Orden cerrada como «no aplica»."
	case "revision/corregir":
		var nuevo int64
		if nuevo, err = s.cu.Corregir(ctx, se.EmpresaID, se.UsuarioID, id, r.FormValue("motivo")); err == nil {
			msg, volver = "Se creó la orden de corrección.", "/cumplimiento/ordenes/"+strconv.FormatInt(nuevo, 10)
		}
	default:
		http.NotFound(w, r)
		return
	}
	if err != nil {
		if s.flashError(w, err) {
			return
		}
	} else if msg != "" {
		setFlash(w, msg)
	}
	http.Redirect(w, r, volver, http.StatusSeeOther)
}

// conformidad records, after an order closes, the conformity of the
// service on its purchase order when the user may; it returns what to add
// to the message.
func (s *Server) conformidad(r *http.Request, id int64) string {
	se := sess(r)
	if !se.Puede("compras") {
		return ""
	}
	msg, err := s.cu.RegistrarConformidad(r.Context(), se.EmpresaID, se.UsuarioID, id)
	if err != nil {
		if m, ok := msgError(err); ok {
			return " No se registró la conformidad en la orden de compra: " + m
		}
		return ""
	}
	if msg != "" {
		return " " + msg
	}
	return ""
}

func (s *Server) cuArchivo(w http.ResponseWriter, r *http.Request) {
	b, nombre, tipo, err := s.cu.Contenido(r.Context(), sess(r).EmpresaID, idDe(r, "id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	disp := "attachment"
	if strings.HasPrefix(tipo, "image/") || tipo == "application/pdf" {
		disp = "inline"
	}
	w.Header().Set("Content-Type", tipo)
	w.Header().Set("Content-Disposition", mime.FormatMediaType(disp, map[string]string{"filename": nombre}))
	w.Header().Set("Content-Security-Policy", "default-src 'none'; img-src 'self'; style-src 'unsafe-inline'; sandbox")
	w.Write(b)
}

func (s *Server) cuConfig(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	if r.Method == http.MethodPost {
		c := cumplimiento.Config{DiasAviso: atoi(r.FormValue("dias_aviso"), -1), Correos: r.FormValue("correos")}
		if err := s.cu.GuardarConfig(r.Context(), se.EmpresaID, c); err != nil {
			if s.flashError(w, err) {
				return
			}
		} else {
			setFlash(w, "Configuración guardada.")
		}
		http.Redirect(w, r, "/cumplimiento/config", http.StatusSeeOther)
		return
	}
	s.render(w, r, "cu_config", page{Title: "Configuración de cumplimientos", S: se, Active: "cu-config", Data: s.cuDatos(r)})
}

// cuVinculos lists the compliance orders of an asset, unit, worker or
// contractor, for their pages.
func (s *Server) cuVinculos(r *http.Request, v cumplimiento.Vinculo) []cumplimiento.Orden {
	list, _ := s.cu.OrdenesDeVinculo(r.Context(), sess(r).EmpresaID, v)
	return list
}

func (s *Server) cuPlazo(r *http.Request, doc string) cumplimiento.Plazo {
	p, _ := s.cu.PlazoContratista(r.Context(), sess(r).EmpresaID, doc)
	return p
}

// ---- enlace del contratista ----

// cuPublicaOrden finds the order of a contractor's link, in the link's licence.
func (s *Server) cuPublicaOrden(w http.ResponseWriter, r *http.Request) (context.Context, cumplimiento.Orden, int, bool) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	w.Header().Set("Referrer-Policy", "no-referrer")
	licencia, err := strconv.Atoi(r.PathValue("lic"))
	if err != nil || licencia <= 0 {
		http.NotFound(w, r)
		return nil, cumplimiento.Orden{}, 0, false
	}
	ctx := db.ConLicencia(r.Context(), licencia)
	o, empresa, err := s.cu.OrdenPorEnlace(ctx, r.PathValue("token"))
	if errors.Is(err, pgx.ErrNoRows) {
		http.NotFound(w, r)
		return nil, o, 0, false
	}
	if err != nil {
		s.serverError(w, err)
		return nil, o, 0, false
	}
	return ctx, o, empresa, true
}

// cuPublica shows a compliance order to its contractor, who checks the
// steps, uploads evidence and leaves notes while it is being worked on.
func (s *Server) cuPublica(w http.ResponseWriter, r *http.Request) {
	ctx, o, empresa, ok := s.cuPublicaOrden(w, r)
	if !ok {
		return
	}
	var errs []string
	if r.Method == http.MethodPost {
		r.Body = http.MaxBytesReader(w, r.Body, cumplimiento.MaxArchivo+(1<<20))
		var err error
		if err = r.ParseMultipartForm(1 << 20); err != nil {
			err = contab.ValidationError{"el archivo es demasiado grande"}
		} else {
			cctx := cumplimiento.ComoContratista(ctx)
			switch r.FormValue("accion") {
			case "paso":
				err = s.cu.MarcarPaso(cctx, empresa, 0, o.ID, atoi(r.FormValue("n"), 0), r.FormValue("hecho") == "1")
			case "evidencia":
				var nombre string
				var b []byte
				if nombre, b, err = leerArchivo(r); err == nil {
					err = s.cu.SubirEvidencia(cctx, empresa, 0, o.ID, nombre, b)
				}
			case "nota":
				err = s.cu.NotaContratista(ctx, empresa, o.ID, r.FormValue("nota"))
			}
		}
		if err == nil {
			http.Redirect(w, r, r.URL.Path+"?listo=1", http.StatusSeeOther)
			return
		}
		m, ok := msgError(err)
		if !ok {
			s.serverError(w, err)
			return
		}
		errs = strings.Split(m, "; ")
		o, _ = s.cu.Orden(ctx, empresa, o.ID)
	}
	b, _ := s.cu.Obligacion(ctx, empresa, o.ObligacionID)
	pasos, _ := s.cu.Checklist(ctx, empresa, o.ID)
	archivos, _ := s.cu.Archivos(ctx, empresa, o.ID, 0)
	docs, _ := s.cu.Archivos(ctx, empresa, 0, o.ObligacionID)
	var nombre string
	s.pool.QueryRow(ctx, `SELECT nombre FROM empresas WHERE id=$1`, empresa).Scan(&nombre)
	flash := ""
	if r.URL.Query().Get("listo") == "1" && len(errs) == 0 {
		flash = "Registrado. Gracias."
	}
	s.render(w, r, "cu_publica", page{Title: o.Titulo, Flash: flash, Errors: errs, Data: map[string]any{
		"O": o, "B": b, "Pasos": pasos, "Archivos": archivos, "Docs": docs, "Empresa": nombre, "MaxMB": cumplimiento.MaxArchivo >> 20,
		"Base": r.URL.Path}})
}

// cuPublicaArchivo serves the contractor the base documents and evidence of its order.
func (s *Server) cuPublicaArchivo(w http.ResponseWriter, r *http.Request) {
	ctx, o, empresa, ok := s.cuPublicaOrden(w, r)
	if !ok {
		return
	}
	id := idDe(r, "id")
	permitido := false
	for _, x := range [][2]int64{{o.ID, 0}, {0, o.ObligacionID}} {
		list, _ := s.cu.Archivos(ctx, empresa, x[0], x[1])
		for _, a := range list {
			permitido = permitido || a.ID == id
		}
	}
	if !permitido {
		http.NotFound(w, r)
		return
	}
	b, nombre, tipo, err := s.cu.Contenido(ctx, empresa, id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", tipo)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": nombre}))
	w.Write(b)
}

// ---- hallazgos y acciones ----

func (s *Server) cuHallazgos(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	q := r.URL.Query()
	f := cumplimiento.FiltroHallazgos{Estado: q.Get("estado"), Area: q.Get("area"), Abiertos: q.Get("estado") == ""}
	list, err := s.cu.Hallazgos(r.Context(), se.EmpresaID, f)
	if err != nil {
		s.serverError(w, err)
		return
	}
	d := s.cuDatos(r)
	d["Lista"], d["F"], d["Estados"] = list, f, cumplimiento.EstadosHallazgo
	s.render(w, r, "cu_hallazgos", page{Title: "Hallazgos", S: se, Active: "cu-hal", Data: d})
}

func (s *Server) cuHallazgoNuevo(w http.ResponseWriter, r *http.Request) {
	h := cumplimiento.Hallazgo{Fecha: time.Now(), Limite: time.Now().AddDate(0, 0, 30), Tipo: "no_conformidad", Severidad: "menor",
		Origen: "auditoria_interna", ResponsableID: sess(r).UsuarioID}
	if id := int64(atoi(r.URL.Query().Get("orden"), 0)); id != 0 {
		if o, err := s.cu.Orden(r.Context(), sess(r).EmpresaID, id); err == nil {
			h.OrdenID, h.Orden, h.Origen, h.Area = o.ID, o.Folio(), "orden", o.Area
		}
	}
	s.renderCuHallazgoNuevo(w, r, h, nil)
}

func (s *Server) renderCuHallazgoNuevo(w http.ResponseWriter, r *http.Request, h cumplimiento.Hallazgo, errs []string) {
	d := s.cuDatos(r)
	d["H"], d["Origenes"], d["Tipos"], d["Severidades"] = h, cumplimiento.OrigenesHallazgo, cumplimiento.TiposHallazgo, cumplimiento.Severidades
	s.render(w, r, "cu_hallazgo_nuevo", page{Title: "Nuevo hallazgo", S: sess(r), Active: "cu-hal", Errors: errs, Data: d})
}

func (s *Server) cuHallazgoCrear(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	h := cumplimiento.Hallazgo{OrdenID: int64(atoi(r.FormValue("orden"), 0)), Origen: r.FormValue("origen"), Tipo: r.FormValue("tipo"),
		Severidad: r.FormValue("severidad"), Area: r.FormValue("area"), Descripcion: r.FormValue("descripcion"),
		ResponsableID: atoi(r.FormValue("responsable"), 0), Fecha: fechaDe(r, "fecha"), Limite: fechaDe(r, "limite")}
	id, err := s.cu.NuevoHallazgo(r.Context(), se.EmpresaID, se.UsuarioID, h)
	if err != nil {
		if m, ok := msgError(err); ok {
			s.renderCuHallazgoNuevo(w, r, h, strings.Split(m, "; "))
			return
		}
		s.serverError(w, err)
		return
	}
	setFlash(w, "Hallazgo registrado: analice su causa y planifique las acciones.")
	http.Redirect(w, r, "/cumplimiento/hallazgos/"+strconv.FormatInt(id, 10), http.StatusSeeOther)
}

func (s *Server) cuHallazgo(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	id := idDe(r, "id")
	h, err := s.cu.Hallazgo(r.Context(), se.EmpresaID, id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	acciones, _ := s.cu.Acciones(r.Context(), se.EmpresaID, id)
	archivos, _ := s.cu.ArchivosHallazgo(r.Context(), se.EmpresaID, id)
	d := s.cuDatos(r)
	d["H"], d["Acciones"], d["Archivos"], d["TiposAccion"], d["MaxMB"] = h, acciones, archivos, cumplimiento.TiposAccion,
		cumplimiento.MaxArchivo>>20
	s.render(w, r, "cu_hallazgo", page{Title: "Hallazgo " + h.Folio(), S: se, Active: "cu-hal", Data: d})
}

func (s *Server) cuHallazgoAccion(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	id := idDe(r, "id")
	ctx := r.Context()
	accion := r.PathValue("accion")
	perm := "cumplimiento"
	if accion == "verificar" || accion == "anular" {
		perm = "cumplimiento_aprobar"
	}
	if !se.Puede(perm) {
		http.Error(w, "No tiene permiso para esta acción.", http.StatusForbidden)
		return
	}
	var err error
	msg := ""
	switch accion {
	case "causa":
		err, msg = s.cu.GuardarCausa(ctx, se.EmpresaID, id, r.FormValue("causa"), atoi(r.FormValue("responsable"), 0), fechaDe(r, "limite")),
			"Análisis guardado."
	case "accion":
		err, msg = s.cu.AgregarAccion(ctx, se.EmpresaID, id, cumplimiento.Accion{Tipo: r.FormValue("tipo"), Descripcion: r.FormValue("descripcion"),
			ResponsableID: atoi(r.FormValue("responsable"), 0), Limite: fechaDe(r, "limite")}), "Acción agregada."
	case "cumplir":
		err, msg = s.cu.CumplirAccion(ctx, se.EmpresaID, se.UsuarioID, id, int64(atoi(r.FormValue("accion"), 0)), r.FormValue("resultado")),
			"Acción cumplida."
	case "evidencia":
		var nombre string
		var b []byte
		if nombre, b, err = leerArchivo(r); err == nil {
			err, msg = s.cu.SubirEvidenciaHallazgo(ctx, se.EmpresaID, se.UsuarioID, id, nombre, b), "Evidencia agregada."
		}
	case "verificar":
		eficaz := r.FormValue("eficaz") == "si"
		err = s.cu.Verificar(ctx, se.EmpresaID, se.UsuarioID, id, eficaz, r.FormValue("verificacion"), r.FormValue("clave"))
		msg = "Hallazgo cerrado: las acciones fueron eficaces."
		if !eficaz {
			msg = "Las acciones no fueron eficaces: el hallazgo vuelve a tratamiento; planifique nuevas acciones."
		}
	case "anular":
		err, msg = s.cu.AnularHallazgo(ctx, se.EmpresaID, se.UsuarioID, id, r.FormValue("motivo")), "Hallazgo anulado."
	default:
		http.NotFound(w, r)
		return
	}
	if err != nil {
		if s.flashError(w, err) {
			return
		}
	} else {
		setFlash(w, msg)
	}
	http.Redirect(w, r, "/cumplimiento/hallazgos/"+strconv.FormatInt(id, 10), http.StatusSeeOther)
}

// ---- plantillas e indicadores ----

func (s *Server) cuPlantillas(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	list, _ := s.cu.Obligaciones(r.Context(), se.EmpresaID, cumplimiento.FiltroObligaciones{})
	usadas := map[string]bool{}
	for _, o := range list {
		usadas[o.Codigo] = true
	}
	s.render(w, r, "cu_plantillas", page{Title: "Plantillas de obligaciones", S: se, Active: "cu-obl", Data: map[string]any{
		"Grupos": cumplimiento.PlantillasPorCategoria(), "Usadas": usadas}})
}

func (s *Server) cuPlantillasImportar(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	n, saltadas, err := s.cu.ImportarPlantillas(r.Context(), se.EmpresaID, r.Form["plantilla"])
	if err != nil {
		if s.flashError(w, err) {
			return
		}
	} else {
		msg := fmt.Sprintf("Se agregaron %d obligaciones. Complete su responsable, área y próximo vencimiento.", n)
		if len(saltadas) > 0 {
			msg += " Ya existían: " + strings.Join(saltadas, ", ") + "."
		}
		setFlash(w, msg)
	}
	http.Redirect(w, r, "/cumplimiento/obligaciones", http.StatusSeeOther)
}

func (s *Server) cuIndicadores(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	hasta := fechaPeriodo(se)
	ind, err := s.cu.Indicadores(r.Context(), se.EmpresaID, hasta)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "cu_indicadores", page{Title: "Indicadores de cumplimiento", S: se, Active: "cu-ind", Data: map[string]any{"I": ind}})
}

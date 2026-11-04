package web

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"contabb/internal/alquileres"
	"contabb/internal/contab"
	"contabb/internal/money"
)

// ---- alquileres (contratos de la licencia) ----

var tiposConcepto = []string{alquileres.Alquiler + ":Alquiler (merced conductiva)", alquileres.Mantenimiento + ":Mantenimiento",
	alquileres.Servicios + ":Servicios comunes", alquileres.Otro + ":Otro"}

var tiposDocInquilino = []string{"6:RUC", "1:DNI", "4:Carné de extranjería", "7:Pasaporte"}

// filasConceptos is how many concepts the contract form offers.
const filasConceptos = 8

func (s *Server) contratosLista(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	q := r.URL.Query()
	f := alquileres.Filtro{Texto: q.Get("q"), Estado: q.Get("estado")}
	list, err := s.alq.Contratos(r.Context(), f)
	if err != nil {
		s.serverError(w, err)
		return
	}
	var mensual money.Amount
	for _, c := range list {
		if c.Estado == alquileres.Vigente {
			mensual += c.Mensual()
		}
	}
	s.render(w, r, "alquileres", page{Title: "Contratos de alquiler", S: sess(r), Active: "alquileres", Data: map[string]any{
		"Lista": list, "F": f, "Mensual": mensual}})
}

func (s *Server) contratoForm(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	c := alquileres.Contrato{Estado: alquileres.Borrador, DiaPago: 1, InquilinoTipoDoc: "6"}
	if id := r.PathValue("id"); id != "" {
		n, _ := strconv.ParseInt(id, 10, 64)
		var err error
		if c, err = s.alq.Contrato(r.Context(), n); err != nil {
			if _, ok := msgError(err); ok {
				http.NotFound(w, r)
				return
			}
			s.serverError(w, err)
			return
		}
	}
	s.renderContrato(w, r, c, nil)
}

// filaConcepto is a row of the concepts in the contract form.
type filaConcepto struct {
	N int
	alquileres.Concepto
}

func (s *Server) renderContrato(w http.ResponseWriter, r *http.Request, c alquileres.Contrato, errs []string) {
	se := sess(r)
	ctx := r.Context()
	filas := make([]filaConcepto, max(filasConceptos, len(c.Conceptos)))
	for i := range filas {
		filas[i].N = i
		if i < len(c.Conceptos) {
			filas[i].Concepto = c.Conceptos[i]
		}
	}
	sel := map[int64]bool{}
	for _, u := range c.Unidades {
		sel[u.ID] = true
	}
	empresas, _ := s.act.EmpresasLicencia(ctx)
	data := map[string]any{"C": c, "Filas": filas, "Unidades": s.opcionesUnidades(r), "Sel": sel, "Empresas": empresas,
		"Tipos": tiposConcepto, "TiposDoc": tiposDocInquilino}
	if c.ID != 0 {
		cuotas, _ := s.alq.Cronograma(ctx, c.ID)
		garantias, _ := s.alq.Garantias(ctx, c.ID)
		data["Cuotas"], data["Garantias"] = cuotas, garantias
	}
	title := "Nuevo contrato de alquiler"
	if c.ID != 0 {
		title = "Contrato " + c.Codigo + " · " + c.InquilinoNombre
	}
	s.render(w, r, "contrato", page{Title: title, S: se, Active: "alquileres", Errors: errs, Data: data})
}

func (s *Server) contratoGuardar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	f := func(k string) string { return strings.TrimSpace(r.FormValue(k)) }
	id, _ := strconv.ParseInt(f("id"), 10, 64)
	c := alquileres.Contrato{ID: id, Codigo: f("codigo"), FechaFirma: parseDate(f("fecha_firma")), Inicio: parseDate(f("inicio")),
		Fin: parseDate(f("fin")), DiaPago: atoi(f("dia_pago"), 0), InquilinoTipoDoc: f("inquilino_tipo_doc"), InquilinoDoc: f("inquilino_doc"),
		InquilinoNombre: f("inquilino_nombre"), InquilinoEmail: f("inquilino_email"), InquilinoDireccion: f("inquilino_direccion"),
		Observaciones: f("observaciones"), Estado: alquileres.Borrador}
	for _, v := range r.Form["unidad"] {
		n, _ := strconv.ParseInt(v, 10, 64)
		c.Unidades = append(c.Unidades, alquileres.UnidadContrato{ID: n})
	}
	var errs []string
	for i := range 64 {
		k := strconv.Itoa(i)
		if r.FormValue("cto_importe_"+k) == "" && r.FormValue("cto_emp_"+k) == "" {
			if i >= filasConceptos {
				break
			}
			continue
		}
		imp, err := money.ParseAmount(f("cto_importe_" + k))
		if err != nil {
			errs = append(errs, fmt.Sprintf("concepto %d: %v", i+1, err))
		}
		u, _ := strconv.ParseInt(f("cto_unidad_"+k), 10, 64)
		c.Conceptos = append(c.Conceptos, alquileres.Concepto{Tipo: f("cto_tipo_" + k), Descripcion: f("cto_desc_" + k),
			EmpresaID: atoi(f("cto_emp_"+k), 0), UnidadID: u, Importe: imp, AfectoIGV: f("cto_igv_"+k) == "on"})
	}
	// a share split appends one rent concept per owner of the unit
	if ru, _ := strconv.ParseInt(f("repartir_unidad"), 10, 64); ru != 0 && f("accion") == "repartir" {
		imp, err := money.ParseAmount(f("repartir_importe"))
		if err != nil || imp <= 0 {
			errs = append(errs, "indique el alquiler mensual total a repartir")
		} else if extra, err := s.alq.RepartirPorCuotas(r.Context(), ru, imp, f("repartir_desc")); err != nil {
			m, _ := msgError(err)
			errs = append(errs, m)
		} else {
			c.Conceptos = append(c.Conceptos, extra...)
			if !contieneUnidad(c.Unidades, ru) {
				c.Unidades = append(c.Unidades, alquileres.UnidadContrato{ID: ru})
			}
		}
		s.renderContrato(w, r, c, errs)
		return
	}
	if len(errs) == 0 {
		nid, err := s.alq.GuardarContrato(r.Context(), se.UsuarioID, c)
		if err == nil {
			setFlash(w, "Contrato "+strings.ToUpper(c.Codigo)+" guardado.")
			http.Redirect(w, r, fmt.Sprintf("/alquileres/%d", nid), http.StatusSeeOther)
			return
		}
		msg, ok := msgError(err)
		if !ok {
			s.serverError(w, err)
			return
		}
		errs = strings.Split(msg, "; ")
	}
	if id != 0 {
		if prev, err := s.alq.Contrato(r.Context(), id); err == nil {
			c.Estado = prev.Estado
		}
	}
	s.renderContrato(w, r, c, errs)
}

func contieneUnidad(list []alquileres.UnidadContrato, id int64) bool {
	for _, u := range list {
		if u.ID == id {
			return true
		}
	}
	return false
}

// contratoOperacion runs the lifecycle of a contract and its deposits.
func (s *Server) contratoOperacion(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	ctx := r.Context()
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	volver := fmt.Sprintf("/alquileres/%d", id)
	f := func(k string) string { return strings.TrimSpace(r.FormValue(k)) }
	var msg string
	var err error
	switch r.PathValue("accion") {
	case "activar":
		err, msg = s.alq.Activar(ctx, id), "Contrato vigente: cronograma generado."
	case "terminar":
		err, msg = s.alq.Terminar(ctx, id, parseDate(f("fecha")), f("resuelto") == "on"), "Contrato terminado."
	case "reabrir":
		err, msg = s.alq.Reabrir(ctx, id), "Contrato reabierto."
	case "borrador":
		err, msg = s.alq.VolverABorrador(ctx, id), "El contrato volvió a borrador."
	case "eliminar":
		err, msg, volver = s.alq.EliminarContrato(ctx, id), "Contrato eliminado.", "/alquileres"
	case "garantia":
		imp, perr := money.ParseAmount(f("importe"))
		if perr != nil {
			err = errorsDe([]string{"importe: " + perr.Error()})
			break
		}
		_, err = s.alq.AgregarGarantia(ctx, alquileres.GarantiaContrato{ContratoID: id, Tipo: f("tipo"), EmpresaID: atoi(f("empresa"), 0),
			Descripcion: f("descripcion"), Importe: imp})
		msg = "Garantía registrada."
	case "garantia-mov", "garantia-anular", "garantia-eliminar":
		gid, _ := strconv.ParseInt(f("garantia_id"), 10, 64)
		g, gerr := s.alq.Garantia(ctx, gid)
		if gerr != nil || g.ContratoID != id {
			http.NotFound(w, r)
			return
		}
		// the entries go to the holding company's books
		if !s.accedeA(r, []int{g.EmpresaID}) {
			err = errorsDe([]string{"los asientos van a " + g.Empresa + ": necesita acceso a esa empresa"})
			break
		}
		switch r.PathValue("accion") {
		case "garantia-mov":
			imp, perr := money.ParseAmount(f("importe"))
			if perr != nil {
				err = errorsDe([]string{"importe: " + perr.Error()})
				break
			}
			_, err = s.alq.Mover(ctx, se.UsuarioID, gid, alquileres.Movimiento{Fecha: parseDate(f("fecha")), Tipo: f("tipo"), Importe: imp,
				Cuenta: f("cuenta"), CuentaAnexo: f("cuenta_anexo"), Glosa: f("glosa")})
			msg = "Movimiento registrado con su asiento."
		case "garantia-anular":
			err, msg = s.alq.AnularMovimiento(ctx, gid), "Último movimiento anulado."
		default:
			err, msg = s.alq.EliminarGarantia(ctx, gid), "Garantía eliminada."
		}
	default:
		http.NotFound(w, r)
		return
	}
	if err != nil {
		m, ok := msgError(err)
		if !ok {
			s.serverError(w, err)
			return
		}
		msg, volver = m, fmt.Sprintf("/alquileres/%d", id)
	}
	setFlash(w, msg)
	http.Redirect(w, r, volver, http.StatusSeeOther)
}

func (s *Server) alquileresConfig(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	cfg, err := s.alq.Config(r.Context(), sess(r).EmpresaID)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.renderAlquileresConfig(w, r, cfg, nil)
}

func (s *Server) renderAlquileresConfig(w http.ResponseWriter, r *http.Request, cfg alquileres.Config, errs []string) {
	s.render(w, r, "alquileres_config", page{Title: "Configuración de alquileres", S: sess(r), Active: "alquileres-config", Errors: errs,
		Data: map[string]any{"Cfg": cfg, "Subdiarios": s.tabla(r, contab.TablaSubdiarios), "Documentos": s.tabla(r, contab.TablaTiposDocumento)}})
}

func (s *Server) alquileresConfigGuardar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	cfg := alquileres.Config{Subdiario: r.FormValue("subdiario"), CtaGarantias: r.FormValue("cta_garantias"),
		CtaAdelantos: r.FormValue("cta_adelantos"), TipoDocumento: r.FormValue("tipo_documento")}
	if err := s.alq.GuardarConfig(r.Context(), sess(r).EmpresaID, cfg); err != nil {
		msg, ok := msgError(err)
		if !ok {
			s.serverError(w, err)
			return
		}
		s.renderAlquileresConfig(w, r, cfg, strings.Split(msg, "; "))
		return
	}
	setFlash(w, "Configuración guardada.")
	http.Redirect(w, r, "/alquileres/config", http.StatusSeeOther)
}

// periodoSesion is the first day of the session's month (January when the
// whole year is selected).
func periodoSesion(r *http.Request) time.Time {
	se := sess(r)
	m := se.Mes
	if m < 1 {
		m = 1
	}
	return time.Date(se.Anio, time.Month(m), 1, 0, 0, 0, 0, time.UTC)
}

// alquileresFacturar lists what the session's company still has to
// invoice of the month's instalments, by contract.
func (s *Server) alquileresFacturar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	periodo := periodoSesion(r)
	pend, err := s.alq.Pendientes(r.Context(), se.EmpresaID, periodo)
	if err != nil {
		s.serverError(w, err)
		return
	}
	var total money.Amount
	for _, p := range pend {
		total += p.Subtotal
	}
	s.render(w, r, "alquileres_facturar", page{Title: "Facturar cuotas de alquiler", S: se, Active: "alquileres-facturar", Data: map[string]any{
		"Pendientes": pend, "Periodo": periodo, "Total": total, "Hoy": fechaConsulta(r)}})
}

func (s *Server) alquileresFacturarGuardar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	if !se.Puede("facturar") {
		setFlash(w, "Necesita el permiso de emitir comprobantes electrónicos.")
		http.Redirect(w, r, "/alquileres/facturar", http.StatusSeeOther)
		return
	}
	var ids []int64
	for _, v := range r.Form["contrato"] {
		n, _ := strconv.ParseInt(v, 10, 64)
		ids = append(ids, n)
	}
	if len(ids) == 0 {
		setFlash(w, "Elija los contratos a facturar.")
		http.Redirect(w, r, "/alquileres/facturar", http.StatusSeeOther)
		return
	}
	res, err := s.alq.Facturar(r.Context(), s.fac, se.EmpresaID, se.UsuarioID, periodoSesion(r), parseDate(r.FormValue("fecha")), ids,
		r.FormValue("emitir") == "on")
	if err != nil {
		m, ok := msgError(err)
		if !ok {
			s.serverError(w, err)
			return
		}
		setFlash(w, m)
		http.Redirect(w, r, "/alquileres/facturar", http.StatusSeeOther)
		return
	}
	msg := fmt.Sprintf("Comprobantes creados: %d", res.Creados)
	if r.FormValue("emitir") == "on" {
		msg += fmt.Sprintf(", emitidos: %d", res.Emitidos)
	}
	msg += "."
	if len(res.Avisos) > 0 {
		msg += " " + strings.Join(res.Avisos, " · ")
	}
	setFlash(w, msg)
	http.Redirect(w, r, "/alquileres/facturar", http.StatusSeeOther)
}

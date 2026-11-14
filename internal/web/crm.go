package web

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"contabb/internal/contab"
	"contabb/internal/crm"
	"contabb/internal/localization/pe/cpe"
	"contabb/internal/localization/pe/see"
	"contabb/internal/money"
)

func parseMonto(v string) money.Amount {
	a, _ := money.ParseAmount(strings.ReplaceAll(strings.TrimSpace(v), ",", ""))
	return a
}

// volverA redirects to a local path from the form, or to def.
func volverA(w http.ResponseWriter, r *http.Request, def string) {
	v := r.FormValue("volver")
	if !strings.HasPrefix(v, "/") || strings.HasPrefix(v, "//") {
		v = def
	}
	http.Redirect(w, r, v, http.StatusSeeOther)
}

// crmDatos adds the salespeople and the user's own to a page's data.
func (s *Server) crmDatos(r *http.Request, data map[string]any) map[string]any {
	se := sess(r)
	data["Vendedores"], _ = s.crm.Vendedores(r.Context(), se.EmpresaID, true)
	data["MiVendedor"] = s.crm.VendedorDe(r.Context(), se.EmpresaID, se.UsuarioID)
	return data
}

// usuarioOpcion is an active user of the licence, offered to link a salesperson.
type usuarioOpcion struct {
	ID     int
	Nombre string
}

func (s *Server) usuariosEmpresa(r *http.Request) ([]usuarioOpcion, error) {
	rows, err := s.pool.Query(r.Context(), `SELECT id, nombre || ' (' || alias || ')' FROM usuarios WHERE activo ORDER BY nombre`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[usuarioOpcion])
}

// ---- prospectos ----

func (s *Server) crmProspectos(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	q := r.URL.Query()
	f := crm.FiltroCRM{Texto: q.Get("q"), Estado: q.Get("estado"), Vendedor: q.Get("vendedor")}
	list, err := s.crm.Prospectos(r.Context(), se.EmpresaID, f)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "crm_prospectos", page{Title: "Prospectos", S: se, Active: "crm-prospectos", Data: s.crmDatos(r, map[string]any{
		"Lista": list, "F": f, "Estados": append(crm.EstadosProspecto, crm.ProspectoConvertido)})})
}

func (s *Server) crmProspecto(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	p := crm.Prospecto{Estado: crm.ProspectoNuevo, DocTipo: "6", Vendedor: s.crm.VendedorDe(r.Context(), se.EmpresaID, se.UsuarioID)}
	var acts []crm.Actividad
	if id := idDe(r, "id"); id != 0 {
		var err error
		if p, err = s.crm.Prospecto(r.Context(), se.EmpresaID, id); err != nil {
			http.NotFound(w, r)
			return
		}
		acts, _ = s.crm.Actividades(r.Context(), se.EmpresaID, crm.FiltroActividades{ProspectoID: id})
	}
	s.renderProspecto(w, r, p, acts, nil)
}

func (s *Server) renderProspecto(w http.ResponseWriter, r *http.Request, p crm.Prospecto, acts []crm.Actividad, errs []string) {
	se := sess(r)
	s.render(w, r, "crm_prospecto", page{Title: "Prospecto", S: se, Active: "crm-prospectos", Errors: errs, Data: s.crmDatos(r, map[string]any{
		"P": p, "Actividades": acts, "Estados": crm.EstadosProspecto, "Origenes": crm.Origenes, "Tipos": crm.TiposActividad,
		"Hoy": hoy()})})
}

func (s *Server) crmProspectoGuardar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	id, _ := strconv.ParseInt(r.FormValue("id"), 10, 64)
	p := crm.Prospecto{ID: id, Contacto: r.FormValue("contacto"), RazonSocial: r.FormValue("razon_social"), DocTipo: r.FormValue("doc_tipo"),
		Doc: r.FormValue("doc"), Email: r.FormValue("email"), Telefono: r.FormValue("telefono"), Origen: r.FormValue("origen"),
		Estado: r.FormValue("estado"), Vendedor: r.FormValue("vendedor"), Notas: r.FormValue("notas")}
	nuevo, err := s.crm.GuardarProspecto(r.Context(), se.EmpresaID, se.UsuarioID, p)
	if err != nil {
		m, ok := msgError(err)
		if !ok {
			s.serverError(w, err)
			return
		}
		var acts []crm.Actividad
		if id != 0 {
			acts, _ = s.crm.Actividades(r.Context(), se.EmpresaID, crm.FiltroActividades{ProspectoID: id})
		}
		s.renderProspecto(w, r, p, acts, strings.Split(m, "; "))
		return
	}
	setFlash(w, "Prospecto guardado.")
	http.Redirect(w, r, fmt.Sprintf("/crm/prospectos/%d", nuevo), http.StatusSeeOther)
}

func (s *Server) crmProspectoConvertir(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	id := idDe(r, "id")
	op, err := s.crm.Convertir(r.Context(), se.EmpresaID, se.UsuarioID, id, r.FormValue("titulo"), parseMonto(r.FormValue("monto")),
		r.FormValue("moneda"))
	if err != nil {
		if !s.flashError(w, err) {
			http.Redirect(w, r, fmt.Sprintf("/crm/prospectos/%d", id), http.StatusSeeOther)
		}
		return
	}
	setFlash(w, "El prospecto ahora es una oportunidad.")
	http.Redirect(w, r, fmt.Sprintf("/crm/oportunidades/%d", op), http.StatusSeeOther)
}

// ---- oportunidades ----

func (s *Server) crmOportunidades(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	q := r.URL.Query()
	f := crm.FiltroCRM{Texto: q.Get("q"), Vendedor: q.Get("vendedor")}
	list, err := s.crm.Oportunidades(r.Context(), se.EmpresaID, f)
	if err != nil {
		s.serverError(w, err)
		return
	}
	cols := s.crm.Embudo(r.Context(), list)
	var abierto, ponderado money.Amount
	for _, c := range cols {
		if c.Clave != crm.EtapaGanada && c.Clave != crm.EtapaPerdida {
			abierto += c.Total
			ponderado += c.Ponderado
		}
	}
	s.render(w, r, "crm_oportunidades", page{Title: "Oportunidades", S: se, Active: "crm-oportunidades", Data: s.crmDatos(r, map[string]any{
		"Columnas": cols, "F": f, "Abierto": abierto, "Ponderado": ponderado})})
}

func (s *Server) crmOportunidad(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	o := crm.Oportunidad{Etapa: crm.EtapaProspeccion, Moneda: "PEN", Vendedor: s.crm.VendedorDe(r.Context(), se.EmpresaID, se.UsuarioID)}
	if id := idDe(r, "id"); id != 0 {
		var err error
		if o, err = s.crm.Oportunidad(r.Context(), se.EmpresaID, id); err != nil {
			http.NotFound(w, r)
			return
		}
	}
	s.renderOportunidad(w, r, o, nil)
}

func (s *Server) renderOportunidad(w http.ResponseWriter, r *http.Request, o crm.Oportunidad, errs []string) {
	se := sess(r)
	data := map[string]any{"O": o, "Etapas": crm.Etapas, "Tipos": crm.TiposActividad, "Hoy": hoy()}
	if o.ID != 0 {
		data["Actividades"], _ = s.crm.Actividades(r.Context(), se.EmpresaID, crm.FiltroActividades{OportunidadID: o.ID})
		data["Cotizaciones"], _ = s.crm.Cotizaciones(r.Context(), se.EmpresaID, crm.FiltroCotizaciones{OportunidadID: o.ID})
	}
	s.render(w, r, "crm_oportunidad", page{Title: "Oportunidad", S: se, Active: "crm-oportunidades", Errors: errs, Data: s.crmDatos(r, data)})
}

func (s *Server) crmOportunidadGuardar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	id, _ := strconv.ParseInt(r.FormValue("id"), 10, 64)
	o := crm.Oportunidad{ID: id, Titulo: r.FormValue("titulo"), ClienteDoc: r.FormValue("cliente_doc"), ClienteNombre: r.FormValue("cliente_nombre"),
		Vendedor: r.FormValue("vendedor"), Etapa: r.FormValue("etapa"), Monto: parseMonto(r.FormValue("monto")), Moneda: r.FormValue("moneda"),
		Probabilidad: atoi(r.FormValue("probabilidad"), 0), Cierre: fechaDe(r, "cierre"), MotivoPerdida: r.FormValue("motivo_perdida"),
		Notas: r.FormValue("notas")}
	nuevo, err := s.crm.GuardarOportunidad(r.Context(), se.EmpresaID, se.UsuarioID, o)
	if err != nil {
		m, ok := msgError(err)
		if !ok {
			s.serverError(w, err)
			return
		}
		s.renderOportunidad(w, r, o, strings.Split(m, "; "))
		return
	}
	setFlash(w, "Oportunidad guardada.")
	http.Redirect(w, r, fmt.Sprintf("/crm/oportunidades/%d", nuevo), http.StatusSeeOther)
}

// crmOportunidadEtapa moves an opportunity in the pipeline: from the
// board by script (it answers 204, or 422 with the message), or from its
// page by a form.
func (s *Server) crmOportunidadEtapa(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	id := idDe(r, "id")
	err := s.crm.MoverOportunidad(r.Context(), se.EmpresaID, id, r.FormValue("etapa"), r.FormValue("motivo"))
	if r.Header.Get("X-Requested-With") == "fetch" {
		if err != nil {
			m, ok := msgError(err)
			if !ok {
				s.serverError(w, err)
				return
			}
			http.Error(w, m, http.StatusUnprocessableEntity)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if err != nil {
		if s.flashError(w, err) {
			return
		}
	} else {
		setFlash(w, "Oportunidad movida a "+crm.NombreEtapa(r.FormValue("etapa"))+".")
	}
	volverA(w, r, fmt.Sprintf("/crm/oportunidades/%d", id))
}

// ---- actividades ----

func (s *Server) crmActividades(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	q := r.URL.Query()
	hasta, _ := time.Parse("2006-01-02", q.Get("hasta"))
	if hasta.IsZero() {
		hasta = hoy().AddDate(0, 0, 7)
	}
	vendedor := q.Get("vendedor")
	if _, ok := q["vendedor"]; !ok {
		vendedor = s.crm.VendedorDe(r.Context(), se.EmpresaID, se.UsuarioID)
	}
	f := crm.FiltroActividades{Pendientes: true, Hasta: hasta, Vendedor: vendedor}
	list, err := s.crm.Actividades(r.Context(), se.EmpresaID, f)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "crm_actividades", page{Title: "Actividades", S: se, Active: "crm-actividades", Data: s.crmDatos(r, map[string]any{
		"Lista": list, "F": f, "Tipos": crm.TiposActividad, "Hoy": hoy()})})
}

func (s *Server) crmActividadGuardar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	pid, _ := strconv.ParseInt(r.FormValue("prospecto_id"), 10, 64)
	oid, _ := strconv.ParseInt(r.FormValue("oportunidad_id"), 10, 64)
	a := crm.Actividad{Tipo: r.FormValue("tipo"), Fecha: fechaDe(r, "fecha"), Hora: r.FormValue("hora"), Asunto: r.FormValue("asunto"),
		Notas: r.FormValue("notas"), Vendedor: r.FormValue("vendedor"), ProspectoID: pid, OportunidadID: oid, Resultado: r.FormValue("resultado")}
	if r.FormValue("hecha") == "on" {
		a.Hecha = time.Now()
	}
	if _, err := s.crm.GuardarActividad(r.Context(), se.EmpresaID, se.UsuarioID, a); err != nil {
		if s.flashError(w, err) {
			return
		}
	} else if a.Hecha.IsZero() {
		setFlash(w, "Actividad agendada.")
	} else {
		setFlash(w, "Actividad registrada.")
	}
	volverA(w, r, "/crm/actividades")
}

func (s *Server) crmActividadHecha(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	if err := s.crm.CompletarActividad(r.Context(), sess(r).EmpresaID, idDe(r, "id"), r.FormValue("resultado")); err != nil {
		if s.flashError(w, err) {
			return
		}
	} else {
		setFlash(w, "Actividad completada.")
	}
	volverA(w, r, "/crm/actividades")
}

func (s *Server) crmActividadEliminar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	if err := s.crm.EliminarActividad(r.Context(), sess(r).EmpresaID, idDe(r, "id")); err != nil {
		if s.flashError(w, err) {
			return
		}
	} else {
		setFlash(w, "Actividad eliminada.")
	}
	volverA(w, r, "/crm/actividades")
}

// ---- cotizaciones ----

func (s *Server) crmCotizaciones(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	f := crm.FiltroCotizaciones{Anio: se.Anio, Mes: se.Mes, Vendedor: r.URL.Query().Get("vendedor")}
	list, err := s.crm.Cotizaciones(r.Context(), se.EmpresaID, f)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "crm_cotizaciones", page{Title: "Cotizaciones", S: se, Active: "crm-cotizaciones", Data: s.crmDatos(r, map[string]any{
		"Lista": list, "F": f})})
}

func (s *Server) crmCotizacion(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	c, err := s.crm.Cotizacion(r.Context(), se.EmpresaID, idDe(r, "id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	data := map[string]any{"C": c, "Hoy": time.Now().Format("2006-01-02")}
	if c.OportunidadID != 0 {
		data["Op"], _ = s.crm.Oportunidad(r.Context(), se.EmpresaID, c.OportunidadID)
	}
	s.render(w, r, "crm_cotizacion", page{Title: "Cotización", S: se, Active: "crm-cotizaciones", Data: s.crmDatos(r, data)})
}

func (s *Server) crmCotizacionImpresion(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	c, err := s.crm.Cotizacion(r.Context(), se.EmpresaID, idDe(r, "id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	cfg, err := s.fac.Config(r.Context(), se.EmpresaID)
	if err != nil {
		s.serverError(w, err)
		return
	}
	var vend crm.Vendedor
	vs, _ := s.crm.Vendedores(r.Context(), se.EmpresaID, false)
	for _, v := range vs {
		if v.Codigo == c.Vendedor {
			vend = v
		}
	}
	s.render(w, r, "crm_cotizacion_impresion", page{Title: "Cotización", S: se, Active: "crm-cotizaciones", Data: map[string]any{
		"C": c, "Cfg": cfg, "Vendedor": vend, "Letras": see.Letras(c.Datos.Totales.Total, c.Datos.Moneda)}})
}

// crmCotizacionForm shows a new quotation (for an opportunity, or copying
// another) or one still pending.
func (s *Server) crmCotizacionForm(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	c := crm.Cotizacion{Datos: cpe.Comprobante{FechaEmision: time.Now().Format("2006-01-02"), Moneda: "PEN", PorcentajeIGV: s.fac.TasaHoy(r.Context(), se.EmpresaID),
		ClienteTipoDoc: "6", Items: []cpe.Item{{Unidad: "NIU", Cantidad: "1", TipoIGV: 1}}},
		Vendedor: s.crm.VendedorDe(r.Context(), se.EmpresaID, se.UsuarioID)}
	q := r.URL.Query()
	if oid, _ := strconv.ParseInt(q.Get("oportunidad"), 10, 64); oid != 0 {
		o, err := s.crm.Oportunidad(r.Context(), se.EmpresaID, oid)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		c.OportunidadID, c.Vendedor = o.ID, o.Vendedor
		c.Datos.ClienteDoc, c.Datos.ClienteNombre, c.Datos.Moneda = o.ClienteDoc, o.ClienteNombre, o.Moneda
		if len(o.ClienteDoc) != 11 {
			c.Datos.ClienteTipoDoc = "1"
		}
	}
	if cid, _ := strconv.ParseInt(q.Get("copiar"), 10, 64); cid != 0 {
		old, err := s.crm.Cotizacion(r.Context(), se.EmpresaID, cid)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		c = crm.Cotizacion{Datos: old.Datos, Lista: old.Lista, Condiciones: old.Condiciones, Vendedor: old.Vendedor, OportunidadID: old.OportunidadID}
		c.Datos.FechaEmision = time.Now().Format("2006-01-02")
	}
	if id := idDe(r, "id"); id != 0 {
		old, err := s.crm.Cotizacion(r.Context(), se.EmpresaID, id)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		if !old.Editable() {
			http.Redirect(w, r, fmt.Sprintf("/crm/cotizaciones/%d", id), http.StatusSeeOther)
			return
		}
		c = old
	}
	s.renderCotVentaForm(w, r, c, nil)
}

func (s *Server) renderCotVentaForm(w http.ResponseWriter, r *http.Request, c crm.Cotizacion, errs []string) {
	se := sess(r)
	if len(c.Datos.Items) == 0 {
		c.Datos.Items = []cpe.Item{{Unidad: "NIU", Cantidad: "1", TipoIGV: 1}}
	}
	plantillas, _ := s.fac.Plantillas(r.Context(), se.EmpresaID)
	listas, _ := s.fac.ListasPrecios(r.Context(), se.EmpresaID, true)
	ops, _ := s.crm.Oportunidades(r.Context(), se.EmpresaID, crm.FiltroCRM{})
	var abiertas []crm.Oportunidad
	for _, o := range ops {
		if o.Abierta() || o.ID == c.OportunidadID {
			abiertas = append(abiertas, o)
		}
	}
	s.render(w, r, "crm_cotizacion_form", page{Title: "Cotización", S: se, Active: "crm-cotizaciones", Errors: errs, Data: s.crmDatos(r,
		map[string]any{"ID": c.ID, "C": c, "V": c.Datos, "TiposIGV": cpe.TiposIGV, "Plantillas": plantillas, "Listas": listas,
			"Lista": c.Lista, "Oportunidades": abiertas})})
}

func (s *Server) crmCotizacionGuardar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	id, _ := strconv.ParseInt(r.FormValue("id"), 10, 64)
	oid, _ := strconv.ParseInt(r.FormValue("oportunidad_id"), 10, 64)
	v, err := leerCPE(r)
	c := crm.Cotizacion{ID: id, Datos: v, Validez: fechaDe(r, "validez"), Lista: r.FormValue("lista_precios"),
		Condiciones: r.FormValue("condiciones"), Vendedor: r.FormValue("vendedor"), OportunidadID: oid}
	if err == nil {
		c.ID, err = s.crm.GuardarCotizacion(r.Context(), se.EmpresaID, se.UsuarioID, c)
	}
	if err != nil {
		m, ok := msgError(err)
		if !ok {
			s.serverError(w, err)
			return
		}
		c.ID = id
		s.renderCotVentaForm(w, r, c, []string{m})
		return
	}
	setFlash(w, "Cotización guardada.")
	http.Redirect(w, r, fmt.Sprintf("/crm/cotizaciones/%d", c.ID), http.StatusSeeOther)
}

func (s *Server) crmCotizacionResponder(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	id := idDe(r, "id")
	acepta := r.FormValue("respuesta") == "aceptada"
	if err := s.crm.ResponderCotizacion(r.Context(), sess(r).EmpresaID, id, acepta, r.FormValue("motivo")); err != nil {
		if s.flashError(w, err) {
			return
		}
	} else if acepta {
		setFlash(w, "Cotización aceptada por el cliente.")
	} else {
		setFlash(w, "Cotización rechazada por el cliente.")
	}
	http.Redirect(w, r, fmt.Sprintf("/crm/cotizaciones/%d", id), http.StatusSeeOther)
}

func (s *Server) crmCotizacionAnular(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	id := idDe(r, "id")
	if err := s.crm.AnularCotizacion(r.Context(), sess(r).EmpresaID, id); err != nil {
		if s.flashError(w, err) {
			return
		}
	} else {
		setFlash(w, "Cotización anulada.")
	}
	http.Redirect(w, r, fmt.Sprintf("/crm/cotizaciones/%d", id), http.StatusSeeOther)
}

func (s *Server) crmCotizacionOrden(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	id := idDe(r, "id")
	oid, aviso, err := s.crm.GenerarOrden(r.Context(), se.EmpresaID, se.UsuarioID, id, r.FormValue("fecha"))
	if err != nil {
		if !s.flashError(w, err) {
			http.Redirect(w, r, fmt.Sprintf("/crm/cotizaciones/%d", id), http.StatusSeeOther)
		}
		return
	}
	setFlash(w, strings.TrimSpace("Se generó la orden de venta. "+aviso))
	http.Redirect(w, r, fmt.Sprintf("/ordenes/%d", oid), http.StatusSeeOther)
}

// ---- cuentas por cobrar y cobranza ----

func (s *Server) crmPorCobrar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	q := r.URL.Query()
	hasta, _ := time.Parse("2006-01-02", q.Get("hasta"))
	f := crm.FiltroCxC{Hasta: hasta, Texto: q.Get("q"), Moneda: q.Get("moneda"), Vendedor: q.Get("vendedor"), Vencidos: q.Get("vencidos") == "1"}
	docs, err := s.crm.CuentasPorCobrar(r.Context(), se.EmpresaID, f)
	if err != nil {
		s.serverError(w, err)
		return
	}
	if f.Hasta.IsZero() {
		f.Hasta = hoy()
	}
	s.render(w, r, "crm_por_cobrar", page{Title: "Cuentas por cobrar", S: se, Active: "crm-cobrar", Data: s.crmDatos(r, map[string]any{
		"F": f, "Docs": docs, "Deudores": s.crm.Deudores(r.Context(), se.EmpresaID, docs), "Resumen": crm.Resumir(docs),
		"Tramos": crm.Tramos, "Ver": q.Get("ver")})})
}

// crmCliente is a customer's account statement: its open documents, credit
// line and collection follow-up.
func (s *Server) crmCliente(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	doc := r.PathValue("doc")
	docs, err := s.crm.CuentasPorCobrar(r.Context(), se.EmpresaID, crm.FiltroCxC{Cliente: doc})
	if err != nil {
		s.serverError(w, err)
		return
	}
	k, conLinea, err := s.crm.Cliente(r.Context(), se.EmpresaID, doc)
	if err != nil {
		s.serverError(w, err)
		return
	}
	nombre := k.Nombre
	if nombre == "" && len(docs) > 0 {
		nombre = docs[0].Cliente
	}
	gestiones, _ := s.crm.Gestiones(r.Context(), se.EmpresaID, doc, 100)
	if nombre == "" && len(gestiones) > 0 {
		nombre = gestiones[0].ClienteNombre
	}
	if nombre == "" {
		s.pool.QueryRow(r.Context(), `SELECT descripcion FROM anexos WHERE empresa_id=$1 AND codigo=$2 ORDER BY tipo LIMIT 1`, se.EmpresaID, doc).
			Scan(&nombre)
	}
	if !conLinea {
		k = crm.Cliente{Doc: doc, Nombre: nombre}
	}
	s.render(w, r, "crm_cliente", page{Title: "Estado de cuenta", S: se, Active: "crm-cobrar", Data: s.crmDatos(r, map[string]any{
		"Doc": doc, "Nombre": nombre, "Docs": docs, "Resumen": crm.Resumir(docs), "Tramos": crm.Tramos, "K": k, "ConLinea": conLinea,
		"Gestiones": gestiones, "Medios": crm.MediosGestion, "Hoy": hoy()})})
}

func (s *Server) crmGestionGuardar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	doc := r.FormValue("cliente_doc")
	g := crm.Gestion{Fecha: fechaDe(r, "fecha"), ClienteDoc: doc, ClienteNombre: r.FormValue("cliente_nombre"), Documento: r.FormValue("documento"),
		Medio: r.FormValue("medio"), Resultado: r.FormValue("resultado"), CompromisoFecha: fechaDe(r, "compromiso_fecha"),
		CompromisoImporte: parseMonto(r.FormValue("compromiso_importe"))}
	if err := s.crm.GuardarGestion(r.Context(), se.EmpresaID, se.UsuarioID, g); err != nil {
		if s.flashError(w, err) {
			return
		}
	} else {
		setFlash(w, "Gestión de cobranza registrada.")
	}
	http.Redirect(w, r, "/crm/clientes/"+url.PathEscape(doc), http.StatusSeeOther)
}

func (s *Server) crmCobranzas(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	list, err := s.crm.Cobranzas(r.Context(), se.EmpresaID, se.Anio, se.Mes)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "crm_cobranzas", page{Title: "Cobranzas", S: se, Active: "crm-cobranzas", Data: map[string]any{"Lista": list}})
}

// cobroDoc is an open receivable offered in the receipt form.
type cobroDoc struct {
	crm.Documento
	Elegido                        bool
	Importe, Retencion, Detraccion string
}

func (s *Server) crmCobranzaForm(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	moneda := r.URL.Query().Get("moneda")
	if moneda != "US" {
		moneda = "MN"
	}
	s.renderCobranzaForm(w, r, crm.Cobranza{Fecha: hoy(), Moneda: moneda}, r.URL.Query().Get("cliente"), nil, nil)
}

func (s *Server) renderCobranzaForm(w http.ResponseWriter, r *http.Request, c crm.Cobranza, cliente string, elegidos map[string]crm.CobroLinea, errs []string) {
	se := sess(r)
	docs, err := s.crm.CuentasPorCobrar(r.Context(), se.EmpresaID, crm.FiltroCxC{Moneda: c.Moneda, Texto: cliente})
	if err != nil {
		s.serverError(w, err)
		return
	}
	var lista []cobroDoc
	for _, d := range docs {
		x := cobroDoc{Documento: d, Importe: d.Saldo.String()}
		if l, ok := elegidos[d.Clave()]; ok {
			x.Elegido, x.Importe = true, l.Importe.String()
			if l.Retencion != 0 {
				x.Retencion = l.Retencion.String()
			}
			if l.Detraccion != 0 {
				x.Detraccion = l.Detraccion.String()
			}
		}
		lista = append(lista, x)
	}
	s.render(w, r, "crm_cobranza_form", page{Title: "Registrar cobranza", S: se, Active: "crm-cobranzas", Errors: errs, Data: map[string]any{
		"C": c, "Docs": lista, "Q": cliente}})
}

func (s *Server) crmCobranzaGuardar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	r.ParseForm()
	c := crm.Cobranza{Fecha: fechaDe(r, "fecha"), Moneda: r.FormValue("moneda"), CuentaCaja: r.FormValue("cuenta_caja"),
		AnexoCaja: r.FormValue("anexo_caja"), Referencia: r.FormValue("referencia"), Observaciones: r.FormValue("observaciones")}
	elegidos := map[string]crm.CobroLinea{}
	for _, k := range r.Form["doc"] {
		parts := strings.SplitN(k, "|", 4)
		if len(parts) != 4 {
			continue
		}
		l := crm.CobroLinea{Cuenta: parts[0], Anexo: parts[1], TipoDoc: parts[2], NumDoc: parts[3], Importe: parseMonto(r.FormValue("importe_" + k)),
			Retencion: parseMonto(r.FormValue("retencion_" + k)), Detraccion: parseMonto(r.FormValue("detraccion_" + k))}
		c.Lineas = append(c.Lineas, l)
		elegidos[k] = l
	}
	id, aviso, err := s.crm.Cobrar(r.Context(), se.EmpresaID, se.UsuarioID, c)
	if err != nil {
		m, ok := msgError(err)
		if !ok {
			s.serverError(w, err)
			return
		}
		s.renderCobranzaForm(w, r, c, r.FormValue("q"), elegidos, strings.Split(m, "; "))
		return
	}
	setFlash(w, strings.TrimSpace("Cobranza registrada y contabilizada. "+aviso))
	http.Redirect(w, r, fmt.Sprintf("/crm/cobranzas/%d", id), http.StatusSeeOther)
}

func (s *Server) crmCobranzaVer(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	c, err := s.crm.Cobranza(r.Context(), se.EmpresaID, idDe(r, "id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	s.render(w, r, "crm_cobranza_ver", page{Title: "Cobranza", S: se, Active: "crm-cobranzas", Data: map[string]any{"C": c}})
}

// ---- comisiones ----

func (s *Server) crmComisiones(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	data := map[string]any{"Mes": se.Mes}
	if se.Mes != 0 {
		com, err := s.crm.Comisiones(r.Context(), se.EmpresaID, se.Anio, se.Mes)
		if err != nil {
			s.serverError(w, err)
			return
		}
		var ventas, total money.Amount
		for _, c := range com {
			ventas += c.Total
			total += c.Comision
		}
		data["Comisiones"], data["Ventas"], data["Total"] = com, ventas, total
	}
	s.render(w, r, "crm_comisiones", page{Title: "Comisiones", S: se, Active: "crm-comisiones", Data: data})
}

// ---- vendedores, clientes y configuración ----

func (s *Server) crmVendedores(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	list, err := s.crm.Vendedores(r.Context(), se.EmpresaID, false)
	if err != nil {
		s.serverError(w, err)
		return
	}
	usuarios, _ := s.usuariosEmpresa(r)
	s.render(w, r, "crm_vendedores", page{Title: "Vendedores", S: se, Active: "crm-vendedores", Data: map[string]any{
		"Lista": list, "Usuarios": usuarios}})
}

func (s *Server) crmVendedorGuardar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	v := crm.Vendedor{Codigo: r.FormValue("codigo"), Nombre: r.FormValue("nombre"), Email: r.FormValue("email"),
		UsuarioID: atoi(r.FormValue("usuario_id"), 0), Comision: parseMonto(r.FormValue("comision")), Meta: parseMonto(r.FormValue("meta")),
		Activo: r.FormValue("activo") == "on"}
	if err := s.crm.GuardarVendedor(r.Context(), se.EmpresaID, v); err != nil {
		if s.flashError(w, err) {
			return
		}
	} else {
		setFlash(w, "Vendedor guardado.")
	}
	http.Redirect(w, r, "/crm/vendedores", http.StatusSeeOther)
}

func (s *Server) crmClientes(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	q := r.URL.Query()
	list, err := s.crm.Clientes(r.Context(), se.EmpresaID, q.Get("q"), q.Get("vendedor"))
	if err != nil {
		s.serverError(w, err)
		return
	}
	data := map[string]any{"Lista": list, "Q": q.Get("q"), "Vendedor": q.Get("vendedor")}
	if doc := q.Get("editar"); doc != "" {
		k, _, _ := s.crm.Cliente(r.Context(), se.EmpresaID, doc)
		data["E"] = k
	}
	s.render(w, r, "crm_clientes", page{Title: "Clientes y crédito", S: se, Active: "crm-clientes", Data: s.crmDatos(r, data)})
}

func (s *Server) crmClienteGuardar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	k := crm.Cliente{Doc: r.FormValue("doc"), Nombre: r.FormValue("nombre"), Limite: parseMonto(r.FormValue("limite")),
		Dias: atoi(r.FormValue("dias"), 0), Vendedor: r.FormValue("vendedor"), Bloqueado: r.FormValue("bloqueado") == "on",
		Observaciones: r.FormValue("observaciones")}
	if err := s.crm.GuardarCliente(r.Context(), se.EmpresaID, k); err != nil {
		if s.flashError(w, err) {
			return
		}
	} else {
		setFlash(w, "Cliente guardado.")
	}
	volverA(w, r, "/crm/clientes")
}

func (s *Server) crmConfig(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	cfg, err := s.crm.Config(r.Context(), se.EmpresaID)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.renderCrmConfig(w, r, cfg, nil)
}

func (s *Server) renderCrmConfig(w http.ResponseWriter, r *http.Request, cfg crm.Config, errs []string) {
	se := sess(r)
	s.render(w, r, "crm_config", page{Title: "Configuración de ventas", S: se, Active: "crm-config", Errors: errs, Data: map[string]any{
		"C": cfg, "Subdiarios": s.tabla(r, contab.TablaSubdiarios)}})
}

func (s *Server) crmConfigGuardar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	cfg := crm.Config{SubdiarioCobros: r.FormValue("subdiario_cobros"), CtaRetenciones: r.FormValue("cta_retenciones"),
		CtaDetracciones: r.FormValue("cta_detracciones"), BloquearCredito: r.FormValue("bloquear_credito") == "on",
		ValidezCotizacion: atoi(r.FormValue("validez_cotizacion"), 0)}
	if err := s.crm.GuardarConfig(r.Context(), se.EmpresaID, cfg); err != nil {
		m, ok := msgError(err)
		if !ok {
			s.serverError(w, err)
			return
		}
		s.renderCrmConfig(w, r, cfg, strings.Split(m, "; "))
		return
	}
	setFlash(w, "Configuración de ventas guardada.")
	http.Redirect(w, r, "/crm/config", http.StatusSeeOther)
}

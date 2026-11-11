package web

import (
	"net/http"
	"strconv"
	"time"

	"contabb/internal/localization/pe/cpe"
	"contabb/internal/localization/pe/see"
)

// ---- órdenes de venta ----

func (s *Server) ordenesLista(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	list, err := s.fac.Ordenes(r.Context(), se.EmpresaID, se.Anio, se.Mes)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "ordenes", page{Title: "Órdenes de venta", S: se, Active: "ordenes", Data: map[string]any{
		"Lista": list, "Hoy": time.Now().Format("2006-01-02")}})
}

func (s *Server) ordenVer(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	o, err := s.fac.Orden(r.Context(), sess(r).EmpresaID, id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	s.render(w, r, "orden_ver", page{Title: "Orden de venta", S: sess(r), Active: "ordenes", Data: map[string]any{
		"O": o, "Hoy": time.Now().Format("2006-01-02")}})
}

func (s *Server) ordenImpresion(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	o, err := s.fac.Orden(r.Context(), se.EmpresaID, id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	cfg, err := s.fac.Config(r.Context(), se.EmpresaID)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "orden_impresion", page{Title: "Orden de venta", S: se, Active: "ordenes", Data: map[string]any{
		"O": o, "C": cfg, "Letras": see.Letras(o.Datos.Totales.Total, o.Datos.Moneda)}})
}

// ordenForm shows a new order (optionally from a template) or one still to
// be exchanged.
func (s *Server) ordenForm(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	v := cpe.Comprobante{FechaEmision: time.Now().Format("2006-01-02"), Moneda: "PEN", PorcentajeIGV: "18.00", ClienteTipoDoc: "1",
		Items: []cpe.Item{{Unidad: "NIU", Cantidad: "1", TipoIGV: 1}}}
	var id int64
	var lista string
	if pid, _ := strconv.ParseInt(r.URL.Query().Get("plantilla"), 10, 64); pid != 0 {
		p, err := s.fac.Plantilla(r.Context(), se.EmpresaID, pid)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		v.Items, v.Observaciones = p.Items, p.Observaciones
	}
	if oid, _ := strconv.ParseInt(r.PathValue("id"), 10, 64); oid != 0 {
		o, err := s.fac.Orden(r.Context(), se.EmpresaID, oid)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		if !o.Editable() {
			http.Redirect(w, r, "/ordenes/"+strconv.FormatInt(oid, 10), http.StatusSeeOther)
			return
		}
		id, v, lista = oid, o.Datos, o.Lista
	}
	s.renderOrdenForm(w, r, id, v, lista, nil)
}

func (s *Server) renderOrdenForm(w http.ResponseWriter, r *http.Request, id int64, v cpe.Comprobante, lista string, errs []string) {
	se := sess(r)
	if len(v.Items) == 0 {
		v.Items = []cpe.Item{{Unidad: "NIU", Cantidad: "1", TipoIGV: 1}}
	}
	plantillas, _ := s.fac.Plantillas(r.Context(), se.EmpresaID)
	listas, _ := s.fac.ListasPrecios(r.Context(), se.EmpresaID, true)
	s.render(w, r, "orden_form", page{Title: "Orden de venta", S: se, Active: "ordenes", Errors: errs, Data: map[string]any{
		"ID": id, "V": v, "TiposIGV": cpe.TiposIGV, "Plantillas": plantillas, "Listas": listas, "Lista": lista}})
}

func (s *Server) ordenGuardar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	id, _ := strconv.ParseInt(r.FormValue("id"), 10, 64)
	v, err := leerCPE(r)
	if err == nil {
		var nuevo int64
		if nuevo, err = s.fac.GuardarOrden(r.Context(), se.EmpresaID, se.UsuarioID, id, v, r.FormValue("lista_precios")); err == nil {
			id = nuevo
		}
	}
	if err != nil {
		m, ok := msgError(err)
		if !ok {
			s.serverError(w, err)
			return
		}
		s.renderOrdenForm(w, r, id, v, r.FormValue("lista_precios"), []string{m})
		return
	}
	setFlash(w, "Orden de venta guardada.")
	http.Redirect(w, r, "/ordenes/"+strconv.FormatInt(id, 10), http.StatusSeeOther)
}

func (s *Server) ordenAnular(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	msg := "Orden de venta anulada."
	if err := s.fac.AnularOrden(r.Context(), sess(r).EmpresaID, id); err != nil {
		m, ok := msgError(err)
		if !ok {
			s.serverError(w, err)
			return
		}
		msg = m
	}
	setFlash(w, msg)
	http.Redirect(w, r, "/ordenes/"+strconv.FormatInt(id, 10), http.StatusSeeOther)
}

// ordenesCanjear creates the voucher draft of the chosen orders and opens
// it to review and issue.
func (s *Server) ordenesCanjear(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	var ids []int64
	for _, v := range r.Form["orden"] {
		if n, _ := strconv.ParseInt(v, 10, 64); n != 0 {
			ids = append(ids, n)
		}
	}
	volver := r.FormValue("volver")
	if volver != "/ordenes" {
		volver = "/ordenes/" + strconv.FormatInt(firstOr(ids, 0), 10)
	}
	cid, err := s.fac.Canjear(r.Context(), se.EmpresaID, se.UsuarioID, ids, r.FormValue("fecha"))
	if err != nil {
		m, ok := msgError(err)
		if !ok {
			s.serverError(w, err)
			return
		}
		setFlash(w, m)
		http.Redirect(w, r, volver, http.StatusSeeOther)
		return
	}
	setFlash(w, "Se creó el borrador del comprobante; revíselo y emítalo.")
	http.Redirect(w, r, "/cpe/"+strconv.FormatInt(cid, 10)+"/editar", http.StatusSeeOther)
}

func firstOr(ids []int64, d int64) int64 {
	if len(ids) > 0 {
		return ids[0]
	}
	return d
}

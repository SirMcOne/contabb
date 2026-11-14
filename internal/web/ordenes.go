package web

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"contabb/internal/localization/pe/cpe"
	"contabb/internal/localization/pe/see"
	"contabb/internal/money"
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
	porRevisar, _ := s.fac.PagosPorRevisar(r.Context(), se.EmpresaID)
	s.render(w, r, "ordenes", page{Title: "Órdenes de venta", S: se, Active: "ordenes", Data: map[string]any{
		"Lista": list, "Hoy": time.Now().Format("2006-01-02"), "PorRevisar": porRevisar}})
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
	se := sess(r)
	lineas, err := s.fac.LineasOrden(r.Context(), se.EmpresaID, id)
	if err != nil {
		s.serverError(w, err)
		return
	}
	docs, _ := s.fac.DocumentosOrden(r.Context(), se.EmpresaID, id)
	pagos, _ := s.fac.PagosOrden(r.Context(), se.EmpresaID, id)
	enlace := ""
	if o.Enlace != "" {
		enlace = enlaceOrden(r, se.LicenciaID, o.Enlace)
	}
	s.render(w, r, "orden_ver", page{Title: "Orden de venta", S: se, Active: "ordenes", Data: map[string]any{
		"O": o, "Hoy": time.Now().Format("2006-01-02"), "Lineas": lineas, "Docs": docs, "Pagos": pagos, "Enlace": enlace}})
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
	v := cpe.Comprobante{FechaEmision: time.Now().Format("2006-01-02"), Moneda: "PEN", PorcentajeIGV: s.fac.TasaHoy(r.Context(), se.EmpresaID), ClienteTipoDoc: "1",
		Items: []cpe.Item{{Unidad: "NIU", Cantidad: "1", TipoIGV: 1}}}
	var id int64
	var lista string
	vendedor := s.crm.VendedorDe(r.Context(), se.EmpresaID, se.UsuarioID)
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
		id, v, lista, vendedor = oid, o.Datos, o.Lista, o.Vendedor
	}
	s.renderOrdenForm(w, r, id, v, lista, vendedor, nil)
}

func (s *Server) renderOrdenForm(w http.ResponseWriter, r *http.Request, id int64, v cpe.Comprobante, lista, vendedor string, errs []string) {
	se := sess(r)
	if len(v.Items) == 0 {
		v.Items = []cpe.Item{{Unidad: "NIU", Cantidad: "1", TipoIGV: 1}}
	}
	plantillas, _ := s.fac.Plantillas(r.Context(), se.EmpresaID)
	listas, _ := s.fac.ListasPrecios(r.Context(), se.EmpresaID, true)
	vendedores, _ := s.crm.Vendedores(r.Context(), se.EmpresaID, true)
	s.render(w, r, "orden_form", page{Title: "Orden de venta", S: se, Active: "ordenes", Errors: errs, Data: map[string]any{
		"ID": id, "V": v, "TiposIGV": cpe.TiposIGV, "Plantillas": plantillas, "Listas": listas, "Lista": lista, "Vendedores": vendedores,
		"Vendedor": vendedor}})
}

func (s *Server) ordenGuardar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	id, _ := strconv.ParseInt(r.FormValue("id"), 10, 64)
	vendedor := r.FormValue("vendedor")
	v, err := leerCPE(r)
	var aviso string
	if err == nil {
		aviso, err = s.creditoOrden(r, id, v)
	}
	if err == nil {
		var nuevo int64
		if nuevo, err = s.fac.GuardarOrden(r.Context(), se.EmpresaID, se.UsuarioID, id, v, r.FormValue("lista_precios")); err == nil {
			id = nuevo
			err = s.crm.VincularOrden(r.Context(), se.EmpresaID, id, vendedor, 0)
		}
	}
	if err != nil {
		m, ok := msgError(err)
		if !ok {
			s.serverError(w, err)
			return
		}
		s.renderOrdenForm(w, r, id, v, r.FormValue("lista_precios"), vendedor, []string{m})
		return
	}
	setFlash(w, strings.TrimSpace("Orden de venta guardada. "+aviso))
	http.Redirect(w, r, "/ordenes/"+strconv.FormatInt(id, 10), http.StatusSeeOther)
}

// creditoOrden checks the customer's credit line for an order's total in
// soles (a saved order's previous total is already in its use).
func (s *Server) creditoOrden(r *http.Request, id int64, v cpe.Comprobante) (string, error) {
	se := sess(r)
	var total, previo money.Amount
	if err := s.fac.CalcularOrden(r.Context(), se.EmpresaID, &v); err != nil {
		return "", nil // GuardarOrden reports it
	}
	total, _ = money.ParseAmount(v.Totales.Total)
	if id != 0 {
		if o, err := s.fac.Orden(r.Context(), se.EmpresaID, id); err == nil && o.Datos.ClienteDoc == v.ClienteDoc {
			p, _ := money.ParseAmount(o.Datos.Totales.Total)
			previo = s.crm.EnSoles(r.Context(), p, o.Datos.Moneda)
		}
	}
	return s.crm.VerificarCredito(r.Context(), se.EmpresaID, v.ClienteDoc, s.crm.EnSoles(r.Context(), total, v.Moneda), previo)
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

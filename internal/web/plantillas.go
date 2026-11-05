package web

import (
	"net/http"
	"strconv"

	"contabb/internal/facturacion"
	"contabb/internal/localization/pe/cpe"
)

// ---- plantillas de venta ----

func (s *Server) plantillasLista(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	list, err := s.fac.Plantillas(r.Context(), se.EmpresaID)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "cpe_plantillas", page{Title: "Plantillas de venta", S: se, Active: "cpe-plantillas", Data: map[string]any{"Lista": list}})
}

func (s *Server) plantillaForm(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	var p facturacion.Plantilla
	if id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64); id != 0 {
		var err error
		if p, err = s.fac.Plantilla(r.Context(), sess(r).EmpresaID, id); err != nil {
			http.NotFound(w, r)
			return
		}
	}
	s.renderPlantilla(w, r, p, nil)
}

func (s *Server) renderPlantilla(w http.ResponseWriter, r *http.Request, p facturacion.Plantilla, errs []string) {
	if len(p.Items) == 0 {
		p.Items = []cpe.Item{{Unidad: "NIU", Cantidad: "1", TipoIGV: 1}}
	}
	s.render(w, r, "cpe_plantilla", page{Title: "Plantilla de venta", S: sess(r), Active: "cpe-plantillas", Errors: errs, Data: map[string]any{
		"ID": p.ID, "Nombre": p.Nombre, "V": cpe.Comprobante{Observaciones: p.Observaciones, Items: p.Items}, "TiposIGV": cpe.TiposIGV}})
}

func (s *Server) plantillaGuardar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	v, err := leerCPE(r)
	id, _ := strconv.ParseInt(r.FormValue("id"), 10, 64)
	p := facturacion.Plantilla{ID: id, Nombre: r.FormValue("nombre"), Observaciones: v.Observaciones, Items: v.Items}
	if err == nil {
		var nuevo int64
		if nuevo, err = s.fac.GuardarPlantilla(r.Context(), sess(r).EmpresaID, p); err == nil {
			p.ID = nuevo
		}
	}
	if err != nil {
		m, ok := msgError(err)
		if !ok {
			s.serverError(w, err)
			return
		}
		s.renderPlantilla(w, r, p, []string{m})
		return
	}
	setFlash(w, "Plantilla guardada.")
	http.Redirect(w, r, "/plantillas/"+strconv.FormatInt(p.ID, 10), http.StatusSeeOther)
}

func (s *Server) plantillaEliminar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err := s.fac.EliminarPlantilla(r.Context(), sess(r).EmpresaID, id); err != nil {
		s.serverError(w, err)
		return
	}
	setFlash(w, "Plantilla eliminada.")
	http.Redirect(w, r, "/plantillas", http.StatusSeeOther)
}

// apiPlantilla returns a template's items and remarks, to load them into
// the voucher form.
func (s *Server) apiPlantilla(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	p, err := s.fac.Plantilla(r.Context(), sess(r).EmpresaID, id)
	if err != nil {
		if _, ok := msgError(err); ok {
			http.NotFound(w, r)
			return
		}
		s.serverError(w, err)
		return
	}
	writeJSON(w, map[string]any{"items": p.Items, "observaciones": p.Observaciones})
}

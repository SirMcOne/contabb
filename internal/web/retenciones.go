package web

import (
	"net/http"
	"strconv"

	"contabb/internal/localization/pe/see"
)

// ---- comprobantes de retención ----

func (s *Server) retencionesLista(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	list, err := s.fac.Retenciones(r.Context(), se.EmpresaID, se.Anio, se.Mes)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "retenciones", page{Title: "Comprobantes de retención", S: se, Active: "compras-ret", Data: map[string]any{"Lista": list}})
}

func (s *Server) retencionVer(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	x, err := s.fac.Retencion(r.Context(), se.EmpresaID, idDe(r, "id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	cfg, err := s.fac.Config(r.Context(), se.EmpresaID)
	if err != nil {
		s.serverError(w, err)
		return
	}
	retenido, pagado := x.Datos.Totales()
	s.render(w, r, "retencion_ver", page{Title: "Comprobante de retención", S: se, Active: "compras-ret", Data: map[string]any{
		"R": x, "C": cfg, "Retenido": retenido, "Pagado": pagado, "Letras": see.Letras(retenido, "PEN")}})
}

func (s *Server) retencionArchivo(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	b, nombre, err := s.fac.ArchivoRetencion(r.Context(), sess(r).EmpresaID, idDe(r, "id"), r.PathValue("cual"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	tipo := "application/xml"
	if r.PathValue("cual") == "cdr" {
		tipo = "application/zip"
	}
	w.Header().Set("Content-Type", tipo)
	w.Header().Set("Content-Disposition", `attachment; filename="`+nombre+`"`)
	w.Write(b)
}

// retencionAccion sends, deletes, reverts or checks a comprobante de retención.
func (s *Server) retencionAccion(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	id := idDe(r, "id")
	volver := "/retenciones/" + strconv.FormatInt(id, 10)
	var msg string
	var err error
	switch r.PathValue("accion") {
	case "emitir":
		msg, err = s.fac.EmitirRetencion(r.Context(), se.EmpresaID, id)
	case "revertir":
		msg, err = s.fac.RevertirRetencion(r.Context(), se.EmpresaID, id, r.FormValue("motivo"))
	case "consultar":
		msg, err = s.fac.ConsultarReversion(r.Context(), se.EmpresaID, id)
	case "eliminar":
		if err = s.fac.EliminarRetencion(r.Context(), se.EmpresaID, id); err == nil {
			msg, volver = "Comprobante de retención eliminado.", "/retenciones"
		}
	default:
		http.NotFound(w, r)
		return
	}
	if err != nil {
		if m, ok := msgError(err); ok {
			msg = m
		} else {
			msg = err.Error() // a failed sending says why; the draft can be sent again
		}
	}
	setFlash(w, msg)
	http.Redirect(w, r, volver, http.StatusSeeOther)
}

// pagoRetenciones makes the comprobantes de retención of a paid batch.
func (s *Server) pagoRetenciones(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	id := idDe(r, "id")
	ids, err := s.fac.GenerarRetenciones(r.Context(), se.EmpresaID, se.UsuarioID, id)
	if err != nil {
		if s.flashError(w, err) {
			return
		}
		http.Redirect(w, r, "/compras/pagos/"+strconv.FormatInt(id, 10), http.StatusSeeOther)
		return
	}
	if len(ids) == 1 {
		setFlash(w, "Se creó el comprobante de retención en borrador: revíselo y envíelo a SUNAT.")
		http.Redirect(w, r, "/retenciones/"+strconv.FormatInt(ids[0], 10), http.StatusSeeOther)
		return
	}
	setFlash(w, strconv.Itoa(len(ids))+" comprobantes de retención creados en borrador, uno por proveedor: envíelos a SUNAT.")
	http.Redirect(w, r, "/compras/pagos/"+strconv.FormatInt(id, 10), http.StatusSeeOther)
}

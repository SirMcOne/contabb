package web

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"contabb/internal/etiquetas"
)

// ---- etiquetas analíticas (de la licencia) ----

func (s *Server) etiquetasPagina(w http.ResponseWriter, r *http.Request) {
	s.renderEtiquetas(w, r, nil)
}

func (s *Server) renderEtiquetas(w http.ResponseWriter, r *http.Request, errs []string) {
	dims, err := s.etq.Dimensiones(r.Context())
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "etiquetas", page{Title: "Etiquetas analíticas", S: sess(r), Active: "etiquetas", Errors: errs, Data: map[string]any{"Dims": dims}})
}

// etiquetaGuardar creates or changes a dimension (accion=dimension) or a
// tag of a dimension, or deletes an unused tag (accion=eliminar).
func (s *Server) etiquetaGuardar(w http.ResponseWriter, r *http.Request) {
	f := func(k string) string { return strings.TrimSpace(r.FormValue(k)) }
	var err error
	msg := "Etiqueta guardada."
	switch f("accion") {
	case "dimension":
		_, err = s.etq.GuardarDimension(r.Context(), etiquetas.Dimension{ID: atoi(f("id"), 0), Codigo: f("codigo"), Nombre: f("nombre"),
			Activo: f("activo") != "off"})
		msg = "Dimensión guardada."
	case "eliminar":
		err, msg = s.etq.EliminarEtiqueta(r.Context(), atoi(f("id"), 0)), "Etiqueta eliminada."
	default:
		_, err = s.etq.GuardarEtiqueta(r.Context(), etiquetas.Etiqueta{ID: atoi(f("id"), 0), DimensionID: atoi(f("dimension"), 0),
			Codigo: f("codigo"), Nombre: f("nombre"), Activo: f("activo") != "off"})
	}
	if err != nil {
		m, ok := msgError(err)
		if !ok {
			s.serverError(w, err)
			return
		}
		s.renderEtiquetas(w, r, strings.Split(m, "; "))
		return
	}
	setFlash(w, msg)
	http.Redirect(w, r, "/etiquetas", http.StatusSeeOther)
}

// etiquetasAsignar sets the tags of an asset, a unit or a bill: one
// select per dimension (etq_<dimension id>).
func (s *Server) etiquetasAsignar(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	objeto := r.FormValue("objeto")
	id, _ := strconv.ParseInt(r.FormValue("id"), 10, 64)
	perm := map[string]string{etiquetas.Activo: "activos", etiquetas.Unidad: "activos", etiquetas.Letra: "letras"}[objeto]
	if perm == "" || !se.Puede(perm) {
		http.Error(w, "sin permiso", http.StatusForbidden)
		return
	}
	volver := map[string]string{etiquetas.Activo: "/activos/%d", etiquetas.Unidad: "/activos/unidades/%d", etiquetas.Letra: "/letras/%d"}[objeto]
	if !s.objetoDeEmpresa(r, objeto, id) {
		http.NotFound(w, r)
		return
	}
	var ids []int
	for k, v := range r.Form {
		if strings.HasPrefix(k, "etq_") && len(v) > 0 {
			ids = append(ids, atoi(v[0], 0))
		}
	}
	msg := "Etiquetas guardadas."
	if err := s.etq.Asignar(r.Context(), objeto, id, ids); err != nil {
		m, ok := msgError(err)
		if !ok {
			s.serverError(w, err)
			return
		}
		msg = m
	}
	setFlash(w, msg)
	http.Redirect(w, r, fmt.Sprintf(volver, id), http.StatusSeeOther)
}

// objetoDeEmpresa checks that the object tagged belongs to the session's
// company.
func (s *Server) objetoDeEmpresa(r *http.Request, objeto string, id int64) bool {
	q := map[string]string{etiquetas.Activo: `SELECT EXISTS (SELECT 1 FROM activos WHERE id=$1 AND empresa_id=$2)`,
		etiquetas.Unidad: `SELECT EXISTS (SELECT 1 FROM unidad_cuotas WHERE unidad_id=$1 AND empresa_id=$2)`,
		etiquetas.Letra:  `SELECT EXISTS (SELECT 1 FROM letras WHERE id=$1 AND empresa_id=$2)`}[objeto]
	var ok bool
	s.pool.QueryRow(r.Context(), q, id, sess(r).EmpresaID).Scan(&ok)
	return ok
}

// bloqueEtiquetas is the data of the tag assignment block of a page.
func (s *Server) bloqueEtiquetas(r *http.Request, objeto string, id int64, puede bool) map[string]any {
	dims, _ := s.etq.Dimensiones(r.Context())
	asig := map[int]etiquetas.Etiqueta{}
	if id != 0 {
		asig, _ = s.etq.Asignadas(r.Context(), objeto, id)
	}
	sel := map[int]int{}
	for d, e := range asig {
		sel[d] = e.ID
	}
	return map[string]any{"Dims": dims, "Sel": sel, "Objeto": objeto, "ID": id, "CSRF": sess(r).CSRF, "Puede": puede}
}

// filtroEtiquetas is the data of the tag filter of a report: the selected
// tag and, where the report groups, the dimension.
func (s *Server) filtroEtiquetas(r *http.Request) map[string]any {
	dims, _ := s.etq.Dimensiones(r.Context())
	return map[string]any{"Dims": dims, "Etiqueta": atoi(r.URL.Query().Get("etiqueta"), 0), "Dimension": atoi(r.URL.Query().Get("dimension"), 0)}
}

// gruposDimension maps each asset to the name of its tag in a dimension
// (nil without a dimension).
func (s *Server) gruposDimension(r *http.Request, dimension int) map[int64]string {
	if dimension == 0 {
		return nil
	}
	ef, err := s.etq.Efectivas(r.Context(), etiquetas.Activo, dimension)
	if err != nil {
		return map[int64]string{}
	}
	out := map[int64]string{}
	for id, e := range ef {
		out[id] = e.Nombre
	}
	return out
}

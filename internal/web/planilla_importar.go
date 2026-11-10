package web

import (
	"fmt"
	"net/http"
	"strings"

	"contabb/internal/contab"
	"contabb/internal/planilla"
)

// ---- importar trabajadores y cuadro de horas ----

// archivoSubido reads the rows of the uploaded file (CSV or .xlsx).
func archivoSubido(w http.ResponseWriter, r *http.Request) ([][]string, error) {
	r.Body = http.MaxBytesReader(w, r.Body, 10<<20)
	f, hdr, err := r.FormFile("archivo")
	if err != nil {
		return nil, contab.ValidationError{"seleccione un archivo CSV o Excel (.xlsx) de hasta 10 MB"}
	}
	defer f.Close()
	return contab.LeerFilas(hdr.Filename, f)
}

// erroresFilas lists the rows with errors as messages.
func erroresFilas(malas []planilla.ErrorFila) []string {
	var out []string
	for _, m := range malas {
		doc := ""
		if m.Documento != "" {
			doc = " (" + m.Documento + ")"
		}
		out = append(out, fmt.Sprintf("Fila %d%s: %s", m.Fila, doc, strings.Join(m.Errores, "; ")))
	}
	return out
}

func (s *Server) trabajadoresImportarForm(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	s.renderImportarTrabajadores(w, r, nil)
}

func (s *Server) renderImportarTrabajadores(w http.ResponseWriter, r *http.Request, errs []string) {
	se := sess(r)
	cat, err := s.catalogos(r)
	if err != nil {
		s.serverError(w, err)
		return
	}
	regs, err := s.pln.Regimenes(r.Context(), se.Localizacion().Codigo(), false)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "trabajadores_importar", page{Title: "Importar trabajadores", S: se, Active: "trabajadores", Errors: errs,
		Data: map[string]any{"Cat": cat, "Regimenes": regs}})
}

func (s *Server) trabajadoresImportar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	filas, err := archivoSubido(w, r)
	var n int
	var malas []planilla.ErrorFila
	if err == nil {
		n, malas, err = s.pln.ImportarTrabajadores(r.Context(), se.EmpresaID, se.Localizacion().Codigo(), filas)
	}
	if msg, ok := msgError(err); ok {
		s.renderImportarTrabajadores(w, r, strings.Split(msg, "; "))
		return
	} else if err != nil {
		s.serverError(w, err)
		return
	}
	if len(malas) > 0 {
		s.renderImportarTrabajadores(w, r, append([]string{"No se importó ningún trabajador. Corrija estas filas y vuelva a subir el archivo:"},
			erroresFilas(malas)...))
		return
	}
	msg := fmt.Sprintf("%d trabajadores importados. Quedan por dar de alta en el T-Registro.", n)
	if n == 1 {
		msg = "1 trabajador importado. Queda por dar de alta en el T-Registro."
	}
	setFlash(w, msg)
	http.Redirect(w, r, "/trabajadores", http.StatusSeeOther)
}

func (s *Server) trabajadoresPlantilla(w http.ResponseWriter, r *http.Request) {
	descargar(w, "text/csv; charset=utf-8", "plantilla_trabajadores.csv", planilla.PlantillaTrabajadores())
}

func (s *Server) tareoCSV(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	anio, mes := periodoPlanilla(r)
	b, err := s.pln.TareoCSV(r.Context(), sess(r).EmpresaID, anio, mes)
	if err != nil {
		s.serverError(w, err)
		return
	}
	descargar(w, "text/csv; charset=utf-8", fmt.Sprintf("cuadro_horas_%04d%02d.csv", anio, mes), b)
}

func (s *Server) tareoImportar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	anio, mes := periodoPlanilla(r)
	filas, err := archivoSubido(w, r)
	var n int
	var malas []planilla.ErrorFila
	if err == nil {
		n, malas, err = s.pln.ImportarTareos(r.Context(), se.EmpresaID, anio, mes, filas)
	}
	var errs []string
	if msg, ok := msgError(err); ok {
		errs = strings.Split(msg, "; ")
	} else if err != nil {
		s.serverError(w, err)
		return
	}
	if len(malas) > 0 {
		errs = append([]string{"No se importó el cuadro de horas. Corrija estas filas y vuelva a subir el archivo:"}, erroresFilas(malas)...)
	}
	if len(errs) > 0 {
		lista, err := s.pln.Tareos(r.Context(), se.EmpresaID, anio, mes)
		if err != nil {
			s.serverError(w, err)
			return
		}
		s.render(w, r, "planilla_tareo", page{Title: "Cuadro de horas", S: se, Active: "planilla-tareo", Errors: errs,
			Data: map[string]any{"Filas": lista, "Anio": anio, "Mes": mes}})
		return
	}
	setFlash(w, fmt.Sprintf("Cuadro de horas importado: %d trabajadores.", n))
	http.Redirect(w, r, fmt.Sprintf("/planilla/tareo?anio=%d&mes=%d", anio, mes), http.StatusSeeOther)
}

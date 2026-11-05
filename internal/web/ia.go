package web

import (
	"errors"
	"net/http"
	"strings"

	"contabb/internal/ia"
)

// UsarIA enables questions in natural language.
// UsarIA enables the natural-language questions and the help assistant.
func (s *Server) UsarIA(m ia.Modelo) {
	s.ia = ia.New(s.pool, m)
	s.ayudaModelo = m
}

func (s *Server) iaForm(w http.ResponseWriter, r *http.Request) {
	if s.ia == nil {
		http.NotFound(w, r)
		return
	}
	s.render(w, r, "ia", page{Title: "Consultar con IA", S: sess(r), Active: "ia", Data: map[string]any{"Enterprise": sess(r).Plan == "enterprise"}})
}

func (s *Server) iaPreguntar(w http.ResponseWriter, r *http.Request) {
	if s.ia == nil {
		http.NotFound(w, r)
		return
	}
	se := sess(r)
	empresas, err := s.empresas(r.Context(), se)
	if err != nil {
		s.serverError(w, err)
		return
	}
	ids := make([]int, len(empresas))
	for i, e := range empresas {
		ids[i] = e.ID
	}
	pregunta := strings.TrimSpace(r.FormValue("pregunta"))
	c := ia.Contexto{EmpresaID: se.EmpresaID, UsuarioID: se.UsuarioID, Empresas: ids, Anio: se.Anio, Mes: se.Mes, Enterprise: se.Plan == "enterprise"}
	resp, err := s.ia.Preguntar(r.Context(), c, pregunta)
	data := map[string]any{"Pregunta": pregunta, "R": resp, "Enterprise": c.Enterprise}
	var eu ia.ErrUsuario
	switch {
	case errors.As(err, &eu):
		data["Error"] = eu.Error()
	case err != nil:
		data["Error"] = "No se pudo responder: " + err.Error()
	}
	s.render(w, r, "ia", page{Title: "Consultar con IA", S: se, Active: "ia", Data: data})
}

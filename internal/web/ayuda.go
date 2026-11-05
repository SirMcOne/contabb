package web

import (
	"log"
	"net/http"
	"strings"

	"contabb/internal/ayuda"
)

// ayudaIndice lists the manuals; a question (POST) is answered by the
// assistant from them, or with the matching sections when no model is set.
func (s *Server) ayudaIndice(w http.ResponseWriter, r *http.Request) {
	data := map[string]any{"Manuales": s.ayuda.Manuales, "Asistente": s.ayudaModelo != nil}
	if r.Method == http.MethodPost {
		pregunta := strings.TrimSpace(r.FormValue("pregunta"))
		data["Pregunta"] = pregunta
		var modelo ayuda.Modelo
		if s.ayudaModelo != nil {
			modelo = s.ayudaModelo
		}
		resp, err := s.ayuda.Preguntar(r.Context(), modelo, pregunta)
		if err != nil {
			log.Printf("asistente de ayuda: %v", err)
			data["Error"] = "El asistente no respondió; estas son las secciones de los manuales que coinciden con su pregunta."
		}
		data["R"] = resp
	}
	s.render(w, r, "ayuda", page{Title: "Ayuda y manuales", S: sess(r), Active: "ayuda", Data: data})
}

func (s *Server) ayudaManual(w http.ResponseWriter, r *http.Request) {
	m, ok := s.ayuda.Manual(r.PathValue("manual"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	s.render(w, r, "ayuda_manual", page{Title: m.Titulo, S: sess(r), Active: "ayuda", Data: map[string]any{
		"M": m, "Manuales": s.ayuda.Manuales}})
}

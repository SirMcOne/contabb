package web

import (
	"log"
	"net/http"
)

// sitio is the public home page shown to visitors of the main domain.
func (s *Server) sitio(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := s.pages["sitio"].ExecuteTemplate(w, "sitio", nil); err != nil {
		log.Printf("sitio: %v", err)
	}
}

package web

import (
	"net/http"

	"contabb/internal/hotel"
)

// ---- hotel: tablero de limpieza ----

// columnaLimpieza is a column of the housekeeping board: a cleaning state
// and its rooms.
type columnaLimpieza struct {
	Estado, Nombre string
	Habitaciones   []hotel.EstadoHabitacion
}

// hotLimpieza is the housekeeping board: the rooms by cleaning state, with
// who is in, who leaves and who arrives today.
func (s *Server) hotLimpieza(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	habs, err := s.hot.Limpieza(r.Context(), se.EmpresaID)
	if err != nil {
		s.serverError(w, err)
		return
	}
	var cols []columnaLimpieza
	for _, e := range hotel.EstadosLimpieza {
		c := columnaLimpieza{Estado: e, Nombre: hotel.NombreLimpieza[e]}
		for _, h := range habs {
			if h.Estado == e {
				c.Habitaciones = append(c.Habitaciones, h)
			}
		}
		cols = append(cols, c)
	}
	s.render(w, r, "hot_limpieza", page{Title: "Limpieza", S: se, Active: "hot-limpieza", Data: map[string]any{
		"Columnas": cols, "Estados": hotel.EstadosLimpieza, "NombreLimpieza": hotel.NombreLimpieza, "Total": len(habs)}})
}

// hotLimpiezaGuardar changes a room's cleaning state, maid or note.
func (s *Server) hotLimpiezaGuardar(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	err := s.hot.CambiarLimpieza(r.Context(), se.EmpresaID, se.UsuarioID, hotel.CambioLimpieza{Habitacion: atoi(r.FormValue("habitacion"), 0),
		Estado: r.FormValue("estado"), Camarera: r.FormValue("camarera"), Nota: r.FormValue("nota")})
	if err != nil && s.flashError(w, err) {
		return
	}
	if err == nil {
		setFlash(w, "Habitación "+r.FormValue("numero")+": "+hotel.NombreLimpieza[r.FormValue("estado")]+".")
	}
	http.Redirect(w, r, "/hotel/limpieza", http.StatusSeeOther)
}

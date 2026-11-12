package web

import (
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"contabb/internal/contab"
	"contabb/internal/tesoreria"
)

// ---- tesorería: bancos, conciliación y flujo de caja ----

// teBancos lists the cash and bank accounts with their balance and the
// statements imported.
func (s *Server) teBancos(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	cuenta := r.URL.Query().Get("cuenta")
	cuentas, err := s.tes.Cuentas(r.Context(), se.EmpresaID, time.Now())
	if err != nil {
		s.serverError(w, err)
		return
	}
	extractos, err := s.tes.Extractos(r.Context(), se.EmpresaID, cuenta)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "te_bancos", page{Title: "Bancos", S: se, Active: "te-bancos", Data: map[string]any{
		"Cuentas": cuentas, "Extractos": extractos, "Cuenta": cuenta}})
}

// teImportar takes a bank statement pasted or uploaded.
func (s *Server) teImportar(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	var errs []string
	d := map[string]any{"Cuenta": r.FormValue("cuenta"), "Inicial": r.FormValue("saldo_inicial"), "Final": r.FormValue("saldo_final"),
		"Texto": r.FormValue("lineas")}
	if r.Method == http.MethodPost {
		texto, nombre := r.FormValue("lineas"), ""
		if f, h, err := r.FormFile("archivo"); err == nil {
			b, _ := io.ReadAll(io.LimitReader(f, 5<<20))
			f.Close()
			texto, nombre = string(b), h.Filename
		}
		id, err := s.tes.ImportarExtracto(r.Context(), se.EmpresaID, se.UsuarioID, r.FormValue("cuenta"),
			parseMonto(r.FormValue("saldo_inicial")), parseMonto(r.FormValue("saldo_final")), nombre, texto)
		if err == nil {
			n, _ := s.tes.Autoconciliar(r.Context(), se.EmpresaID, se.UsuarioID, id)
			setFlash(w, fmt.Sprintf("Extracto importado; %d movimientos se conciliaron solos.", n))
			http.Redirect(w, r, fmt.Sprintf("/tesoreria/extractos/%d", id), http.StatusSeeOther)
			return
		}
		m, ok := msgError(err)
		if !ok {
			s.serverError(w, err)
			return
		}
		errs = strings.Split(m, "; ")
		d["Texto"] = texto
	}
	cuentas, _ := s.tes.Cuentas(r.Context(), se.EmpresaID, time.Now())
	d["Cuentas"] = cuentas
	s.render(w, r, "te_importar", page{Title: "Importar extracto", S: se, Active: "te-bancos", Errors: errs, Data: d})
}

// filaMovimiento is a statement line with the ledger lines it could match.
type filaMovimiento struct {
	tesoreria.Movimiento
	Candidatas []tesoreria.LineaLibro
}

// teExtracto is the matching desk: the statement's movements, what they
// match, and the ledger lines still pending.
func (s *Server) teExtracto(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	e, err := s.tes.Extracto(r.Context(), se.EmpresaID, idDe(r, "id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	movs, err := s.tes.Movimientos(r.Context(), se.EmpresaID, e.ID)
	if err != nil {
		s.serverError(w, err)
		return
	}
	pend, err := s.tes.LineasPendientes(r.Context(), se.EmpresaID, e)
	if err != nil {
		s.serverError(w, err)
		return
	}
	filas := make([]filaMovimiento, len(movs))
	for i, m := range movs {
		filas[i].Movimiento = m
		if m.Conciliado() {
			continue
		}
		for _, l := range pend {
			if l.Importe == m.Importe {
				filas[i].Candidatas = append(filas[i].Candidatas, l)
			}
		}
	}
	cfg, _ := s.tes.Config(r.Context(), se.EmpresaID)
	centros, _ := s.svc.CentrosCosto(r.Context(), se.EmpresaID)
	s.render(w, r, "te_extracto", page{Title: "Extracto " + e.Cuenta, S: se, Active: "te-bancos", Data: map[string]any{
		"E": e, "Filas": filas, "Pendientes": pend, "Cfg": cfg, "Centros": centros}})
}

func (s *Server) teExtractoAccion(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	id := idDe(r, "id")
	volver := fmt.Sprintf("/tesoreria/extractos/%d", id)
	mov, _ := strconv.ParseInt(r.FormValue("movimiento"), 10, 64)
	ctx := r.Context()
	var err error
	msg := ""
	switch r.PathValue("accion") {
	case "autoconciliar":
		var n int
		n, err = s.tes.Autoconciliar(ctx, se.EmpresaID, se.UsuarioID, id)
		msg = fmt.Sprintf("Se conciliaron %d movimientos.", n)
	case "conciliar":
		comp, sec, _ := strings.Cut(r.FormValue("linea"), "-")
		c, _ := strconv.ParseInt(comp, 10, 64)
		err = s.tes.Conciliar(ctx, se.EmpresaID, se.UsuarioID, mov, c, atoi(sec, 0))
		msg = "Movimiento conciliado."
	case "desconciliar":
		err = s.tes.Desconciliar(ctx, se.EmpresaID, mov)
		msg = "Se deshizo la conciliación."
	case "asiento":
		_, err = s.tes.CrearAsiento(ctx, se.EmpresaID, se.UsuarioID, mov, r.FormValue("contra"), r.FormValue("centro"), r.FormValue("glosa"))
		msg = "Asiento registrado y conciliado."
	case "eliminar":
		err = s.tes.EliminarExtracto(ctx, se.EmpresaID, id)
		msg, volver = "Extracto eliminado.", "/tesoreria"
	default:
		http.NotFound(w, r)
		return
	}
	if err != nil {
		if s.flashError(w, err) {
			return
		}
	} else {
		setFlash(w, msg)
	}
	http.Redirect(w, r, volver, http.StatusSeeOther)
}

// teConciliacion is the reconciliation statement of a bank statement's
// closing date, to print and file.
func (s *Server) teConciliacion(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	c, err := s.tes.Conciliacion(r.Context(), se.EmpresaID, idDe(r, "id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	s.render(w, r, "te_conciliacion", page{Title: "Conciliación bancaria", S: se, Active: "te-bancos", Data: map[string]any{"C": c}})
}

// teFlujo is the cash projection by week or month, with the real flow of
// the last months.
func (s *Server) teFlujo(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	moneda, periodo := r.URL.Query().Get("moneda"), r.URL.Query().Get("periodo")
	f, err := s.tes.Proyeccion(r.Context(), se.EmpresaID, moneda, periodo)
	if err != nil {
		s.serverError(w, err)
		return
	}
	real, err := s.tes.Real(r.Context(), se.EmpresaID, f.Moneda, time.Now())
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "te_flujo", page{Title: "Flujo de caja", S: se, Active: "te-flujo", Data: map[string]any{"F": f, "Real": real}})
}

func (s *Server) tePartidas(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	var errs []string
	if r.Method == http.MethodPost {
		p := tesoreria.Partida{Fecha: fechaDe(r, "fecha"), Concepto: r.FormValue("concepto"), Tipo: r.FormValue("tipo"),
			Importe: parseMonto(r.FormValue("importe")), Moneda: r.FormValue("moneda"), Mensual: r.FormValue("mensual") == "on",
			Hasta: fechaDe(r, "hasta")}
		err := s.tes.GuardarPartida(r.Context(), se.EmpresaID, p)
		if err == nil {
			setFlash(w, "Partida registrada.")
			http.Redirect(w, r, "/tesoreria/partidas", http.StatusSeeOther)
			return
		}
		m, ok := msgError(err)
		if !ok {
			s.serverError(w, err)
			return
		}
		errs = strings.Split(m, "; ")
	}
	list, err := s.tes.Partidas(r.Context(), se.EmpresaID)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "te_partidas", page{Title: "Partidas del flujo", S: se, Active: "te-partidas", Errors: errs, Data: map[string]any{
		"Lista": list, "Hoy": time.Now()}})
}

func (s *Server) tePartidaEliminar(w http.ResponseWriter, r *http.Request) {
	if err := s.tes.EliminarPartida(r.Context(), sess(r).EmpresaID, idDe(r, "id")); err != nil {
		s.serverError(w, err)
		return
	}
	setFlash(w, "Partida eliminada.")
	http.Redirect(w, r, "/tesoreria/partidas", http.StatusSeeOther)
}

func (s *Server) teConfig(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	if r.Method == http.MethodPost {
		if err := s.tes.GuardarConfig(r.Context(), se.EmpresaID, tesoreria.Config{Subdiario: r.FormValue("subdiario")}); err != nil {
			if s.flashError(w, err) {
				return
			}
		} else {
			setFlash(w, "Configuración guardada.")
		}
		http.Redirect(w, r, "/tesoreria/config", http.StatusSeeOther)
		return
	}
	cfg, err := s.tes.Config(r.Context(), se.EmpresaID)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "te_config", page{Title: "Configuración de tesorería", S: se, Active: "te-config", Data: map[string]any{
		"Cfg": cfg, "Subdiarios": s.tabla(r, contab.TablaSubdiarios)}})
}

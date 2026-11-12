package web

import (
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"contabb/internal/money"
	"contabb/internal/presupuesto"
)

// ---- presupuestos ----

func (s *Server) prLista(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	list, err := s.pre.Lista(r.Context(), se.EmpresaID, 0)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "pr_lista", page{Title: "Presupuestos", S: se, Active: "pr-lista", Data: map[string]any{"Lista": list, "Anio": se.Anio}})
}

func (s *Server) prCrear(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	var errs []string
	b := presupuesto.Base{Origen: r.FormValue("origen"), Anio: atoi(r.FormValue("anio_base"), 0)}
	b.Presupuesto, _ = strconv.ParseInt(r.FormValue("copia"), 10, 64)
	b.Ajuste = leerRate(&errs, "ajuste", strings.TrimSuffix(strings.TrimSpace(r.FormValue("ajuste")), "%"))
	if len(errs) > 0 {
		setFlash(w, strings.Join(errs, "; "))
		http.Redirect(w, r, "/presupuestos", http.StatusSeeOther)
		return
	}
	id, err := s.pre.Crear(r.Context(), se.EmpresaID, atoi(r.FormValue("anio"), 0), r.FormValue("nombre"), b)
	if err != nil {
		if s.flashError(w, err) {
			return
		}
		http.Redirect(w, r, "/presupuestos", http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/presupuestos/%d", id), http.StatusSeeOther)
}

// filasNuevas is how many empty rows the grid offers to add lines.
const filasNuevas = 5

func (s *Server) prVer(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	p, err := s.pre.Presupuesto(r.Context(), se.EmpresaID, idDe(r, "id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	lineas, err := s.pre.Lineas(r.Context(), se.EmpresaID, p.ID)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.renderPresupuesto(w, r, p, lineas, nil)
}

func (s *Server) renderPresupuesto(w http.ResponseWriter, r *http.Request, p presupuesto.Presupuesto, lineas []presupuesto.Linea, errs []string) {
	se := sess(r)
	var total [12]money.Amount
	for _, l := range lineas {
		for m, v := range l.Meses {
			if l.Ingreso() {
				v = -v
			}
			total[m] += v
		}
	}
	if p.Borrador() {
		lineas = append(lineas, make([]presupuesto.Linea, filasNuevas)...)
	}
	centros, _ := s.svc.CentrosCosto(r.Context(), se.EmpresaID)
	s.render(w, r, "pr_presupuesto", page{Title: p.Nombre, S: se, Active: "pr-lista", Errors: errs, Data: map[string]any{
		"P": p, "Lineas": lineas, "Total": total, "Centros": centros}})
}

func (s *Server) prAccion(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	id := idDe(r, "id")
	ctx := r.Context()
	volver := fmt.Sprintf("/presupuestos/%d", id)
	var err error
	msg := ""
	accion := r.PathValue("accion")
	if (accion == "aprobar" || accion == "reabrir") && !se.Puede("presupuestos_aprobar") {
		http.Error(w, "No tiene permiso para aprobar presupuestos.", http.StatusForbidden)
		return
	}
	switch accion {
	case "guardar":
		r.ParseForm()
		var lineas []presupuesto.Linea
		for i := range r.Form["cuenta"] {
			l := presupuesto.Linea{Cuenta: formCol(r, "cuenta", i), Centro: formCol(r, "centro", i)}
			anual := parseMonto(formCol(r, "anual", i))
			for m := 0; m < 12; m++ {
				l.Meses[m] = parseMonto(formCol(r, fmt.Sprintf("m%d", m+1), i))
			}
			// a yearly amount on a row without months is spread evenly
			if l.Total() == 0 && anual != 0 {
				l.Meses = presupuesto.Repartir(anual)
			}
			lineas = append(lineas, l)
		}
		if err := s.pre.Guardar(ctx, se.EmpresaID, id, lineas); err != nil {
			m, ok := msgError(err)
			if !ok {
				s.serverError(w, err)
				return
			}
			p, perr := s.pre.Presupuesto(ctx, se.EmpresaID, id)
			if perr != nil {
				http.NotFound(w, r)
				return
			}
			// keep what was typed, with the errors
			for len(lineas) > 0 && lineas[len(lineas)-1].Cuenta == "" && lineas[len(lineas)-1].Total() == 0 {
				lineas = lineas[:len(lineas)-1]
			}
			s.renderPresupuesto(w, r, p, lineas, strings.Split(m, "; "))
			return
		}
		msg = "Presupuesto guardado."
	case "importar":
		texto := r.FormValue("lineas")
		if f, _, ferr := r.FormFile("archivo"); ferr == nil {
			b, _ := io.ReadAll(io.LimitReader(f, 5<<20))
			f.Close()
			texto = string(b)
		}
		var n int
		n, err = s.pre.Importar(ctx, se.EmpresaID, id, texto)
		msg = fmt.Sprintf("Se importaron %d líneas.", n)
	case "aprobar":
		err = s.pre.Aprobar(ctx, se.EmpresaID, se.UsuarioID, id)
		msg = "Presupuesto aprobado: es el que se compara con lo ejecutado."
	case "reabrir":
		err = s.pre.Reabrir(ctx, se.EmpresaID, id)
		msg = "El presupuesto volvió a borrador."
	case "eliminar":
		err = s.pre.Eliminar(ctx, se.EmpresaID, id)
		msg, volver = "Presupuesto eliminado.", "/presupuestos"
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

// prEjecucion compares a budget with what was posted.
func (s *Server) prEjecucion(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	q := r.URL.Query()
	list, err := s.pre.Lista(r.Context(), se.EmpresaID, 0)
	if err != nil {
		s.serverError(w, err)
		return
	}
	id, _ := strconv.ParseInt(q.Get("id"), 10, 64)
	if id == 0 {
		id, _ = s.pre.Aprobado(r.Context(), se.EmpresaID, se.Anio)
	}
	if id == 0 && len(list) > 0 {
		id = list[0].ID
	}
	d := map[string]any{"Lista": list}
	if id != 0 {
		hasta := se.Mes
		if hasta == 0 {
			hasta = 12
		}
		f := presupuesto.Filtro{Desde: atoi(q.Get("desde"), 1), Hasta: atoi(q.Get("hasta"), hasta), Centro: q.Get("centro"),
			PorCentro: q.Get("por") == "centro"}
		e, err := s.pre.Ejecucion(r.Context(), se.EmpresaID, id, f)
		if err != nil {
			if s.flashError(w, err) {
				return
			}
			http.Redirect(w, r, "/presupuestos", http.StatusSeeOther)
			return
		}
		d["E"] = e
	}
	centros, _ := s.svc.CentrosCosto(r.Context(), se.EmpresaID)
	d["Centros"] = centros
	s.render(w, r, "pr_ejecucion", page{Title: "Ejecución presupuestal", S: se, Active: "pr-ejecucion", Data: d})
}

package web

import (
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"contabb/internal/asistencia"
	"contabb/internal/contab"
)

// ---- control de asistencia ----

func hoyAsistencia() time.Time {
	t := time.Now().In(asistencia.Peru)
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

// mesAsistencia is the session's month (this month when the whole year is chosen).
func mesAsistencia(se *session) (int, int) {
	if se.Mes == 0 {
		h := hoyAsistencia()
		if h.Year() == se.Anio {
			return se.Anio, int(h.Month())
		}
		return se.Anio, 12
	}
	return se.Anio, se.Mes
}

// filaPanel is a worker's line on the day's panel.
type filaPanel struct {
	asistencia.Trabajador
	Dia asistencia.Dia
}

// asPanel shows a day: who came in, who is late, who is absent.
func (s *Server) asPanel(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	fecha := fechaDe(r, "fecha")
	if fecha.IsZero() {
		fecha = hoyAsistencia()
	}
	area := r.URL.Query().Get("area")
	ts, err := s.asi.Trabajadores(r.Context(), se.EmpresaID, fecha, area)
	if err != nil {
		s.serverError(w, err)
		return
	}
	var filas []filaPanel
	cuenta := map[string]int{}
	for _, t := range ts {
		dias, err := s.asi.Calcular(r.Context(), se.EmpresaID, t.ID, fecha, fecha)
		if err != nil {
			s.serverError(w, err)
			return
		}
		d := dias[0]
		if fecha.Equal(hoyAsistencia()) && d.Estado == asistencia.Falta {
			d.Estado = "por_llegar" // the day is not over
		}
		cuenta[d.Estado]++
		filas = append(filas, filaPanel{t, d})
	}
	centros, _ := s.svc.CentrosCosto(r.Context(), se.EmpresaID)
	pendientes, _ := s.asi.Solicitudes(r.Context(), se.EmpresaID, "pendiente", 0)
	s.render(w, r, "as_panel", page{Title: "Asistencia", S: se, Active: "as-panel", Data: map[string]any{
		"Filas": filas, "Fecha": fecha, "Cuenta": cuenta, "Area": area, "Areas": centros, "Pendientes": len(pendientes),
		"Anterior": fecha.AddDate(0, 0, -1), "Siguiente": fecha.AddDate(0, 0, 1)}})
}

// asTrabajador is a worker's month: the register of attendance with the
// marks, and what can be done on them.
func (s *Server) asTrabajador(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	id := idDe(r, "id")
	t, err := s.asi.Trabajador(r.Context(), se.EmpresaID, id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	anio, mes := mesAsistencia(se)
	desde := time.Date(anio, time.Month(mes), 1, 0, 0, 0, 0, time.UTC)
	hasta := desde.AddDate(0, 1, -1)
	dias, err := s.asi.Calcular(r.Context(), se.EmpresaID, id, desde, hasta)
	if err != nil {
		s.serverError(w, err)
		return
	}
	marcas, _ := s.asi.Marcas(r.Context(), se.EmpresaID, id, desde, hasta)
	horarios, _ := s.asi.Horarios(r.Context(), se.EmpresaID)
	sols, _ := s.asi.Solicitudes(r.Context(), se.EmpresaID, "", id)
	cfg, _ := s.fac.Config(r.Context(), se.EmpresaID)
	s.render(w, r, "as_trabajador", page{Title: "Asistencia · " + t.Nombre, S: se, Active: "as-panel", Data: map[string]any{
		"T": t, "Dias": dias, "Marcas": marcas, "Horarios": horarios, "Solicitudes": sols, "Desde": desde, "Mes": mes, "Anio": anio,
		"C": cfg, "Hoy": hoyAsistencia()}})
}

// asTrabajadorAccion registers a manual mark, voids one, sets the PIN or
// the schedule of a worker.
func (s *Server) asTrabajadorAccion(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	id := idDe(r, "id")
	ctx := r.Context()
	var err error
	msg := ""
	switch r.PathValue("accion") {
	case "marca":
		var mom time.Time
		if mom, err = time.ParseInLocation("2006-01-02 15:04", r.FormValue("fecha")+" "+r.FormValue("hora"), asistencia.Peru); err != nil {
			err = contab.ValidationError{"indique la fecha y la hora"}
			break
		}
		_, err = s.asi.Marcar(ctx, se.EmpresaID, id, asistencia.NuevaMarca{Momento: mom, Tipo: r.FormValue("tipo"), Origen: asistencia.Manual,
			Motivo: r.FormValue("motivo"), Usuario: se.UsuarioID, IP: ipCliente(r)})
		msg = "Marcación registrada."
	case "anular":
		err, msg = s.asi.AnularMarca(ctx, se.EmpresaID, se.UsuarioID, int64(atoi(r.FormValue("marca"), 0)), r.FormValue("motivo")),
			"Marcación anulada; el registro la conserva."
	case "pin":
		err, msg = s.asi.FijarPIN(ctx, se.EmpresaID, id, r.FormValue("pin")), "PIN actualizado: entrégueselo al trabajador."
	case "horario":
		err, msg = s.asi.AsignarHorario(ctx, se.EmpresaID, int64(atoi(r.FormValue("horario"), 0)), []int64{id}), "Horario asignado."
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
	http.Redirect(w, r, "/asistencia/trabajadores/"+strconv.FormatInt(id, 10), http.StatusSeeOther)
}

// ipCliente is the client's address, behind the proxy.
func ipCliente(r *http.Request) string {
	if f := r.Header.Get("X-Forwarded-For"); f != "" {
		return strings.TrimSpace(strings.Split(f, ",")[0])
	}
	return r.RemoteAddr
}

func (s *Server) asFoto(w http.ResponseWriter, r *http.Request) {
	b, err := s.asi.Foto(r.Context(), sess(r).EmpresaID, idDe(r, "id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", http.DetectContentType(b))
	w.Header().Set("Cache-Control", "private, no-store")
	w.Write(b)
}

// ---- horarios ----

func (s *Server) asHorarios(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	list, err := s.asi.Horarios(r.Context(), se.EmpresaID)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "as_horarios", page{Title: "Horarios", S: se, Active: "as-horarios", Data: map[string]any{"Lista": list,
		"Abrev": []string{"Lu", "Ma", "Mi", "Ju", "Vi", "Sá", "Do"}}})
}

func (s *Server) asHorario(w http.ResponseWriter, r *http.Request) {
	h := asistencia.Horario{Refrigerio: 60, Activo: true}
	for i := 0; i < 5; i++ {
		h.Dias[i] = &asistencia.Turno{Entrada: "08:00", Salida: "17:00"}
	}
	if id := idDe(r, "id"); id != 0 {
		var err error
		if h, err = s.asi.Horario(r.Context(), sess(r).EmpresaID, id); err != nil {
			http.NotFound(w, r)
			return
		}
	}
	s.renderAsHorario(w, r, h, nil)
}

func (s *Server) renderAsHorario(w http.ResponseWriter, r *http.Request, h asistencia.Horario, errs []string) {
	se := sess(r)
	ts, _ := s.asi.Trabajadores(r.Context(), se.EmpresaID, hoyAsistencia(), "")
	s.render(w, r, "as_horario", page{Title: "Horario", S: se, Active: "as-horarios", Errors: errs, Data: map[string]any{
		"H": h, "Dias": asistencia.DiasSemana, "Trabajadores": ts}})
}

func (s *Server) asHorarioGuardar(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	h := asistencia.Horario{ID: int64(atoi(r.FormValue("id"), 0)), Codigo: r.FormValue("codigo"), Nombre: r.FormValue("nombre"),
		Refrigerio: atoi(r.FormValue("refrigerio"), -1), Activo: r.FormValue("activo") == "on"}
	for i := 0; i < 7; i++ {
		if r.FormValue(fmt.Sprintf("labora_%d", i)) == "on" {
			h.Dias[i] = &asistencia.Turno{Entrada: r.FormValue(fmt.Sprintf("entrada_%d", i)), Salida: r.FormValue(fmt.Sprintf("salida_%d", i))}
		}
	}
	id, err := s.asi.GuardarHorario(r.Context(), se.EmpresaID, h)
	if err == nil {
		var ts []int64
		for _, v := range r.PostForm["trabajador"] {
			ts = append(ts, int64(atoi(v, 0)))
		}
		if len(ts) > 0 {
			err = s.asi.AsignarHorario(r.Context(), se.EmpresaID, id, ts)
		}
	}
	if err != nil {
		if m, ok := msgError(err); ok {
			s.renderAsHorario(w, r, h, strings.Split(m, "; "))
			return
		}
		s.serverError(w, err)
		return
	}
	setFlash(w, "Horario guardado.")
	http.Redirect(w, r, "/asistencia/horarios/"+strconv.FormatInt(id, 10), http.StatusSeeOther)
}

// ---- solicitudes ----

func (s *Server) asSolicitudes(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	estado := r.URL.Query().Get("estado")
	if _, ok := r.URL.Query()["estado"]; !ok {
		estado = "pendiente"
	}
	list, err := s.asi.Solicitudes(r.Context(), se.EmpresaID, estado, 0)
	if err != nil {
		s.serverError(w, err)
		return
	}
	ts, _ := s.asi.Trabajadores(r.Context(), se.EmpresaID, hoyAsistencia(), "")
	s.render(w, r, "as_solicitudes", page{Title: "Solicitudes de asistencia", S: se, Active: "as-sol", Data: map[string]any{
		"Lista": list, "Estado": estado, "Tipos": asistencia.TiposSolicitud, "Trabajadores": ts, "Hoy": hoyAsistencia()}})
}

func (s *Server) asSolicitudCrear(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	x := asistencia.Solicitud{TrabajadorID: int64(atoi(r.FormValue("trabajador"), 0)), Tipo: r.FormValue("tipo"), Desde: fechaDe(r, "desde"),
		Hasta: fechaDe(r, "hasta"), HoraDesde: r.FormValue("hora_desde"), HoraHasta: r.FormValue("hora_hasta"), MarcaTipo: r.FormValue("marca_tipo"),
		Motivo: r.FormValue("motivo")}
	var archivo []byte
	nombre := ""
	if f, h, err := r.FormFile("archivo"); err == nil {
		archivo, _ = io.ReadAll(io.LimitReader(f, 5<<20+1))
		f.Close()
		nombre = h.Filename
	}
	if _, err := s.asi.NuevaSolicitud(r.Context(), se.EmpresaID, se.UsuarioID, x, archivo, nombre); err != nil {
		if s.flashError(w, err) {
			return
		}
	} else {
		setFlash(w, "Solicitud registrada: queda pendiente de aprobación.")
	}
	http.Redirect(w, r, "/asistencia/solicitudes", http.StatusSeeOther)
}

func (s *Server) asSolicitudRevisar(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	aprobar := r.FormValue("decision") == "aprobar"
	msg := "Solicitud rechazada."
	if aprobar {
		msg = "Solicitud aprobada."
	}
	if err := s.asi.Revisar(r.Context(), se.EmpresaID, se.UsuarioID, idDe(r, "id"), aprobar, r.FormValue("nota")); err != nil {
		if s.flashError(w, err) {
			return
		}
	} else {
		setFlash(w, msg)
	}
	http.Redirect(w, r, "/asistencia/solicitudes", http.StatusSeeOther)
}

func (s *Server) asSolicitudArchivo(w http.ResponseWriter, r *http.Request) {
	b, nombre, tipo, err := s.asi.ArchivoSolicitud(r.Context(), sess(r).EmpresaID, idDe(r, "id"), 0)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	servirArchivo(w, b, nombre, tipo)
}

// servirArchivo sends an uploaded file, shown inline when it is an image
// or a PDF, in a sandbox.
func servirArchivo(w http.ResponseWriter, b []byte, nombre, tipo string) {
	disp := "attachment"
	if strings.HasPrefix(tipo, "image/") || tipo == "application/pdf" {
		disp = "inline"
	}
	w.Header().Set("Content-Type", tipo)
	w.Header().Set("Content-Disposition", fmt.Sprintf("%s; filename=%q", disp, nombre))
	w.Header().Set("Content-Security-Policy", "default-src 'none'; img-src 'self'; style-src 'unsafe-inline'; sandbox")
	w.Write(b)
}

// ---- horas extra y mes ----

func (s *Server) asExtras(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	anio, mes := mesAsistencia(se)
	list, err := s.asi.ExtrasDelMes(r.Context(), se.EmpresaID, anio, mes)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "as_extras", page{Title: "Horas extra", S: se, Active: "as-extras", Data: map[string]any{"Lista": list, "Mes": mes,
		"Anio": anio}})
}

func (s *Server) asExtraAprobar(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	if err := s.asi.AprobarExtra(r.Context(), se.EmpresaID, se.UsuarioID, int64(atoi(r.FormValue("trabajador"), 0)), fechaDe(r, "fecha"),
		atoi(r.FormValue("minutos"), -1), r.FormValue("nota")); err != nil {
		if s.flashError(w, err) {
			return
		}
	} else {
		setFlash(w, "Horas extra registradas.")
	}
	http.Redirect(w, r, "/asistencia/extras", http.StatusSeeOther)
}

func (s *Server) asMes(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	anio, mes := mesAsistencia(se)
	list, err := s.asi.ResumenMes(r.Context(), se.EmpresaID, anio, mes)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "as_mes", page{Title: "Asistencia del mes", S: se, Active: "as-mes", Data: map[string]any{"Lista": list, "Mes": mes,
		"Anio": anio}})
}

func (s *Server) asMesPlanilla(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	anio, mes := mesAsistencia(se)
	n, err := s.asi.PasarAPlanilla(r.Context(), se.EmpresaID, anio, mes)
	if err != nil {
		if m, ok := msgError(err); ok {
			setFlash(w, m)
		} else {
			setFlash(w, err.Error())
		}
	} else {
		setFlash(w, fmt.Sprintf("Cuadro de horas actualizado con la asistencia de %d trabajadores. Revíselo antes de calcular la planilla.", n))
	}
	http.Redirect(w, r, "/asistencia/mes", http.StatusSeeOther)
}

// ---- importar, configuración y quiosco ----

func (s *Server) asImportar(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	var errs []string
	texto := ""
	if r.Method == http.MethodPost {
		texto = r.FormValue("lineas")
		if f, _, err := r.FormFile("archivo"); err == nil {
			b, _ := io.ReadAll(io.LimitReader(f, 5<<20))
			f.Close()
			texto = string(b)
		}
		n, rep, err := s.asi.ImportarReloj(r.Context(), se.EmpresaID, texto)
		if err == nil {
			setFlash(w, fmt.Sprintf("Se importaron %d marcaciones (%d ya estaban).", n, rep))
			http.Redirect(w, r, "/asistencia", http.StatusSeeOther)
			return
		}
		m, ok := msgError(err)
		if !ok {
			m = err.Error()
		}
		errs = strings.Split(m, "; ")
	}
	s.render(w, r, "as_importar", page{Title: "Importar marcaciones", S: se, Active: "as-importar", Errors: errs,
		Data: map[string]any{"Texto": texto}})
}

func (s *Server) asConfig(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	if r.Method == http.MethodPost {
		c := asistencia.Config{Tolerancia: atoi(r.FormValue("tolerancia"), -1), MarcacionPortal: r.FormValue("portal") == "on",
			ExigirUbicacion: r.FormValue("ubicacion") == "on", Radio: atoi(r.FormValue("radio"), 0), ExigirFoto: r.FormValue("foto") == "on"}
		if lat, err := strconv.ParseFloat(strings.TrimSpace(r.FormValue("latitud")), 64); err == nil {
			c.Latitud = &lat
		}
		if lon, err := strconv.ParseFloat(strings.TrimSpace(r.FormValue("longitud")), 64); err == nil {
			c.Longitud = &lon
		}
		if err := s.asi.GuardarConfig(r.Context(), se.EmpresaID, c); err != nil {
			if s.flashError(w, err) {
				return
			}
		} else {
			setFlash(w, "Configuración guardada.")
		}
		http.Redirect(w, r, "/asistencia/config", http.StatusSeeOther)
		return
	}
	cfg, err := s.asi.Config(r.Context(), se.EmpresaID)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "as_config", page{Title: "Configuración de asistencia", S: se, Active: "as-config", Data: map[string]any{
		"C": cfg, "Portal": enlacePortal(r)}})
}

// enlacePortal is the address of the workers' portal.
func enlacePortal(r *http.Request) string {
	esquema := "https"
	if r.TLS == nil && (strings.HasPrefix(r.Host, "localhost") || strings.HasPrefix(r.Host, "127.0.0.1")) {
		esquema = "http"
	}
	return esquema + "://" + r.Host + "/t"
}

// asQuiosco is a shared device where workers mark with their document and PIN.
func (s *Server) asQuiosco(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	var errs []string
	hecho := ""
	if r.Method == http.MethodPost {
		t, _, err := s.asi.VerificarPIN(r.Context(), se.EmpresaID, r.FormValue("documento"), r.FormValue("pin"))
		if err == nil {
			var foto []byte
			if f, _, ferr := r.FormFile("foto"); ferr == nil {
				foto, _ = io.ReadAll(io.LimitReader(f, 3<<20+1))
				f.Close()
			}
			var m asistencia.Marca
			if m, err = s.asi.Marcar(r.Context(), se.EmpresaID, t.ID, asistencia.NuevaMarca{Origen: asistencia.Quiosco, Foto: foto,
				IP: ipCliente(r)}); err == nil {
				hecho = fmt.Sprintf("%s: %s registrada a las %s.", t.Nombre, m.Tipo, m.Hora())
			}
		}
		if err != nil {
			m, ok := msgError(err)
			if !ok {
				s.serverError(w, err)
				return
			}
			errs = strings.Split(m, "; ")
		}
	}
	s.render(w, r, "as_quiosco", page{Title: "Quiosco de marcación", S: se, Active: "as-quiosco", Errors: errs, Flash: hecho,
		Data: map[string]any{"Hora": time.Now().In(asistencia.Peru)}})
}

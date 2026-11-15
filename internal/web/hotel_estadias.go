package web

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"contabb/internal/hotel"
	"contabb/internal/pos"
)

// ---- hotel: recepción, check-in y folio ----

// filasHuesped is how many guests the check-in form offers.
const filasHuesped = 3

// hotRecepcion is the front desk's day: arrivals due, guests in house,
// departures due and the last hotel day closed.
func (s *Server) hotRecepcion(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	ctx := r.Context()
	hoy := hotel.Hoy()
	llegadas, err := s.hot.Llegadas(ctx, se.EmpresaID, hoy)
	if err != nil {
		s.serverError(w, err)
		return
	}
	enCasa, err := s.hot.EnCasa(ctx, se.EmpresaID)
	if err != nil {
		s.serverError(w, err)
		return
	}
	var salidas []hotel.Estadia
	for _, e := range enCasa {
		if !e.SalidaPrevista.After(hoy) {
			salidas = append(salidas, e)
		}
	}
	ultimo, _ := s.hot.UltimoDia(ctx, se.EmpresaID)
	// the day to close: the one after the last closed, or yesterday
	cerrar := hoy.AddDate(0, 0, -1)
	if ultimo != nil && !ultimo.Fecha.Before(cerrar) {
		cerrar = ultimo.Fecha.AddDate(0, 0, 1)
	}
	s.render(w, r, "hot_recepcion", page{Title: "Recepción", S: se, Active: "hot-recepcion", Data: map[string]any{
		"Hoy": hoy, "Llegadas": llegadas, "EnCasa": enCasa, "Salidas": salidas, "Ultimo": ultimo, "Cerrar": cerrar,
		"NombreEstado": hotel.NombreEstado}})
}

// hotCheckin is the check-in form of a booking's room (?reserva=&linea=) or
// of a guest with no booking.
func (s *Server) hotCheckin(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	in := hotel.Entrada{SalidaPrevista: hotel.Hoy().AddDate(0, 0, 1)}
	in.ReservaID, _ = strconv.ParseInt(r.URL.Query().Get("reserva"), 10, 64)
	in.Linea = atoi(r.URL.Query().Get("linea"), 0)
	in.HabitacionID = atoi(r.URL.Query().Get("habitacion"), 0)
	s.renderCheckin(w, r, in, nil)
}

func (s *Server) renderCheckin(w http.ResponseWriter, r *http.Request, in hotel.Entrada, errs []string) {
	se := sess(r)
	ctx := r.Context()
	var res hotel.Reserva
	var linea hotel.LineaReserva
	if in.ReservaID != 0 {
		var err error
		if res, err = s.hot.Reserva(ctx, se.EmpresaID, in.ReservaID); err != nil {
			http.NotFound(w, r)
			return
		}
		for _, l := range res.Lineas {
			if l.Linea == in.Linea {
				linea = l
			}
		}
		if in.HabitacionID == 0 {
			in.HabitacionID = linea.HabitacionID
		}
		// a booking under a DNI: its customer is likely the guest
		if len(in.Huespedes) == 0 && len(res.ClienteDoc) == 8 {
			in.Huespedes = []hotel.Huesped{{TipoDoc: "1", NumeroDoc: res.ClienteDoc, Nombres: res.ClienteNombre}}
		}
	}
	habs, _ := s.hot.Habitaciones(ctx, se.EmpresaID, true)
	enCasa, _ := s.hot.EnCasa(ctx, se.EmpresaID)
	ocupada := map[int]bool{}
	for _, e := range enCasa {
		ocupada[e.HabitacionID] = true
	}
	var libres []hotel.Habitacion
	for _, h := range habs {
		if !ocupada[h.ID] && !h.Bloqueada(hotel.Hoy()) && (linea.TipoID == 0 || h.TipoID == linea.TipoID) {
			libres = append(libres, h)
		}
	}
	for len(in.Huespedes) < filasHuesped {
		in.Huespedes = append(in.Huespedes, hotel.Huesped{TipoDoc: "1"})
	}
	s.render(w, r, "hot_checkin", page{Title: "Check-in", S: se, Active: "hot-recepcion", Errors: errs, Data: map[string]any{
		"E": in, "R": res, "L": linea, "Habitaciones": libres, "TiposDoc": hotel.TiposDoc, "NombreLimpieza": hotel.NombreLimpieza,
		"Paises": hotel.Paises, "Regiones": hotel.Regiones, "Motivos": hotel.MotivosT1}})
}

// fechaCol reads the i-th date of a repeated form field.
func fechaCol(r *http.Request, k string, i int) *time.Time {
	if d := parseDate(formCol(r, k, i)); !d.IsZero() {
		return &d
	}
	return nil
}

// hotCheckinGuardar opens the stay from the check-in form.
func (s *Server) hotCheckinGuardar(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	r.ParseForm()
	in := hotel.Entrada{Linea: atoi(r.FormValue("linea"), 0), HabitacionID: atoi(r.FormValue("habitacion"), 0), SalidaPrevista: fechaDe(r, "salida"),
		Precio: parseMonto(r.FormValue("precio")), ClienteDoc: r.FormValue("cliente_doc"), ClienteNombre: r.FormValue("cliente_nombre"),
		Observaciones: r.FormValue("observaciones")}
	in.ReservaID, _ = strconv.ParseInt(r.FormValue("reserva"), 10, 64)
	for i := range r.Form["h_numero"] {
		in.Huespedes = append(in.Huespedes, hotel.Huesped{TipoDoc: formCol(r, "h_tipo", i), NumeroDoc: formCol(r, "h_numero", i),
			Nombres: formCol(r, "h_nombres", i), Apellidos: formCol(r, "h_apellidos", i), Nacionalidad: formCol(r, "h_nacionalidad", i),
			PaisResidencia: formCol(r, "h_pais", i), FechaNacimiento: fechaCol(r, "h_nacimiento", i), Sexo: formCol(r, "h_sexo", i),
			Telefono: formCol(r, "h_telefono", i), Correo: formCol(r, "h_correo", i), Procedencia: formCol(r, "h_procedencia", i),
			Profesion: formCol(r, "h_profesion", i), MotivoViaje: formCol(r, "h_motivo", i), TarjetaAndina: formCol(r, "h_tarjeta", i),
			IngresoPais: fechaCol(r, "h_ingreso", i)})
	}
	id, err := s.hot.CheckIn(r.Context(), se.EmpresaID, se.UsuarioID, in, se.Puede("hotel_sobreventa"))
	if err != nil {
		m, ok := msgError(err)
		if !ok {
			s.serverError(w, err)
			return
		}
		s.renderCheckin(w, r, in, strings.Split(m, "; "))
		return
	}
	setFlash(w, "Check-in registrado.")
	http.Redirect(w, r, fmt.Sprintf("/hotel/estadias/%d", id), http.StatusSeeOther)
}

// hotEstadia is a stay's folio: its guests, its charges and what to add.
func (s *Server) hotEstadia(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	e, err := s.hot.Estadia(r.Context(), se.EmpresaID, idDe(r, "id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	adelantos, _ := s.hot.AdelantosEstadia(r.Context(), se.EmpresaID, e)
	porAplicar, _ := hotel.PorAplicar(adelantos)
	tc, errTC := s.fac.TipoCambioComercial(r.Context(), se.EmpresaID, hoy())
	s.render(w, r, "hot_estadia", page{Title: "Estadía " + e.Codigo(), S: se, Active: "hot-recepcion", Data: map[string]any{
		"E": e, "NombreConcepto": hotel.NombreConcepto, "Anular": se.Puede("hotel_anular"), "Adelantos": adelantos, "PorAplicar": porAplicar,
		"Medios": pos.Medios, "NombreMedio": pos.NombreMedio, "TC": tc, "ConTC": errTC == nil, "Paises": hotel.Paises, "Regiones": hotel.Regiones, "Motivos": hotel.MotivosT1}})
}

// hotEstadiaAccion adds a charge to a folio, voids one or receives a
// deposit at the reception till.
func (s *Server) hotEstadiaAccion(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	id := idDe(r, "id")
	var err error
	msg := ""
	switch r.PathValue("accion") {
	case "cargo":
		_, err = s.hot.AgregarCargo(r.Context(), se.EmpresaID, se.UsuarioID, id, hotel.NuevoCargo{Producto: r.FormValue("producto"),
			Cantidad: r.FormValue("cantidad"), Precio: parseMonto(r.FormValue("precio")), Concepto: r.FormValue("concepto"),
			Descripcion: r.FormValue("descripcion"), Folio: r.FormValue("folio")})
		msg = "Cargo agregado."
	case "huesped":
		var ingreso *time.Time
		if f := fechaDe(r, "ingreso_pais"); !f.IsZero() {
			ingreso = &f
		}
		err = s.hot.ActualizarHuesped(r.Context(), se.EmpresaID, hotel.Huesped{ID: atoi(r.FormValue("huesped"), 0),
			Nacionalidad: r.FormValue("nacionalidad"), PaisResidencia: r.FormValue("pais"), Procedencia: r.FormValue("procedencia"),
			MotivoViaje: r.FormValue("motivo"), TarjetaAndina: r.FormValue("tarjeta"), IngresoPais: ingreso})
		msg = "Datos del huésped guardados."
	case "mover":
		cargo, _ := strconv.ParseInt(r.FormValue("cargo"), 10, 64)
		var folio string
		folio, err = s.hot.MoverCargo(r.Context(), se.EmpresaID, cargo)
		msg = "Cargo pasado al folio " + folio + "."
	case "anular":
		cargo, _ := strconv.ParseInt(r.FormValue("cargo"), 10, 64)
		err = s.hot.AnularCargo(r.Context(), se.EmpresaID, se.UsuarioID, cargo, r.FormValue("motivo"), se.Puede("hotel_anular"))
		msg = "Cargo anulado."
	case "adelanto":
		moneda, importe, pagos := s.pagoAdelanto(r)
		var res pos.Resultado
		res, err = s.hot.CobrarAdelanto(r.Context(), se.EmpresaID, se.UsuarioID, 0, id, moneda, importe, pagos)
		msg = s.mensajeAdelanto(r, res)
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
	http.Redirect(w, r, fmt.Sprintf("/hotel/estadias/%d", id), http.StatusSeeOther)
}

// hotCerrarDia closes a hotel day: the nights are charged and the bookings
// that did not come are marked.
func (s *Server) hotCerrarDia(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	d, err := s.hot.CerrarDia(r.Context(), se.EmpresaID, se.UsuarioID, fechaDe(r, "fecha"))
	if err != nil {
		if s.flashError(w, err) {
			return
		}
	} else {
		setFlash(w, fmt.Sprintf("Día %s cerrado: %d noches cargadas, %d reservas no se presentaron.", d.Fecha.Format("02/01/2006"), d.Noches, d.NoShow))
	}
	http.Redirect(w, r, "/hotel/recepcion", http.StatusSeeOther)
}

// apiHotHuesped is a guest's record by document or, for a DNI not seen
// before, RENIEC's name.
func (s *Server) apiHotHuesped(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	tipo, doc := r.URL.Query().Get("tipo"), strings.TrimSpace(r.URL.Query().Get("doc"))
	h, ok, err := s.hot.BuscarHuesped(r.Context(), se.EmpresaID, tipo, doc)
	if err != nil {
		s.serverError(w, err)
		return
	}
	if ok {
		f := func(t *time.Time) string {
			if t == nil {
				return ""
			}
			return t.Format("2006-01-02")
		}
		writeJSON(w, map[string]string{"nombres": h.Nombres, "apellidos": h.Apellidos, "nacionalidad": h.Nacionalidad, "pais": h.PaisResidencia,
			"nacimiento": f(h.FechaNacimiento), "sexo": h.Sexo, "telefono": h.Telefono, "correo": h.Correo, "procedencia": h.Procedencia,
			"profesion": h.Profesion, "motivo": h.MotivoViaje, "tarjeta": h.TarjetaAndina, "ingreso": f(h.IngresoPais), "origen": "registrado"})
		return
	}
	if tipo == "1" && len(doc) == 8 {
		if nombre, _, _, origen, err := s.pos.Cliente(r.Context(), se.EmpresaID, doc); err == nil {
			writeJSON(w, map[string]string{"nombres": nombre, "nacionalidad": "PERUANA", "pais": "PERÚ", "origen": origen})
			return
		}
	}
	writeJSON(w, map[string]string{"error": "huésped nuevo"})
}

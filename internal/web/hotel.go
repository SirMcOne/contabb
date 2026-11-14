package web

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"contabb/internal/hotel"
	"contabb/internal/money"
	"contabb/internal/pos"
)

// ---- hoteles ----

// filasReserva is how many room rows the booking form offers.
const filasReserva = 3

// hotCalendario shows the rooms by night with their bookings, the rooms
// free by type and the bookings with rooms to assign.
func (s *Server) hotCalendario(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	desde := parseDate(r.URL.Query().Get("desde"))
	if desde.IsZero() {
		desde = hotel.Hoy()
	}
	dias := atoi(r.URL.Query().Get("dias"), 14)
	c, err := s.hot.Calendario(r.Context(), se.EmpresaID, desde, dias)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "hot_calendario", page{Title: "Calendario de habitaciones", S: se, Active: "hot-calendario", Data: map[string]any{
		"C": c, "Desde": desde, "Antes": desde.AddDate(0, 0, -len(c.Dias)), "Despues": desde.AddDate(0, 0, len(c.Dias)), "Dias": len(c.Dias),
		"Hoy": hotel.Hoy(), "NombreEstado": hotel.NombreEstado}})
}

// hotReservas lists the bookings of some dates.
func (s *Server) hotReservas(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	f := hotel.FiltroReservas{Desde: parseDate(r.URL.Query().Get("desde")), Hasta: parseDate(r.URL.Query().Get("hasta")),
		Estado: r.URL.Query().Get("estado"), Texto: r.URL.Query().Get("q")}
	if f.Desde.IsZero() {
		f.Desde = hotel.Hoy()
	}
	if f.Hasta.IsZero() {
		f.Hasta = f.Desde.AddDate(0, 1, 0)
	}
	list, err := s.hot.Reservas(r.Context(), se.EmpresaID, f)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "hot_reservas", page{Title: "Reservas", S: se, Active: "hot-reservas", Data: map[string]any{
		"Lista": list, "F": f, "NombreEstado": hotel.NombreEstado, "Estados": []string{hotel.Tentativa, hotel.Confirmada, hotel.EnCasa,
			hotel.Salida, hotel.Cancelada, hotel.NoShow}}})
}

// hotReserva shows a booking, or the form of a new one (?llegada=,
// ?habitacion= prefill it from the calendar).
func (s *Server) hotReserva(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	res := hotel.Reserva{Estado: hotel.Tentativa, Canal: "directo"}
	if id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64); id != 0 {
		var err error
		if res, err = s.hot.Reserva(r.Context(), se.EmpresaID, id); err != nil {
			http.NotFound(w, r)
			return
		}
	} else {
		res.Llegada = parseDate(r.URL.Query().Get("llegada"))
		if res.Llegada.IsZero() {
			res.Llegada = hotel.Hoy()
		}
		res.Salida = res.Llegada.AddDate(0, 0, 1)
		if h := atoi(r.URL.Query().Get("habitacion"), 0); h != 0 {
			res.Lineas = []hotel.LineaReserva{{HabitacionID: h}}
		}
	}
	s.renderReserva(w, r, res, nil)
}

func (s *Server) renderReserva(w http.ResponseWriter, r *http.Request, res hotel.Reserva, errs []string) {
	se := sess(r)
	tipos, _ := s.hot.Tipos(r.Context(), se.EmpresaID, true)
	habs, _ := s.hot.Habitaciones(r.Context(), se.EmpresaID, true)
	filas := res.Lineas
	if res.Editable() || res.ID == 0 {
		for len(filas) < filasReserva {
			filas = append(filas, hotel.LineaReserva{})
		}
	}
	titulo := "Nueva reserva"
	var adelantos []hotel.Adelanto
	var porAplicar money.Amount
	if res.ID != 0 {
		titulo = "Reserva " + res.Codigo()
		adelantos, _ = s.hot.AdelantosReserva(r.Context(), se.EmpresaID, res.ID)
		porAplicar, _ = hotel.PorAplicar(adelantos)
	}
	s.render(w, r, "hot_reserva", page{Title: titulo, S: se, Active: "hot-reservas", Errors: errs, Data: map[string]any{
		"R": res, "Filas": filas, "Tipos": tipos, "Habitaciones": habs, "Canales": hotel.Canales, "NombreCanal": hotel.NombreCanal,
		"NombreEstado": hotel.NombreEstado, "Adelantos": adelantos, "Medios": pos.Medios, "NombreMedio": pos.NombreMedio,
		"PorAplicar": porAplicar}})
}

// hotReservaGuardar saves a booking from its form.
func (s *Server) hotReservaGuardar(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	r.ParseForm()
	res := hotel.Reserva{ClienteDoc: r.FormValue("cliente_doc"), ClienteNombre: r.FormValue("cliente_nombre"), Telefono: r.FormValue("telefono"),
		Correo: r.FormValue("correo"), Llegada: fechaDe(r, "llegada"), Salida: fechaDe(r, "salida"), Canal: r.FormValue("canal"),
		Observaciones: r.FormValue("observaciones"), Estado: hotel.Tentativa}
	res.ID, _ = strconv.ParseInt(r.FormValue("id"), 10, 64)
	for i := range r.Form["tipo"] {
		res.Lineas = append(res.Lineas, hotel.LineaReserva{TipoID: atoi(formCol(r, "tipo", i), 0), HabitacionID: atoi(formCol(r, "habitacion", i), 0),
			Adultos: atoi(formCol(r, "adultos", i), 1), Edades: formCol(r, "edades", i), Precio: parseMonto(formCol(r, "precio", i)),
			Huesped: formCol(r, "huesped", i)})
	}
	id, err := s.hot.GuardarReserva(r.Context(), se.EmpresaID, se.UsuarioID, res, se.Puede("hotel_sobreventa"))
	if err != nil {
		m, ok := msgError(err)
		if !ok {
			s.serverError(w, err)
			return
		}
		s.renderReserva(w, r, res, strings.Split(m, "; "))
		return
	}
	setFlash(w, "Reserva guardada.")
	http.Redirect(w, r, fmt.Sprintf("/hotel/reservas/%d", id), http.StatusSeeOther)
}

// hotReservaAccion confirms or cancels a booking, or receives its deposit
// at the reception till.
func (s *Server) hotReservaAccion(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	id := idDe(r, "id")
	var err error
	msg := ""
	switch r.PathValue("accion") {
	case "confirmar":
		err, msg = s.hot.Confirmar(r.Context(), se.EmpresaID, id), "Reserva confirmada."
	case "cancelar":
		err, msg = s.hot.Cancelar(r.Context(), se.EmpresaID, id, r.FormValue("motivo")), "Reserva cancelada."
	case "adelanto":
		importe, pagos := pagoAdelanto(r)
		var res pos.Resultado
		res, err = s.hot.CobrarAdelanto(r.Context(), se.EmpresaID, se.UsuarioID, id, 0, importe, pagos)
		msg = s.mensajeAdelanto(r, res)
	case "liquidar":
		var l hotel.Liquidacion
		l, err = s.hot.LiquidarAdelantos(r.Context(), se.EmpresaID, se.UsuarioID, id, parseMonto(r.FormValue("retener")), r.FormValue("medio"))
		msg = strings.TrimSpace(fmt.Sprintf("Adelantos liquidados: S/ %s de penalidad y S/ %s devueltos con nota de crédito. %s",
			l.Retenido.Display(), l.Devuelto.Display(), l.Aviso))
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
	http.Redirect(w, r, fmt.Sprintf("/hotel/reservas/%d", id), http.StatusSeeOther)
}

// apiHotCotizar prices the nights of a stay of a room type, for the form.
func (s *Server) apiHotCotizar(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var o *hotel.Ocupantes
	if q.Has("adultos") {
		edades, err := hotel.LeerEdades(q.Get("edades"))
		if err != nil {
			m, _ := msgError(err)
			writeJSON(w, map[string]string{"error": m})
			return
		}
		cfg, _ := s.hot.Config(r.Context(), sess(r).EmpresaID)
		x := cfg.Clasificar(max(atoi(q.Get("adultos"), 1), 1), edades)
		o = &x
	}
	c, err := s.hot.CotizarOcupacion(r.Context(), sess(r).EmpresaID, atoi(q.Get("tipo"), 0), parseDate(q.Get("llegada")), parseDate(q.Get("salida")), o)
	if err != nil {
		m, _ := msgError(err)
		writeJSON(w, map[string]string{"error": m})
		return
	}
	writeJSON(w, map[string]string{"promedio": c.Promedio.String(), "total": c.Total.String(), "noches": strconv.Itoa(len(c.Noches)),
		"adicional": c.Adicionales.PorNoche.String()})
}

// apiHotCliente is the customer of a document: registered, or SUNAT's or
// RENIEC's.
func (s *Server) apiHotCliente(w http.ResponseWriter, r *http.Request) {
	nombre, direccion, email, origen, err := s.pos.Cliente(r.Context(), sess(r).EmpresaID, r.URL.Query().Get("doc"))
	if err != nil {
		m, ok := msgError(err)
		if !ok {
			m = "no se encontró el documento"
		}
		writeJSON(w, map[string]string{"error": m})
		return
	}
	writeJSON(w, map[string]string{"nombre": nombre, "direccion": direccion, "email": email, "origen": origen})
}

// hotConfig keeps the room types, rooms, rates and the hotel setup.
func (s *Server) hotConfig(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	ctx := r.Context()
	if r.Method == http.MethodPost {
		r.ParseForm()
		var err error
		msg := "Configuración guardada."
		switch r.FormValue("que") {
		case "tipo":
			err = s.hot.GuardarTipo(ctx, se.EmpresaID, hotel.Tipo{ID: atoi(r.FormValue("id"), 0), Codigo: r.FormValue("codigo"),
				Descripcion: r.FormValue("descripcion"), Adultos: atoi(r.FormValue("adultos"), 2), Ninos: atoi(r.FormValue("ninos"), 0),
				Camas: r.FormValue("camas"), Precio: parseMonto(r.FormValue("precio")), Producto: r.FormValue("producto"),
				Categoria: r.FormValue("categoria"), SinBano: r.FormValue("sin_bano") == "on", Plazas: atoi(r.FormValue("plazas"), 0),
				MaxAdicionales: atoi(r.FormValue("max_adicionales"), 0), AforoMaximo: atoi(r.FormValue("aforo_maximo"), 0),
				MaxInfantes: atoi(r.FormValue("max_infantes"), 1), PrecioAdultoAdicional: parseMonto(r.FormValue("precio_adulto_adicional")),
				PrecioNinoAdicional: parseMonto(r.FormValue("precio_nino_adicional")), PrecioInfante: parseMonto(r.FormValue("precio_infante")),
				Activo: r.FormValue("activo") == "on"})
			msg = "Tipo de habitación guardado."
		case "habitacion":
			err = s.hot.GuardarHabitacion(ctx, se.EmpresaID, hotel.Habitacion{ID: atoi(r.FormValue("id"), 0), Numero: r.FormValue("numero"),
				Piso: r.FormValue("piso"), TipoID: atoi(r.FormValue("tipo"), 0), BloqueoDesde: fechaForm(r, "bloqueo_desde"),
				BloqueoHasta: fechaForm(r, "bloqueo_hasta"), BloqueoMotivo: r.FormValue("bloqueo_motivo"), Activo: r.FormValue("activo") == "on"})
			msg = "Habitación guardada."
		case "tarifa":
			err = s.hot.GuardarTarifa(ctx, se.EmpresaID, hotel.Tarifa{ID: atoi(r.FormValue("id"), 0), TipoID: atoi(r.FormValue("tipo"), 0),
				Nombre: r.FormValue("nombre"), Desde: fechaDe(r, "desde"), Hasta: fechaDe(r, "hasta"), Dias: strings.Join(r.Form["dias"], ""),
				Precio: parseMonto(r.FormValue("precio")), EstanciaMinima: atoi(r.FormValue("estancia_minima"), 1), Activo: r.FormValue("activo") == "on"})
			msg = "Tarifa guardada."
		default:
			err = s.hot.GuardarConfig(ctx, se.EmpresaID, hotel.Config{HoraCheckin: r.FormValue("hora_checkin"), HoraCheckout: r.FormValue("hora_checkout"),
				ProductoAlojamiento: r.FormValue("producto_alojamiento"), DiasTentativa: atoi(r.FormValue("dias_tentativa"), 2),
				CajaID: atoi(r.FormValue("caja"), 0), ProductoAnticipo: r.FormValue("producto_anticipo"),
				ProductoPenalidad: r.FormValue("producto_penalidad"), EdadNinoDesde: atoi(r.FormValue("edad_nino"), 3),
				EdadAdultoDesde: atoi(r.FormValue("edad_adulto"), 12), InfanteAforo: r.FormValue("infante_aforo") == "on"})
		}
		if err != nil {
			if s.flashError(w, err) {
				return
			}
		} else {
			setFlash(w, msg)
		}
		http.Redirect(w, r, "/hotel/config", http.StatusSeeOther)
		return
	}
	cfg, err := s.hot.Config(ctx, se.EmpresaID)
	if err != nil {
		s.serverError(w, err)
		return
	}
	tipos, _ := s.hot.Tipos(ctx, se.EmpresaID, false)
	habs, _ := s.hot.Habitaciones(ctx, se.EmpresaID, false)
	tarifas, _ := s.hot.Tarifas(ctx, se.EmpresaID)
	cajas, _ := s.pos.Cajas(ctx, se.EmpresaID, true)
	s.render(w, r, "hot_config", page{Title: "Configuración del hotel", S: se, Active: "hot-config", Data: map[string]any{
		"Cfg": cfg, "Tipos": tipos, "Habitaciones": habs, "Tarifas": tarifas, "Cajas": cajas, "Categorias": hotel.Categorias, "NombreCategoria": hotel.NombreCategoria,
		"Dias": []struct{ Codigo, Nombre string }{{"1", "Lu"}, {"2", "Ma"}, {"3", "Mi"}, {"4", "Ju"}, {"5", "Vi"}, {"6", "Sá"}, {"7", "Do"}}}})
}

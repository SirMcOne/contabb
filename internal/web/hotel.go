package web

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"contabb/internal/facturacion"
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
	var porAplicar hotel.Saldos
	if res.ID != 0 {
		titulo = "Reserva " + res.Codigo()
		adelantos, _ = s.hot.AdelantosReserva(r.Context(), se.EmpresaID, res.ID)
		porAplicar, _ = hotel.PorAplicar(adelantos)
	}
	planes, _ := s.hot.Planes(r.Context(), se.EmpresaID, true)
	tc, errTC := s.fac.TipoCambioComercial(r.Context(), se.EmpresaID, hoy())
	// the penalty is kept from the deposits in the booking's currency; from
	// deposits only in soles, a penalty in dollars at the hotel's rate of today
	retener, monedaRetener := res.Penalidad, res.Moneda
	if res.Moneda == "USD" && porAplicar["USD"] == 0 && porAplicar["PEN"] > 0 {
		monedaRetener = "PEN"
		if tc, err := s.hot.TipoCambioHotel(r.Context(), se.EmpresaID, hotel.Hoy()); err == nil {
			retener = tc.ASoles(res.Penalidad)
		}
	}
	paquetes, _ := s.hot.Paquetes(r.Context(), se.EmpresaID, true)
	var constancias []hotel.Constancia
	enlaceReserva := ""
	if res.ID != 0 {
		constancias, _ = s.hot.Constancias(r.Context(), se.EmpresaID, res.ID)
		if t := s.hot.EnlaceReserva(r.Context(), se.EmpresaID, res.ID); t != "" {
			enlaceReserva = enlacePublico(r, se.LicenciaID, "hr", t)
		}
	}
	s.render(w, r, "hot_reserva", page{Title: titulo, S: se, Active: "hot-reservas", Errors: errs, Data: map[string]any{
		"R": res, "Filas": filas, "Tipos": tipos, "Habitaciones": habs, "Canales": hotel.Canales, "NombreCanal": hotel.NombreCanal,
		"NombreEstado": hotel.NombreEstado, "Adelantos": adelantos, "Medios": pos.Medios, "NombreMedio": pos.NombreMedio, "TC": tc, "ConTC": errTC == nil,
		"PorAplicar": porAplicar, "Retener": min(retener, porAplicar[monedaRetener]), "MonedaRetener": monedaRetener, "Planes": planes,
		"Paquetes": paquetes, "Monedas": hotel.Monedas, "Simbolo": hotel.SimboloMoneda, "Constancias": constancias, "EnlaceReserva": enlaceReserva}})
}

// hotReservaGuardar saves a booking from its form.
func (s *Server) hotReservaGuardar(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	r.ParseForm()
	res := hotel.Reserva{ClienteDoc: r.FormValue("cliente_doc"), ClienteNombre: r.FormValue("cliente_nombre"), Telefono: r.FormValue("telefono"),
		Correo: r.FormValue("correo"), Llegada: fechaDe(r, "llegada"), Salida: fechaDe(r, "salida"), Canal: r.FormValue("canal"),
		Observaciones: r.FormValue("observaciones"), Estado: hotel.Tentativa, CodigoPromocional: r.FormValue("codigo_promocional"),
		Moneda: r.FormValue("moneda")}
	res.ID, _ = strconv.ParseInt(r.FormValue("id"), 10, 64)
	for i := range r.Form["tipo"] {
		res.Lineas = append(res.Lineas, hotel.LineaReserva{TipoID: atoi(formCol(r, "tipo", i), 0), HabitacionID: atoi(formCol(r, "habitacion", i), 0),
			Adultos: atoi(formCol(r, "adultos", i), 1), Edades: formCol(r, "edades", i), Precio: parseMonto(formCol(r, "precio", i)),
			Huesped: formCol(r, "huesped", i), PlanID: atoi(formCol(r, "plan", i), 0), PaqueteID: atoi(formCol(r, "paquete", i), 0)})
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
		moneda, importe, pagos := s.pagoAdelanto(r)
		var res pos.Resultado
		res, err = s.hot.CobrarAdelanto(r.Context(), se.EmpresaID, se.UsuarioID, id, 0, moneda, importe, pagos)
		msg = s.mensajeAdelanto(r, res)
	case "liquidar":
		var l hotel.Liquidacion
		l, err = s.hot.LiquidarAdelantos(r.Context(), se.EmpresaID, se.UsuarioID, id, parseMonto(r.FormValue("retener")), r.FormValue("medio"))
		var partes []string
		if l.Retenido > 0 {
			partes = append(partes, fmt.Sprintf("%s %s de penalidad", hotel.SimboloMoneda[l.Moneda], l.Retenido.Display()))
		}
		if len(l.Devuelto) > 0 {
			partes = append(partes, l.Devuelto.Texto()+" devueltos con nota de crédito")
		}
		msg = strings.TrimSpace("Adelantos liquidados: " + strings.Join(partes, " y ") + ". " + l.Aviso)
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
	tipo, llegada, salida := atoi(q.Get("tipo"), 0), parseDate(q.Get("llegada")), parseDate(q.Get("salida"))
	reserva, _ := strconv.ParseInt(q.Get("reserva"), 10, 64)
	c, err := s.hot.CotizarPedido(r.Context(), sess(r).EmpresaID, hotel.Pedido{Tipo: tipo, Plan: atoi(q.Get("plan"), 0), Paquete: atoi(q.Get("paquete"), 0),
		Llegada: llegada, Salida: salida, Ocupantes: o, Codigo: q.Get("codigo"), Salvo: reserva})
	if err != nil {
		m, _ := msgError(err)
		writeJSON(w, map[string]string{"error": m})
		return
	}
	aviso := ""
	if err := s.hot.RevisarRestricciones(r.Context(), sess(r).EmpresaID, tipo, llegada, salida); err != nil {
		aviso, _ = msgError(err)
	}
	var promos []string
	for _, p := range c.Promociones {
		promos = append(promos, p.Nombre+" -"+p.Descuento.Display())
	}
	paquete := ""
	if c.Paquete != nil {
		paquete = c.Paquete.Nombre + ": " + c.Paquete.Texto()
	}
	writeJSON(w, map[string]string{"promedio": c.Promedio.String(), "total": c.Total.String(), "noches": strconv.Itoa(len(c.Noches)),
		"adicional": c.Adicionales.PorNoche.String(), "politica": c.Plan.Texto(), "aviso": aviso, "promociones": strings.Join(promos, "; "),
		"paquete": paquete, "moneda": c.Moneda, "simbolo": hotel.SimboloMoneda[c.Moneda]})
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
				Precio: parseMonto(r.FormValue("precio")), EstanciaMinima: atoi(r.FormValue("estancia_minima"), 1), Activo: r.FormValue("activo") == "on",
				PlanID: atoi(r.FormValue("plan"), 0), PrecioAdultoAdicional: montoOpcional(r.FormValue("precio_adulto_adicional")),
				PrecioNinoAdicional: montoOpcional(r.FormValue("precio_nino_adicional")), PrecioInfante: montoOpcional(r.FormValue("precio_infante"))})
			msg = "Tarifa guardada."
		case "plan":
			err = s.hot.GuardarPlan(ctx, se.EmpresaID, hotel.Plan{Codigo: r.FormValue("codigo"), Nombre: r.FormValue("nombre"),
				AjustePorcentaje: parseMonto(r.FormValue("ajuste_porcentaje")), AjusteImporte: parseMonto(r.FormValue("ajuste_importe")),
				Incluye: r.FormValue("incluye"), Politica: politicaDe(r), Activo: r.FormValue("activo") == "on", Moneda: r.FormValue("moneda"),
				Web: r.FormValue("web") == "on"})
			msg = "Plan tarifario guardado."
		case "restriccion":
			err = s.hot.GuardarRestriccion(ctx, se.EmpresaID, hotel.Restriccion{TipoID: atoi(r.FormValue("tipo"), 0), Desde: fechaDe(r, "desde"),
				Hasta: fechaDe(r, "hasta"), Cerrado: r.FormValue("cerrado") == "on", CerradoLlegada: r.FormValue("cerrado_llegada") == "on",
				CerradoSalida: r.FormValue("cerrado_salida") == "on", EstanciaMinima: atoi(r.FormValue("estancia_minima"), 0),
				EstanciaMaxima: atoi(r.FormValue("estancia_maxima"), 0), Motivo: r.FormValue("motivo")})
			msg = "Restricción guardada."
		case "paquete":
			p := hotel.Paquete{Codigo: r.FormValue("codigo"), Nombre: r.FormValue("nombre"), PlanID: atoi(r.FormValue("plan"), 0),
				PrecioNoche: montoOpcional(r.FormValue("precio_noche")), Activo: r.FormValue("activo") == "on", Web: r.FormValue("web") == "on"}
			for i := range r.Form["producto"] {
				p.Componentes = append(p.Componentes, hotel.Componente{Producto: formCol(r, "producto", i), Cantidad: formCol(r, "cantidad", i),
					Frecuencia: formCol(r, "frecuencia", i), Por: formCol(r, "por", i), Alimentacion: formCol(r, "alimentacion", i) == "on",
					CentroCosto: formCol(r, "centro_costo", i)})
			}
			err = s.hot.GuardarPaquete(ctx, se.EmpresaID, p)
			msg = "Paquete guardado."
		case "promocion":
			err = s.hot.GuardarPromocion(ctx, se.EmpresaID, hotel.Promocion{Codigo: r.FormValue("codigo"), Nombre: r.FormValue("nombre"),
				Tipo: r.FormValue("tipo_promocion"), DescuentoPorcentaje: parseMonto(r.FormValue("descuento")), Dias: atoi(r.FormValue("dias"), 0),
				NochesMinimas: atoi(r.FormValue("noches_minimas"), 0), NochesGratis: atoi(r.FormValue("noches_gratis"), 0),
				ReservaDesde: fechaForm(r, "reserva_desde"), ReservaHasta: fechaForm(r, "reserva_hasta"), EstadiaDesde: fechaForm(r, "estadia_desde"),
				EstadiaHasta: fechaForm(r, "estadia_hasta"), Tipos: enteros(r.Form["tipos"]), Planes: enteros(r.Form["planes"]),
				Cupo: atoi(r.FormValue("cupo"), 0), Acumulable: r.FormValue("acumulable") == "on", Activo: r.FormValue("activo") == "on"})
			msg = "Promoción guardada."
		case "tipo_cambio", "tipo_cambio_eliminar", "tc_margenes":
			msg, err = s.guardarTipoCambio(r)
		case "web":
			err = s.hot.GuardarWeb(ctx, se.EmpresaID, hotel.Web{Activo: r.FormValue("web_activo") == "on", Rack: r.FormValue("web_rack") == "on",
				Retencion: atoi(r.FormValue("web_retencion"), 30), LibroURL: r.FormValue("web_libro_url"), Terminos: r.FormValue("web_terminos"),
				Pago: r.FormValue("web_pago")})
			msg = "Reservas por internet guardadas."
		case "ical":
			_, err = s.hot.GuardarCanalICal(ctx, se.EmpresaID, hotel.CanalICal{ID: atoi(r.FormValue("id"), 0),
				HabitacionID: atoi(r.FormValue("habitacion"), 0), Nombre: r.FormValue("nombre"), Importar: r.FormValue("importar"),
				Activo: r.FormValue("activo") == "on"})
			msg = "Calendario iCal guardado."
		case "ical_eliminar":
			err = s.hot.EliminarCanalICal(ctx, se.EmpresaID, atoi(r.FormValue("id"), 0))
			msg = "Calendario iCal eliminado; sus reservas quedan."
		case "ical_sincronizar":
			err = s.hot.SincronizarCanalICal(ctx, se.EmpresaID, atoi(r.FormValue("id"), 0))
			msg = "Calendario leído: vea el resultado en la tabla."
		case "restriccion_eliminar":
			err = s.hot.EliminarRestriccion(ctx, se.EmpresaID, atoi(r.FormValue("id"), 0))
			msg = "Restricción eliminada."
		default:
			err = s.hot.GuardarConfig(ctx, se.EmpresaID, hotel.Config{HoraCheckin: r.FormValue("hora_checkin"), HoraCheckout: r.FormValue("hora_checkout"),
				ProductoAlojamiento: r.FormValue("producto_alojamiento"), DiasTentativa: atoi(r.FormValue("dias_tentativa"), 2),
				CajaID: atoi(r.FormValue("caja"), 0), ProductoAnticipo: r.FormValue("producto_anticipo"),
				ProductoPenalidad: r.FormValue("producto_penalidad"), EdadNinoDesde: atoi(r.FormValue("edad_nino"), 3),
				EdadAdultoDesde: atoi(r.FormValue("edad_adulto"), 12), InfanteAforo: r.FormValue("infante_aforo") == "on", Politica: politicaDe(r)})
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
	planes, _ := s.hot.Planes(ctx, se.EmpresaID, false)
	restricciones, _ := s.hot.Restricciones(ctx, se.EmpresaID)
	paquetes, _ := s.hot.Paquetes(ctx, se.EmpresaID, false)
	promociones, _ := s.hot.Promociones(ctx, se.EmpresaID)
	cajas, _ := s.pos.Cajas(ctx, se.EmpresaID, true)
	web, _ := s.hot.ConfigWeb(ctx, se.EmpresaID)
	enlaceWeb := ""
	if web.Codigo != "" {
		enlaceWeb = enlacePublico(r, se.LicenciaID, "hotel", web.Codigo)
	}
	canales, _ := s.hot.CanalesICal(ctx, se.EmpresaID)
	enlacesICal := map[int]string{}
	for _, c := range canales {
		enlacesICal[c.ID] = enlacePublico(r, se.LicenciaID, "ical", c.Token+".ics")
	}
	s.render(w, r, "hot_config", page{Title: "Configuración del hotel", S: se, Active: "hot-config", Data: map[string]any{
		"Cfg": cfg, "Web": web, "EnlaceWeb": enlaceWeb, "CanalesICal": canales, "EnlacesICal": enlacesICal, "Tipos": tipos, "Habitaciones": habs, "Tarifas": tarifas, "Cajas": cajas, "Planes": planes, "Restricciones": restricciones, "Paquetes": paquetes,
		"Promociones": promociones, "TC": s.tipoCambioVista(r), "Monedas": hotel.Monedas, "Simbolo": hotel.SimboloMoneda,
		"TiposPromocion": hotel.NombreTipoPromocion, "Frecuencias": hotel.NombreFrecuencia, "Pors": hotel.NombrePor, "Categorias": hotel.Categorias, "NombreCategoria": hotel.NombreCategoria,
		"Dias": []struct{ Codigo, Nombre string }{{"1", "Lu"}, {"2", "Ma"}, {"3", "Mi"}, {"4", "Ju"}, {"5", "Vi"}, {"6", "Sá"}, {"7", "Do"}}}})
}

// politicaDe reads a cancellation policy from a form: percentages and
// nights go in hundredths, as amounts.
func politicaDe(r *http.Request) hotel.Politica {
	return hotel.Politica{DiasCancelacion: atoi(r.FormValue("dias_cancelacion"), 0), NoReembolsable: r.FormValue("no_reembolsable") == "on",
		PenalidadTipo: r.FormValue("penalidad_tipo"), Penalidad: parseMonto(r.FormValue("penalidad")),
		AdelantoPorcentaje: parseMonto(r.FormValue("adelanto_porcentaje"))}
}

// montoOpcional reads an amount that may be left empty (nil).
func montoOpcional(v string) *money.Amount {
	if strings.TrimSpace(v) == "" {
		return nil
	}
	a := parseMonto(v)
	return &a
}

// enteros reads the ids checked in a form.
func enteros(v []string) []int32 {
	out := []int32{}
	for _, x := range v {
		if n := atoi(x, -1); n >= 0 {
			out = append(out, int32(n))
		}
	}
	return out
}

// vistaTC is the company's commercial rate for its configuration section.
type vistaTC struct {
	Hoy                       facturacion.TipoCambio
	Aviso                     string
	Lista                     []facturacion.TipoCambio
	MargenCompra, MargenVenta money.Amount
}

func (s *Server) tipoCambioVista(r *http.Request) vistaTC {
	se := sess(r)
	var v vistaTC
	var err error
	if v.Hoy, err = s.fac.TipoCambioComercial(r.Context(), se.EmpresaID, hoy()); err != nil {
		v.Aviso, _ = msgError(err)
	}
	v.Lista, _ = s.fac.TiposCambioComerciales(r.Context(), se.EmpresaID)
	v.MargenCompra, v.MargenVenta, _ = s.fac.MargenesTC(r.Context(), se.EmpresaID)
	return v
}

// guardarTipoCambio saves the commercial rate of a day, removes it, or
// saves the margins, from the section the hotel and the tills share.
func (s *Server) guardarTipoCambio(r *http.Request) (string, error) {
	se := sess(r)
	switch r.FormValue("que") {
	case "tipo_cambio":
		compra, _ := money.ParseRate(r.FormValue("compra"))
		venta, _ := money.ParseRate(r.FormValue("venta"))
		return "Tipo de cambio guardado.", s.fac.GuardarTipoCambioComercial(r.Context(), se.EmpresaID,
			facturacion.TipoCambio{Fecha: fechaDe(r, "fecha"), Compra: compra, Venta: venta})
	case "tipo_cambio_eliminar":
		return "Tipo de cambio eliminado.", s.fac.EliminarTipoCambioComercial(r.Context(), se.EmpresaID, fechaDe(r, "fecha"))
	}
	return "Márgenes del tipo de cambio guardados.", s.fac.GuardarMargenesTC(r.Context(), se.EmpresaID, parseMonto(r.FormValue("margen_compra")),
		parseMonto(r.FormValue("margen_venta")))
}

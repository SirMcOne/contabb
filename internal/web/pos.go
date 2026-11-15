package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"contabb/internal/facturacion"
	"contabb/internal/hotel"
	"contabb/internal/localization/pe/cpe"
	"contabb/internal/pos"
)

// ---- punto de venta ----

// filasVenta is how many product rows the sale screen offers.
const filasVenta = 8

// productoPOS is a product offered at the till with its price with taxes.
type productoPOS struct {
	Codigo, Descripcion string
	Precio              string // per unit with taxes, with its decimals: the screen multiplies it
	Barras              string // its barcode, when it has one
	Muestra             string // what one unit costs, in cents, as the voucher rounds it
	Moneda              string // of the price: PEN, or USD (sold only in vouchers in dollars)
}

func (s *Server) poInicio(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	if !puedeSalon(se) {
		http.Error(w, "sin permiso", http.StatusForbidden)
		return
	}
	cajas, err := s.pos.Cajas(r.Context(), se.EmpresaID, true)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "po_inicio", page{Title: "Punto de venta", S: se, Active: "po-inicio", Data: map[string]any{"Cajas": cajas}})
}

func (s *Server) poAbrir(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	id, err := s.pos.AbrirTurnoMonedas(r.Context(), se.EmpresaID, se.UsuarioID, int(idDe(r, "id")), parseMonto(r.FormValue("fondo")),
		parseMonto(r.FormValue("fondo_usd")))
	if err != nil {
		if s.flashError(w, err) {
			return
		}
		http.Redirect(w, r, "/pos", http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/pos/turnos/%d/vender", id), http.StatusSeeOther)
}

// poVender is the sale screen of an open shift: it charges the sale, puts
// it on hold or brings back an order on hold (?pedido=).
func (s *Server) poVender(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	ctx := r.Context()
	t, err := s.pos.Turno(ctx, se.EmpresaID, idDe(r, "id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if !t.Abierta() {
		http.Redirect(w, r, fmt.Sprintf("/pos/turnos/%d", t.ID), http.StatusSeeOther)
		return
	}
	caja, err := s.pos.Caja(ctx, se.EmpresaID, t.CajaID)
	if err != nil {
		s.serverError(w, err)
		return
	}
	v := pos.Venta{Tipo: cpe.Boleta}
	var errs []string
	if id, _ := strconv.ParseInt(r.URL.Query().Get("pedido"), 10, 64); id != 0 && r.Method == http.MethodGet {
		p, err := s.pos.Pedido(ctx, se.EmpresaID, id)
		if err != nil || p.CajaID != caja.ID || p.Estado != "abierto" {
			http.NotFound(w, r)
			return
		}
		// ?partes=N: one of N equal parts of what is left (split bill)
		v = p.VentaParte(atoi(r.URL.Query().Get("partes"), 1))
	}
	if r.Method == http.MethodPost {
		r.ParseForm()
		v = pos.Venta{Tipo: r.FormValue("tipo"), ClienteDoc: r.FormValue("cliente_doc"), ClienteNombre: r.FormValue("cliente_nombre"),
			ClienteDireccion: r.FormValue("cliente_direccion"), ClienteEmail: r.FormValue("cliente_email"), Referencia: r.FormValue("referencia"),
			PuedeCredito: se.Puede("pos_credito"), VueltoMoneda: r.FormValue("vuelto_moneda"), Moneda: r.FormValue("moneda")}
		switch v.Tipo {
		case pos.DocNota:
			v.Tipo, v.Documento = cpe.Boleta, pos.DocNota
		case pos.DocHabitacion:
			v.Tipo, v.Documento, v.Folio = cpe.Boleta, pos.DocHabitacion, r.FormValue("folio")
			v.EstadiaID, _ = strconv.ParseInt(r.FormValue("estadia"), 10, 64)
		}
		v.PedidoID, _ = strconv.ParseInt(r.FormValue("pedido"), 10, 64)
		if se.Puede("pos_precios") {
			v.Lista = r.FormValue("lista")
		}
		for i := range r.Form["producto"] {
			it := pos.ItemVenta{Producto: formCol(r, "producto", i), Cantidad: formCol(r, "cantidad", i), Linea: atoi(formCol(r, "linea", i), 0)}
			if se.Puede("pos_almacen") {
				it.Almacen = formCol(r, "almacen", i)
			}
			v.Items = append(v.Items, it)
		}
		for _, m := range pos.Medios {
			v.Pagos = append(v.Pagos, pos.Pago{Medio: m, Importe: parseMonto(r.FormValue(m)), Referencia: r.FormValue("ref_" + m)})
		}
		if v.PuedeCredito {
			v.Pagos = append(v.Pagos, pos.Pago{Medio: pos.MedioCredito, Importe: parseMonto(r.FormValue(pos.MedioCredito))})
		}
		if r.FormValue("accion") == "espera" {
			id, err := s.pos.PonerEnEspera(ctx, se.EmpresaID, se.UsuarioID, t.ID, v)
			if err == nil {
				p, _ := s.pos.Pedido(ctx, se.EmpresaID, id)
				setFlash(w, "Cuenta "+p.Codigo()+" en espera.")
				http.Redirect(w, r, fmt.Sprintf("/pos/turnos/%d/vender", t.ID), http.StatusSeeOther)
				return
			}
			m, ok := msgError(err)
			if !ok {
				s.serverError(w, err)
				return
			}
			errs = strings.Split(m, "; ")
		} else {
			res, err := s.pos.Vender(ctx, se.EmpresaID, se.UsuarioID, t.ID, v)
			if err == nil {
				msg := fmt.Sprintf("Venta registrada: total %s %s", hotel.SimboloMoneda[res.Moneda], res.Total.Display())
				if res.Vuelto > 0 {
					msg += ", vuelto " + vueltoTexto(res)
				}
				msg += "."
				if res.Aviso != "" {
					msg += " " + res.Aviso
				}
				setFlash(w, msg)
				destino := fmt.Sprintf("/pos/turnos/%d/vender?venta=%d", t.ID, res.VentaID)
				if res.CpeID != 0 {
					destino += fmt.Sprintf("&ultima=%d", res.CpeID)
				}
				// a bill split in equal parts goes on with the next part
				if partes := atoi(r.FormValue("partes"), 0); v.PedidoID != 0 && partes > 1 {
					if p, err := s.pos.Pedido(ctx, se.EmpresaID, v.PedidoID); err == nil && p.Estado == "abierto" {
						destino += fmt.Sprintf("&pedido=%d&partes=%d", v.PedidoID, partes-1)
					}
				}
				http.Redirect(w, r, destino, http.StatusSeeOther)
				return
			}
			m, ok := msgError(err)
			if !ok {
				s.serverError(w, err)
				return
			}
			errs = strings.Split(m, "; ")
		}
	}
	for len(v.Items) < filasVenta {
		v.Items = append(v.Items, pos.ItemVenta{})
	}
	lista := caja.Lista
	if v.Lista != "" {
		lista = v.Lista
	}
	productos, grupos, err := s.productosCaja(ctx, se.EmpresaID, lista, true)
	if err != nil {
		s.serverError(w, err)
		return
	}
	var almacenes, listas any
	if se.Puede("pos_almacen") && s.inv.Activo(ctx, se.EmpresaID) {
		almacenes, _ = s.inv.Almacenes(ctx, se.EmpresaID, true)
	}
	if se.Puede("pos_precios") {
		listas, _ = s.fac.ListasPrecios(ctx, se.EmpresaID, true)
	}
	abiertos, err := s.pos.PedidosAbiertos(ctx, se.EmpresaID, caja.ID)
	if err != nil {
		s.serverError(w, err)
		return
	}
	// the hold bar shows the counter's orders; the tables have their own screen
	var pedidos []pos.Pedido
	for _, p := range abiertos {
		if p.Modalidad == pos.ModalidadDirecta {
			pedidos = append(pedidos, p)
		}
	}
	cfg, err := s.pos.Config(ctx, se.EmpresaID)
	if err != nil {
		s.serverError(w, err)
		return
	}
	pagos := map[string]string{}
	for _, p := range v.Pagos {
		if p.Importe != 0 {
			pagos[p.Medio] = p.Importe.String()
		}
	}
	// the commercial rate the screen converts the dollars with
	tc, errTC := s.fac.TipoCambioComercial(ctx, se.EmpresaID, hoy())
	habitaciones, err := s.pos.EstadiasEnCasa(ctx, se.EmpresaID, caja)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "po_vender", page{Title: "Vender · " + caja.Nombre, S: se, Active: "po-inicio", Errors: errs, Data: map[string]any{
		"T": t, "Caja": caja, "V": v, "Productos": productos, "Grupos": grupos, "Medios": pos.Medios, "NombreMedio": pos.NombreMedio,
		"Pagos": pagos, "Ultima": r.URL.Query().Get("ultima"), "Venta": r.URL.Query().Get("venta"), "Almacenes": almacenes,
		"Listas": listas, "Pedidos": pedidos, "NotasVenta": cfg.NotasVenta, "Credito": se.Puede("pos_credito"),
		"Partes": atoi(r.FormValue("partes"), 0), "Habitaciones": habitaciones, "TC": tc, "ConTC": errTC == nil,
		"VueltoMoneda": v.VueltoMoneda}})
}

// grupoPOS is a tab of the product grid: a category and its products.
type grupoPOS struct {
	Codigo, Nombre string
	Productos      []productoPOS
}

// productosCaja lists what the till sells with its price with taxes, and
// the same products by category for the grid; those priced in dollars only
// conDolares (the sale screen: they go in vouchers in dollars).
func (s *Server) productosCaja(ctx context.Context, empresa int, lista string, conDolares bool) ([]productoPOS, []grupoPOS, error) {
	ps, err := s.fac.ProductosParaVender(ctx, empresa, "", lista)
	if err != nil {
		return nil, nil, err
	}
	cats, _ := s.fac.Categorias(ctx, empresa)
	nombres := map[string]string{}
	for _, c := range cats {
		nombres[c.Codigo] = c.Descripcion
	}
	var productos []productoPOS
	var grupos []grupoPOS
	pos := map[string]int{}
	tasa := s.fac.TasaHoy(ctx, empresa)
	for _, p := range ps {
		if p.Moneda == "" {
			p.Moneda = "PEN"
		}
		if p.Series || p.Moneda != "PEN" && !(conDolares && p.Moneda == "USD") {
			continue
		}
		// the price with taxes, as the voucher computes it
		pct := tasa
		if p.TasaGeneral {
			pct = facturacion.TasaGeneral
		}
		c := cpe.Comprobante{Tipo: cpe.Boleta, Moneda: "PEN", PorcentajeIGV: pct,
			Items: []cpe.Item{{Unidad: p.Unidad, Descripcion: p.Descripcion, Cantidad: "1", ValorUnitario: p.ValorUnitario, TipoIGV: p.TipoIGV}}}
		if cpe.Calcular(&c) != nil {
			continue
		}
		x := productoPOS{p.Codigo, p.Descripcion, c.Items[0].PrecioUnitario, p.CodigoBarras, c.Items[0].Total, p.Moneda}
		productos = append(productos, x)
		i, ok := pos[p.Categoria]
		if !ok {
			i = len(grupos)
			pos[p.Categoria] = i
			grupos = append(grupos, grupoPOS{Codigo: p.Categoria, Nombre: primeroNoVacio(nombres[p.Categoria], p.Categoria, "Otros")})
		}
		grupos[i].Productos = append(grupos[i].Productos, x)
	}
	return productos, grupos, nil
}

func primeroNoVacio(v ...string) string {
	for _, x := range v {
		if x != "" {
			return x
		}
	}
	return ""
}

// poTicket prints a till sale on a thermal printer roll, 80 or 58 mm wide.
func (s *Server) poTicket(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	cpeID, ordenID, ancho, err := s.pos.Ticket(r.Context(), se.EmpresaID, idDe(r, "id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if ordenID != 0 {
		// a charge to a hotel room prints its slip for the guest to sign
		if vale, ok := s.hot.ValeDeOrden(r.Context(), se.EmpresaID, ordenID); ok {
			o, err := s.fac.Orden(r.Context(), se.EmpresaID, ordenID)
			if err != nil {
				http.NotFound(w, r)
				return
			}
			cfg, err := s.fac.Config(r.Context(), se.EmpresaID)
			if err != nil {
				s.serverError(w, err)
				return
			}
			s.render(w, r, "po_vale", page{Title: "Vale de cargo", S: se, Active: "po-inicio", Data: map[string]any{
				"O": o, "C": cfg, "V": vale, "Ancho": ancho}})
			return
		}
		// a sales order prints as such until it is exchanged
		http.Redirect(w, r, fmt.Sprintf("/ordenes/%d/impresion", ordenID), http.StatusSeeOther)
		return
	}
	data, err := s.impresionDatos(r.Context(), se.EmpresaID, cpeID)
	if errors.Is(err, errSinNumero) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		s.serverError(w, err)
		return
	}
	data["Ancho"] = ancho
	s.render(w, r, "po_ticket", page{Title: "Ticket", S: se, Active: "po-inicio", Data: data})
}

func (s *Server) poTurno(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	t, err := s.pos.Turno(r.Context(), se.EmpresaID, idDe(r, "id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	pedidos, _ := s.pos.PedidosAbiertos(r.Context(), se.EmpresaID, t.CajaID)
	caja, _ := s.pos.Caja(r.Context(), se.EmpresaID, t.CajaID)
	s.render(w, r, "po_turno", page{Title: "Turno de " + t.Caja, S: se, Active: "po-turnos", Data: map[string]any{
		"T": t, "Medios": pos.Medios, "NombreMedio": pos.NombreMedio, "Pedidos": pedidos, "Descargo": s.descargoActivo(r), "Caja": caja}})
}

func (s *Server) poTurnoAccion(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	id := idDe(r, "id")
	ctx := r.Context()
	volver := fmt.Sprintf("/pos/turnos/%d", id)
	var err error
	msg := ""
	switch r.PathValue("accion") {
	case "mover":
		err = s.pos.Mover(ctx, se.EmpresaID, se.UsuarioID, id, pos.Movimiento{Tipo: r.FormValue("tipo"), Importe: parseMonto(r.FormValue("importe")),
			Motivo: r.FormValue("motivo"), Moneda: r.FormValue("moneda")})
		msg = "Movimiento de caja registrado."
		if r.FormValue("volver") == "vender" {
			volver += "/vender"
		}
	case "cerrar":
		msg, err = s.pos.CerrarTurno(ctx, se.EmpresaID, se.UsuarioID, id, pos.Cierre{Contado: parseMonto(r.FormValue("contado")),
			ContadoUSD:    parseMonto(r.FormValue("contado_usd")),
			Observaciones: r.FormValue("observaciones"), DejarPedidos: r.FormValue("dejar_pedidos") == "on",
			CanjearNotas: r.FormValue("canjear_notas") == "on", NoEnviar: r.FormValue("enviar_firmados") != "on"})
		msg = strings.TrimSpace("Turno cerrado. " + msg)
	case "contabilizar":
		var n, pend int
		n, pend, err = s.pos.Contabilizar(ctx, se.EmpresaID, se.UsuarioID, id)
		msg = fmt.Sprintf("Recibos de cobranza registrados: %d. Ventas en espera de su comprobante: %d.", n, pend)
	case "enviar":
		msg, err = s.pos.EnviarFirmados(ctx, se.EmpresaID, se.UsuarioID, id)
		if err == nil {
			// what SUNAT accepted gets its receipt
			n, _, errC := s.pos.Contabilizar(ctx, se.EmpresaID, se.UsuarioID, id)
			if errC == nil && n > 0 {
				msg = strings.TrimSpace(msg + fmt.Sprintf(" Recibos de cobranza registrados: %d.", n))
			}
		}
	case "descargo":
		msg, err = s.pos.RecalcularDescargo(ctx, se.EmpresaID, se.UsuarioID, id)
	case "anular-pedido":
		pid, _ := strconv.ParseInt(r.FormValue("pedido"), 10, 64)
		err = s.pos.AnularPedido(ctx, se.EmpresaID, pid)
		msg = "Cuenta en espera anulada."
		if r.FormValue("volver") == "vender" {
			volver += "/vender"
		}
	case "diferencia":
		msg, err = s.pos.ContabilizarDiferencia(ctx, se.EmpresaID, se.UsuarioID, id)
		if msg == "" {
			msg = "No hay diferencia por contabilizar."
		}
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

func (s *Server) poTurnos(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	list, err := s.pos.Turnos(r.Context(), se.EmpresaID, 200)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "po_turnos", page{Title: "Turnos de caja", S: se, Active: "po-turnos", Data: map[string]any{"Lista": list}})
}

func (s *Server) poConfig(w http.ResponseWriter, r *http.Request) {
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
		case "caja":
			c := pos.Caja{ID: atoi(r.FormValue("id"), 0), Codigo: r.FormValue("codigo"), Nombre: r.FormValue("nombre"),
				SerieBoleta: r.FormValue("serie_boleta"), SerieFactura: r.FormValue("serie_factura"), Lista: r.FormValue("lista"),
				CtaEfectivo: r.FormValue("cta_efectivo"), AnexoEfectivo: r.FormValue("anexo_efectivo"), Almacen: r.FormValue("almacen"),
				Vista: r.FormValue("vista"), AnchoTicket: atoi(r.FormValue("ancho_ticket"), 80), Modalidades: r.Form["modalidades"], Envio: r.FormValue("envio"),
				CargoHabitacion: r.FormValue("cargo_habitacion") == "on", Activo: r.FormValue("activo") == "on",
				CtaEfectivoME: r.FormValue("cta_efectivo_me"), AnexoEfectivoME: r.FormValue("anexo_efectivo_me")}
			_, err = s.pos.GuardarCaja(ctx, se.EmpresaID, c)
			msg = "Caja guardada."
		case "tipo_cambio", "tipo_cambio_eliminar", "tc_margenes":
			msg, err = s.guardarTipoCambio(r)
		case "mesa":
			err = s.pos.GuardarMesa(ctx, se.EmpresaID, pos.Mesa{Codigo: r.FormValue("codigo"), Nombre: r.FormValue("nombre"), Zona: r.FormValue("zona"),
				Capacidad: atoi(r.FormValue("capacidad"), 0), Activo: r.FormValue("activo") == "on"})
			msg = "Mesa guardada."
		case "area":
			err = s.pos.GuardarArea(ctx, se.EmpresaID, pos.Area{Codigo: r.FormValue("codigo"), Descripcion: r.FormValue("descripcion"),
				CentroCosto: r.FormValue("centro_costo"), Almacen: r.FormValue("almacen"), Comanda: r.FormValue("comanda") == "on",
				Activo: r.FormValue("activo") == "on"})
			msg = "Área guardada."
		default:
			err = s.pos.GuardarConfig(ctx, se.EmpresaID, pos.Config{CtaTarjeta: r.FormValue("cta_tarjeta"), CtaBilletera: r.FormValue("cta_billetera"),
				CtaTransferencia: r.FormValue("cta_transferencia"), AnexoTarjeta: r.FormValue("anexo_tarjeta"),
				AnexoBilletera: r.FormValue("anexo_billetera"), AnexoTransferencia: r.FormValue("anexo_transferencia"),
				CtaFaltante: r.FormValue("cta_faltante"), CtaSobrante: r.FormValue("cta_sobrante"), Stock: r.FormValue("stock"),
				CtaAnticipos: r.FormValue("cta_anticipos"), NotasVenta: r.FormValue("notas_venta") == "on",
				ProductoRecargo: r.FormValue("producto_recargo"), Descargo: r.FormValue("descargo_recetas"),
				CtaTarjetaME: r.FormValue("cta_tarjeta_me"), AnexoTarjetaME: r.FormValue("anexo_tarjeta_me"),
				CtaTransferenciaME: r.FormValue("cta_transferencia_me"), AnexoTransferenciaME: r.FormValue("anexo_transferencia_me")})
		}
		if err != nil {
			if s.flashError(w, err) {
				return
			}
		} else {
			setFlash(w, msg)
		}
		http.Redirect(w, r, "/pos/config", http.StatusSeeOther)
		return
	}
	cfg, err := s.pos.Config(ctx, se.EmpresaID)
	if err != nil {
		s.serverError(w, err)
		return
	}
	cajas, _ := s.pos.Cajas(ctx, se.EmpresaID, false)
	series, _ := s.fac.Series(ctx, se.EmpresaID)
	listas, _ := s.fac.ListasPrecios(ctx, se.EmpresaID, true)
	areas, _ := s.pos.Areas(ctx, se.EmpresaID, false)
	almacenes, _ := s.inv.Almacenes(ctx, se.EmpresaID, true)
	centros, _ := s.svc.CentrosCosto(ctx, se.EmpresaID)
	mesas, _ := s.pos.Mesas(ctx, se.EmpresaID, false)
	s.render(w, r, "po_config", page{Title: "Configuración del punto de venta", S: se, Active: "po-config", Data: map[string]any{
		"Cfg": cfg, "Cajas": cajas, "Series": series, "Listas": listas, "Areas": areas, "Almacenes": almacenes, "Centros": centros,
		"Inventario": s.inv.Activo(ctx, se.EmpresaID), "Mesas": mesas, "Modalidades": pos.Modalidades, "NombreModalidad": pos.NombreModalidad,
		"TC": s.tipoCambioVista(r)}})
}

// poReporteAreas shows the till sales by area and cost centre between two
// dates.
func (s *Server) poReporteAreas(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	hasta := parseDate(r.URL.Query().Get("hasta"))
	if hasta.IsZero() {
		hasta = hoy()
	}
	desde := parseDate(r.URL.Query().Get("desde"))
	if desde.IsZero() {
		desde = time.Date(hasta.Year(), hasta.Month(), 1, 0, 0, 0, 0, time.UTC)
	}
	list, err := s.pos.VentasPorArea(r.Context(), se.EmpresaID, desde, hasta)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "po_areas", page{Title: "Ventas por área", S: se, Active: "po-areas", Data: map[string]any{
		"Lista": list, "Desde": desde, "Hasta": hasta}})
}

// areasPOS lists the active point-of-sale areas for the catalogue forms.
func areasPOS(s *Server, r *http.Request) []pos.Area {
	list, _ := s.pos.Areas(r.Context(), sess(r).EmpresaID, true)
	return list
}

// descargoActivo tells whether the tills discharge the recipes' materials.
func (s *Server) descargoActivo(r *http.Request) bool {
	cfg, err := s.pos.Config(r.Context(), sess(r).EmpresaID)
	return err == nil && cfg.Descargo == pos.DescargoCierre
}

// apiPosCliente is the customer of a DNI or RUC typed at the till: the
// registered one or, if new, SUNAT's or RENIEC's.
func (s *Server) apiPosCliente(w http.ResponseWriter, r *http.Request) {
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

// vueltoTexto writes the change of a sale: in dollars, with its value in
// soles.
func vueltoTexto(r pos.Resultado) string {
	if r.VueltoMoneda == "USD" {
		return fmt.Sprintf("US$ %s (S/ %s)", r.Vuelto.Display(), r.VueltoSoles.Display())
	}
	return "S/ " + r.Vuelto.Display()
}

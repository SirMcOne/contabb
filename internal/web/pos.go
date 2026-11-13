package web

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"contabb/internal/localization/pe/cpe"
	"contabb/internal/pos"
)

// ---- punto de venta ----

// filasVenta is how many product rows the sale screen offers.
const filasVenta = 8

// productoPOS is a product offered at the till with its price with taxes.
type productoPOS struct {
	Codigo, Descripcion string
	Precio              string
	Barras              string // its barcode, when it has one
}

func (s *Server) poInicio(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	cajas, err := s.pos.Cajas(r.Context(), se.EmpresaID, true)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "po_inicio", page{Title: "Punto de venta", S: se, Active: "po-inicio", Data: map[string]any{"Cajas": cajas}})
}

func (s *Server) poAbrir(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	id, err := s.pos.AbrirTurno(r.Context(), se.EmpresaID, se.UsuarioID, int(idDe(r, "id")), parseMonto(r.FormValue("fondo")))
	if err != nil {
		if s.flashError(w, err) {
			return
		}
		http.Redirect(w, r, "/pos", http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/pos/turnos/%d/vender", id), http.StatusSeeOther)
}

// poVender is the sale screen of an open shift.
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
	if r.Method == http.MethodPost {
		r.ParseForm()
		v = pos.Venta{Tipo: r.FormValue("tipo"), ClienteDoc: r.FormValue("cliente_doc"), ClienteNombre: r.FormValue("cliente_nombre"),
			ClienteDireccion: r.FormValue("cliente_direccion"), ClienteEmail: r.FormValue("cliente_email")}
		for i := range r.Form["producto"] {
			it := pos.ItemVenta{Producto: formCol(r, "producto", i), Cantidad: formCol(r, "cantidad", i)}
			if se.Puede("pos_almacen") {
				it.Almacen = formCol(r, "almacen", i)
			}
			v.Items = append(v.Items, it)
		}
		for _, m := range pos.Medios {
			v.Pagos = append(v.Pagos, pos.Pago{Medio: m, Importe: parseMonto(r.FormValue(m)), Referencia: r.FormValue("ref_" + m)})
		}
		res, err := s.pos.Vender(ctx, se.EmpresaID, se.UsuarioID, t.ID, v)
		if err == nil {
			msg := fmt.Sprintf("Venta registrada: total S/ %s", res.Total.Display())
			if res.Vuelto > 0 {
				msg += fmt.Sprintf(", vuelto S/ %s", res.Vuelto.Display())
			}
			msg += "."
			if res.Aviso != "" {
				msg += " " + res.Aviso
			}
			setFlash(w, msg)
			http.Redirect(w, r, fmt.Sprintf("/pos/turnos/%d/vender?ultima=%d", t.ID, res.CpeID), http.StatusSeeOther)
			return
		}
		m, ok := msgError(err)
		if !ok {
			s.serverError(w, err)
			return
		}
		errs = strings.Split(m, "; ")
	}
	for len(v.Items) < filasVenta {
		v.Items = append(v.Items, pos.ItemVenta{})
	}
	ps, err := s.fac.ProductosParaVender(ctx, se.EmpresaID, "", caja.Lista)
	if err != nil {
		s.serverError(w, err)
		return
	}
	var productos []productoPOS
	for _, p := range ps {
		if p.Series || (p.Moneda != "PEN" && p.Moneda != "") {
			continue
		}
		// the price with taxes, as the voucher computes it
		c := cpe.Comprobante{Tipo: cpe.Boleta, Moneda: "PEN", PorcentajeIGV: "18.00",
			Items: []cpe.Item{{Unidad: p.Unidad, Descripcion: p.Descripcion, Cantidad: "1", ValorUnitario: p.ValorUnitario, TipoIGV: p.TipoIGV}}}
		if cpe.Calcular(&c) != nil {
			continue
		}
		productos = append(productos, productoPOS{p.Codigo, p.Descripcion, c.Items[0].PrecioUnitario, p.CodigoBarras})
	}
	var almacenes any
	if se.Puede("pos_almacen") && s.inv.Activo(ctx, se.EmpresaID) {
		almacenes, _ = s.inv.Almacenes(ctx, se.EmpresaID, true)
	}
	pagos := map[string]string{}
	for _, p := range v.Pagos {
		if p.Importe != 0 {
			pagos[p.Medio] = p.Importe.String()
		}
	}
	s.render(w, r, "po_vender", page{Title: "Vender · " + caja.Nombre, S: se, Active: "po-inicio", Errors: errs, Data: map[string]any{
		"T": t, "Caja": caja, "V": v, "Productos": productos, "Medios": pos.Medios, "NombreMedio": pos.NombreMedio, "Pagos": pagos,
		"Ultima": r.URL.Query().Get("ultima"), "Almacenes": almacenes}})
}

func (s *Server) poTurno(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	t, err := s.pos.Turno(r.Context(), se.EmpresaID, idDe(r, "id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	s.render(w, r, "po_turno", page{Title: "Turno de " + t.Caja, S: se, Active: "po-turnos", Data: map[string]any{
		"T": t, "Medios": pos.Medios, "NombreMedio": pos.NombreMedio}})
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
			Motivo: r.FormValue("motivo")})
		msg = "Movimiento de caja registrado."
		if r.FormValue("volver") == "vender" {
			volver += "/vender"
		}
	case "cerrar":
		msg, err = s.pos.CerrarTurno(ctx, se.EmpresaID, se.UsuarioID, id, parseMonto(r.FormValue("contado")), r.FormValue("observaciones"))
		msg = strings.TrimSpace("Turno cerrado. " + msg)
	case "contabilizar":
		var n, pend int
		n, pend, err = s.pos.Contabilizar(ctx, se.EmpresaID, se.UsuarioID, id)
		msg = fmt.Sprintf("Recibos de cobranza registrados: %d. Ventas en espera de su comprobante: %d.", n, pend)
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
		var err error
		msg := "Configuración guardada."
		switch r.FormValue("que") {
		case "caja":
			c := pos.Caja{ID: atoi(r.FormValue("id"), 0), Codigo: r.FormValue("codigo"), Nombre: r.FormValue("nombre"),
				SerieBoleta: r.FormValue("serie_boleta"), SerieFactura: r.FormValue("serie_factura"), Lista: r.FormValue("lista"),
				CtaEfectivo: r.FormValue("cta_efectivo"), AnexoEfectivo: r.FormValue("anexo_efectivo"), Almacen: r.FormValue("almacen"),
				Activo: r.FormValue("activo") == "on"}
			_, err = s.pos.GuardarCaja(ctx, se.EmpresaID, c)
			msg = "Caja guardada."
		case "area":
			err = s.pos.GuardarArea(ctx, se.EmpresaID, pos.Area{Codigo: r.FormValue("codigo"), Descripcion: r.FormValue("descripcion"),
				CentroCosto: r.FormValue("centro_costo"), Almacen: r.FormValue("almacen"), Comanda: r.FormValue("comanda") == "on",
				Activo: r.FormValue("activo") == "on"})
			msg = "Área guardada."
		default:
			err = s.pos.GuardarConfig(ctx, se.EmpresaID, pos.Config{CtaTarjeta: r.FormValue("cta_tarjeta"), CtaBilletera: r.FormValue("cta_billetera"),
				CtaTransferencia: r.FormValue("cta_transferencia"), AnexoTarjeta: r.FormValue("anexo_tarjeta"),
				AnexoBilletera: r.FormValue("anexo_billetera"), AnexoTransferencia: r.FormValue("anexo_transferencia"),
				CtaFaltante: r.FormValue("cta_faltante"), CtaSobrante: r.FormValue("cta_sobrante"), Stock: r.FormValue("stock")})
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
	s.render(w, r, "po_config", page{Title: "Configuración del punto de venta", S: se, Active: "po-config", Data: map[string]any{
		"Cfg": cfg, "Cajas": cajas, "Series": series, "Listas": listas, "Areas": areas, "Almacenes": almacenes, "Centros": centros,
		"Inventario": s.inv.Activo(ctx, se.EmpresaID)}})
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

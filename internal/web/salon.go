package web

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"contabb/internal/pos"
)

// ---- punto de venta: salón, pedidos, comandas y cocina ----

// puedeSalon tells whether the user takes orders: a cashier (pos) or a
// waiter (pos_pedidos).
func puedeSalon(se *session) bool { return se.Puede("pos") || se.Puede("pos_pedidos") }

// filasPedido is how many product rows the order screen offers to add.
const filasPedido = 5

// poSalon is the dining room of a shift's till: the tables with their
// orders, and the take-away and delivery orders.
func (s *Server) poSalon(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	if !soloPeru(w, r) {
		return
	}
	if !puedeSalon(se) {
		http.Error(w, "sin permiso", http.StatusForbidden)
		return
	}
	ctx := r.Context()
	t, err := s.pos.Turno(ctx, se.EmpresaID, idDe(r, "id"))
	if err != nil || !t.Abierta() {
		http.NotFound(w, r)
		return
	}
	caja, err := s.pos.Caja(ctx, se.EmpresaID, t.CajaID)
	if err != nil {
		s.serverError(w, err)
		return
	}
	mesas, err := s.pos.Mesas(ctx, se.EmpresaID, true)
	if err != nil {
		s.serverError(w, err)
		return
	}
	abiertos, err := s.pos.PedidosAbiertos(ctx, se.EmpresaID, caja.ID)
	if err != nil {
		s.serverError(w, err)
		return
	}
	var otros []pos.Pedido
	for _, p := range abiertos {
		if p.Modalidad == pos.ModalidadLlevar || p.Modalidad == pos.ModalidadDelivery {
			otros = append(otros, p)
		}
	}
	s.render(w, r, "po_salon", page{Title: "Mesas y pedidos · " + caja.Nombre, S: se, Active: "po-inicio", Data: map[string]any{
		"T": t, "Caja": caja, "Mesas": mesas, "Otros": otros, "NombreModalidad": pos.NombreModalidad}})
}

// poNuevoPedido opens an order at a table, to take away or for delivery.
func (s *Server) poNuevoPedido(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	if !puedeSalon(se) {
		http.Error(w, "sin permiso", http.StatusForbidden)
		return
	}
	turno := idDe(r, "id")
	id, err := s.pos.NuevoPedido(r.Context(), se.EmpresaID, se.UsuarioID, turno, pos.Pedido{Modalidad: r.FormValue("modalidad"),
		MesaID: atoi(r.FormValue("mesa"), 0), Personas: atoi(r.FormValue("personas"), 0), Referencia: r.FormValue("referencia"),
		Telefono: r.FormValue("telefono"), Direccion: r.FormValue("direccion")})
	if err != nil {
		if s.flashError(w, err) {
			return
		}
		http.Redirect(w, r, fmt.Sprintf("/pos/turnos/%d/salon", turno), http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/pos/pedidos/%d", id), http.StatusSeeOther)
}

// pedidoDeSalon reads an order for the order screens with the open shift of
// its till.
func (s *Server) pedidoDeSalon(w http.ResponseWriter, r *http.Request) (pos.Pedido, pos.Caja, bool) {
	se := sess(r)
	if !puedeSalon(se) {
		http.Error(w, "sin permiso", http.StatusForbidden)
		return pos.Pedido{}, pos.Caja{}, false
	}
	p, err := s.pos.Pedido(r.Context(), se.EmpresaID, idDe(r, "pid"))
	if err != nil {
		http.NotFound(w, r)
		return p, pos.Caja{}, false
	}
	c, err := s.pos.Caja(r.Context(), se.EmpresaID, p.CajaID)
	if err != nil {
		s.serverError(w, err)
		return p, c, false
	}
	return p, c, true
}

// poPedido is an order of the dining room: its rounds, what to add, and
// the kitchen, pre-bill, charge and table actions.
func (s *Server) poPedido(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	p, caja, ok := s.pedidoDeSalon(w, r)
	if !ok {
		return
	}
	se := sess(r)
	ctx := r.Context()
	ps, _, err := s.productosCaja(ctx, se.EmpresaID, primeroNoVacio(p.Lista, caja.Lista), false)
	if err != nil {
		s.serverError(w, err)
		return
	}
	mesas, _ := s.pos.Mesas(ctx, se.EmpresaID, true)
	abiertos, _ := s.pos.PedidosAbiertos(ctx, se.EmpresaID, caja.ID)
	var otros []pos.Pedido
	for _, x := range abiertos {
		if x.ID != p.ID {
			otros = append(otros, x)
		}
	}
	nuevas := false
	for _, l := range p.Lineas {
		nuevas = nuevas || (l.Enviado == nil && !l.Anulada)
	}
	s.render(w, r, "po_pedido", page{Title: "Pedido " + p.Codigo(), S: se, Active: "po-inicio", Data: map[string]any{
		"P": p, "Caja": caja, "Productos": ps, "Filas": make([]struct{}, filasPedido), "Mesas": mesas, "Otros": otros, "Nuevas": nuevas,
		"NombreModalidad": pos.NombreModalidad, "Cobrar": se.Puede("pos"), "Anular": se.Puede("pos_anular")}})
}

// poPedidoAccion adds products, sends a round to the kitchen, voids a line,
// or moves or joins the order.
func (s *Server) poPedidoAccion(w http.ResponseWriter, r *http.Request) {
	p, _, ok := s.pedidoDeSalon(w, r)
	if !ok {
		return
	}
	se := sess(r)
	ctx := r.Context()
	r.ParseForm()
	volver := fmt.Sprintf("/pos/pedidos/%d", p.ID)
	var err error
	msg := ""
	switch r.PathValue("accion") {
	case "agregar":
		var ls []pos.LineaNueva
		for i := range r.Form["producto"] {
			ls = append(ls, pos.LineaNueva{Producto: formCol(r, "producto", i), Cantidad: formCol(r, "cantidad", i), Nota: formCol(r, "nota", i)})
		}
		err = s.pos.AgregarLineas(ctx, se.EmpresaID, p.ID, ls)
		msg = "Productos agregados; envíelos a cocina."
		if err == nil && r.FormValue("enviar") != "" {
			var ronda int
			if ronda, err = s.pos.Enviar(ctx, se.EmpresaID, p.ID); err == nil {
				volver = fmt.Sprintf("/pos/pedidos/%d/comandas?ronda=%d&imprimir=1", p.ID, ronda)
				msg = fmt.Sprintf("Ronda %d enviada a cocina.", ronda)
			}
		}
	case "enviar":
		var ronda int
		if ronda, err = s.pos.Enviar(ctx, se.EmpresaID, p.ID); err == nil {
			volver = fmt.Sprintf("/pos/pedidos/%d/comandas?ronda=%d&imprimir=1", p.ID, ronda)
			msg = fmt.Sprintf("Ronda %d enviada a cocina.", ronda)
		}
	case "anular":
		err = s.pos.AnularLinea(ctx, se.EmpresaID, se.UsuarioID, p.ID, atoi(r.FormValue("linea"), 0), r.FormValue("motivo"), se.Puede("pos_anular"))
		msg = "Línea anulada."
	case "mover":
		err = s.pos.MoverPedido(ctx, se.EmpresaID, p.ID, atoi(r.FormValue("mesa"), 0))
		msg = "Pedido movido de mesa."
	case "unir":
		destino, _ := strconv.ParseInt(r.FormValue("destino"), 10, 64)
		err = s.pos.UnirPedidos(ctx, se.EmpresaID, p.ID, destino)
		volver, msg = fmt.Sprintf("/pos/pedidos/%d", destino), "Pedidos unidos."
	default:
		http.NotFound(w, r)
		return
	}
	if err != nil {
		if s.flashError(w, err) {
			return
		}
		volver = fmt.Sprintf("/pos/pedidos/%d", p.ID)
	} else {
		setFlash(w, msg)
	}
	http.Redirect(w, r, volver, http.StatusSeeOther)
}

// poPrecuenta prints what is left to charge of an order; it is not a
// voucher.
func (s *Server) poPrecuenta(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	_, caja, ok := s.pedidoDeSalon(w, r)
	if !ok {
		return
	}
	se := sess(r)
	p, comp, err := s.pos.Precuenta(r.Context(), se.EmpresaID, idDe(r, "pid"))
	if err != nil {
		if m, ok := msgError(err); ok {
			setFlash(w, m)
			http.Redirect(w, r, fmt.Sprintf("/pos/pedidos/%d", p.ID), http.StatusSeeOther)
			return
		}
		s.serverError(w, err)
		return
	}
	cfg, _ := s.fac.Config(r.Context(), se.EmpresaID)
	s.render(w, r, "po_precuenta", page{Title: "Precuenta " + p.Codigo(), S: se, Active: "po-inicio", Data: map[string]any{
		"P": p, "V": comp, "C": cfg, "Ancho": caja.AnchoTicket, "Partes": []int{2, 3, 4, 5, 6}, "Turno": caja.Turno}})
}

// poComandas prints the kitchen tickets of a round; with ?imprimir=1 the
// page prints itself (silently in a kiosk-mode browser).
func (s *Server) poComandas(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	p, caja, ok := s.pedidoDeSalon(w, r)
	if !ok {
		return
	}
	se := sess(r)
	list, err := s.pos.Comandas(r.Context(), se.EmpresaID, "", p.ID, atoi(r.URL.Query().Get("ronda"), 0))
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "po_comandas", page{Title: "Comandas " + p.Codigo(), S: se, Active: "po-inicio", Data: map[string]any{
		"P": p, "Lista": list, "Ancho": caja.AnchoTicket, "Imprimir": r.URL.Query().Get("imprimir") == "1",
		"NombreModalidad": pos.NombreModalidad}})
}

// poCocina is the kitchen screen of an area: the tickets not ready yet, oldest
// first. It reloads itself.
func (s *Server) poCocina(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	if !puedeSalon(se) {
		http.Error(w, "sin permiso", http.StatusForbidden)
		return
	}
	ctx := r.Context()
	area := strings.ToUpper(strings.TrimSpace(r.FormValue("area")))
	if r.Method == http.MethodPost {
		s.pos.MarcarLista(ctx, se.EmpresaID, idDe(r, "cid"))
		http.Redirect(w, r, "/pos/cocina?area="+area, http.StatusSeeOther)
		return
	}
	list, err := s.pos.Comandas(ctx, se.EmpresaID, area, 0, 0)
	if err != nil {
		s.serverError(w, err)
		return
	}
	areas, _ := s.pos.Areas(ctx, se.EmpresaID, true)
	s.render(w, r, "po_cocina", page{Title: "Cocina", S: se, Active: "po-cocina", Data: map[string]any{
		"Lista": list, "Area": area, "Areas": areas, "NombreModalidad": pos.NombreModalidad}})
}

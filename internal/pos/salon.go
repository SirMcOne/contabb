package pos

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"contabb/internal/contab"
	"contabb/internal/localization/pe/cpe"
)

// ---- salón: mesas, rondas, comandas y cuenta dividida ----

// cobroDePedido checks that what a sale charges of an order's lines is
// still pending.
func (s *Service) cobroDePedido(ctx context.Context, empresa int, v Venta) error {
	p, err := s.Pedido(ctx, empresa, v.PedidoID)
	if err != nil {
		return err
	}
	pend := map[int]*LineaPedido{}
	for i := range p.Lineas {
		pend[p.Lineas[i].Linea] = &p.Lineas[i]
	}
	cobra := map[int]string{}
	for _, it := range v.Items {
		if it.Linea == 0 || strings.TrimSpace(it.Producto) == "" {
			continue
		}
		l, ok := pend[it.Linea]
		if !ok || !l.Pendiente() {
			return contab.ValidationError{fmt.Sprintf("la línea %d de la cuenta ya está cobrada o anulada", it.Linea)}
		}
		q := decimal(primero(strings.TrimSpace(it.Cantidad), "1"))
		if prev, ok := cobra[it.Linea]; ok {
			q.Add(q, decimal(prev))
		}
		if q.Cmp(l.PorCobrar()) > 0 {
			return contab.ValidationError{fmt.Sprintf("%s: quedan %s por cobrar", l.Producto, texto(l.PorCobrar()))}
		}
		cobra[it.Linea] = texto(q)
	}
	return nil
}

// Mesa is a table of the dining room.
type Mesa struct {
	ID                   int
	Codigo, Nombre, Zona string
	Capacidad            int
	Activo               bool
	// its open order, if any
	PedidoID int64
	Desde    *time.Time
	Personas int
	Lineas   int
}

// Ocupada tells whether the table has an open order.
func (m Mesa) Ocupada() bool { return m.PedidoID != 0 }

// Mesas lists the tables, by zone and code, with their open order.
func (s *Service) Mesas(ctx context.Context, empresa int, soloActivas bool) ([]Mesa, error) {
	rows, err := s.pool.Query(ctx, `SELECT m.id, m.codigo, m.nombre, m.zona, m.capacidad, m.activo, COALESCE(p.id, 0), p.creado, COALESCE(p.personas, 0),
			COALESCE((SELECT count(*) FROM pos_pedido_lineas l WHERE l.pedido_id = p.id AND NOT l.anulada), 0)::int
		FROM pos_mesas m LEFT JOIN pos_pedidos p ON p.mesa_id = m.id AND p.estado = 'abierto'
		WHERE m.empresa_id=$1 AND (m.activo OR NOT $2) ORDER BY m.zona, m.codigo`, empresa, soloActivas)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Mesa])
}

// GuardarMesa creates a table (ID 0) or changes one.
func (s *Service) GuardarMesa(ctx context.Context, empresa int, m Mesa) error {
	m.Codigo, m.Nombre, m.Zona = strings.ToUpper(strings.TrimSpace(m.Codigo)), strings.TrimSpace(m.Nombre), strings.TrimSpace(m.Zona)
	if m.Nombre == "" {
		m.Nombre = "Mesa " + m.Codigo
	}
	switch {
	case m.Codigo == "":
		return contab.ValidationError{"indique el código de la mesa"}
	case m.Capacidad < 0:
		return contab.ValidationError{"la capacidad no puede ser negativa"}
	}
	var err error
	if m.ID == 0 {
		_, err = s.pool.Exec(ctx, `INSERT INTO pos_mesas (empresa_id, codigo, nombre, zona, capacidad, activo) VALUES ($1,$2,$3,$4,$5,$6)
			ON CONFLICT (empresa_id, codigo) DO UPDATE SET nombre=EXCLUDED.nombre, zona=EXCLUDED.zona, capacidad=EXCLUDED.capacidad,
				activo=EXCLUDED.activo`, empresa, m.Codigo, m.Nombre, m.Zona, m.Capacidad, m.Activo)
	} else {
		_, err = s.pool.Exec(ctx, `UPDATE pos_mesas SET codigo=$3, nombre=$4, zona=$5, capacidad=$6, activo=$7 WHERE id=$1 AND empresa_id=$2`,
			m.ID, empresa, m.Codigo, m.Nombre, m.Zona, m.Capacidad, m.Activo)
	}
	if err != nil && strings.Contains(err.Error(), "pos_mesas_empresa_id_codigo_key") {
		return contab.ValidationError{"ya hay una mesa con el código " + m.Codigo}
	}
	return err
}

// NuevoPedido opens an order of a shift's till: at a table (salon), to take
// away or for delivery. A table holds one open order; a delivery takes the
// setup's delivery fee as its first line.
func (s *Service) NuevoPedido(ctx context.Context, empresa, usuario int, turno int64, p Pedido) (int64, error) {
	if err := s.abierto(ctx, empresa, turno); err != nil {
		return 0, err
	}
	var caja int
	s.pool.QueryRow(ctx, `SELECT caja_id FROM pos_turnos WHERE id=$1`, turno).Scan(&caja)
	c, err := s.Caja(ctx, empresa, caja)
	if err != nil {
		return 0, err
	}
	p.Referencia, p.Telefono, p.Direccion = strings.TrimSpace(p.Referencia), strings.TrimSpace(p.Telefono), strings.TrimSpace(p.Direccion)
	var errs contab.ValidationError
	if p.Modalidad == ModalidadDirecta || !slices.Contains(Modalidades, p.Modalidad) || !c.Ofrece(p.Modalidad) {
		errs = append(errs, "la caja no atiende "+strings.ToLower(primero(NombreModalidad[p.Modalidad], p.Modalidad)))
	}
	switch p.Modalidad {
	case ModalidadSalon:
		var libre bool
		s.pool.QueryRow(ctx, `SELECT activo AND NOT EXISTS (SELECT 1 FROM pos_pedidos WHERE mesa_id = m.id AND estado = 'abierto')
			FROM pos_mesas m WHERE id=$1 AND empresa_id=$2`, p.MesaID, empresa).Scan(&libre)
		if !libre {
			errs = append(errs, "la mesa no existe o ya está ocupada")
		}
	case ModalidadLlevar:
		if p.Referencia == "" {
			errs = append(errs, "indique el nombre del cliente")
		}
	case ModalidadDelivery:
		if p.Referencia == "" || p.Telefono == "" || p.Direccion == "" {
			errs = append(errs, "un delivery necesita el nombre, el teléfono y la dirección del cliente")
		}
	}
	if len(errs) > 0 {
		return 0, errs
	}
	var mesa *int
	if p.Modalidad == ModalidadSalon {
		mesa = &p.MesaID
	}
	var id int64
	err = s.pool.QueryRow(ctx, `INSERT INTO pos_pedidos (empresa_id, caja_id, numero, modalidad, referencia, telefono, direccion, mesa_id, personas,
			usuario_id, mozo_id)
		VALUES ($1, $2, COALESCE((SELECT max(numero) FROM pos_pedidos WHERE empresa_id=$1), 0) + 1, $3, $4, $5, $6, $7, $8, $9, $9) RETURNING id`,
		empresa, caja, p.Modalidad, p.Referencia, p.Telefono, p.Direccion, mesa, max(p.Personas, 0), nullUsuario(usuario)).Scan(&id)
	if err != nil && strings.Contains(err.Error(), "pos_pedidos_mesa") {
		return 0, contab.ValidationError{"la mesa ya está ocupada"}
	}
	if err != nil {
		return 0, err
	}
	if p.Modalidad == ModalidadDelivery {
		cfg, err := s.Config(ctx, empresa)
		if err != nil {
			return id, err
		}
		if cfg.ProductoRecargo != "" {
			// the fee needs no kitchen: it goes as already sent
			if _, err := s.pool.Exec(ctx, `INSERT INTO pos_pedido_lineas (pedido_id, linea, producto, cantidad, enviado) VALUES ($1, 1, $2, 1, now())`,
				id, cfg.ProductoRecargo); err != nil {
				return id, err
			}
		}
	}
	return id, nil
}

// LineaNueva is a product added to an order, with the note for the kitchen.
type LineaNueva struct {
	Producto, Cantidad, Nota string
}

// AgregarLineas adds products to an open order, not sent to the kitchen
// yet. They are checked as a sale would check them and take their area.
func (s *Service) AgregarLineas(ctx context.Context, empresa int, pedido int64, lineas []LineaNueva) error {
	p, err := s.Pedido(ctx, empresa, pedido)
	if err != nil {
		return err
	}
	if p.Estado != "abierto" {
		return contab.ValidationError{"el pedido ya está " + p.Estado}
	}
	c, err := s.Caja(ctx, empresa, p.CajaID)
	if err != nil {
		return err
	}
	v := Venta{Tipo: cpe.Boleta, Lista: p.Lista}
	var notas []string
	for _, l := range lineas {
		if strings.TrimSpace(l.Producto) == "" {
			continue
		}
		v.Items = append(v.Items, ItemVenta{Producto: l.Producto, Cantidad: l.Cantidad})
		notas = append(notas, strings.TrimSpace(l.Nota))
	}
	if len(v.Items) == 0 {
		return contab.ValidationError{"agregue al menos un producto"}
	}
	comp, err := s.Preparar(ctx, empresa, c, v)
	if err != nil {
		return err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var ultima int
	tx.QueryRow(ctx, `SELECT COALESCE(max(linea), 0) FROM pos_pedido_lineas WHERE pedido_id=$1`, pedido).Scan(&ultima)
	for i, it := range comp.Items {
		if _, err := tx.Exec(ctx, `INSERT INTO pos_pedido_lineas (pedido_id, linea, producto, cantidad, nota, area) VALUES ($1,$2,$3,$4,$5,$6)`,
			pedido, ultima+i+1, it.Producto, it.Cantidad, notas[i], it.Area); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// Enviar sends the order's new lines to the kitchen as a new round, with a
// kitchen ticket per area that prints them (lines with no area go on one
// general ticket). It returns the round.
func (s *Service) Enviar(ctx context.Context, empresa int, pedido int64) (int, error) {
	p, err := s.Pedido(ctx, empresa, pedido)
	if err != nil {
		return 0, err
	}
	if p.Estado != "abierto" {
		return 0, contab.ValidationError{"el pedido ya está " + p.Estado}
	}
	areas, err := s.areasPorCodigo(ctx, empresa)
	if err != nil {
		return 0, err
	}
	ronda := 1
	nuevas := map[string]bool{}
	var orden []string
	for _, l := range p.Lineas {
		if l.Ronda >= ronda {
			ronda = l.Ronda + 1
		}
		if l.Enviado != nil || l.Anulada {
			continue
		}
		a, ok := areas[l.Area]
		if l.Area != "" && ok && !a.Comanda {
			nuevas["-"] = true // sent, with no ticket
			continue
		}
		if !nuevas[l.Area] {
			orden = append(orden, l.Area)
		}
		nuevas[l.Area] = true
	}
	if len(nuevas) == 0 {
		return 0, contab.ValidationError{"no hay productos nuevos para enviar a cocina"}
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `UPDATE pos_pedido_lineas SET enviado=now(), ronda=$2 WHERE pedido_id=$1 AND enviado IS NULL AND NOT anulada`,
		pedido, ronda); err != nil {
		return 0, err
	}
	for _, a := range orden {
		if _, err := tx.Exec(ctx, `INSERT INTO pos_comandas (empresa_id, pedido_id, area, ronda) VALUES ($1,$2,$3,$4)`, empresa, pedido, a, ronda); err != nil {
			return 0, err
		}
	}
	return ronda, tx.Commit(ctx)
}

// AnularLinea removes a line of an open order: one not sent to the kitchen
// is just deleted; one sent needs the pos_anular permission and a reason,
// and stays on record as voided.
func (s *Service) AnularLinea(ctx context.Context, empresa, usuario int, pedido int64, linea int, motivo string, puede bool) error {
	p, err := s.Pedido(ctx, empresa, pedido)
	if err != nil {
		return err
	}
	if p.Estado != "abierto" {
		return contab.ValidationError{"el pedido ya está " + p.Estado}
	}
	var l *LineaPedido
	for i := range p.Lineas {
		if p.Lineas[i].Linea == linea {
			l = &p.Lineas[i]
		}
	}
	motivo = strings.TrimSpace(motivo)
	switch {
	case l == nil || l.Anulada:
		return contab.ValidationError{"la línea no existe o ya está anulada"}
	case decimal(l.Cobrada).Sign() > 0:
		return contab.ValidationError{"la línea ya está cobrada en parte"}
	case l.Enviado == nil:
		_, err = s.pool.Exec(ctx, `DELETE FROM pos_pedido_lineas WHERE pedido_id=$1 AND linea=$2`, pedido, linea)
		return err
	case !puede:
		return contab.ValidationError{"la línea ya se envió a cocina: anularla requiere el permiso de anular"}
	case motivo == "":
		return contab.ValidationError{"indique el motivo de la anulación"}
	}
	_, err = s.pool.Exec(ctx, `UPDATE pos_pedido_lineas SET anulada=true, anulada_por=$3, motivo=$4 WHERE pedido_id=$1 AND linea=$2`,
		pedido, linea, nullUsuario(usuario), motivo)
	return err
}

// MoverPedido moves a table's order to another free table.
func (s *Service) MoverPedido(ctx context.Context, empresa int, pedido int64, mesa int) error {
	p, err := s.Pedido(ctx, empresa, pedido)
	if err != nil {
		return err
	}
	if p.Estado != "abierto" || p.MesaID == 0 {
		return contab.ValidationError{"solo se mueve el pedido abierto de una mesa"}
	}
	_, err = s.pool.Exec(ctx, `UPDATE pos_pedidos SET mesa_id=$3 WHERE id=$1 AND empresa_id=$2
		AND EXISTS (SELECT 1 FROM pos_mesas WHERE id=$3 AND empresa_id=$2 AND activo)`, pedido, empresa, mesa)
	if err != nil && strings.Contains(err.Error(), "pos_pedidos_mesa") {
		return contab.ValidationError{"la mesa de destino está ocupada: únalas"}
	}
	return err
}

// UnirPedidos passes the lines (and kitchen tickets) of an open order to
// another open order of the same till and closes the first as voided.
func (s *Service) UnirPedidos(ctx context.Context, empresa int, origen, destino int64) error {
	a, err := s.Pedido(ctx, empresa, origen)
	if err != nil {
		return err
	}
	b, err := s.Pedido(ctx, empresa, destino)
	if err != nil {
		return err
	}
	switch {
	case origen == destino:
		return contab.ValidationError{"elija otro pedido para unir"}
	case a.Estado != "abierto" || b.Estado != "abierto":
		return contab.ValidationError{"solo se unen pedidos abiertos"}
	case a.CajaID != b.CajaID:
		return contab.ValidationError{"los pedidos son de cajas distintas"}
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var ultima int
	tx.QueryRow(ctx, `SELECT COALESCE(max(linea), 0) FROM pos_pedido_lineas WHERE pedido_id=$1`, destino).Scan(&ultima)
	if _, err := tx.Exec(ctx, `UPDATE pos_pedido_lineas SET pedido_id=$2, linea = linea + $3 WHERE pedido_id=$1`, origen, destino, ultima); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE pos_comandas SET pedido_id=$2 WHERE pedido_id=$1`, origen, destino); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE pos_pedidos SET estado='anulado', cerrado=now(), referencia = trim(referencia || ' (unido a ' || $3 || ')')
		WHERE id=$1 AND empresa_id=$2`, origen, empresa, b.Codigo()); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Precuenta is what is left to charge of an order, priced as a sale would
// price it now; it is not a voucher.
func (s *Service) Precuenta(ctx context.Context, empresa int, pedido int64) (Pedido, cpe.Comprobante, error) {
	p, err := s.Pedido(ctx, empresa, pedido)
	if err != nil {
		return p, cpe.Comprobante{}, err
	}
	c, err := s.Caja(ctx, empresa, p.CajaID)
	if err != nil {
		return p, cpe.Comprobante{}, err
	}
	v := p.VentaDePedido()
	v.Tipo, v.ClienteDoc, v.ClienteNombre = cpe.Boleta, "", ""
	if len(v.Items) == 0 {
		return p, cpe.Comprobante{}, contab.ValidationError{"el pedido no tiene nada por cobrar"}
	}
	comp, err := s.Preparar(ctx, empresa, c, v)
	return p, comp, err
}

// Comanda is a kitchen ticket: the lines of one round for one area.
type Comanda struct {
	ID       int64
	Pedido   Pedido
	Area     string
	Ronda    int
	Creado   time.Time
	Lista    *time.Time
	Lineas   []LineaPedido
	AreaDesc string
}

// Comandas lists the kitchen tickets of an area ("" for all) not marked
// ready, oldest first, or those of one round of an order (pedido and
// ronda not zero), ready or not.
func (s *Service) Comandas(ctx context.Context, empresa int, area string, pedido int64, ronda int) ([]Comanda, error) {
	q := `SELECT k.id, k.pedido_id, k.area, k.ronda, k.creado, k.lista, COALESCE(a.descripcion, '')
		FROM pos_comandas k LEFT JOIN pos_areas a ON a.empresa_id = k.empresa_id AND a.codigo = k.area WHERE k.empresa_id=$1`
	args := []any{empresa}
	if pedido != 0 {
		q += ` AND k.pedido_id=$2 AND k.ronda=$3`
		args = append(args, pedido, ronda)
	} else {
		q += ` AND k.lista IS NULL AND ($2 = '-' OR k.area = $2)`
		args = append(args, primero(area, "-"))
	}
	rows, err := s.pool.Query(ctx, q+` ORDER BY k.id`, args...)
	if err != nil {
		return nil, err
	}
	type fila struct {
		Comanda
		pedido int64
	}
	var list []fila
	for rows.Next() {
		var f fila
		if err := rows.Scan(&f.ID, &f.pedido, &f.Area, &f.Ronda, &f.Creado, &f.Lista, &f.AreaDesc); err != nil {
			rows.Close()
			return nil, err
		}
		list = append(list, f)
	}
	rows.Close()
	out := make([]Comanda, 0, len(list))
	pedidos := map[int64]Pedido{}
	for _, f := range list {
		p, ok := pedidos[f.pedido]
		if !ok {
			if p, err = s.Pedido(ctx, empresa, f.pedido); err != nil {
				return nil, err
			}
			pedidos[f.pedido] = p
		}
		f.Pedido = p
		for _, l := range p.Lineas {
			if l.Ronda == f.Ronda && l.Area == f.Area {
				f.Lineas = append(f.Lineas, l)
			}
		}
		out = append(out, f.Comanda)
	}
	return out, nil
}

// MarcarLista marks a kitchen ticket as ready.
func (s *Service) MarcarLista(ctx context.Context, empresa int, id int64) error {
	_, err := s.pool.Exec(ctx, `UPDATE pos_comandas SET lista=now() WHERE id=$1 AND empresa_id=$2 AND lista IS NULL`, id, empresa)
	return err
}

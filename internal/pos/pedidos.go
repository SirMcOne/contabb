package pos

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"contabb/internal/contab"
	"contabb/internal/localization/pe/cpe"
)

// ---- pedidos: cuentas en espera ----

// Pedido is an open account of a till: a sale put on hold to charge later.
// It belongs to the till, not to a shift, so it outlives the shift.
type Pedido struct {
	ID                        int64
	CajaID                    int
	Numero                    int
	Modalidad                 string
	Referencia                string
	Tipo                      string // the voucher it will take
	ClienteDoc, ClienteNombre string
	Lista                     string
	Estado                    string // abierto, cobrado or anulado
	Usuario                   string
	Creado                    time.Time
	MesaID                    int
	Mesa                      string // the table's name
	Personas                  int
	Telefono, Direccion       string // of a delivery
	Lineas                    []LineaPedido
}

// Codigo is the order's printed number.
func (p Pedido) Codigo() string { return fmt.Sprintf("P-%06d", p.Numero) }

// LineaPedido is a product of an order; the price comes when it is charged.
type LineaPedido struct {
	Linea             int
	Producto          string
	Descripcion       string
	Cantidad, Cobrada string
	Almacen, Nota     string
	Anulada           bool
	Area              string
	Ronda             int        // the round it went to the kitchen in; 0: not sent
	Enviado           *time.Time // when it was sent to the kitchen
	Motivo            string     // why it was voided after being sent
}

// Pendiente tells whether part of the line is left to charge.
func (l LineaPedido) Pendiente() bool { return !l.Anulada && l.PorCobrar().Sign() > 0 }

// PorCobrar is the quantity left to charge of a line.
func (l LineaPedido) PorCobrar() *big.Rat {
	if l.Anulada {
		return new(big.Rat)
	}
	q, c := decimal(l.Cantidad), decimal(l.Cobrada)
	return q.Sub(q, c)
}

// decimal reads a quantity; an invalid one is zero.
func decimal(s string) *big.Rat {
	r, ok := new(big.Rat).SetString(strings.TrimSpace(s))
	if !ok {
		return new(big.Rat)
	}
	return r
}

// texto writes a quantity with up to 10 decimals, as a voucher takes it.
func texto(r *big.Rat) string {
	s := r.FloatString(10)
	if strings.Contains(s, ".") {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	return s
}

const pedidoSelect = `SELECT p.id, p.caja_id, p.numero, p.modalidad, p.referencia, p.tipo, p.cliente_doc, p.cliente_nombre, p.lista, p.estado,
		COALESCE(u.alias, ''), p.creado, COALESCE(p.mesa_id, 0), COALESCE(m.nombre, ''), p.personas, p.telefono, p.direccion
	FROM pos_pedidos p LEFT JOIN usuarios u ON u.id = p.usuario_id LEFT JOIN pos_mesas m ON m.id = p.mesa_id`

func scanPedido(r pgx.CollectableRow) (Pedido, error) {
	var p Pedido
	return p, r.Scan(&p.ID, &p.CajaID, &p.Numero, &p.Modalidad, &p.Referencia, &p.Tipo, &p.ClienteDoc, &p.ClienteNombre, &p.Lista, &p.Estado,
		&p.Usuario, &p.Creado, &p.MesaID, &p.Mesa, &p.Personas, &p.Telefono, &p.Direccion)
}

// PedidosAbiertos lists the orders on hold of a till, oldest first, with
// their lines.
func (s *Service) PedidosAbiertos(ctx context.Context, empresa, caja int) ([]Pedido, error) {
	rows, err := s.pool.Query(ctx, pedidoSelect+` WHERE p.empresa_id=$1 AND p.caja_id=$2 AND p.estado = 'abierto' ORDER BY p.id`, empresa, caja)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, scanPedido)
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].Lineas, err = s.lineasPedido(ctx, empresa, list[i].ID); err != nil {
			return nil, err
		}
	}
	return list, nil
}

// Pedido reads an order with its lines.
func (s *Service) Pedido(ctx context.Context, empresa int, id int64) (Pedido, error) {
	rows, err := s.pool.Query(ctx, pedidoSelect+` WHERE p.id=$1 AND p.empresa_id=$2`, id, empresa)
	if err != nil {
		return Pedido{}, err
	}
	p, err := pgx.CollectExactlyOneRow(rows, scanPedido)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, contab.ValidationError{"la cuenta en espera no existe"}
	}
	if err != nil {
		return p, err
	}
	p.Lineas, err = s.lineasPedido(ctx, empresa, id)
	return p, err
}

func (s *Service) lineasPedido(ctx context.Context, empresa int, id int64) ([]LineaPedido, error) {
	rows, err := s.pool.Query(ctx, `SELECT l.linea, l.producto, COALESCE(p.descripcion, ''), trim_scale(l.cantidad)::text, trim_scale(l.cobrada)::text,
			l.almacen, l.nota, l.anulada, l.area, l.ronda, l.enviado, l.motivo
		FROM pos_pedido_lineas l LEFT JOIN productos p ON p.empresa_id = $2 AND p.codigo = l.producto
		WHERE l.pedido_id=$1 ORDER BY l.linea`, id, empresa)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[LineaPedido])
}

// pedidoAbierto checks that an order is open and belongs to the till.
func (s *Service) pedidoAbierto(ctx context.Context, empresa, caja int, id int64) error {
	var estado string
	var deCaja int
	if err := s.pool.QueryRow(ctx, `SELECT estado, caja_id FROM pos_pedidos WHERE id=$1 AND empresa_id=$2`, id, empresa).Scan(&estado, &deCaja); err != nil {
		return contab.ValidationError{"la cuenta en espera no existe"}
	}
	switch {
	case deCaja != caja:
		return contab.ValidationError{"la cuenta en espera es de otra caja"}
	case estado != "abierto":
		return contab.ValidationError{"la cuenta en espera ya está " + estado}
	}
	return nil
}

// PonerEnEspera keeps the sale typed at the till as an order on hold (a new
// one, or the one it came from with its lines replaced) and returns it. The
// products are checked as a sale would check them.
func (s *Service) PonerEnEspera(ctx context.Context, empresa, usuario int, turno int64, v Venta) (int64, error) {
	if err := s.abierto(ctx, empresa, turno); err != nil {
		return 0, err
	}
	var caja int
	s.pool.QueryRow(ctx, `SELECT caja_id FROM pos_turnos WHERE id=$1`, turno).Scan(&caja)
	c, err := s.Caja(ctx, empresa, caja)
	if err != nil {
		return 0, err
	}
	if v.PedidoID != 0 {
		if err := s.pedidoAbierto(ctx, empresa, caja, v.PedidoID); err != nil {
			return 0, err
		}
		var tocado bool
		s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pos_pedido_lineas WHERE pedido_id=$1 AND (enviado IS NOT NULL OR cobrada > 0))`,
			v.PedidoID).Scan(&tocado)
		if tocado {
			return 0, contab.ValidationError{"la cuenta ya fue enviada a cocina o cobrada en parte: cámbiela desde la pantalla del pedido"}
		}
	}
	// the customer is optional on hold: check only the products
	prueba := v
	prueba.Tipo, prueba.ClienteDoc, prueba.ClienteNombre = cpe.Boleta, "", ""
	if v.Tipo != cpe.Factura {
		v.Tipo = cpe.Boleta
	}
	comp, err := s.Preparar(ctx, empresa, c, prueba)
	if err != nil {
		return 0, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	id := v.PedidoID
	ref := strings.TrimSpace(v.Referencia)
	if id == 0 {
		err = tx.QueryRow(ctx, `INSERT INTO pos_pedidos (empresa_id, caja_id, numero, referencia, tipo, cliente_doc, cliente_nombre, lista, usuario_id)
			VALUES ($1, $2, COALESCE((SELECT max(numero) FROM pos_pedidos WHERE empresa_id=$1), 0) + 1, $3, $4, $5, $6, $7, $8) RETURNING id`,
			empresa, caja, ref, v.Tipo, strings.TrimSpace(v.ClienteDoc), strings.TrimSpace(v.ClienteNombre), v.Lista, nullUsuario(usuario)).Scan(&id)
	} else {
		_, err = tx.Exec(ctx, `UPDATE pos_pedidos SET referencia=$3, tipo=$4, cliente_doc=$5, cliente_nombre=$6, lista=$7 WHERE id=$1 AND empresa_id=$2`,
			id, empresa, ref, v.Tipo, strings.TrimSpace(v.ClienteDoc), strings.TrimSpace(v.ClienteNombre), v.Lista)
		if err == nil {
			_, err = tx.Exec(ctx, `DELETE FROM pos_pedido_lineas WHERE pedido_id=$1`, id)
		}
	}
	if err != nil {
		return 0, err
	}
	for i, it := range comp.Items {
		if _, err := tx.Exec(ctx, `INSERT INTO pos_pedido_lineas (pedido_id, linea, producto, cantidad, almacen) VALUES ($1,$2,$3,$4,$5)`,
			id, i+1, it.Producto, it.Cantidad, strings.ToUpper(strings.TrimSpace(itemAlmacen(v, i)))); err != nil {
			return 0, err
		}
	}
	return id, tx.Commit(ctx)
}

// itemAlmacen is the warehouse the cashier chose for the i-th product
// typed, counting only the rows with a product.
func itemAlmacen(v Venta, i int) string {
	n := 0
	for _, it := range v.Items {
		if strings.TrimSpace(it.Producto) == "" {
			continue
		}
		if n == i {
			return it.Almacen
		}
		n++
	}
	return ""
}

// AnularPedido voids an order on hold.
func (s *Service) AnularPedido(ctx context.Context, empresa int, id int64) error {
	tag, err := s.pool.Exec(ctx, `UPDATE pos_pedidos SET estado='anulado', cerrado=now() WHERE id=$1 AND empresa_id=$2 AND estado='abierto'`, id, empresa)
	if err == nil && tag.RowsAffected() == 0 {
		return contab.ValidationError{"la cuenta en espera no existe o ya no está abierta"}
	}
	return err
}

// VentaDePedido is the sale an order brings back to the screen: what is
// left to charge of its lines, its customer and price list.
func (p Pedido) VentaDePedido() Venta { return p.VentaParte(1) }

// VentaParte is one of the partes equal parts left to charge of an order:
// each line's pending quantity divided by partes (the last part takes
// what is left, so the parts add up exactly).
func (p Pedido) VentaParte(partes int) Venta {
	if partes < 1 {
		partes = 1
	}
	v := Venta{Tipo: p.Tipo, ClienteDoc: p.ClienteDoc, ClienteNombre: p.ClienteNombre, Lista: p.Lista, PedidoID: p.ID, Referencia: p.Referencia}
	for _, l := range p.Lineas {
		if !l.Pendiente() {
			continue
		}
		q := l.PorCobrar()
		if partes > 1 {
			q.Quo(q, big.NewRat(int64(partes), 1))
			q = decimal(q.FloatString(10)) // a voucher takes 10 decimals
		}
		if q.Sign() > 0 {
			v.Items = append(v.Items, ItemVenta{Producto: l.Producto, Cantidad: texto(q), Almacen: l.Almacen, Linea: l.Linea})
		}
	}
	return v
}

// Ticket is the voucher (or the sales order) of a till sale and the width
// of its till's roll.
func (s *Service) Ticket(ctx context.Context, empresa int, venta int64) (cpeID, ordenID int64, ancho int, err error) {
	err = s.pool.QueryRow(ctx, `SELECT COALESCE(v.cpe_id, 0), COALESCE(v.orden_id, 0), c.ancho_ticket FROM pos_ventas v
			JOIN pos_turnos t ON t.id = v.turno_id JOIN pos_cajas c ON c.id = t.caja_id
		WHERE v.id=$1 AND v.empresa_id=$2`, venta, empresa).Scan(&cpeID, &ordenID, &ancho)
	return cpeID, ordenID, ancho, err
}

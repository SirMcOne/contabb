package facturacion

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"contabb/internal/contab"
	"contabb/internal/localization/pe/cpe"
	"contabb/internal/localization/pe/gre"
)

// States of a sales order, derived from its vouchers.
const (
	OrdenPendiente = "pendiente" // nothing invoiced yet
	OrdenParcial   = "parcial"   // part invoiced, the rest still to be
	OrdenEnCanje   = "en canje"  // one of its vouchers is still a draft
	OrdenCanjeada  = "canjeada"  // every line invoiced
	OrdenCerrada   = "cerrada"   // part invoiced; the rest will not be
	OrdenAnulada   = "anulada"
)

// States of the delivery of an order by guías de remisión.
const (
	EntregaParcial  = "entrega parcial"
	EntregaCompleta = "entregada"
)

// cpeVigente keeps the vouchers (v) that count: voided or rejected ones
// leave their quantities to be invoiced again.
const cpeVigente = `v.estado NOT IN ('anulado', 'rechazado')`

// facturadaLinea and entregadaLinea are the quantities of an order line
// (l) invoiced and delivered so far.
const (
	facturadaLinea = `COALESCE((SELECT sum(c.cantidad) FROM ordenes_venta_canjes c JOIN cpe v ON v.id = c.cpe_id
		WHERE c.orden_id = l.orden_id AND c.linea = l.linea AND ` + cpeVigente + `), 0)`
	entregadaLinea = `COALESCE((SELECT sum(NULLIF(it.x->>'cantidad', '')::numeric) FROM guias g
		CROSS JOIN LATERAL jsonb_array_elements(g.datos->'items') it(x)
		WHERE g.orden_id = l.orden_id AND g.estado NOT IN ('anulado', 'rechazado') AND (it.x->>'linea_orden')::int = l.linea), 0)`
)

// ordenAvance joins to each order (o) its vouchers (k), how many of its
// lines are still to be invoiced or delivered (p) and its guías (e).
const ordenAvance = ` LEFT JOIN LATERAL (
		SELECT bool_or(v.estado = 'borrador') AS borrador, count(DISTINCT v.id) AS docs,
			(array_agg(v.id ORDER BY v.id DESC))[1] AS ultimo,
			(array_agg(v.serie || '-' || COALESCE(v.numero::text, 'borrador') ORDER BY v.id DESC))[1] AS ultimo_doc
		FROM ordenes_venta_canjes c JOIN cpe v ON v.id = c.cpe_id WHERE c.orden_id = o.id AND ` + cpeVigente + `) k ON true
	LEFT JOIN LATERAL (
		SELECT count(*) FILTER (WHERE l.cantidad > ` + facturadaLinea + `) AS por_facturar,
			count(*) FILTER (WHERE l.cantidad > ` + entregadaLinea + `) AS por_entregar
		FROM ordenes_venta_lineas l WHERE l.orden_id = o.id) p ON true
	LEFT JOIN LATERAL (SELECT count(*) AS guias FROM guias g WHERE g.orden_id = o.id AND g.estado NOT IN ('anulado', 'rechazado')) e ON true`

// ordenEstado and ordenEntrega compute an order's states over ordenAvance.
const (
	ordenEstado = `CASE WHEN o.anulada THEN 'anulada' WHEN k.borrador THEN 'en canje' WHEN k.docs = 0 THEN 'pendiente'
		WHEN p.por_facturar = 0 THEN 'canjeada' WHEN o.cerrada THEN 'cerrada' ELSE 'parcial' END`
	ordenEntrega = `CASE WHEN e.guias = 0 THEN '' WHEN p.por_entregar = 0 THEN 'entregada' ELSE 'entrega parcial' END`
)

// Orden is a sales order: an internal receipt, neither sent to SUNAT nor
// posted, later exchanged, whole or in parts, for facturas or boletas.
type Orden struct {
	ID         int64
	Numero     int
	Fecha      time.Time
	Datos      cpe.Comprobante // customer, items and totals; no type or series
	Estado     string
	CpeID      int64  // the latest voucher it was exchanged for, if any
	Cpe        string // its series and number
	Modificado time.Time
	Lista      string // the price list it was priced with
	Vendedor   string // the salesperson's code
	Entrega    string // "", EntregaParcial or EntregaCompleta
	Cerrada    bool
	Enlace     string // token of the customer's link; empty: not shared
}

// Codigo is the order's printed number.
func (o Orden) Codigo() string { return fmt.Sprintf("OV-%06d", o.Numero) }

// Editable tells whether the order can still be changed or voided: nothing
// invoiced or delivered yet.
func (o Orden) Editable() bool { return o.Estado == OrdenPendiente && o.Entrega == "" }

// PorFacturar tells whether part of the order can still be invoiced.
func (o Orden) PorFacturar() bool { return o.Estado == OrdenPendiente || o.Estado == OrdenParcial }

// PorEntregar tells whether part of the order can still be delivered.
func (o Orden) PorEntregar() bool {
	return o.Estado != OrdenAnulada && o.Estado != OrdenCerrada && o.Entrega != EntregaCompleta
}

const ordenSelect = `SELECT o.id, o.numero, o.fecha, o.datos, ` + ordenEstado + `, COALESCE(k.ultimo, 0), COALESCE(k.ultimo_doc, ''),
		o.modificado, o.lista_precios, o.vendedor, ` + ordenEntrega + `, o.cerrada, COALESCE(o.enlace, '')
	FROM ordenes_venta o` + ordenAvance

func scanOrdenes(rows pgx.Rows) ([]Orden, error) {
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Orden])
}

// Ordenes lists the company's sales orders of a month (the whole year
// when mes is 0), newest first.
func (s *Service) Ordenes(ctx context.Context, empresa, anio, mes int) ([]Orden, error) {
	rows, err := s.pool.Query(ctx, ordenSelect+` WHERE o.empresa_id=$1 AND extract(year FROM o.fecha)=$2 AND ($3 = 0 OR extract(month FROM o.fecha)=$3)
		ORDER BY o.numero DESC`, empresa, anio, mes)
	if err != nil {
		return nil, err
	}
	return scanOrdenes(rows)
}

// Orden reads one sales order.
func (s *Service) Orden(ctx context.Context, empresa int, id int64) (Orden, error) {
	rows, err := s.pool.Query(ctx, ordenSelect+` WHERE o.id=$1 AND o.empresa_id=$2`, id, empresa)
	if err != nil {
		return Orden{}, err
	}
	o, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[Orden])
	if errors.Is(err, pgx.ErrNoRows) {
		return o, contab.ValidationError{"la orden de venta no existe"}
	}
	return o, err
}

// OrdenesDeCPE lists the orders a voucher invoices.
func (s *Service) OrdenesDeCPE(ctx context.Context, empresa int, cpeID int64) ([]Orden, error) {
	rows, err := s.pool.Query(ctx, ordenSelect+` WHERE o.empresa_id=$1
		AND EXISTS (SELECT 1 FROM ordenes_venta_canjes c WHERE c.orden_id = o.id AND c.cpe_id=$2) ORDER BY o.numero`, empresa, cpeID)
	if err != nil {
		return nil, err
	}
	return scanOrdenes(rows)
}

// LineaOrden is a line of an order with what has been invoiced and
// delivered of it.
type LineaOrden struct {
	Linea                          int
	Producto, Descripcion, Unidad  string
	Cantidad, Facturada, Entregada string
	PorFacturar, PorEntregar       string
}

// cantidad trims a numeric's trailing zeros: "2.5000000000" is "2.5".
func cantidad(s string) string {
	if strings.Contains(s, ".") {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	return s
}

// LineasOrden lists the lines of an order with their progress.
func (s *Service) LineasOrden(ctx context.Context, empresa int, id int64) ([]LineaOrden, error) {
	return lineasOrden(ctx, s.pool, empresa, id)
}

// consultor runs queries on the pool or inside a transaction.
type consultor interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

func lineasOrden(ctx context.Context, q consultor, empresa int, id int64) ([]LineaOrden, error) {
	rows, err := q.Query(ctx, `SELECT l.linea, l.producto, l.descripcion, l.unidad, l.cantidad::text,
			(`+facturadaLinea+`)::text, (`+entregadaLinea+`)::text,
			GREATEST(l.cantidad - `+facturadaLinea+`, 0)::text, GREATEST(l.cantidad - `+entregadaLinea+`, 0)::text
		FROM ordenes_venta_lineas l JOIN ordenes_venta o ON o.id = l.orden_id
		WHERE l.orden_id=$1 AND o.empresa_id=$2 ORDER BY l.linea`, id, empresa)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (LineaOrden, error) {
		var l LineaOrden
		err := r.Scan(&l.Linea, &l.Producto, &l.Descripcion, &l.Unidad, &l.Cantidad, &l.Facturada, &l.Entregada, &l.PorFacturar, &l.PorEntregar)
		l.Cantidad, l.Facturada, l.Entregada = cantidad(l.Cantidad), cantidad(l.Facturada), cantidad(l.Entregada)
		l.PorFacturar, l.PorEntregar = cantidad(l.PorFacturar), cantidad(l.PorEntregar)
		return l, err
	})
}

// DocOrden is a voucher or guía of an order.
type DocOrden struct {
	ID     int64
	Tipo   string // 01, 03 or 09
	Numero string // series and number, or "serie-borrador"
	Fecha  time.Time
	Estado string
	Total  string // vouchers
}

// DocumentosOrden lists the vouchers and guías of an order, oldest first.
func (s *Service) DocumentosOrden(ctx context.Context, empresa int, id int64) ([]DocOrden, error) {
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT v.id, v.tipo, v.serie || '-' || COALESCE(v.numero::text, 'borrador'), v.fecha_emision,
			v.estado, v.total::text
		FROM ordenes_venta_canjes c JOIN cpe v ON v.id = c.cpe_id JOIN ordenes_venta o ON o.id = c.orden_id
		WHERE c.orden_id=$1 AND o.empresa_id=$2
		UNION ALL
		SELECT g.id, '09', g.serie || '-' || COALESCE(g.numero::text, 'borrador'), g.fecha_traslado, g.estado, ''
		FROM guias g WHERE g.orden_id=$1 AND g.empresa_id=$2
		ORDER BY 4, 1`, id, empresa)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[DocOrden])
}

// calcularOrden checks an order's data and computes its totals as a
// voucher's (a factura for a customer with RUC, a boleta otherwise).
func (s *Service) calcularOrden(ctx context.Context, empresa int, v *cpe.Comprobante) error {
	v.ClienteNombre = strings.TrimSpace(v.ClienteNombre)
	var errs contab.ValidationError
	if v.ClienteNombre == "" {
		errs = append(errs, "indique el nombre del cliente")
	}
	if v.FechaEmision == "" {
		errs = append(errs, "indique la fecha")
	}
	if len(v.Items) == 0 {
		errs = append(errs, "la orden necesita al menos un ítem")
	}
	for i, it := range v.Items {
		if strings.TrimSpace(it.Descripcion) == "" {
			errs = append(errs, fmt.Sprintf("ítem %d: indique la descripción", i+1))
		}
	}
	if len(errs) > 0 {
		return errs
	}
	v.Tipo, v.Serie, v.Numero = cpe.Boleta, "", 0
	if v.ClienteTipoDoc == "6" {
		v.Tipo = cpe.Factura
	}
	if v.Moneda == "" {
		v.Moneda = "PEN"
	}
	if v.PorcentajeIGV == "" {
		p, err := s.TasaComprobante(ctx, empresa, v.FechaEmision, v.Items)
		if err != nil {
			return err
		}
		v.PorcentajeIGV = p
	}
	if v.Operacion == 0 {
		v.Operacion = 1
	}
	if err := cpe.Calcular(v); err != nil {
		return err
	}
	v.Tipo = "" // the voucher type is chosen when exchanging it
	return s.validarCuentasVentas(ctx, empresa, Config{}, *v)
}

// CalcularOrden checks a quotation or order's data and computes its totals.
func (s *Service) CalcularOrden(ctx context.Context, empresa int, v *cpe.Comprobante) error {
	return s.calcularOrden(ctx, empresa, v)
}

// GuardarOrden creates (id 0) or changes a sales order still to be
// exchanged, priced with a list (empty: the catalogue's values). New
// orders take the company's next number.
func (s *Service) GuardarOrden(ctx context.Context, empresa, usuario int, id int64, v cpe.Comprobante, lista string) (int64, error) {
	if err := s.calcularOrden(ctx, empresa, &v); err != nil {
		return 0, err
	}
	datos, err := json.Marshal(v)
	if err != nil {
		return 0, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	if id == 0 {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(7105, $1)`, empresa); err != nil {
			return 0, err
		}
		err = tx.QueryRow(ctx, `INSERT INTO ordenes_venta (empresa_id, numero, fecha, cliente_doc, cliente_nombre, moneda, total, datos, usuario_id,
				lista_precios)
			SELECT $1, COALESCE(max(numero), 0) + 1, $2, $3, $4, $5, $6, $7, $8, $9 FROM ordenes_venta WHERE empresa_id=$1 RETURNING id`,
			empresa, v.FechaEmision, v.ClienteDoc, v.ClienteNombre, v.Moneda, v.Totales.Total, datos, nullUsuario(usuario), lista).Scan(&id)
		if err != nil {
			return 0, err
		}
	} else {
		var estado, entrega string
		if err := tx.QueryRow(ctx, `SELECT `+ordenEstado+`, `+ordenEntrega+` FROM ordenes_venta o`+ordenAvance+`
			WHERE o.id=$1 AND o.empresa_id=$2`, id, empresa).Scan(&estado, &entrega); err != nil {
			return 0, contab.ValidationError{"la orden de venta no existe"}
		}
		if estado != OrdenPendiente || entrega != "" {
			return 0, contab.ValidationError{"solo se modifican las órdenes sin facturar ni entregar"}
		}
		if _, err := tx.Exec(ctx, `UPDATE ordenes_venta SET fecha=$3, cliente_doc=$4, cliente_nombre=$5, moneda=$6, total=$7, datos=$8,
				lista_precios=$9, modificado=now() WHERE id=$1 AND empresa_id=$2`,
			id, empresa, v.FechaEmision, v.ClienteDoc, v.ClienteNombre, v.Moneda, v.Totales.Total, datos, lista); err != nil {
			return 0, err
		}
	}
	if err := guardarLineasOrden(ctx, tx, id, v.Items); err != nil {
		return 0, err
	}
	return id, tx.Commit(ctx)
}

// guardarLineasOrden replaces the lines of an order with its items.
func guardarLineasOrden(ctx context.Context, tx pgx.Tx, id int64, items []cpe.Item) error {
	if _, err := tx.Exec(ctx, `DELETE FROM ordenes_venta_lineas WHERE orden_id=$1`, id); err != nil {
		return err
	}
	cero := func(s string) string {
		if s == "" {
			return "0"
		}
		return s
	}
	for i, it := range items {
		if _, err := tx.Exec(ctx, `INSERT INTO ordenes_venta_lineas (orden_id, linea, producto, descripcion, unidad, cantidad, valor_unitario,
				subtotal, igv, total) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
			id, i+1, it.Producto, it.Descripcion, it.Unidad, cero(it.Cantidad), cero(it.ValorUnitario), cero(it.Subtotal), cero(it.IGV),
			cero(it.Total)); err != nil {
			return err
		}
	}
	return nil
}

// AnularOrden voids an order still to be exchanged.
func (s *Service) AnularOrden(ctx context.Context, empresa int, id int64) error {
	o, err := s.Orden(ctx, empresa, id)
	if err != nil {
		return err
	}
	if !o.Editable() {
		return contab.ValidationError{"solo se anulan las órdenes sin facturar ni entregar; una facturada en parte se cierra"}
	}
	_, err = s.pool.Exec(ctx, `UPDATE ordenes_venta SET anulada=true, modificado=now() WHERE id=$1 AND empresa_id=$2`, id, empresa)
	return err
}

// CerrarOrden closes a partly invoiced order (cerrar) so the rest is not
// invoiced, or reopens it.
func (s *Service) CerrarOrden(ctx context.Context, empresa int, id int64, cerrar bool) error {
	o, err := s.Orden(ctx, empresa, id)
	if err != nil {
		return err
	}
	if cerrar && o.Estado != OrdenParcial {
		return contab.ValidationError{"solo se cierran las órdenes facturadas en parte"}
	}
	if !cerrar && o.Estado != OrdenCerrada {
		return contab.ValidationError{"la orden no está cerrada"}
	}
	_, err = s.pool.Exec(ctx, `UPDATE ordenes_venta SET cerrada=$3, modificado=now() WHERE id=$1 AND empresa_id=$2`, id, empresa, cerrar)
	return err
}

// Canjear exchanges what is left to invoice of sales orders of one
// customer and currency for a new voucher draft dated fecha: a factura to
// a customer with RUC, a boleta otherwise, under the company's first active
// series of that type. The orders stay "en canje" until the draft is
// issued; deleting the draft, or voiding or rejecting the voucher, leaves
// its quantities to be invoiced again.
func (s *Service) Canjear(ctx context.Context, empresa, usuario int, ids []int64, fecha string) (int64, error) {
	return s.canjear(ctx, empresa, usuario, ids, nil, fecha)
}

// CanjearParcial invoices part of one order: cantidades maps each line
// number to the quantity invoiced now (lines left out are not invoiced).
func (s *Service) CanjearParcial(ctx context.Context, empresa, usuario int, id int64, cantidades map[int]string, fecha string) (int64, error) {
	if len(cantidades) == 0 {
		return 0, contab.ValidationError{"indique las cantidades a facturar"}
	}
	return s.canjear(ctx, empresa, usuario, []int64{id}, cantidades, fecha)
}

// rat reads a decimal quantity; an empty one is zero, an invalid one nil.
func rat(s string) *big.Rat {
	s = strings.TrimSpace(s)
	if s == "" {
		return new(big.Rat)
	}
	r, ok := new(big.Rat).SetString(s)
	if !ok || strings.ContainsAny(s, "/eE") {
		return nil
	}
	return r
}

// fraccion is the part q of an item of quantity total: the per-item
// amounts (discount, ISC, bag tax) are prorated.
func fraccion(it cpe.Item, q, total *big.Rat) cpe.Item {
	if q.Cmp(total) == 0 {
		return it
	}
	part := new(big.Rat).Quo(q, total)
	prorrata := func(s string) string {
		r := rat(s)
		if strings.TrimSpace(s) == "" || r == nil {
			return s
		}
		return new(big.Rat).Mul(r, part).FloatString(2)
	}
	it.Cantidad = cantidad(q.FloatString(10))
	it.Descuento, it.ISC, it.ImpuestoBolsas = prorrata(it.Descuento), prorrata(it.ISC), prorrata(it.ImpuestoBolsas)
	if n := q.Num().Int64(); q.IsInt() && n < int64(len(it.Series)) {
		it.Series = it.Series[:n]
	} else if !q.IsInt() {
		it.Series = nil
	}
	return it
}

// canje is the quantity of an order line a voucher invoices.
type canje struct {
	orden    int64
	linea    int
	cantidad string
}

func (s *Service) canjear(ctx context.Context, empresa, usuario int, ids []int64, cantidades map[int]string, fecha string) (int64, error) {
	if len(ids) == 0 {
		return 0, contab.ValidationError{"elija las órdenes a canjear"}
	}
	if fecha == "" {
		return 0, contab.ValidationError{"indique la fecha de emisión"}
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(7105, $1)`, empresa); err != nil {
		return 0, err
	}
	rows, err := tx.Query(ctx, ordenSelect+` WHERE o.empresa_id=$1 AND o.id = ANY($2) ORDER BY o.numero`, empresa, ids)
	if err != nil {
		return 0, err
	}
	ordenes, err := scanOrdenes(rows)
	if err != nil {
		return 0, err
	}
	if len(ordenes) != len(ids) {
		return 0, contab.ValidationError{"alguna de las órdenes no existe"}
	}
	var v cpe.Comprobante
	var codigos []string
	var lineas []canje
	for i, o := range ordenes {
		if !o.PorFacturar() {
			return 0, contab.ValidationError{fmt.Sprintf("la orden %s está %s", o.Codigo(), o.Estado)}
		}
		d := o.Datos
		if i == 0 {
			v = d
			v.Items, v.Observaciones = nil, ""
		} else if d.ClienteTipoDoc != v.ClienteTipoDoc || d.ClienteDoc != v.ClienteDoc || d.Moneda != v.Moneda {
			return 0, contab.ValidationError{"las órdenes de un canje deben ser del mismo cliente y moneda"}
		}
		ls, err := lineasOrden(ctx, tx, empresa, o.ID)
		if err != nil {
			return 0, err
		}
		completa := o.Estado == OrdenPendiente
		var errs contab.ValidationError
		for _, l := range ls {
			if l.Linea < 1 || l.Linea > len(d.Items) {
				continue
			}
			resto, total := rat(l.PorFacturar), rat(l.Cantidad)
			q := resto
			if cantidades != nil {
				if q = rat(cantidades[l.Linea]); q == nil || q.Sign() < 0 {
					errs = append(errs, fmt.Sprintf("ítem %d: cantidad inválida", l.Linea))
					continue
				}
				if q.Cmp(resto) > 0 {
					errs = append(errs, fmt.Sprintf("ítem %d: quedan %s por facturar", l.Linea, l.PorFacturar))
					continue
				}
			}
			if q.Cmp(total) != 0 {
				completa = false
			}
			if q.Sign() == 0 {
				continue
			}
			v.Items = append(v.Items, fraccion(d.Items[l.Linea-1], q, total))
			lineas = append(lineas, canje{o.ID, l.Linea, cantidad(q.FloatString(10))})
		}
		if len(errs) > 0 {
			return 0, errs
		}
		if !completa && (rat(d.DescuentoGlobal).Sign() != 0 || rat(d.TotalOtrosCargos).Sign() != 0) {
			return 0, contab.ValidationError{fmt.Sprintf("la orden %s tiene descuento global u otros cargos: se factura completa", o.Codigo())}
		}
		codigos = append(codigos, o.Codigo())
		if d.Observaciones != "" && !strings.Contains(v.Observaciones, d.Observaciones) {
			v.Observaciones = strings.TrimSpace(v.Observaciones + " " + d.Observaciones)
		}
	}
	if len(v.Items) == 0 {
		return 0, contab.ValidationError{"no hay cantidades por facturar"}
	}
	v.Tipo = cpe.Boleta
	if v.ClienteTipoDoc == "6" {
		v.Tipo = cpe.Factura
	}
	tx.QueryRow(ctx, `SELECT serie FROM series WHERE empresa_id=$1 AND tipo=$2 AND activo ORDER BY serie LIMIT 1`, empresa, v.Tipo).Scan(&v.Serie)
	if v.Serie == "" {
		return 0, contab.ValidationError{fmt.Sprintf("la empresa no tiene una serie activa de %s", strings.ToLower(cpe.NombreTipo[v.Tipo]))}
	}
	ref := "ORDEN DE VENTA " + strings.Join(codigos, ", ")
	if len(codigos) > 1 {
		ref = "ÓRDENES DE VENTA " + strings.Join(codigos, ", ")
	}
	v.Observaciones = strings.TrimSpace(ref + " " + v.Observaciones)
	v.Numero, v.FechaEmision, v.FechaVencimiento, v.Totales = 0, fecha, "", cpe.Totales{}
	// the rate of the day it is invoiced, not of the order
	if v.PorcentajeIGV, err = s.TasaComprobante(ctx, empresa, fecha, v.Items); err != nil {
		return 0, err
	}
	if v.Moneda == "USD" {
		// orders carry no rate: the voucher takes the selling rate of its date
		f, err := time.Parse("2006-01-02", fecha)
		if err != nil {
			return 0, contab.ValidationError{"fecha de emisión inválida"}
		}
		tc, _, err := s.contab.RateFor(ctx, f, contab.ConvVenta)
		if err != nil {
			return 0, contab.ValidationError{err.Error()}
		}
		v.TipoCambio = tc.Display()
	}
	// the guías issued for these orders that no other of their vouchers cites
	grows, err := tx.Query(ctx, `SELECT DISTINCT g.serie || '-' || g.numero FROM guias g
		WHERE g.empresa_id=$1 AND g.orden_id = ANY($2) AND g.estado = 'aceptado' AND g.numero IS NOT NULL
			AND NOT EXISTS (SELECT 1 FROM ordenes_venta_canjes c JOIN cpe v ON v.id = c.cpe_id
				CROSS JOIN LATERAL jsonb_array_elements(COALESCE(v.datos->'guias', '[]'::jsonb)) x
				WHERE c.orden_id = g.orden_id AND `+cpeVigente+` AND x->>'serie_numero' = g.serie || '-' || g.numero)
		ORDER BY 1`, empresa, ids)
	if err != nil {
		return 0, err
	}
	guias, err := pgx.CollectRows(grows, pgx.RowTo[string])
	if err != nil {
		return 0, err
	}
	v.Guias = nil
	for _, g := range guias {
		v.Guias = append(v.Guias, cpe.Guia{Tipo: 1, SerieNumero: g})
	}
	cid, err := s.Guardar(ctx, empresa, usuario, 0, v)
	if err != nil {
		return 0, err
	}
	fallo := func(err error) (int64, error) {
		s.pool.Exec(ctx, `DELETE FROM cpe WHERE id=$1 AND empresa_id=$2`, cid, empresa)
		return 0, err
	}
	vendedor := ""
	for _, o := range ordenes {
		if o.Vendedor != "" {
			vendedor = o.Vendedor
			break
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE cpe SET vendedor=$3 WHERE id=$1 AND empresa_id=$2`, cid, empresa, vendedor); err != nil {
		return fallo(err)
	}
	for _, l := range lineas {
		if _, err := tx.Exec(ctx, `INSERT INTO ordenes_venta_canjes (orden_id, cpe_id, linea, cantidad) VALUES ($1,$2,$3,$4)`,
			l.orden, cid, l.linea, l.cantidad); err != nil {
			return fallo(err)
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE ordenes_venta SET modificado=now() WHERE empresa_id=$1 AND id = ANY($2)`, empresa, ids); err != nil {
		return fallo(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fallo(err)
	}
	return cid, nil
}

// GuiaDesdeOrden is a new guía for what is left to deliver of a sales
// order, addressed to its customer and citing its issued vouchers.
func (s *Service) GuiaDesdeOrden(ctx context.Context, empresa int, id int64) (gre.Guia, error) {
	o, err := s.Orden(ctx, empresa, id)
	if err != nil {
		return gre.Guia{}, err
	}
	if !o.PorEntregar() {
		return gre.Guia{}, contab.ValidationError{fmt.Sprintf("la orden %s no tiene nada por entregar", o.Codigo())}
	}
	ls, err := s.LineasOrden(ctx, empresa, id)
	if err != nil {
		return gre.Guia{}, err
	}
	v := o.Datos
	g := s.GuiaNueva(ctx, empresa)
	g.DestinatarioTipoDoc, g.DestinatarioDoc, g.DestinatarioNombre = v.ClienteTipoDoc, v.ClienteDoc, v.ClienteNombre
	g.DestinatarioEmail = v.ClienteEmail
	if g.DestinatarioTipoDoc == "-" {
		g.DestinatarioTipoDoc, g.DestinatarioDoc = "1", ""
	}
	g.Llegada.Direccion = v.ClienteDireccion
	g.Observaciones = "ORDEN DE VENTA " + o.Codigo()
	docs, err := s.DocumentosOrden(ctx, empresa, id)
	if err != nil {
		return gre.Guia{}, err
	}
	for _, d := range docs {
		if (d.Tipo == cpe.Factura || d.Tipo == cpe.Boleta) && (d.Estado == Aceptado || d.Estado == "baja_pendiente") {
			g.Documentos = append(g.Documentos, gre.Documento{Tipo: d.Tipo, Numero: d.Numero})
		}
	}
	g.Items = nil
	for _, l := range ls {
		if r := rat(l.PorEntregar); r == nil || r.Sign() <= 0 || l.Linea > len(v.Items) {
			continue
		}
		it := v.Items[l.Linea-1]
		g.Items = append(g.Items, gre.Item{Codigo: it.Producto, CodigoSunat: it.CodigoSunat, Descripcion: it.Descripcion,
			Unidad: it.Unidad, Cantidad: l.PorEntregar, LineaOrden: l.Linea})
	}
	if len(g.Items) == 0 {
		return gre.Guia{}, contab.ValidationError{fmt.Sprintf("la orden %s no tiene nada por entregar", o.Codigo())}
	}
	return g, nil
}

// validarEntrega checks the items of guía id (0: a new one) that deliver
// lines of the order ordenID against what is left to deliver. Without an
// order, the items lose their lines.
func (s *Service) validarEntrega(ctx context.Context, empresa int, id, ordenID int64, items []gre.Item) error {
	if ordenID == 0 {
		for i := range items {
			items[i].LineaOrden = 0
		}
		return nil
	}
	o, err := s.Orden(ctx, empresa, ordenID)
	if err != nil {
		return err
	}
	if o.Estado == OrdenAnulada || o.Estado == OrdenCerrada {
		return contab.ValidationError{fmt.Sprintf("la orden %s está %s", o.Codigo(), o.Estado)}
	}
	ls, err := s.LineasOrden(ctx, empresa, ordenID)
	if err != nil {
		return err
	}
	// what this draft already delivers is available to it again
	propio := map[int]*big.Rat{}
	if id != 0 {
		if d, err := s.Guia(ctx, empresa, id); err == nil {
			for _, it := range d.Datos.Items {
				if q := rat(it.Cantidad); it.LineaOrden > 0 && q != nil {
					if propio[it.LineaOrden] == nil {
						propio[it.LineaOrden] = new(big.Rat)
					}
					propio[it.LineaOrden].Add(propio[it.LineaOrden], q)
				}
			}
		}
	}
	resto := map[int]*big.Rat{}
	for _, l := range ls {
		r := rat(l.PorEntregar)
		if p := propio[l.Linea]; p != nil {
			r = new(big.Rat).Add(r, p)
		}
		resto[l.Linea] = r
	}
	var errs contab.ValidationError
	pedido := map[int]*big.Rat{}
	for i, it := range items {
		if it.LineaOrden == 0 {
			continue
		}
		if resto[it.LineaOrden] == nil {
			errs = append(errs, fmt.Sprintf("ítem %d: la orden no tiene la línea %d", i+1, it.LineaOrden))
			continue
		}
		if pedido[it.LineaOrden] == nil {
			pedido[it.LineaOrden] = new(big.Rat)
		}
		if q := rat(it.Cantidad); q != nil {
			pedido[it.LineaOrden].Add(pedido[it.LineaOrden], q)
		}
	}
	for linea, q := range pedido {
		if q.Cmp(resto[linea]) > 0 {
			errs = append(errs, fmt.Sprintf("línea %d de la orden: quedan %s por entregar", linea, cantidad(resto[linea].FloatString(10))))
		}
	}
	if len(errs) > 0 {
		return errs
	}
	return nil
}

package facturacion

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"contabb/internal/contab"
	"contabb/internal/localization/pe/cpe"
)

// States of a sales order, derived from its voucher.
const (
	OrdenPendiente = "pendiente" // to be exchanged
	OrdenEnCanje   = "en canje"  // its voucher is still a draft
	OrdenCanjeada  = "canjeada"
	OrdenAnulada   = "anulada"
)

// ordenEstado computes the state of an order (o) joined to its voucher (v):
// a voided or rejected voucher leaves the order to be exchanged again.
const ordenEstado = `CASE WHEN o.anulada THEN 'anulada'
	WHEN v.id IS NULL OR v.estado IN ('anulado', 'rechazado') THEN 'pendiente'
	WHEN v.estado = 'borrador' THEN 'en canje' ELSE 'canjeada' END`

// Orden is a sales order: an internal receipt, neither sent to SUNAT nor
// posted, later exchanged for a factura or boleta.
type Orden struct {
	ID         int64
	Numero     int
	Fecha      time.Time
	Datos      cpe.Comprobante // customer, items and totals; no type or series
	Estado     string
	CpeID      int64  // the voucher it was exchanged for, if any
	Cpe        string // its series and number
	Modificado time.Time
	Lista      string // the price list it was priced with
	Vendedor   string // the salesperson's code
}

// Codigo is the order's printed number.
func (o Orden) Codigo() string { return fmt.Sprintf("OV-%06d", o.Numero) }

// Editable tells whether the order can still be changed or voided.
func (o Orden) Editable() bool { return o.Estado == OrdenPendiente }

const ordenSelect = `SELECT o.id, o.numero, o.fecha, o.datos, ` + ordenEstado + `, COALESCE(v.id, 0),
		COALESCE(v.serie || '-' || COALESCE(v.numero::text, 'borrador'), ''), o.modificado, o.lista_precios,
		o.vendedor
	FROM ordenes_venta o LEFT JOIN cpe v ON v.id = o.cpe_id`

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

// OrdenesDeCPE lists the orders exchanged for a voucher.
func (s *Service) OrdenesDeCPE(ctx context.Context, empresa int, cpeID int64) ([]Orden, error) {
	rows, err := s.pool.Query(ctx, ordenSelect+` WHERE o.empresa_id=$1 AND o.cpe_id=$2 ORDER BY o.numero`, empresa, cpeID)
	if err != nil {
		return nil, err
	}
	return scanOrdenes(rows)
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
		v.PorcentajeIGV = "18.00"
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
		var estado string
		if err := tx.QueryRow(ctx, `SELECT `+ordenEstado+` FROM ordenes_venta o LEFT JOIN cpe v ON v.id = o.cpe_id
			WHERE o.id=$1 AND o.empresa_id=$2 FOR UPDATE OF o`, id, empresa).Scan(&estado); err != nil {
			return 0, contab.ValidationError{"la orden de venta no existe"}
		}
		if estado != OrdenPendiente {
			return 0, contab.ValidationError{"solo se modifican las órdenes por canjear"}
		}
		if _, err := tx.Exec(ctx, `UPDATE ordenes_venta SET fecha=$3, cliente_doc=$4, cliente_nombre=$5, moneda=$6, total=$7, datos=$8,
				cpe_id=NULL, lista_precios=$9, modificado=now() WHERE id=$1 AND empresa_id=$2`,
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
		return contab.ValidationError{"solo se anulan las órdenes por canjear"}
	}
	_, err = s.pool.Exec(ctx, `UPDATE ordenes_venta SET anulada=true, modificado=now() WHERE id=$1 AND empresa_id=$2`, id, empresa)
	return err
}

// Canjear exchanges sales orders of one customer and currency for a new
// voucher draft dated fecha: a factura to a customer with RUC, a boleta
// otherwise, under the company's first active series of that type, with
// the items of every order. The orders stay "en canje" until the draft is
// issued; deleting the draft, or voiding or rejecting the voucher, leaves
// them to be exchanged again.
func (s *Service) Canjear(ctx context.Context, empresa, usuario int, ids []int64, fecha string) (int64, error) {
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
	for i, o := range ordenes {
		if o.Estado != OrdenPendiente {
			return 0, contab.ValidationError{fmt.Sprintf("la orden %s está %s", o.Codigo(), o.Estado)}
		}
		d := o.Datos
		if i == 0 {
			v = d
			v.Items, v.Observaciones = nil, ""
		} else if d.ClienteTipoDoc != v.ClienteTipoDoc || d.ClienteDoc != v.ClienteDoc || d.Moneda != v.Moneda {
			return 0, contab.ValidationError{"las órdenes de un canje deben ser del mismo cliente y moneda"}
		}
		v.Items = append(v.Items, d.Items...)
		codigos = append(codigos, o.Codigo())
		if d.Observaciones != "" && !strings.Contains(v.Observaciones, d.Observaciones) {
			v.Observaciones = strings.TrimSpace(v.Observaciones + " " + d.Observaciones)
		}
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
	cid, err := s.Guardar(ctx, empresa, usuario, 0, v)
	if err != nil {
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
		s.pool.Exec(ctx, `DELETE FROM cpe WHERE id=$1 AND empresa_id=$2`, cid, empresa)
		return 0, err
	}
	if _, err := tx.Exec(ctx, `UPDATE ordenes_venta SET cpe_id=$3, modificado=now() WHERE empresa_id=$1 AND id = ANY($2)`, empresa, ids, cid); err != nil {
		s.pool.Exec(ctx, `DELETE FROM cpe WHERE id=$1 AND empresa_id=$2`, cid, empresa)
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		s.pool.Exec(ctx, `DELETE FROM cpe WHERE id=$1 AND empresa_id=$2`, cid, empresa)
		return 0, err
	}
	return cid, nil
}

package compras

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"contabb/internal/contab"
	"contabb/internal/series"
)

// nonil keeps a missing list of serials an empty array.
func nonil(l []string) []string {
	if l == nil {
		return []string{}
	}
	return l
}

// Recepcion records goods received, or a service found conforming, against
// the lines of a purchase order.
type Recepcion struct {
	ID            int64
	Numero        int
	Fecha         time.Time
	Guia          string // the supplier's dispatch guide
	Almacen       string // where stocked goods enter; empty: the inventory setup's
	Observaciones string
	Anulada       bool
	Usuario       string
	Lineas        []RecepcionLinea
}

// RecepcionLinea is the quantity received of an order's line.
type RecepcionLinea struct {
	Linea       int // the order's line, from 1
	Descripcion string
	Cantidad    string
	Lote        string // of goods kept by lot
	Vencimiento time.Time
	Series      []string // of goods kept by serial number
}

// Codigo is the reception's printed number.
func (r Recepcion) Codigo() string { return fmt.Sprintf("RC-%06d", r.Numero) }

func (s *Service) recepciones(ctx context.Context, orden int64) ([]Recepcion, error) {
	rows, err := s.pool.Query(ctx, `SELECT r.id, r.numero, r.fecha, r.guia, r.almacen, r.observaciones, r.anulada, COALESCE(u.nombre, '')
		FROM recepciones r LEFT JOIN usuarios u ON u.id = r.usuario_id WHERE r.orden_id=$1 ORDER BY r.numero`, orden)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Recepcion, error) {
		var r Recepcion
		err := row.Scan(&r.ID, &r.Numero, &r.Fecha, &r.Guia, &r.Almacen, &r.Observaciones, &r.Anulada, &r.Usuario)
		return r, err
	})
	if err != nil {
		return nil, err
	}
	for i := range list {
		rows, err := s.pool.Query(ctx, `SELECT rl.linea, l.descripcion, trim_scale(rl.cantidad)::text, rl.lote,
				COALESCE(rl.vencimiento, '0001-01-01'), rl.series
			FROM recepciones_lineas rl JOIN ordenes_compra_lineas l ON l.orden_id=$2 AND l.linea = rl.linea
			WHERE rl.recepcion_id=$1 ORDER BY rl.linea`, list[i].ID, orden)
		if err != nil {
			return nil, err
		}
		if list[i].Lineas, err = pgx.CollectRows(rows, pgx.RowToStructByPos[RecepcionLinea]); err != nil {
			return nil, err
		}
	}
	return list, nil
}

// Recibir records a reception of an approved order: for each order line
// (by its number) the quantity received, which cannot exceed what is still
// pending. Lines with an empty or zero quantity are left out.
func (s *Service) Recibir(ctx context.Context, empresa, usuario int, orden int64, r Recepcion) (int64, error) {
	o, err := s.Orden(ctx, empresa, orden)
	if err != nil {
		return 0, err
	}
	if o.Estado != Emitida && o.Estado != Registrada {
		return 0, contab.ValidationError{"solo se reciben las órdenes aprobadas"}
	}
	var errs contab.ValidationError
	if r.Fecha.IsZero() {
		errs = append(errs, "indique la fecha de la recepción")
	} else if r.Fecha.Before(o.Fecha) {
		errs = append(errs, "la recepción es anterior a la orden")
	}
	var lineas []RecepcionLinea
	var porSerie []series.Linea
	for _, l := range r.Lineas {
		c := strings.TrimSpace(strings.ReplaceAll(l.Cantidad, ",", "."))
		if c == "" {
			continue
		}
		if l.Linea < 1 || l.Linea > len(o.Lineas) {
			errs = append(errs, fmt.Sprintf("la orden no tiene la línea %d", l.Linea))
			continue
		}
		ol := o.Lineas[l.Linea-1]
		var ok, cero bool
		// numeric arithmetic in the database keeps the quantities' decimals exact
		if err := s.pool.QueryRow(ctx, `SELECT $1::numeric + $2::numeric <= $3::numeric, $1::numeric <= 0`, c, ol.Recibido, ol.Cantidad).
			Scan(&ok, &cero); err != nil {
			errs = append(errs, fmt.Sprintf("línea %d: la cantidad no es un número", l.Linea))
			continue
		}
		if cero {
			continue
		}
		if !ok {
			errs = append(errs, fmt.Sprintf("línea %d: se pidió %s y ya se recibió %s; no se puede recibir %s más", l.Linea, ol.Cantidad, ol.Recibido, c))
			continue
		}
		lote := strings.ToUpper(strings.TrimSpace(l.Lote))
		if ol.Producto != "" && lote == "" {
			var porLote bool
			s.pool.QueryRow(ctx, `SELECT inventariable AND lotes FROM productos WHERE empresa_id=$1 AND codigo=$2`, empresa, ol.Producto).Scan(&porLote)
			if porLote {
				errs = append(errs, fmt.Sprintf("línea %d: %s se controla por lotes: indique el lote", l.Linea, ol.Descripcion))
			}
		}
		lineas = append(lineas, RecepcionLinea{Linea: l.Linea, Cantidad: c, Lote: lote, Vencimiento: l.Vencimiento, Series: l.Series})
		porSerie = append(porSerie, series.Linea{N: l.Linea, Producto: ol.Producto, Cantidad: c, Series: l.Series})
	}
	errs = append(errs, series.Validar(ctx, s.pool, empresa, porSerie, true, true, nil)...)
	r.Almacen = strings.ToUpper(strings.TrimSpace(r.Almacen))
	if r.Almacen != "" {
		var ok bool
		s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM almacenes WHERE empresa_id=$1 AND codigo=$2 AND activo)`, empresa, r.Almacen).Scan(&ok)
		if !ok {
			errs = append(errs, fmt.Sprintf("el almacén %s no existe", r.Almacen))
		}
	}
	if len(lineas) == 0 && len(errs) == 0 {
		errs = append(errs, "indique la cantidad recibida de al menos una línea")
	}
	if len(errs) > 0 {
		return 0, errs
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(7107, $1)`, empresa); err != nil {
		return 0, err
	}
	var id int64
	if err := tx.QueryRow(ctx, `INSERT INTO recepciones (empresa_id, orden_id, numero, fecha, guia, almacen, observaciones, usuario_id)
		SELECT $1, $2, COALESCE(max(numero), 0) + 1, $3, $4, $5, $6, NULLIF($7, 0) FROM recepciones WHERE empresa_id=$1 RETURNING id`,
		empresa, orden, r.Fecha, strings.ToUpper(strings.TrimSpace(r.Guia)), r.Almacen, strings.TrimSpace(r.Observaciones), usuario).Scan(&id); err != nil {
		return 0, err
	}
	for _, l := range lineas {
		var venc any
		if !l.Vencimiento.IsZero() {
			venc = l.Vencimiento
		}
		if _, err := tx.Exec(ctx, `INSERT INTO recepciones_lineas (recepcion_id, linea, cantidad, lote, vencimiento, series)
			VALUES ($1,$2,$3,$4,$5,$6)`, id, l.Linea, l.Cantidad, l.Lote, venc, nonil(l.Series)); err != nil {
			return 0, err
		}
	}
	return id, tx.Commit(ctx)
}

// AnularRecepcion voids a reception of an order.
func (s *Service) AnularRecepcion(ctx context.Context, empresa int, orden, id int64) error {
	t, err := s.pool.Exec(ctx, `UPDATE recepciones SET anulada=true WHERE id=$1 AND orden_id=$2 AND empresa_id=$3 AND NOT anulada`, id, orden, empresa)
	if err != nil {
		return err
	}
	if t.RowsAffected() == 0 {
		return contab.ValidationError{"la recepción no existe o ya está anulada"}
	}
	return nil
}

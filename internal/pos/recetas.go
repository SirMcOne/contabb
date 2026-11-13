package pos

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"contabb/internal/contab"
	"contabb/internal/inventario"
)

// ---- descargo de insumos por receta ----

// What the close does with the recipes of the dishes sold.
const (
	DescargoNo     = "no"
	DescargoCierre = "cierre"
)

// DescargarRecetas takes out of stock, once per shift, the materials of
// the dishes the shift sold: the goods with an active recipe that are not
// stocked themselves, sold in accepted vouchers or in sales orders. Each
// material leaves (operation 10) from the warehouse of the dish's area, or
// else the till's or the inventory setup's, in one movement per warehouse.
// Vouchers not accepted yet wait for a recalculation. A discharge that
// cannot be posted is a notice: the shift closes anyway.
func (s *Service) DescargarRecetas(ctx context.Context, empresa, usuario int, turno int64) (string, error) {
	cfg, err := s.Config(ctx, empresa)
	if err != nil || cfg.Descargo != DescargoCierre || !s.inv.Activo(ctx, empresa) {
		return "", err
	}
	var cerrado *time.Time
	var cajaCodigo, cajaAlmacen string
	var hechos int
	if err := s.pool.QueryRow(ctx, `SELECT t.cerrado, c.codigo, c.almacen,
			(SELECT count(*) FROM pos_descargos d JOIN inventario_movimientos m ON m.id = d.movimiento_id WHERE d.turno_id = t.id AND NOT m.anulado)::int
		FROM pos_turnos t JOIN pos_cajas c ON c.id = t.caja_id WHERE t.id=$1 AND t.empresa_id=$2`, turno, empresa).
		Scan(&cerrado, &cajaCodigo, &cajaAlmacen, &hechos); err != nil {
		return "", contab.ValidationError{"el turno no existe"}
	}
	if cerrado == nil {
		return "", contab.ValidationError{"cierre el turno antes de descargar sus recetas"}
	}
	if hechos > 0 {
		return "", nil
	}
	icfg, err := s.inv.Config(ctx, empresa)
	if err != nil {
		return "", err
	}
	// the dishes sold, with the warehouse of their area, and the materials
	// of their recipe: quantity sold × material ÷ yield ÷ (1 − loss)
	rows, err := s.pool.Query(ctx, `WITH vendido AS (
			SELECT upper(it.x->>'producto') AS producto, COALESCE(it.x->>'area', '') AS area, (it.x->>'cantidad')::numeric AS cantidad
			FROM pos_ventas v JOIN cpe c ON c.id = v.cpe_id CROSS JOIN LATERAL jsonb_array_elements(c.datos->'items') it(x)
			WHERE v.turno_id=$1 AND c.estado IN ('aceptado', 'baja_pendiente') AND c.tipo IN ('01', '03')
			UNION ALL
			SELECT upper(it.x->>'producto'), COALESCE(it.x->>'area', ''), (it.x->>'cantidad')::numeric
			FROM pos_ventas v JOIN ordenes_venta o ON o.id = v.orden_id CROSS JOIN LATERAL jsonb_array_elements(o.datos->'items') it(x)
			WHERE v.turno_id=$1 AND NOT o.anulada
		), receta AS (
			SELECT DISTINCT ON (r.producto) r.id, r.producto, r.cantidad FROM recetas r
			WHERE r.empresa_id=$2 AND r.activo ORDER BY r.producto, r.nombre <> 'Principal', r.id
		)
		SELECT COALESCE(NULLIF(a.almacen, ''), ''), i.producto,
			sum(v.cantidad * i.cantidad / r.cantidad / (1 - i.merma / 100))::float8
		FROM vendido v JOIN productos p ON p.empresa_id=$2 AND p.codigo = v.producto AND NOT p.inventariable
			JOIN receta r ON r.producto = v.producto JOIN receta_insumos i ON i.receta_id = r.id
			LEFT JOIN pos_areas a ON a.empresa_id=$2 AND a.codigo = v.area
		GROUP BY 1, 2 ORDER BY 1, 2`, turno, empresa)
	if err != nil {
		return "", err
	}
	porAlmacen := map[string][]inventario.LineaMovimiento{}
	for rows.Next() {
		var alm, prod string
		var q float64
		if err := rows.Scan(&alm, &prod, &q); err != nil {
			rows.Close()
			return "", err
		}
		alm = primero(alm, cajaAlmacen, icfg.Almacen)
		porAlmacen[alm] = append(porAlmacen[alm], inventario.LineaMovimiento{Producto: prod,
			Cantidad: strconv.FormatFloat(math.Round(q*1e6)/1e6, 'f', -1, 64)})
	}
	rows.Close()
	if len(porAlmacen) == 0 {
		return "", nil
	}
	almacenes := make([]string, 0, len(porAlmacen))
	for a := range porAlmacen {
		almacenes = append(almacenes, a)
	}
	sort.Strings(almacenes)
	c := cerrado.In(peru)
	fecha := time.Date(c.Year(), c.Month(), c.Day(), 0, 0, 0, 0, time.UTC)
	var ids []int64
	for _, a := range almacenes {
		id, err := s.inv.GuardarMovimiento(ctx, empresa, usuario, inventario.Movimiento{Fecha: fecha, Tipo: "S", Operacion: "10", Almacen: a,
			DocTipo: "00", DocSerie: "TC", DocNumero: fmt.Sprint(turno), Glosa: fmt.Sprintf("Descargo de recetas · caja %s · turno %d", cajaCodigo, turno),
			Lineas: porAlmacen[a]})
		var ve contab.ValidationError
		if errors.As(err, &ve) {
			for _, x := range ids {
				s.inv.AnularMovimiento(ctx, empresa, x)
			}
			return "El descargo de recetas no se registró: " + ve.Error() + ". Corríjalo y use «Recalcular descargo» en el turno.", nil
		}
		if err != nil {
			return "", err
		}
		ids = append(ids, id)
	}
	for _, id := range ids {
		if _, err := s.pool.Exec(ctx, `INSERT INTO pos_descargos (turno_id, movimiento_id) VALUES ($1,$2)`, turno, id); err != nil {
			return "", err
		}
	}
	if len(ids) == 1 {
		return "Se descargaron los insumos de las recetas vendidas.", nil
	}
	return fmt.Sprintf("Se descargaron los insumos de las recetas vendidas en %d almacenes.", len(ids)), nil
}

// RecalcularDescargo voids a shift's discharge and posts it again: after a
// voucher was accepted or voided, or a recipe was corrected.
func (s *Service) RecalcularDescargo(ctx context.Context, empresa, usuario int, turno int64) (string, error) {
	rows, err := s.pool.Query(ctx, `SELECT d.movimiento_id FROM pos_descargos d JOIN pos_turnos t ON t.id = d.turno_id
		WHERE d.turno_id=$1 AND t.empresa_id=$2`, turno, empresa)
	if err != nil {
		return "", err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		rows.Scan(&id)
		ids = append(ids, id)
	}
	rows.Close()
	for _, id := range ids {
		if err := s.inv.AnularMovimiento(ctx, empresa, id); err != nil && !strings.Contains(err.Error(), "anulado") {
			var ve contab.ValidationError
			if !errors.As(err, &ve) {
				return "", err
			}
		}
	}
	if _, err := s.pool.Exec(ctx, `DELETE FROM pos_descargos WHERE turno_id=$1`, turno); err != nil {
		return "", err
	}
	aviso, err := s.DescargarRecetas(ctx, empresa, usuario, turno)
	if err == nil && aviso == "" {
		aviso = "No hay recetas vendidas por descargar."
	}
	return aviso, err
}

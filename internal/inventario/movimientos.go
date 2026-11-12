package inventario

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"contabb/internal/contab"
	"contabb/internal/series"
)

// LineaMovimiento is a good moved by hand.
type LineaMovimiento struct {
	Producto, Descripcion, Unidad string
	Lote                          string
	Vencimiento                   time.Time
	Cantidad                      string
	CostoUnitario                 string   // entries, in soles; empty: at the running cost
	Series                        []string // of goods kept by serial number
}

// Movimiento is an entry, exit or transfer registered by hand.
type Movimiento struct {
	ID                           int64
	Numero                       int
	Fecha                        time.Time
	Tipo                         string // E, S or T
	Operacion                    string // SUNAT table 12
	Almacen, Destino             string
	DocTipo, DocSerie, DocNumero string
	Glosa                        string
	Origen                       string // '' by hand, 'toma' from a physical count
	Anulado                      bool
	Usuario                      string
	Lineas                       []LineaMovimiento
}

// Codigo is the movement's printed number.
func (m Movimiento) Codigo() string {
	return fmt.Sprintf("%s-%06d", map[string]string{"E": "NI", "S": "NS", "T": "TR"}[m.Tipo], m.Numero)
}

// TipoTexto names the kind of movement.
func (m Movimiento) TipoTexto() string {
	return map[string]string{"E": "Entrada", "S": "Salida", "T": "Transferencia"}[m.Tipo]
}

const movSelect = `SELECT m.id, m.numero, m.fecha, m.tipo, m.operacion, m.almacen, m.almacen_destino, m.doc_tipo, m.doc_serie,
		m.doc_numero, m.glosa, m.origen, m.anulado, COALESCE(u.nombre, '')
	FROM inventario_movimientos m LEFT JOIN usuarios u ON u.id = m.usuario_id`

func scanMov(r pgx.CollectableRow) (Movimiento, error) {
	var m Movimiento
	err := r.Scan(&m.ID, &m.Numero, &m.Fecha, &m.Tipo, &m.Operacion, &m.Almacen, &m.Destino, &m.DocTipo, &m.DocSerie, &m.DocNumero,
		&m.Glosa, &m.Origen, &m.Anulado, &m.Usuario)
	return m, err
}

// Movimientos lists the movements by hand of a period, newest first.
func (s *Service) Movimientos(ctx context.Context, empresa, anio, mes int) ([]Movimiento, error) {
	rows, err := s.pool.Query(ctx, movSelect+` WHERE m.empresa_id=$1 AND extract(year FROM m.fecha)=$2
			AND ($3 = 0 OR extract(month FROM m.fecha)=$3) ORDER BY m.fecha DESC, m.numero DESC`, empresa, anio, mes)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanMov)
}

// Movimiento reads a movement with its goods.
func (s *Service) Movimiento(ctx context.Context, empresa int, id int64) (Movimiento, error) {
	rows, err := s.pool.Query(ctx, movSelect+` WHERE m.id=$1 AND m.empresa_id=$2`, id, empresa)
	if err != nil {
		return Movimiento{}, err
	}
	m, err := pgx.CollectExactlyOneRow(rows, scanMov)
	if errors.Is(err, pgx.ErrNoRows) {
		return m, contab.ValidationError{"el movimiento no existe"}
	}
	if err != nil {
		return m, err
	}
	rows, err = s.pool.Query(ctx, `SELECT l.producto, COALESCE(p.descripcion, ''), COALESCE(p.unidad, ''), l.lote, l.vencimiento,
			trim_scale(l.cantidad)::text, COALESCE(trim_scale(l.costo_unitario)::text, ''), l.series
		FROM inventario_movimientos_lineas l LEFT JOIN productos p ON p.empresa_id=$2 AND p.codigo = l.producto
		WHERE l.movimiento_id=$1 ORDER BY l.linea`, id, empresa)
	if err != nil {
		return m, err
	}
	m.Lineas, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (LineaMovimiento, error) {
		var l LineaMovimiento
		var venc *time.Time
		err := r.Scan(&l.Producto, &l.Descripcion, &l.Unidad, &l.Lote, &venc, &l.Cantidad, &l.CostoUnitario, &l.Series)
		if venc != nil {
			l.Vencimiento = *venc
		}
		return l, err
	})
	return m, err
}

func numeroPositivo(v string) (string, bool) {
	v = strings.TrimSpace(strings.ReplaceAll(v, ",", ""))
	f, err := strconv.ParseFloat(v, 64)
	return v, err == nil && f > 0
}

// GuardarMovimiento registers an entry, exit or transfer of stocked goods.
func (s *Service) GuardarMovimiento(ctx context.Context, empresa, usuario int, m Movimiento) (int64, error) {
	return s.guardarMovimiento(ctx, empresa, usuario, m, "", 0)
}

// guardarMovimiento registers a movement; origen and toma mark the
// adjustments of a physical count.
func (s *Service) guardarMovimiento(ctx context.Context, empresa, usuario int, m Movimiento, origen string, toma int64) (int64, error) {
	m.Almacen, m.Destino = strings.ToUpper(strings.TrimSpace(m.Almacen)), strings.ToUpper(strings.TrimSpace(m.Destino))
	m.DocTipo, m.DocSerie = strings.TrimSpace(m.DocTipo), strings.ToUpper(strings.TrimSpace(m.DocSerie))
	m.DocNumero, m.Glosa = strings.TrimSpace(m.DocNumero), strings.TrimSpace(m.Glosa)
	if m.DocTipo == "" {
		m.DocTipo = "00"
	}
	var errs contab.ValidationError
	if !s.Activo(ctx, empresa) {
		errs = append(errs, "la empresa no lleva inventarios: actívelos en la configuración de compras")
	}
	if m.Fecha.IsZero() {
		errs = append(errs, "indique la fecha")
	}
	if origen == "" && !operacionValida(m.Operacion, m.Tipo) {
		errs = append(errs, "elija el tipo de operación")
	}
	if !s.existeAlmacen(ctx, empresa, m.Almacen) {
		errs = append(errs, "elija el almacén")
	}
	if m.Tipo == "T" && (!s.existeAlmacen(ctx, empresa, m.Destino) || m.Destino == m.Almacen) {
		errs = append(errs, "elija el almacén de destino, distinto del de origen")
	}
	cfg, err := s.Config(ctx, empresa)
	if err != nil {
		return 0, err
	}
	if !cfg.Desde.IsZero() && m.Fecha.Before(cfg.Desde) {
		errs = append(errs, "el movimiento es anterior al inicio de los inventarios")
	}
	var lineas []LineaMovimiento
	var porSerie []series.Linea
	for _, l := range m.Lineas {
		l.Producto, l.Lote = strings.ToUpper(strings.TrimSpace(l.Producto)), strings.ToUpper(strings.TrimSpace(l.Lote))
		if l.Producto == "" && strings.TrimSpace(l.Cantidad) == "" {
			continue
		}
		n := len(lineas) + 1
		var inventariable, lotes bool
		if err := s.pool.QueryRow(ctx, `SELECT inventariable, lotes FROM productos WHERE empresa_id=$1 AND codigo=$2`, empresa, l.Producto).
			Scan(&inventariable, &lotes); err != nil {
			errs = append(errs, fmt.Sprintf("línea %d: el producto %s no existe", n, l.Producto))
		} else if !inventariable {
			errs = append(errs, fmt.Sprintf("línea %d: el producto %s no es inventariable", n, l.Producto))
		} else if lotes && l.Lote == "" && m.Tipo == "E" {
			errs = append(errs, fmt.Sprintf("línea %d: el producto %s se controla por lotes: indique el lote", n, l.Producto))
		}
		var ok bool
		if l.Cantidad, ok = numeroPositivo(l.Cantidad); !ok {
			errs = append(errs, fmt.Sprintf("línea %d: la cantidad debe ser mayor que cero", n))
		}
		l.CostoUnitario = strings.TrimSpace(strings.ReplaceAll(l.CostoUnitario, ",", ""))
		if m.Tipo != "E" {
			l.CostoUnitario = ""
		} else if l.CostoUnitario != "" {
			if f, err := strconv.ParseFloat(l.CostoUnitario, 64); err != nil || f < 0 {
				errs = append(errs, fmt.Sprintf("línea %d: el costo unitario no es válido", n))
			}
		} else if m.Operacion == "16" || m.Operacion == "02" || m.Operacion == "18" {
			errs = append(errs, fmt.Sprintf("línea %d: indique el costo unitario", n))
		}
		if m.Tipo == "T" {
			l.Series = nil // a transfer keeps the serials in stock
		}
		lineas = append(lineas, l)
		porSerie = append(porSerie, series.Linea{N: n, Producto: l.Producto, Cantidad: l.Cantidad, Series: l.Series})
	}
	if len(lineas) == 0 {
		errs = append(errs, "el movimiento necesita al menos un producto")
	}
	if m.Tipo != "T" {
		errs = append(errs, series.Validar(ctx, s.pool, empresa, porSerie, m.Tipo == "E", origen == "", nil)...)
	}
	if len(errs) > 0 {
		return 0, errs
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(7110, $1)`, empresa); err != nil {
		return 0, err
	}
	var id int64
	if err := tx.QueryRow(ctx, `INSERT INTO inventario_movimientos (empresa_id, numero, fecha, tipo, operacion, almacen, almacen_destino,
			doc_tipo, doc_serie, doc_numero, glosa, origen, usuario_id, toma_id)
		SELECT $1, COALESCE(max(numero), 0) + 1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, NULLIF($12, 0), NULLIF($13::bigint, 0)
		FROM inventario_movimientos WHERE empresa_id=$1 RETURNING id`,
		empresa, m.Fecha, m.Tipo, m.Operacion, m.Almacen, m.Destino, m.DocTipo, m.DocSerie, m.DocNumero, m.Glosa, origen, usuario, toma).Scan(&id); err != nil {
		return 0, err
	}
	for i, l := range lineas {
		var venc, costo any
		if !l.Vencimiento.IsZero() {
			venc = l.Vencimiento
		}
		if l.CostoUnitario != "" {
			costo = l.CostoUnitario
		}
		if l.Series == nil {
			l.Series = []string{}
		}
		if _, err := tx.Exec(ctx, `INSERT INTO inventario_movimientos_lineas (movimiento_id, linea, producto, lote, vencimiento, cantidad,
				costo_unitario, series) VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`, id, i+1, l.Producto, l.Lote, venc, l.Cantidad, costo, l.Series); err != nil {
			return 0, err
		}
	}
	return id, tx.Commit(ctx)
}

// AnularMovimiento voids a movement by hand. The adjustment of a closed
// physical count is voided by voiding the count.
func (s *Service) AnularMovimiento(ctx context.Context, empresa int, id int64) error {
	t, err := s.pool.Exec(ctx, `UPDATE inventario_movimientos SET anulado=true WHERE id=$1 AND empresa_id=$2 AND NOT anulado AND origen = ''`,
		id, empresa)
	if err != nil {
		return err
	}
	if t.RowsAffected() == 0 {
		return contab.ValidationError{"el movimiento no existe, ya está anulado o viene de una toma de inventario"}
	}
	return nil
}

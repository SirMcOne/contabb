package compras

import (
	"context"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"contabb/internal/contab"
	"contabb/internal/money"
)

// Proveedor sums up a supplier's purchase orders, deliveries and ratings.
type Proveedor struct {
	Doc, Nombre       string
	Ordenes           int
	CompradoMN        money.Amount // orders not voided, in soles
	CompradoUS        money.Amount // and in dollars
	Entregas, ATiempo int          // orders fully received that had a delivery date, and those received by it
	Evaluaciones      int
	Calidad, Plazo    float64 // average ratings, 1 to 5
	Precio, Servicio  float64
	UltimaOrden       time.Time
}

// PctATiempo is the share of deliveries on time, or -1 with none to measure.
func (p Proveedor) PctATiempo() int {
	if p.Entregas == 0 {
		return -1
	}
	return p.ATiempo * 100 / p.Entregas
}

// Puntaje is the average of the four ratings, or 0 with no evaluation.
func (p Proveedor) Puntaje() float64 {
	if p.Evaluaciones == 0 {
		return 0
	}
	return (p.Calidad + p.Plazo + p.Precio + p.Servicio) / 4
}

// Proveedores sums up the suppliers of the company's orders, the best
// rated first.
func (s *Service) Proveedores(ctx context.Context, empresa int, texto string) ([]Proveedor, error) {
	rows, err := s.pool.Query(ctx, `WITH o AS (
			SELECT o.id, o.proveedor_doc, o.proveedor_nombre, o.moneda, o.total, o.fecha, o.fecha_entrega,
				(SELECT max(r.fecha) FROM recepciones r WHERE r.orden_id = o.id AND NOT r.anulada) AS recibida,
				NOT EXISTS (SELECT 1 FROM ordenes_compra_lineas l WHERE l.orden_id = o.id AND l.cantidad > COALESCE((SELECT sum(rl.cantidad)
					FROM recepciones_lineas rl JOIN recepciones r ON r.id = rl.recepcion_id
					WHERE r.orden_id = o.id AND NOT r.anulada AND rl.linea = l.linea), 0)) AS completa
			FROM ordenes_compra o WHERE o.empresa_id=$1 AND NOT o.anulada AND o.proveedor_doc <> ''
		), p AS (
			SELECT proveedor_doc, (array_agg(proveedor_nombre ORDER BY fecha DESC))[1] AS nombre, count(*) AS ordenes,
				COALESCE(sum(total) FILTER (WHERE moneda = 'PEN'), 0) AS mn, COALESCE(sum(total) FILTER (WHERE moneda = 'USD'), 0) AS us,
				count(*) FILTER (WHERE completa AND fecha_entrega IS NOT NULL) AS entregas,
				count(*) FILTER (WHERE completa AND fecha_entrega IS NOT NULL AND recibida <= fecha_entrega) AS a_tiempo,
				max(fecha) AS ultima
			FROM o GROUP BY proveedor_doc
		), e AS (
			SELECT proveedor_doc, count(*) AS n, avg(calidad) AS calidad, avg(plazo) AS plazo, avg(precio) AS precio, avg(servicio) AS servicio
			FROM evaluaciones_proveedor WHERE empresa_id=$1 GROUP BY proveedor_doc
		)
		SELECT p.proveedor_doc, p.nombre, p.ordenes, p.mn, p.us, p.entregas, p.a_tiempo, COALESCE(e.n, 0),
			COALESCE(e.calidad, 0)::float8, COALESCE(e.plazo, 0)::float8, COALESCE(e.precio, 0)::float8, COALESCE(e.servicio, 0)::float8, p.ultima
		FROM p LEFT JOIN e ON e.proveedor_doc = p.proveedor_doc
		WHERE $2 = '' OR p.proveedor_doc LIKE $2 || '%' OR upper(p.nombre) LIKE '%' || $2 || '%'
		ORDER BY COALESCE((e.calidad + e.plazo + e.precio + e.servicio) / 4, 0) DESC, p.mn DESC, p.nombre`,
		empresa, strings.ToUpper(strings.TrimSpace(texto)))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Proveedor])
}

// Proveedor sums up one supplier, or names one with no order yet.
func (s *Service) Proveedor(ctx context.Context, empresa int, doc string) (Proveedor, error) {
	list, err := s.Proveedores(ctx, empresa, doc)
	if err != nil {
		return Proveedor{}, err
	}
	for _, p := range list {
		if p.Doc == doc {
			return p, nil
		}
	}
	// a supplier with no purchase order: an annex of the chart, as those it owes
	var p Proveedor
	if s.pool.QueryRow(ctx, `SELECT codigo, descripcion FROM anexos WHERE empresa_id=$1 AND codigo=$2 LIMIT 1`, empresa, doc).Scan(&p.Doc, &p.Nombre) == nil {
		return p, nil
	}
	return Proveedor{}, contab.ValidationError{"no hay órdenes de compra ni anexo de ese proveedor"}
}

// Evaluacion rates a supplier, from 1 (poor) to 5 (excellent).
type Evaluacion struct {
	ID                               int64
	ProveedorDoc, ProveedorNombre    string
	Fecha                            time.Time
	OrdenID                          int64
	OrdenNumero                      int
	Calidad, Plazo, Precio, Servicio int
	Comentario                       string
	Usuario                          string
}

// OrdenCodigo is the number of the order rated, if any.
func (e Evaluacion) OrdenCodigo() string {
	if e.OrdenNumero == 0 {
		return ""
	}
	return Orden{Numero: e.OrdenNumero}.Codigo()
}

// Evaluaciones lists a supplier's evaluations, newest first.
func (s *Service) Evaluaciones(ctx context.Context, empresa int, doc string) ([]Evaluacion, error) {
	rows, err := s.pool.Query(ctx, `SELECT e.id, e.proveedor_doc, e.proveedor_nombre, e.fecha, COALESCE(e.orden_id, 0), COALESCE(o.numero, 0),
			e.calidad, e.plazo, e.precio, e.servicio, e.comentario, COALESCE(u.nombre, '')
		FROM evaluaciones_proveedor e LEFT JOIN ordenes_compra o ON o.id = e.orden_id LEFT JOIN usuarios u ON u.id = e.usuario_id
		WHERE e.empresa_id=$1 AND e.proveedor_doc=$2 ORDER BY e.fecha DESC, e.id DESC`, empresa, doc)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Evaluacion])
}

// Evaluar records an evaluation of a supplier the company ordered from,
// optionally about one of its orders.
func (s *Service) Evaluar(ctx context.Context, empresa, usuario int, e Evaluacion) error {
	p, err := s.Proveedor(ctx, empresa, strings.TrimSpace(e.ProveedorDoc))
	if err != nil {
		return err
	}
	if p.Ordenes == 0 {
		return contab.ValidationError{"no hay órdenes de compra de ese proveedor"}
	}
	var errs contab.ValidationError
	if e.Fecha.IsZero() {
		errs = append(errs, "indique la fecha")
	}
	for _, n := range []int{e.Calidad, e.Plazo, e.Precio, e.Servicio} {
		if n < 1 || n > 5 {
			errs = append(errs, "califique la calidad, el plazo, el precio y el servicio del 1 al 5")
			break
		}
	}
	if e.OrdenID != 0 {
		var ok bool
		s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM ordenes_compra WHERE id=$1 AND empresa_id=$2 AND proveedor_doc=$3)`,
			e.OrdenID, empresa, p.Doc).Scan(&ok)
		if !ok {
			errs = append(errs, "la orden de compra no es de este proveedor")
		}
	}
	if len(errs) > 0 {
		return errs
	}
	_, err = s.pool.Exec(ctx, `INSERT INTO evaluaciones_proveedor (empresa_id, proveedor_doc, proveedor_nombre, fecha, orden_id, calidad, plazo,
			precio, servicio, comentario, usuario_id) VALUES ($1,$2,$3,$4,NULLIF($5::bigint, 0),$6,$7,$8,$9,$10,NULLIF($11, 0))`,
		empresa, p.Doc, p.Nombre, e.Fecha, e.OrdenID, e.Calidad, e.Plazo, e.Precio, e.Servicio, strings.TrimSpace(e.Comentario), usuario)
	return err
}

// EliminarEvaluacion deletes an evaluation.
func (s *Service) EliminarEvaluacion(ctx context.Context, empresa int, id int64) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM evaluaciones_proveedor WHERE id=$1 AND empresa_id=$2`, id, empresa)
	return err
}

// OrdenesDe lists a supplier's orders, newest first.
func (s *Service) OrdenesDe(ctx context.Context, empresa int, doc string) ([]Orden, error) {
	rows, err := s.pool.Query(ctx, ordenSelect+` WHERE o.empresa_id=$1 AND o.proveedor_doc=$2 ORDER BY o.numero DESC LIMIT 100`, empresa, doc)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanOrden)
}

package inventario

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"contabb/internal/contab"
)

// LineaToma is a good of a physical count, by lot.
type LineaToma struct {
	Producto, Descripcion, Unidad string
	Lote                          string
	Sistema                       float64  // the stock when the count began
	Contado                       *float64 // nil: not counted yet
}

// Diferencia is what was counted less what the system had.
func (l LineaToma) Diferencia() float64 {
	if l.Contado == nil {
		return 0
	}
	return *l.Contado - l.Sistema
}

// Toma is a physical count of a warehouse.
type Toma struct {
	ID            int64
	Numero        int
	Fecha         time.Time
	Almacen       string
	Estado        string // abierta, cerrada, anulada
	Observaciones string
	Usuario       string
	Lineas        []LineaToma
	Movimientos   []Movimiento // the adjustments of a closed count
}

// Codigo is the count's printed number.
func (t Toma) Codigo() string { return fmt.Sprintf("TI-%06d", t.Numero) }

// Tomas lists the physical counts, newest first.
func (s *Service) Tomas(ctx context.Context, empresa int) ([]Toma, error) {
	rows, err := s.pool.Query(ctx, `SELECT t.id, t.numero, t.fecha, t.almacen, t.estado, t.observaciones, COALESCE(u.nombre, '')
		FROM tomas_inventario t LEFT JOIN usuarios u ON u.id = t.usuario_id WHERE t.empresa_id=$1 ORDER BY t.numero DESC`, empresa)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Toma, error) {
		var t Toma
		err := r.Scan(&t.ID, &t.Numero, &t.Fecha, &t.Almacen, &t.Estado, &t.Observaciones, &t.Usuario)
		return t, err
	})
}

// Toma reads a physical count with its goods and adjustments.
func (s *Service) Toma(ctx context.Context, empresa int, id int64) (Toma, error) {
	var t Toma
	err := s.pool.QueryRow(ctx, `SELECT t.id, t.numero, t.fecha, t.almacen, t.estado, t.observaciones, COALESCE(u.nombre, '')
		FROM tomas_inventario t LEFT JOIN usuarios u ON u.id = t.usuario_id WHERE t.id=$1 AND t.empresa_id=$2`, id, empresa).
		Scan(&t.ID, &t.Numero, &t.Fecha, &t.Almacen, &t.Estado, &t.Observaciones, &t.Usuario)
	if errors.Is(err, pgx.ErrNoRows) {
		return t, contab.ValidationError{"la toma de inventario no existe"}
	}
	if err != nil {
		return t, err
	}
	rows, err := s.pool.Query(ctx, `SELECT l.producto, COALESCE(p.descripcion, ''), COALESCE(p.unidad, ''), l.lote, l.sistema::float8,
			l.contado::float8
		FROM tomas_inventario_lineas l LEFT JOIN productos p ON p.empresa_id=$2 AND p.codigo = l.producto
		WHERE l.toma_id=$1 ORDER BY p.descripcion, l.producto, l.lote`, id, empresa)
	if err != nil {
		return t, err
	}
	if t.Lineas, err = pgx.CollectRows(rows, pgx.RowToStructByPos[LineaToma]); err != nil {
		return t, err
	}
	rows, err = s.pool.Query(ctx, movSelect+` WHERE m.toma_id=$1 ORDER BY m.numero`, id)
	if err != nil {
		return t, err
	}
	t.Movimientos, err = pgx.CollectRows(rows, scanMov)
	return t, err
}

// NuevaToma opens a physical count of a warehouse at a date, with the stock
// the system has of each stocked good (and the active ones it has none of).
func (s *Service) NuevaToma(ctx context.Context, empresa, usuario int, fecha time.Time, almacen, observaciones string) (int64, error) {
	almacen = strings.ToUpper(strings.TrimSpace(almacen))
	var errs contab.ValidationError
	if !s.Activo(ctx, empresa) {
		errs = append(errs, "la empresa no lleva inventarios")
	}
	if fecha.IsZero() {
		errs = append(errs, "indique la fecha de la toma")
	}
	if !s.existeAlmacen(ctx, empresa, almacen) {
		errs = append(errs, "elija el almacén")
	}
	var abierta int
	s.pool.QueryRow(ctx, `SELECT count(*) FROM tomas_inventario WHERE empresa_id=$1 AND almacen=$2 AND estado='abierta'`, empresa, almacen).Scan(&abierta)
	if abierta > 0 {
		errs = append(errs, "el almacén ya tiene una toma abierta: ciérrela o anúlela")
	}
	if len(errs) > 0 {
		return 0, errs
	}
	calc, err := s.Calcular(ctx, empresa, fecha, "")
	if err != nil {
		return 0, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(7111, $1)`, empresa); err != nil {
		return 0, err
	}
	var id int64
	if err := tx.QueryRow(ctx, `INSERT INTO tomas_inventario (empresa_id, numero, fecha, almacen, observaciones, usuario_id)
		SELECT $1, COALESCE(max(numero), 0) + 1, $2, $3, $4, NULLIF($5, 0) FROM tomas_inventario WHERE empresa_id=$1 RETURNING id`,
		empresa, fecha, almacen, strings.TrimSpace(observaciones), usuario).Scan(&id); err != nil {
		return 0, err
	}
	for _, x := range calc.Existencias {
		if x.Almacen != almacen {
			continue
		}
		if _, err := tx.Exec(ctx, `INSERT INTO tomas_inventario_lineas (toma_id, producto, lote, sistema) VALUES ($1,$2,$3,$4)`,
			id, x.Producto, x.Lote, x.Cantidad); err != nil {
			return 0, err
		}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO tomas_inventario_lineas (toma_id, producto, lote, sistema)
		SELECT $1, codigo, '', 0 FROM productos WHERE empresa_id=$2 AND inventariable AND activo ON CONFLICT DO NOTHING`, id, empresa); err != nil {
		return 0, err
	}
	return id, tx.Commit(ctx)
}

// Conteo is what was counted of a good and lot; an empty quantity leaves it
// not counted.
type Conteo struct {
	Producto, Lote, Cantidad string
}

// GuardarConteo records the quantities counted in an open count, adding the
// goods or lots it did not have.
func (s *Service) GuardarConteo(ctx context.Context, empresa int, id int64, conteos []Conteo) error {
	t, err := s.Toma(ctx, empresa, id)
	if err != nil {
		return err
	}
	if t.Estado != "abierta" {
		return contab.ValidationError{"la toma ya está " + t.Estado}
	}
	var errs contab.ValidationError
	type fila struct {
		producto, lote string
		contado        any
	}
	var filas []fila
	for _, c := range conteos {
		c.Producto, c.Lote = strings.ToUpper(strings.TrimSpace(c.Producto)), strings.ToUpper(strings.TrimSpace(c.Lote))
		v := strings.TrimSpace(strings.ReplaceAll(c.Cantidad, ",", ""))
		if c.Producto == "" {
			continue
		}
		var contado any
		if v != "" {
			f, err := strconv.ParseFloat(v, 64)
			if err != nil || f < 0 {
				errs = append(errs, fmt.Sprintf("%s: la cantidad contada no es válida", c.Producto))
				continue
			}
			contado = v
		}
		var ok bool
		s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM productos WHERE empresa_id=$1 AND codigo=$2 AND inventariable)`, empresa, c.Producto).Scan(&ok)
		if !ok {
			errs = append(errs, fmt.Sprintf("el producto %s no existe o no es inventariable", c.Producto))
			continue
		}
		filas = append(filas, fila{c.Producto, c.Lote, contado})
	}
	if len(errs) > 0 {
		return errs
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	for _, f := range filas {
		if _, err := tx.Exec(ctx, `INSERT INTO tomas_inventario_lineas (toma_id, producto, lote, sistema, contado) VALUES ($1,$2,$3,0,$4)
			ON CONFLICT (toma_id, producto, lote) DO UPDATE SET contado=EXCLUDED.contado`, id, f.producto, f.lote, f.contado); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// CerrarToma closes an open count, posting its differences as adjustments
// (table 12, 28): an entry for the surpluses, at the running cost, and an
// exit for the shortages. Goods not counted are left as they are.
func (s *Service) CerrarToma(ctx context.Context, empresa, usuario int, id int64) error {
	t, err := s.Toma(ctx, empresa, id)
	if err != nil {
		return err
	}
	if t.Estado != "abierta" {
		return contab.ValidationError{"la toma ya está " + t.Estado}
	}
	var contadas int
	sobrantes := Movimiento{Fecha: t.Fecha, Tipo: "E", Operacion: "28", Almacen: t.Almacen, Glosa: "SOBRANTES DE LA TOMA " + t.Codigo()}
	faltantes := Movimiento{Fecha: t.Fecha, Tipo: "S", Operacion: "28", Almacen: t.Almacen, Glosa: "FALTANTES DE LA TOMA " + t.Codigo()}
	for _, l := range t.Lineas {
		if l.Contado == nil {
			continue
		}
		contadas++
		d := l.Diferencia()
		if math.Abs(d) < eps {
			continue
		}
		lm := LineaMovimiento{Producto: l.Producto, Lote: l.Lote, Cantidad: strconv.FormatFloat(math.Abs(d), 'f', -1, 64)}
		if d > 0 {
			sobrantes.Lineas = append(sobrantes.Lineas, lm)
		} else {
			faltantes.Lineas = append(faltantes.Lineas, lm)
		}
	}
	if contadas == 0 {
		return contab.ValidationError{"registre lo contado antes de cerrar la toma"}
	}
	for _, m := range []Movimiento{sobrantes, faltantes} {
		if len(m.Lineas) == 0 {
			continue
		}
		if _, err := s.guardarMovimiento(ctx, empresa, usuario, m, "toma", id); err != nil {
			return err
		}
	}
	_, err = s.pool.Exec(ctx, `UPDATE tomas_inventario SET estado='cerrada' WHERE id=$1 AND empresa_id=$2`, id, empresa)
	return err
}

// AnularToma voids a count and, if it was closed, its adjustments.
func (s *Service) AnularToma(ctx context.Context, empresa int, id int64) error {
	t, err := s.Toma(ctx, empresa, id)
	if err != nil {
		return err
	}
	if t.Estado == "anulada" {
		return contab.ValidationError{"la toma ya está anulada"}
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `UPDATE inventario_movimientos SET anulado=true WHERE toma_id=$1 AND empresa_id=$2`, id, empresa); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE tomas_inventario SET estado='anulada' WHERE id=$1 AND empresa_id=$2`, id, empresa); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

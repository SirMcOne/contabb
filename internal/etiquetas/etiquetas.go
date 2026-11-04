// Package etiquetas keeps the free analytic tags of a licence (the
// economic group), grouped by dimension, and their assignment to fixed
// assets, real-estate units and bills of exchange. An object carries at
// most one tag per dimension; an asset that is a component of a unit
// takes the unit's tag in a dimension where it has none of its own.
package etiquetas

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"contabb/internal/contab"
)

type Service struct{ pool *pgxpool.Pool }

func New(pool *pgxpool.Pool) *Service { return &Service{pool: pool} }

// Objects that take tags.
const (
	Activo = "activo"
	Unidad = "unidad"
	Letra  = "letra"
)

// Dimension groups tags: Proyecto, Régimen, Estado comercial.
type Dimension struct {
	ID        int
	Codigo    string
	Nombre    string
	Activo    bool
	Etiquetas []Etiqueta
}

// Etiqueta is a value of a dimension.
type Etiqueta struct {
	ID          int
	DimensionID int
	Dimension   string // its dimension's name
	Codigo      string
	Nombre      string
	Activo      bool
}

// Dimensiones lists the licence's dimensions with their tags.
func (s *Service) Dimensiones(ctx context.Context) ([]Dimension, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, codigo, nombre, activo FROM etiqueta_dimensiones ORDER BY nombre`)
	if err != nil {
		return nil, err
	}
	dims, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Dimension, error) {
		var d Dimension
		err := r.Scan(&d.ID, &d.Codigo, &d.Nombre, &d.Activo)
		return d, err
	})
	if err != nil {
		return nil, err
	}
	tags, err := s.todas(ctx)
	if err != nil {
		return nil, err
	}
	pos := map[int]int{}
	for i, d := range dims {
		pos[d.ID] = i
	}
	for _, t := range tags {
		if i, ok := pos[t.DimensionID]; ok {
			dims[i].Etiquetas = append(dims[i].Etiquetas, t)
		}
	}
	return dims, nil
}

func (s *Service) todas(ctx context.Context) ([]Etiqueta, error) {
	rows, err := s.pool.Query(ctx, `SELECT e.id, e.dimension_id, d.nombre, e.codigo, e.nombre, e.activo
		FROM etiquetas e JOIN etiqueta_dimensiones d ON d.id = e.dimension_id ORDER BY d.nombre, e.nombre`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Etiqueta, error) {
		var e Etiqueta
		err := r.Scan(&e.ID, &e.DimensionID, &e.Dimension, &e.Codigo, &e.Nombre, &e.Activo)
		return e, err
	})
}

// Etiqueta reads a tag.
func (s *Service) Etiqueta(ctx context.Context, id int) (Etiqueta, error) {
	var e Etiqueta
	err := s.pool.QueryRow(ctx, `SELECT e.id, e.dimension_id, d.nombre, e.codigo, e.nombre, e.activo
		FROM etiquetas e JOIN etiqueta_dimensiones d ON d.id = e.dimension_id WHERE e.id=$1`, id).Scan(&e.ID, &e.DimensionID,
		&e.Dimension, &e.Codigo, &e.Nombre, &e.Activo)
	if errors.Is(err, pgx.ErrNoRows) {
		return e, contab.ValidationError{"la etiqueta no existe"}
	}
	return e, err
}

func duplicada(err error, que, codigo string) error {
	if err != nil && strings.Contains(err.Error(), "duplicate key") {
		return contab.ValidationError{fmt.Sprintf("ya existe %s %s", que, codigo)}
	}
	return err
}

// GuardarDimension creates a dimension or, with ID, renames it.
func (s *Service) GuardarDimension(ctx context.Context, d Dimension) (int, error) {
	d.Codigo, d.Nombre = strings.ToUpper(strings.TrimSpace(d.Codigo)), strings.TrimSpace(d.Nombre)
	if d.Codigo == "" || d.Nombre == "" {
		return 0, contab.ValidationError{"indique el código y el nombre de la dimensión"}
	}
	var err error
	if d.ID == 0 {
		err = s.pool.QueryRow(ctx, `INSERT INTO etiqueta_dimensiones (codigo, nombre, activo) VALUES ($1,$2,$3) RETURNING id`,
			d.Codigo, d.Nombre, d.Activo).Scan(&d.ID)
	} else {
		_, err = s.pool.Exec(ctx, `UPDATE etiqueta_dimensiones SET codigo=$2, nombre=$3, activo=$4 WHERE id=$1`, d.ID, d.Codigo, d.Nombre, d.Activo)
	}
	return d.ID, duplicada(err, "la dimensión", d.Codigo)
}

// GuardarEtiqueta creates a tag of a dimension or, with ID, renames it.
func (s *Service) GuardarEtiqueta(ctx context.Context, e Etiqueta) (int, error) {
	e.Codigo, e.Nombre = strings.ToUpper(strings.TrimSpace(e.Codigo)), strings.TrimSpace(e.Nombre)
	if e.Codigo == "" || e.Nombre == "" {
		return 0, contab.ValidationError{"indique el código y el nombre de la etiqueta"}
	}
	var existe bool
	s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM etiqueta_dimensiones WHERE id=$1)`, e.DimensionID).Scan(&existe)
	if !existe {
		return 0, contab.ValidationError{"elija la dimensión"}
	}
	var err error
	if e.ID == 0 {
		err = s.pool.QueryRow(ctx, `INSERT INTO etiquetas (dimension_id, codigo, nombre, activo) VALUES ($1,$2,$3,$4) RETURNING id`,
			e.DimensionID, e.Codigo, e.Nombre, e.Activo).Scan(&e.ID)
	} else {
		_, err = s.pool.Exec(ctx, `UPDATE etiquetas SET codigo=$2, nombre=$3, activo=$4 WHERE id=$1`, e.ID, e.Codigo, e.Nombre, e.Activo)
	}
	return e.ID, duplicada(err, "la etiqueta", e.Codigo)
}

// EliminarEtiqueta deletes a tag that no object carries.
func (s *Service) EliminarEtiqueta(ctx context.Context, id int) error {
	var usada bool
	s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM etiqueta_asignaciones WHERE etiqueta_id=$1)`, id).Scan(&usada)
	if usada {
		return contab.ValidationError{"la etiqueta está asignada; desactívela en lugar de eliminarla"}
	}
	_, err := s.pool.Exec(ctx, `DELETE FROM etiquetas WHERE id=$1`, id)
	return err
}

// Asignadas are the tags an object carries itself, by dimension.
func (s *Service) Asignadas(ctx context.Context, objeto string, id int64) (map[int]Etiqueta, error) {
	rows, err := s.pool.Query(ctx, `SELECT e.id, e.dimension_id, d.nombre, e.codigo, e.nombre, e.activo
		FROM etiqueta_asignaciones x JOIN etiquetas e ON e.id = x.etiqueta_id JOIN etiqueta_dimensiones d ON d.id = x.dimension_id
		WHERE x.objeto=$1 AND x.objeto_id=$2`, objeto, id)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Etiqueta, error) {
		var e Etiqueta
		err := r.Scan(&e.ID, &e.DimensionID, &e.Dimension, &e.Codigo, &e.Nombre, &e.Activo)
		return e, err
	})
	out := map[int]Etiqueta{}
	for _, e := range list {
		out[e.DimensionID] = e
	}
	return out, err
}

// Asignar replaces an object's tags: at most one per dimension (zero ids
// are ignored).
func (s *Service) Asignar(ctx context.Context, objeto string, id int64, etiquetas []int) error {
	if objeto != Activo && objeto != Unidad && objeto != Letra {
		return contab.ValidationError{"objeto inválido"}
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `DELETE FROM etiqueta_asignaciones WHERE objeto=$1 AND objeto_id=$2`, objeto, id); err != nil {
		return err
	}
	dims := map[int]bool{}
	for _, eid := range etiquetas {
		if eid == 0 {
			continue
		}
		var dim int
		if err := tx.QueryRow(ctx, `SELECT dimension_id FROM etiquetas WHERE id=$1`, eid).Scan(&dim); err != nil {
			return contab.ValidationError{"la etiqueta no existe"}
		}
		if dims[dim] {
			return contab.ValidationError{"solo una etiqueta por dimensión"}
		}
		dims[dim] = true
		if _, err := tx.Exec(ctx, `INSERT INTO etiqueta_asignaciones (objeto, objeto_id, dimension_id, etiqueta_id) VALUES ($1,$2,$3,$4)`,
			objeto, id, dim, eid); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// Efectivas are the tags of a dimension that the objects of a kind carry:
// for assets, their own or else their unit's.
func (s *Service) Efectivas(ctx context.Context, objeto string, dimension int) (map[int64]Etiqueta, error) {
	q := `SELECT x.objeto_id, e.id, e.dimension_id, d.nombre, e.codigo, e.nombre, e.activo
		FROM etiqueta_asignaciones x JOIN etiquetas e ON e.id = x.etiqueta_id JOIN etiqueta_dimensiones d ON d.id = x.dimension_id
		WHERE x.objeto=$1 AND x.dimension_id=$2`
	if objeto == Activo {
		q += ` UNION ALL
		SELECT a.id, e.id, e.dimension_id, d.nombre, e.codigo, e.nombre, e.activo
		FROM activos a JOIN etiqueta_asignaciones x ON x.objeto = 'unidad' AND x.objeto_id = a.unidad_id AND x.dimension_id = $2
		JOIN etiquetas e ON e.id = x.etiqueta_id JOIN etiqueta_dimensiones d ON d.id = x.dimension_id
		WHERE NOT EXISTS (SELECT 1 FROM etiqueta_asignaciones y WHERE y.objeto = 'activo' AND y.objeto_id = a.id AND y.dimension_id = $2)`
	}
	rows, err := s.pool.Query(ctx, q, objeto, dimension)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]Etiqueta{}
	for rows.Next() {
		var id int64
		var e Etiqueta
		if err := rows.Scan(&id, &e.ID, &e.DimensionID, &e.Dimension, &e.Codigo, &e.Nombre, &e.Activo); err != nil {
			return nil, err
		}
		out[id] = e
	}
	return out, rows.Err()
}

// FiltroActivo is the SQL condition (on assets aliased a) that keeps the
// assets carrying the tag in parameter $n, their own or their unit's; a
// zero tag keeps every asset.
func FiltroActivo(n int) string {
	p := fmt.Sprintf("$%d", n)
	return `(` + p + ` = 0 OR EXISTS (SELECT 1 FROM etiqueta_asignaciones x WHERE x.etiqueta_id = ` + p + ` AND x.objeto = 'activo'
		AND x.objeto_id = a.id) OR EXISTS (SELECT 1 FROM etiqueta_asignaciones x WHERE x.etiqueta_id = ` + p + ` AND x.objeto = 'unidad'
		AND x.objeto_id = a.unidad_id AND NOT EXISTS (SELECT 1 FROM etiqueta_asignaciones y WHERE y.objeto = 'activo'
		AND y.objeto_id = a.id AND y.dimension_id = x.dimension_id)))`
}

// FiltroObjeto is the SQL condition that keeps the objects (column col)
// of a kind carrying the tag in parameter $n; zero keeps all.
func FiltroObjeto(objeto, col string, n int) string {
	p := fmt.Sprintf("$%d", n)
	return `(` + p + ` = 0 OR EXISTS (SELECT 1 FROM etiqueta_asignaciones x WHERE x.etiqueta_id = ` + p + ` AND x.objeto = '` + objeto +
		`' AND x.objeto_id = ` + col + `))`
}

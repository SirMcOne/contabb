// Package produccion keeps the recipes (bill of materials and conversion
// costs) and the production orders, which consume materials and yield
// finished goods at their actual cost through inventory movements.
package produccion

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"contabb/internal/contab"
	"contabb/internal/inventario"
	"contabb/internal/money"
)

type Service struct {
	pool *pgxpool.Pool
	inv  *inventario.Service
}

func New(pool *pgxpool.Pool, inv *inventario.Service) *Service { return &Service{pool: pool, inv: inv} }

func nullUsuario(id int) *int {
	if id == 0 {
		return nil
	}
	return &id
}

// cantidad reads a positive quantity.
func cantidad(v string) (float64, bool) {
	f, err := strconv.ParseFloat(strings.ReplaceAll(strings.TrimSpace(v), ",", ""), 64)
	return f, err == nil && f > 0 && !math.IsInf(f, 0)
}

// texto writes a quantity with up to four decimals.
func texto(f float64) string {
	return strconv.FormatFloat(math.Round(f*10000)/10000, 'f', -1, 64)
}

// ---- recetas ----

// Insumo is a material of a recipe.
type Insumo struct {
	Producto, Descripcion, Unidad string
	Cantidad                      string  // per batch
	Merma                         string  // %
	CostoUnitario                 float64 // current, for the standard cost
}

// Receta is how a product is made: a batch yields Cantidad units from its
// materials, plus the labour and overhead of the batch.
type Receta struct {
	ID                    int64
	Producto, Descripcion string // of the product made
	Unidad                string
	Nombre                string
	Cantidad              string
	ManoObra, Indirectos  money.Amount
	Activo                bool
	Notas                 string
	Insumos               []Insumo
}

// Costo is the standard cost of a recipe at today's material costs.
type Costo struct {
	Materiales, Conversion money.Amount // per batch
	Unitario               float64
}

func (s *Service) Recetas(ctx context.Context, empresa int, soloActivas bool) ([]Receta, error) {
	rows, err := s.pool.Query(ctx, `SELECT r.id, r.producto, COALESCE(p.descripcion, ''), COALESCE(p.unidad, ''), r.nombre, trim_scale(r.cantidad)::text,
			r.mano_obra, r.indirectos, r.activo, r.notas
		FROM recetas r LEFT JOIN productos p ON p.empresa_id = r.empresa_id AND p.codigo = r.producto
		WHERE r.empresa_id=$1 AND (r.activo OR NOT $2) ORDER BY r.producto, r.nombre`, empresa, soloActivas)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Receta, error) {
		var x Receta
		err := r.Scan(&x.ID, &x.Producto, &x.Descripcion, &x.Unidad, &x.Nombre, &x.Cantidad, &x.ManoObra, &x.Indirectos, &x.Activo, &x.Notas)
		return x, err
	})
}

func (s *Service) Receta(ctx context.Context, empresa int, id int64) (Receta, error) {
	var x Receta
	err := s.pool.QueryRow(ctx, `SELECT r.id, r.producto, COALESCE(p.descripcion, ''), COALESCE(p.unidad, ''), r.nombre, trim_scale(r.cantidad)::text,
			r.mano_obra, r.indirectos, r.activo, r.notas
		FROM recetas r LEFT JOIN productos p ON p.empresa_id = r.empresa_id AND p.codigo = r.producto
		WHERE r.id=$1 AND r.empresa_id=$2`, id, empresa).
		Scan(&x.ID, &x.Producto, &x.Descripcion, &x.Unidad, &x.Nombre, &x.Cantidad, &x.ManoObra, &x.Indirectos, &x.Activo, &x.Notas)
	if errors.Is(err, pgx.ErrNoRows) {
		return x, contab.ValidationError{"la receta no existe"}
	}
	if err != nil {
		return x, err
	}
	rows, err := s.pool.Query(ctx, `SELECT i.producto, COALESCE(p.descripcion, ''), COALESCE(p.unidad, ''), trim_scale(i.cantidad)::text,
			trim_scale(i.merma)::text, 0::float8
		FROM receta_insumos i JOIN recetas r ON r.id = i.receta_id
		LEFT JOIN productos p ON p.empresa_id = r.empresa_id AND p.codigo = i.producto
		WHERE i.receta_id=$1 ORDER BY i.linea`, id)
	if err != nil {
		return x, err
	}
	x.Insumos, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Insumo])
	return x, err
}

// producto checks a stocked good a recipe can use or make.
func (s *Service) producto(ctx context.Context, empresa int, codigo string) string {
	var inventariable, series bool
	if err := s.pool.QueryRow(ctx, `SELECT inventariable, series FROM productos WHERE empresa_id=$1 AND codigo=$2`, empresa, codigo).
		Scan(&inventariable, &series); err != nil {
		return "el producto " + codigo + " no existe"
	}
	if !inventariable {
		return "el producto " + codigo + " no es inventariable"
	}
	if series {
		return "el producto " + codigo + " se controla por número de serie: la producción no lo maneja"
	}
	return ""
}

// esServicio tells whether an item is a service, which takes no recipe.
func (s *Service) esServicio(ctx context.Context, empresa int, codigo string) bool {
	var tipo string
	s.pool.QueryRow(ctx, `SELECT tipo FROM productos WHERE empresa_id=$1 AND codigo=$2`, empresa, codigo).Scan(&tipo)
	return tipo == "S"
}

// GuardarReceta creates a recipe (ID 0) or replaces one.
func (s *Service) GuardarReceta(ctx context.Context, empresa int, x Receta) (int64, error) {
	x.Producto, x.Nombre, x.Notas = strings.ToUpper(strings.TrimSpace(x.Producto)), strings.TrimSpace(x.Nombre), strings.TrimSpace(x.Notas)
	var errs contab.ValidationError
	// a dish sold at the till may have a recipe though it is not stocked:
	// its materials leave with the sales (see the point of sale)
	if m := s.producto(ctx, empresa, x.Producto); m != "" && (!strings.HasSuffix(m, "no es inventariable") || s.esServicio(ctx, empresa, x.Producto)) {
		errs = append(errs, m)
	}
	if x.Nombre == "" {
		x.Nombre = "Principal"
	}
	base, ok := cantidad(x.Cantidad)
	if !ok {
		errs = append(errs, "la cantidad que rinde la receta debe ser mayor que cero")
	}
	if x.ManoObra < 0 || x.Indirectos < 0 {
		errs = append(errs, "la mano de obra y los costos indirectos no pueden ser negativos")
	}
	var insumos []Insumo
	vistos := map[string]bool{}
	for _, i := range x.Insumos {
		i.Producto = strings.ToUpper(strings.TrimSpace(i.Producto))
		if i.Producto == "" && strings.TrimSpace(i.Cantidad) == "" {
			continue
		}
		n := fmt.Sprintf("material %d: ", len(insumos)+1)
		if m := s.producto(ctx, empresa, i.Producto); m != "" {
			errs = append(errs, n+m)
		}
		if i.Producto == x.Producto {
			errs = append(errs, n+"un producto no puede ser material de sí mismo")
		}
		if vistos[i.Producto] {
			errs = append(errs, n+i.Producto+" se repite")
		}
		vistos[i.Producto] = true
		c, ok := cantidad(i.Cantidad)
		if !ok {
			errs = append(errs, n+"la cantidad debe ser mayor que cero")
		}
		merma := 0.0
		if strings.TrimSpace(i.Merma) != "" {
			var err error
			merma, err = strconv.ParseFloat(strings.TrimSpace(i.Merma), 64)
			if err != nil || merma < 0 || merma >= 100 {
				errs = append(errs, n+"la merma es un porcentaje de 0 a menos de 100")
			}
		}
		insumos = append(insumos, Insumo{Producto: i.Producto, Cantidad: texto(c), Merma: texto(merma)})
	}
	if len(insumos) == 0 {
		errs = append(errs, "la receta necesita al menos un material")
	}
	if len(errs) > 0 {
		return 0, errs
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	id := x.ID
	if id == 0 {
		err = tx.QueryRow(ctx, `INSERT INTO recetas (empresa_id, producto, nombre, cantidad, mano_obra, indirectos, activo, notas)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8) RETURNING id`, empresa, x.Producto, x.Nombre, texto(base), x.ManoObra, x.Indirectos, x.Activo, x.Notas).Scan(&id)
	} else {
		var t pgconn.CommandTag
		t, err = tx.Exec(ctx, `UPDATE recetas SET producto=$3, nombre=$4, cantidad=$5, mano_obra=$6, indirectos=$7, activo=$8, notas=$9
			WHERE id=$1 AND empresa_id=$2`, id, empresa, x.Producto, x.Nombre, texto(base), x.ManoObra, x.Indirectos, x.Activo, x.Notas)
		if err == nil && t.RowsAffected() == 0 {
			return 0, contab.ValidationError{"la receta no existe"}
		}
		if err == nil {
			_, err = tx.Exec(ctx, `DELETE FROM receta_insumos WHERE receta_id=$1`, id)
		}
	}
	if err != nil {
		if strings.Contains(err.Error(), "recetas_empresa_id_producto_nombre_key") {
			return 0, contab.ValidationError{"el producto ya tiene una receta con ese nombre"}
		}
		return 0, err
	}
	for n, i := range insumos {
		if _, err := tx.Exec(ctx, `INSERT INTO receta_insumos (receta_id, linea, producto, cantidad, merma) VALUES ($1,$2,$3,$4,$5)`,
			id, n+1, i.Producto, i.Cantidad, i.Merma); err != nil {
			return 0, err
		}
	}
	return id, tx.Commit(ctx)
}

// CostoEstandar values a recipe at today's average cost of its materials,
// and fills each material's unit cost.
func (s *Service) CostoEstandar(ctx context.Context, empresa int, x *Receta) (Costo, error) {
	calc, err := s.inv.Calcular(ctx, empresa, time.Now(), "")
	if err != nil {
		return Costo{}, err
	}
	var mat float64
	for i := range x.Insumos {
		in := &x.Insumos[i]
		if sal := calc.Saldos[in.Producto]; sal != nil {
			in.CostoUnitario = sal.Unitario
		}
		c, _ := strconv.ParseFloat(in.Cantidad, 64)
		mat += c * in.CostoUnitario
	}
	co := Costo{Materiales: money.Amount(math.Round(mat * 100)), Conversion: x.ManoObra + x.Indirectos}
	if base, ok := cantidad(x.Cantidad); ok {
		co.Unitario = float64(co.Materiales+co.Conversion) / 100 / base
	}
	return co, nil
}

// ---- órdenes ----

// Consumo is a material of an order: what the recipe says and what was used.
type Consumo struct {
	Producto, Descripcion, Unidad string
	Estandar                      string
	Real                          string // once finished
}

// Orden is a production order.
type Orden struct {
	ID                               int64
	Numero                           int
	Fecha                            time.Time
	RecetaID                         int64
	Receta                           string
	Producto, Descripcion            string
	Cantidad                         string
	AlmacenInsumos, AlmacenProducto  string
	Estado                           string
	Producida                        string
	Lote                             string
	Vencimiento                      *time.Time
	CostoMateriales, CostoConversion money.Amount
	SalidaID, EntradaID              int64
	Terminada                        *time.Time
	Observaciones                    string
	Consumos                         []Consumo
}

func (o Orden) Codigo() string { return fmt.Sprintf("OP-%06d", o.Numero) }

func (o Orden) Costo() money.Amount { return o.CostoMateriales + o.CostoConversion }

// CostoUnitario is the cost of each unit produced.
func (o Orden) CostoUnitario() float64 {
	q, ok := cantidad(o.Producida)
	if !ok {
		return 0
	}
	return float64(o.Costo()) / 100 / q
}

const ordenSelect = `SELECT o.id, o.numero, o.fecha, o.receta_id, r.nombre, o.producto, COALESCE(p.descripcion, ''), trim_scale(o.cantidad)::text,
		o.almacen_insumos, o.almacen_producto, o.estado, COALESCE(trim_scale(o.producida)::text, ''), o.lote, o.vencimiento,
		o.costo_materiales, o.costo_conversion, COALESCE(o.salida_id, 0), COALESCE(o.entrada_id, 0), o.terminada, o.observaciones
	FROM produccion_ordenes o JOIN recetas r ON r.id = o.receta_id
	LEFT JOIN productos p ON p.empresa_id = o.empresa_id AND p.codigo = o.producto`

func scanOrden(r pgx.CollectableRow) (Orden, error) {
	var o Orden
	err := r.Scan(&o.ID, &o.Numero, &o.Fecha, &o.RecetaID, &o.Receta, &o.Producto, &o.Descripcion, &o.Cantidad, &o.AlmacenInsumos,
		&o.AlmacenProducto, &o.Estado, &o.Producida, &o.Lote, &o.Vencimiento, &o.CostoMateriales, &o.CostoConversion, &o.SalidaID,
		&o.EntradaID, &o.Terminada, &o.Observaciones)
	return o, err
}

// Ordenes lists the orders of a year (and month, unless it is 0), newest first.
func (s *Service) Ordenes(ctx context.Context, empresa, anio, mes int) ([]Orden, error) {
	rows, err := s.pool.Query(ctx, ordenSelect+` WHERE o.empresa_id=$1 AND extract(year FROM o.fecha)=$2 AND ($3 = 0 OR extract(month FROM o.fecha)=$3)
		ORDER BY o.numero DESC`, empresa, anio, mes)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanOrden)
}

func (s *Service) Orden(ctx context.Context, empresa int, id int64) (Orden, error) {
	rows, err := s.pool.Query(ctx, ordenSelect+` WHERE o.id=$1 AND o.empresa_id=$2`, id, empresa)
	if err != nil {
		return Orden{}, err
	}
	o, err := pgx.CollectExactlyOneRow(rows, scanOrden)
	if errors.Is(err, pgx.ErrNoRows) {
		return o, contab.ValidationError{"la orden de producción no existe"}
	}
	if err != nil {
		return o, err
	}
	rows, err = s.pool.Query(ctx, `SELECT c.producto, COALESCE(p.descripcion, ''), COALESCE(p.unidad, ''), trim_scale(c.estandar)::text,
			COALESCE(trim_scale(c.real)::text, '')
		FROM produccion_consumos c LEFT JOIN productos p ON p.empresa_id=$2 AND p.codigo = c.producto
		WHERE c.orden_id=$1 ORDER BY c.linea`, id, empresa)
	if err != nil {
		return o, err
	}
	o.Consumos, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Consumo])
	return o, err
}

// NuevaOrden plans an order: the recipe scaled to the quantity, with its waste.
func (s *Service) NuevaOrden(ctx context.Context, empresa, usuario int, o Orden) (int64, error) {
	o.AlmacenInsumos, o.AlmacenProducto = strings.ToUpper(strings.TrimSpace(o.AlmacenInsumos)), strings.ToUpper(strings.TrimSpace(o.AlmacenProducto))
	var errs contab.ValidationError
	x, err := s.Receta(ctx, empresa, o.RecetaID)
	if err != nil {
		errs = append(errs, "elija la receta")
	} else if !x.Activo {
		errs = append(errs, "la receta no está activa")
	} else if m := s.producto(ctx, empresa, x.Producto); m != "" {
		errs = append(errs, m+": su receta descarga los materiales con las ventas del punto de venta, no con órdenes de producción")
	}
	if o.Fecha.IsZero() {
		errs = append(errs, "indique la fecha")
	}
	q, ok := cantidad(o.Cantidad)
	if !ok {
		errs = append(errs, "la cantidad a producir debe ser mayor que cero")
	}
	almacenes, _ := s.inv.Almacenes(ctx, empresa, true)
	existe := map[string]bool{}
	for _, a := range almacenes {
		existe[a.Codigo] = true
	}
	if !existe[o.AlmacenInsumos] || !existe[o.AlmacenProducto] {
		errs = append(errs, "elija el almacén de los materiales y el del producto terminado")
	}
	if len(errs) > 0 {
		return 0, errs
	}
	base, _ := cantidad(x.Cantidad)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(7140, $1)`, empresa); err != nil {
		return 0, err
	}
	var id int64
	if err := tx.QueryRow(ctx, `INSERT INTO produccion_ordenes (empresa_id, numero, fecha, receta_id, producto, cantidad, almacen_insumos,
			almacen_producto, observaciones, usuario_id)
		SELECT $1, COALESCE(max(numero), 0) + 1, $2, $3, $4, $5, $6, $7, $8, $9 FROM produccion_ordenes WHERE empresa_id=$1 RETURNING id`,
		empresa, o.Fecha, x.ID, x.Producto, texto(q), o.AlmacenInsumos, o.AlmacenProducto, strings.TrimSpace(o.Observaciones),
		nullUsuario(usuario)).Scan(&id); err != nil {
		return 0, err
	}
	for n, in := range x.Insumos {
		c, _ := strconv.ParseFloat(in.Cantidad, 64)
		merma, _ := strconv.ParseFloat(in.Merma, 64)
		estandar := c * q / base / (1 - merma/100)
		if _, err := tx.Exec(ctx, `INSERT INTO produccion_consumos (orden_id, linea, producto, estandar) VALUES ($1,$2,$3,$4)`,
			id, n+1, in.Producto, texto(estandar)); err != nil {
			return 0, err
		}
	}
	return id, tx.Commit(ctx)
}

// Cierre is what was produced and used, typed when an order is finished.
type Cierre struct {
	Fecha       time.Time
	Producida   string
	Reales      []string // per material, in order; empty: the standard
	Lote        string
	Vencimiento time.Time
}

// Terminar finishes an order: the materials leave their warehouse
// (operation 10) at the kardex's running cost, and the goods made enter
// theirs (operation 19) at that cost plus the recipe's labour and
// overhead for the quantity made.
func (s *Service) Terminar(ctx context.Context, empresa, usuario int, id int64, c Cierre) error {
	o, err := s.Orden(ctx, empresa, id)
	if err != nil {
		return err
	}
	if o.Estado != "planificada" {
		return contab.ValidationError{"la orden ya está " + o.Estado}
	}
	x, err := s.Receta(ctx, empresa, o.RecetaID)
	if err != nil {
		return err
	}
	var errs contab.ValidationError
	if c.Fecha.IsZero() {
		c.Fecha = o.Fecha
	}
	if c.Fecha.Before(o.Fecha) {
		errs = append(errs, "la fecha de término es anterior a la de la orden")
	}
	q, ok := cantidad(c.Producida)
	if !ok {
		errs = append(errs, "indique la cantidad producida")
	}
	salida := inventario.Movimiento{Fecha: c.Fecha, Tipo: "S", Operacion: "10", Almacen: o.AlmacenInsumos, DocTipo: "00", DocSerie: "OP",
		DocNumero: fmt.Sprintf("%06d", o.Numero), Glosa: "Consumo de la " + o.Codigo()}
	reales := make([]string, len(o.Consumos))
	for i, k := range o.Consumos {
		v := k.Estandar
		if i < len(c.Reales) && strings.TrimSpace(c.Reales[i]) != "" {
			v = c.Reales[i]
		}
		f, ok := cantidad(v)
		if !ok {
			errs = append(errs, fmt.Sprintf("%s: la cantidad usada debe ser mayor que cero", k.Producto))
			continue
		}
		reales[i] = texto(f)
		salida.Lineas = append(salida.Lineas, inventario.LineaMovimiento{Producto: k.Producto, Cantidad: reales[i]})
	}
	if len(errs) > 0 {
		return errs
	}
	salidaID, err := s.inv.GuardarMovimiento(ctx, empresa, usuario, salida)
	if err != nil {
		return err
	}
	deshacer := func(e error) error {
		s.inv.AnularMovimiento(ctx, empresa, salidaID)
		return e
	}
	materiales, err := s.costoSalida(ctx, empresa, c.Fecha, salidaID)
	if err != nil {
		return deshacer(err)
	}
	// labour and overhead in proportion to the quantity made
	base, _ := cantidad(x.Cantidad)
	conversion := money.Amount(math.Round(float64(x.ManoObra+x.Indirectos) * q / base))
	unitario := float64(materiales+conversion) / 100 / q
	entrada := inventario.Movimiento{Fecha: c.Fecha, Tipo: "E", Operacion: "19", Almacen: o.AlmacenProducto, DocTipo: "00", DocSerie: "OP",
		DocNumero: fmt.Sprintf("%06d", o.Numero), Glosa: "Producción de la " + o.Codigo(),
		Lineas: []inventario.LineaMovimiento{{Producto: o.Producto, Lote: c.Lote, Vencimiento: c.Vencimiento, Cantidad: texto(q),
			CostoUnitario: strconv.FormatFloat(unitario, 'f', 6, 64)}}}
	entradaID, err := s.inv.GuardarMovimiento(ctx, empresa, usuario, entrada)
	if err != nil {
		return deshacer(err)
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var venc *time.Time
	if !c.Vencimiento.IsZero() {
		venc = &c.Vencimiento
	}
	if _, err := tx.Exec(ctx, `UPDATE produccion_ordenes SET estado='terminada', producida=$3, lote=$4, vencimiento=$5, costo_materiales=$6,
			costo_conversion=$7, salida_id=$8, entrada_id=$9, terminada=$10 WHERE id=$1 AND empresa_id=$2`,
		id, empresa, texto(q), strings.ToUpper(strings.TrimSpace(c.Lote)), venc, materiales, conversion, salidaID, entradaID, c.Fecha); err != nil {
		return err
	}
	for i, r := range reales {
		if _, err := tx.Exec(ctx, `UPDATE produccion_consumos SET real=$3 WHERE orden_id=$1 AND linea=$2`, id, i+1, r); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// costoSalida is what the kardex charged for an exit's materials.
func (s *Service) costoSalida(ctx context.Context, empresa int, fecha time.Time, salida int64) (money.Amount, error) {
	calc, err := s.inv.Calcular(ctx, empresa, fecha, "")
	if err != nil {
		return 0, err
	}
	var total money.Amount
	for _, m := range calc.Movs {
		if m.Origen == "M" && m.OrigenID == salida {
			total += m.Total
		}
	}
	return total, nil
}

// Recalcular updates a finished order's cost when the cost of its
// materials changed afterwards (a purchase registered late, a correction).
func (s *Service) Recalcular(ctx context.Context, empresa int, id int64) (money.Amount, error) {
	o, err := s.Orden(ctx, empresa, id)
	if err != nil {
		return 0, err
	}
	if o.Estado != "terminada" {
		return 0, contab.ValidationError{"solo se recalcula una orden terminada"}
	}
	materiales, err := s.costoSalida(ctx, empresa, *o.Terminada, o.SalidaID)
	if err != nil {
		return 0, err
	}
	q, _ := cantidad(o.Producida)
	unitario := float64(materiales+o.CostoConversion) / 100 / q
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `UPDATE inventario_movimientos_lineas SET costo_unitario=$2 WHERE movimiento_id=$1`,
		o.EntradaID, strconv.FormatFloat(unitario, 'f', 6, 64)); err != nil {
		return 0, err
	}
	if _, err := tx.Exec(ctx, `UPDATE produccion_ordenes SET costo_materiales=$3 WHERE id=$1 AND empresa_id=$2`, id, empresa, materiales); err != nil {
		return 0, err
	}
	return materiales - o.CostoMateriales, tx.Commit(ctx)
}

// Anular voids an order; a finished one voids its two movements.
func (s *Service) Anular(ctx context.Context, empresa int, id int64) error {
	o, err := s.Orden(ctx, empresa, id)
	if err != nil {
		return err
	}
	if o.Estado == "anulada" {
		return contab.ValidationError{"la orden ya está anulada"}
	}
	for _, m := range []int64{o.EntradaID, o.SalidaID} {
		if m != 0 {
			if err := s.inv.AnularMovimiento(ctx, empresa, m); err != nil {
				return err
			}
		}
	}
	_, err = s.pool.Exec(ctx, `UPDATE produccion_ordenes SET estado='anulada' WHERE id=$1 AND empresa_id=$2`, id, empresa)
	return err
}

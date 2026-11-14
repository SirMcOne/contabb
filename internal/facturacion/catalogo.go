package facturacion

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"strings"

	"github.com/jackc/pgx/v5"

	"contabb/internal/contab"
	"contabb/internal/localization/pe/cpe"
)

// ---- catálogo de productos y servicios ----

// One catalogue serves sales and purchases. Goods (tipo B) can be stocked
// when the company keeps inventories; services (S) and goods that are not
// stocked are quick items of an order or voucher.

// TiposExistencia is SUNAT's table 5 (kinds of stock).
var TiposExistencia = []struct{ Codigo, Nombre string }{
	{"01", "Mercaderías"}, {"02", "Productos terminados"}, {"03", "Materias primas"}, {"04", "Envases"},
	{"05", "Materiales auxiliares, suministros y repuestos"}, {"06", "Embalajes"}, {"07", "Subproductos"},
	{"08", "Desechos y desperdicios"}, {"91", "Otros 1"}, {"92", "Otros 2"}, {"93", "Otros 3"}, {"99", "Otros"},
}

type Producto struct {
	Codigo, Descripcion, Unidad, CodigoSunat string
	ValorUnitario                            string // sales value, before IGV
	Moneda                                   string
	TipoIGV                                  int
	CuentaVentas                             string
	Activo                                   bool
	Tipo                                     string // B goods, S services
	Inventariable                            bool
	Categoria, Marca, TipoExistencia         string
	ValorCompra                              string // reference cost, before IGV
	CuentaCompras                            string
	Detraccion                               string // SUNAT table 54
	StockMinimo                              string // of a stocked good; 0: none
	Lotes                                    bool   // a stocked good's stock is kept by lot
	Series                                   bool   // a stocked good is followed by serial number
	Area                                     string // point-of-sale area; empty: its category's
	AlmacenVenta                             string // warehouse it is sold from at the till; empty: the till's
	CodigoBarras                             string // what the scanner reads, when it is not the code
	TasaGeneral                              bool   // always at the general IGV rate (18 %), outside the main activity
}

// Servicio tells whether the item is a service.
func (p Producto) Servicio() bool { return p.Tipo == "S" }

const productoSelect = `SELECT p.codigo, p.descripcion, p.unidad, p.codigo_sunat, trim_scale(p.valor_unitario)::text, p.moneda, p.tipo_igv,
		p.cuenta_ventas, p.activo, p.tipo, p.inventariable, p.categoria, p.marca, p.tipo_existencia, trim_scale(p.valor_compra)::text,
		p.cuenta_compras, p.detraccion, trim_scale(p.stock_minimo)::text, p.lotes, p.series, p.area, p.almacen_venta, p.codigo_barras,
		p.tasa_general
	FROM productos p`

func scanProducto(r pgx.CollectableRow) (Producto, error) {
	var p Producto
	return p, r.Scan(&p.Codigo, &p.Descripcion, &p.Unidad, &p.CodigoSunat, &p.ValorUnitario, &p.Moneda, &p.TipoIGV, &p.CuentaVentas,
		&p.Activo, &p.Tipo, &p.Inventariable, &p.Categoria, &p.Marca, &p.TipoExistencia, &p.ValorCompra, &p.CuentaCompras, &p.Detraccion,
		&p.StockMinimo, &p.Lotes, &p.Series, &p.Area, &p.AlmacenVenta, &p.CodigoBarras, &p.TasaGeneral)
}

// FiltroProductos narrows the catalogue.
type FiltroProductos struct {
	Texto       string // start of the code or part of the description
	Categoria   string
	Tipo        string // B, S or empty
	SoloActivos bool
}

// Catalogo lists the company's items.
func (s *Service) Catalogo(ctx context.Context, empresa int, f FiltroProductos) ([]Producto, error) {
	rows, err := s.pool.Query(ctx, productoSelect+` WHERE p.empresa_id=$1
			AND ($2 = '' OR p.codigo LIKE $2 || '%' OR upper(p.descripcion) LIKE '%' || $2 || '%')
			AND (NOT $3 OR p.activo) AND ($4 = '' OR p.categoria = $4) AND ($5 = '' OR p.tipo = $5)
		ORDER BY p.codigo LIMIT 1000`, empresa, strings.ToUpper(strings.TrimSpace(f.Texto)), f.SoloActivos, f.Categoria, f.Tipo)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanProducto)
}

func (s *Service) Productos(ctx context.Context, empresa int, q string, soloActivos bool) ([]Producto, error) {
	return s.Catalogo(ctx, empresa, FiltroProductos{Texto: q, SoloActivos: soloActivos})
}

// Producto reads one item.
func (s *Service) Producto(ctx context.Context, empresa int, codigo string) (Producto, error) {
	rows, err := s.pool.Query(ctx, productoSelect+` WHERE p.empresa_id=$1 AND p.codigo=$2`, empresa, strings.ToUpper(strings.TrimSpace(codigo)))
	if err != nil {
		return Producto{}, err
	}
	p, err := pgx.CollectExactlyOneRow(rows, scanProducto)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, contab.ValidationError{"el producto no existe"}
	}
	return p, err
}

// ProductosParaVender lists the active items as an order or voucher takes
// them: with the value of the price list (when it has one) and the
// accounts of their category when they have none of their own.
func (s *Service) ProductosParaVender(ctx context.Context, empresa int, q, lista string) ([]Producto, error) {
	rows, err := s.pool.Query(ctx, `SELECT p.codigo, p.descripcion, p.unidad, p.codigo_sunat,
			trim_scale(COALESCE(l.valor_unitario, p.valor_unitario))::text, CASE WHEN l.valor_unitario IS NULL THEN p.moneda ELSE lp.moneda END,
			p.tipo_igv, COALESCE(NULLIF(p.cuenta_ventas, ''), c.cuenta_ventas, ''), p.activo, p.tipo, p.inventariable, p.categoria, p.marca,
			p.tipo_existencia, trim_scale(p.valor_compra)::text, COALESCE(NULLIF(p.cuenta_compras, ''), c.cuenta_compras, ''), p.detraccion,
			trim_scale(p.stock_minimo)::text, p.lotes, p.series, COALESCE(NULLIF(p.area, ''), c.area, ''), p.almacen_venta, p.codigo_barras,
			p.tasa_general
		FROM productos p
		LEFT JOIN catalogo_categorias c ON c.empresa_id = p.empresa_id AND c.codigo = p.categoria
		LEFT JOIN listas_precios lp ON lp.empresa_id = p.empresa_id AND lp.codigo = $3 AND lp.activo
		LEFT JOIN listas_precios_items l ON l.empresa_id = p.empresa_id AND l.lista = lp.codigo AND l.producto = p.codigo
		WHERE p.empresa_id=$1 AND p.activo AND ($2 = '' OR p.codigo LIKE $2 || '%' OR upper(p.descripcion) LIKE '%' || $2 || '%'
			OR p.codigo_barras = $2)
		ORDER BY p.codigo LIMIT 1000`, empresa, strings.ToUpper(strings.TrimSpace(q)), lista)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanProducto)
}

// InventarioActivo tells whether the company keeps inventories.
func (s *Service) InventarioActivo(ctx context.Context, empresa int) bool {
	var si bool
	s.pool.QueryRow(ctx, `SELECT inventario FROM compras_config WHERE empresa_id=$1`, empresa).Scan(&si)
	return si
}

// refsCatalogo is what checking items needs from the database.
type refsCatalogo struct {
	inventario bool
	categorias map[string]bool
	cuentas    map[string]bool // code → takes entries
}

// cargarRefs reads the company's categories and the given accounts.
func (s *Service) cargarRefs(ctx context.Context, empresa int, cuentas []string) (refsCatalogo, error) {
	r := refsCatalogo{inventario: s.InventarioActivo(ctx, empresa), categorias: map[string]bool{}, cuentas: map[string]bool{}}
	rows, err := s.pool.Query(ctx, `SELECT codigo FROM catalogo_categorias WHERE empresa_id=$1`, empresa)
	if err != nil {
		return r, err
	}
	cats, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return r, err
	}
	for _, c := range cats {
		r.categorias[c] = true
	}
	rows, err = s.pool.Query(ctx, `SELECT codigo, imputable AND activo FROM cuentas WHERE empresa_id=$1 AND codigo = ANY($2)`, empresa, cuentas)
	if err != nil {
		return r, err
	}
	defer rows.Close()
	for rows.Next() {
		var c string
		var ok bool
		if err := rows.Scan(&c, &ok); err != nil {
			return r, err
		}
		r.cuentas[c] = ok
	}
	return r, rows.Err()
}

// decimalValido tells whether s is a non-negative decimal number.
func decimalValido(s string) bool {
	r, ok := new(big.Rat).SetString(s)
	return ok && r.Sign() >= 0 && !strings.ContainsAny(s, "/eE")
}

// normalizar completes an item's defaults and lists what is wrong with it.
func (p *Producto) normalizar(r refsCatalogo) []string {
	p.Codigo = strings.ToUpper(strings.TrimSpace(p.Codigo))
	p.Descripcion = strings.TrimSpace(p.Descripcion)
	p.Unidad = strings.ToUpper(strings.TrimSpace(p.Unidad))
	p.Categoria = strings.ToUpper(strings.TrimSpace(p.Categoria))
	p.Marca = strings.TrimSpace(p.Marca)
	p.CuentaVentas, p.CuentaCompras = strings.TrimSpace(p.CuentaVentas), strings.TrimSpace(p.CuentaCompras)
	p.ValorUnitario, p.ValorCompra = strings.TrimSpace(p.ValorUnitario), strings.TrimSpace(p.ValorCompra)
	var errs []string
	if p.Codigo == "" || p.Descripcion == "" {
		errs = append(errs, "código y descripción son obligatorios")
	}
	if len(p.Codigo) > 30 {
		errs = append(errs, "el código tiene más de 30 caracteres")
	}
	if p.Tipo == "" {
		p.Tipo = "B"
		if p.Unidad == "ZZ" {
			p.Tipo = "S"
		}
	}
	if p.Unidad == "" {
		p.Unidad = map[string]string{"S": "ZZ"}[p.Tipo]
		if p.Unidad == "" {
			p.Unidad = "NIU"
		}
	}
	if p.Moneda == "" {
		p.Moneda = "PEN"
	}
	if p.TipoIGV == 0 {
		p.TipoIGV = 1
	}
	if p.ValorUnitario == "" {
		p.ValorUnitario = "0"
	}
	if p.ValorCompra == "" {
		p.ValorCompra = "0"
	}
	p.StockMinimo = strings.TrimSpace(strings.ReplaceAll(p.StockMinimo, ",", ""))
	if p.StockMinimo == "" || !p.Inventariable {
		p.StockMinimo = "0"
	}
	if !p.Inventariable {
		p.Lotes, p.Series = false, false
	}
	if p.Lotes && p.Series {
		errs = append(errs, "un bien se controla por lotes o por número de serie, no por ambos")
	}
	if !decimalValido(p.StockMinimo) {
		errs = append(errs, "stock mínimo inválido")
	}
	switch {
	case p.Tipo != "B" && p.Tipo != "S":
		errs = append(errs, "el tipo es B (bien) o S (servicio)")
	case p.Tipo == "S" && p.Inventariable:
		errs = append(errs, "un servicio no se inventaría")
	case p.Inventariable && !r.inventario:
		errs = append(errs, "para inventariar productos, active primero los inventarios en la configuración de compras")
	}
	prueba := cpe.Comprobante{Items: []cpe.Item{{Descripcion: "x", Cantidad: "1", ValorUnitario: p.ValorUnitario, TipoIGV: p.TipoIGV}}}
	if err := cpe.Calcular(&prueba); err != nil {
		errs = append(errs, "valor de venta o tipo de IGV inválido")
	}
	if !decimalValido(p.ValorCompra) {
		errs = append(errs, "valor de compra inválido")
	}
	if p.Categoria != "" && !r.categorias[p.Categoria] {
		errs = append(errs, fmt.Sprintf("la categoría %s no existe", p.Categoria))
	}
	if p.TipoExistencia != "" {
		ok := false
		for _, t := range TiposExistencia {
			ok = ok || t.Codigo == p.TipoExistencia
		}
		if !ok {
			errs = append(errs, "el tipo de existencia no está en la tabla 5 de SUNAT")
		}
	}
	if p.Detraccion != "" && (len(p.Detraccion) != 3 || strings.Trim(p.Detraccion, "0123456789") != "") {
		errs = append(errs, "el código de detracción tiene 3 dígitos (tabla 54 de SUNAT)")
	}
	for _, c := range []struct{ cuenta, nombre string }{{p.CuentaVentas, "ventas"}, {p.CuentaCompras, "compras"}} {
		if c.cuenta != "" && !r.cuentas[c.cuenta] {
			errs = append(errs, fmt.Sprintf("la cuenta de %s %s no existe o no es imputable", c.nombre, c.cuenta))
		}
	}
	return errs
}

const productoUpsert = `INSERT INTO productos (empresa_id, codigo, descripcion, unidad, codigo_sunat, valor_unitario, moneda, tipo_igv,
		cuenta_ventas, activo, tipo, inventariable, categoria, marca, tipo_existencia, valor_compra, cuenta_compras, detraccion,
		stock_minimo, lotes, series)
	VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21)
	ON CONFLICT (empresa_id, codigo) DO UPDATE SET descripcion=EXCLUDED.descripcion, unidad=EXCLUDED.unidad,
		codigo_sunat=EXCLUDED.codigo_sunat, valor_unitario=EXCLUDED.valor_unitario, moneda=EXCLUDED.moneda,
		tipo_igv=EXCLUDED.tipo_igv, cuenta_ventas=EXCLUDED.cuenta_ventas, activo=EXCLUDED.activo, tipo=EXCLUDED.tipo,
		inventariable=EXCLUDED.inventariable, categoria=EXCLUDED.categoria, marca=EXCLUDED.marca,
		tipo_existencia=EXCLUDED.tipo_existencia, valor_compra=EXCLUDED.valor_compra, cuenta_compras=EXCLUDED.cuenta_compras,
		detraccion=EXCLUDED.detraccion, stock_minimo=EXCLUDED.stock_minimo, lotes=EXCLUDED.lotes,
		series=EXCLUDED.series`

func productoArgs(empresa int, p Producto) []any {
	return []any{empresa, p.Codigo, p.Descripcion, p.Unidad, p.CodigoSunat, p.ValorUnitario, p.Moneda, p.TipoIGV, p.CuentaVentas, p.Activo,
		p.Tipo, p.Inventariable, p.Categoria, p.Marca, p.TipoExistencia, p.ValorCompra, p.CuentaCompras, p.Detraccion, p.StockMinimo, p.Lotes,
		p.Series}
}

// GuardarProducto creates or changes an item.
func (s *Service) GuardarProducto(ctx context.Context, empresa int, p Producto) error {
	r, err := s.cargarRefs(ctx, empresa, []string{strings.TrimSpace(p.CuentaVentas), strings.TrimSpace(p.CuentaCompras)})
	if err != nil {
		return err
	}
	if errs := p.normalizar(r); len(errs) > 0 {
		return contab.ValidationError(errs)
	}
	if errs := s.validarVentaPOS(ctx, empresa, &p); len(errs) > 0 {
		return errs
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, productoUpsert, productoArgs(empresa, p)...); err != nil {
		return err
	}
	// kept apart from the upsert so an import without these columns keeps them
	_, err = tx.Exec(ctx, `UPDATE productos SET area=$3, almacen_venta=$4, codigo_barras=$5, tasa_general=$6 WHERE empresa_id=$1 AND codigo=$2`,
		empresa, p.Codigo, p.Area, p.AlmacenVenta, p.CodigoBarras, p.TasaGeneral)
	if err != nil && strings.Contains(err.Error(), "productos_codigo_barras") {
		return contab.ValidationError{"el código de barras " + p.CodigoBarras + " ya es de otro producto"}
	}
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// validarVentaPOS checks the point-of-sale fields of an item: its area,
// its sales warehouse and its barcode.
func (s *Service) validarVentaPOS(ctx context.Context, empresa int, p *Producto) contab.ValidationError {
	p.Area = strings.ToUpper(strings.TrimSpace(p.Area))
	p.AlmacenVenta = strings.ToUpper(strings.TrimSpace(p.AlmacenVenta))
	p.CodigoBarras = strings.ToUpper(strings.TrimSpace(p.CodigoBarras))
	var errs contab.ValidationError
	if p.Area != "" && !s.existe(ctx, `SELECT EXISTS (SELECT 1 FROM pos_areas WHERE empresa_id=$1 AND codigo=$2)`, empresa, p.Area) {
		errs = append(errs, "el área "+p.Area+" no existe en el punto de venta")
	}
	if p.AlmacenVenta != "" {
		switch {
		case !p.Inventariable:
			errs = append(errs, "solo un bien inventariable tiene almacén de venta")
		case !s.existe(ctx, `SELECT EXISTS (SELECT 1 FROM almacenes WHERE empresa_id=$1 AND codigo=$2 AND activo)`, empresa, p.AlmacenVenta):
			errs = append(errs, "el almacén "+p.AlmacenVenta+" no existe o no está activo")
		}
	}
	if p.CodigoBarras != "" && p.CodigoBarras != p.Codigo &&
		s.existe(ctx, `SELECT EXISTS (SELECT 1 FROM productos WHERE empresa_id=$1 AND codigo=$2)`, empresa, p.CodigoBarras) {
		errs = append(errs, "el código de barras "+p.CodigoBarras+" es el código de otro producto")
	}
	return errs
}

func (s *Service) existe(ctx context.Context, sql string, args ...any) bool {
	var ok bool
	s.pool.QueryRow(ctx, sql, args...).Scan(&ok)
	return ok
}

// ---- categorías ----

type Categoria struct {
	Codigo, Descripcion                                                          string
	CuentaVentas, CuentaCompras, CuentaExistencias, CuentaVariacion, CuentaCosto string
	Activo                                                                       bool
	Area                                                                         string // point-of-sale area of its items
	Productos                                                                    int
}

func (s *Service) Categorias(ctx context.Context, empresa int) ([]Categoria, error) {
	rows, err := s.pool.Query(ctx, `SELECT c.codigo, c.descripcion, c.cuenta_ventas, c.cuenta_compras, c.cuenta_existencias,
			c.cuenta_variacion, c.cuenta_costo, c.activo, c.area, (SELECT count(*) FROM productos p WHERE p.empresa_id = c.empresa_id AND p.categoria = c.codigo)
		FROM catalogo_categorias c WHERE c.empresa_id=$1 ORDER BY c.codigo`, empresa)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Categoria])
}

func (s *Service) GuardarCategoria(ctx context.Context, empresa int, c Categoria) error {
	c.Codigo = strings.ToUpper(strings.TrimSpace(c.Codigo))
	c.Descripcion = strings.TrimSpace(c.Descripcion)
	var errs contab.ValidationError
	if c.Codigo == "" || c.Descripcion == "" {
		errs = append(errs, "código y descripción son obligatorios")
	}
	cuentas := []struct{ cuenta, nombre string }{{c.CuentaVentas, "ventas"}, {c.CuentaCompras, "compras"},
		{c.CuentaExistencias, "existencias"}, {c.CuentaVariacion, "variación de existencias"}, {c.CuentaCosto, "costo de ventas"}}
	var codigos []string
	for _, x := range cuentas {
		codigos = append(codigos, strings.TrimSpace(x.cuenta))
	}
	r, err := s.cargarRefs(ctx, empresa, codigos)
	if err != nil {
		return err
	}
	for i, x := range cuentas {
		if codigos[i] != "" && !r.cuentas[codigos[i]] {
			errs = append(errs, fmt.Sprintf("la cuenta de %s %s no existe o no es imputable", x.nombre, codigos[i]))
		}
	}
	c.Area = strings.ToUpper(strings.TrimSpace(c.Area))
	if c.Area != "" && !s.existe(ctx, `SELECT EXISTS (SELECT 1 FROM pos_areas WHERE empresa_id=$1 AND codigo=$2)`, empresa, c.Area) {
		errs = append(errs, "el área "+c.Area+" no existe en el punto de venta")
	}
	if len(errs) > 0 {
		return errs
	}
	_, err = s.pool.Exec(ctx, `INSERT INTO catalogo_categorias (empresa_id, codigo, descripcion, cuenta_ventas, cuenta_compras,
			cuenta_existencias, cuenta_variacion, cuenta_costo, activo, area) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
		ON CONFLICT (empresa_id, codigo) DO UPDATE SET descripcion=EXCLUDED.descripcion, cuenta_ventas=EXCLUDED.cuenta_ventas,
			cuenta_compras=EXCLUDED.cuenta_compras, cuenta_existencias=EXCLUDED.cuenta_existencias,
			cuenta_variacion=EXCLUDED.cuenta_variacion, cuenta_costo=EXCLUDED.cuenta_costo, activo=EXCLUDED.activo, area=EXCLUDED.area`,
		empresa, c.Codigo, c.Descripcion, codigos[0], codigos[1], codigos[2], codigos[3], codigos[4], c.Activo, c.Area)
	return err
}

// EliminarCategoria deletes a category no item uses.
func (s *Service) EliminarCategoria(ctx context.Context, empresa int, codigo string) error {
	var n int
	s.pool.QueryRow(ctx, `SELECT count(*) FROM productos WHERE empresa_id=$1 AND categoria=$2`, empresa, codigo).Scan(&n)
	if n > 0 {
		return contab.ValidationError{fmt.Sprintf("la categoría tiene %d productos; cámbielos de categoría o desactívela", n)}
	}
	_, err := s.pool.Exec(ctx, `DELETE FROM catalogo_categorias WHERE empresa_id=$1 AND codigo=$2`, empresa, codigo)
	return err
}

// ---- listas de precios ----

type ListaPrecios struct {
	Codigo, Descripcion, Moneda string
	Activo                      bool
	Productos                   int
}

func (s *Service) ListasPrecios(ctx context.Context, empresa int, soloActivas bool) ([]ListaPrecios, error) {
	rows, err := s.pool.Query(ctx, `SELECT l.codigo, l.descripcion, l.moneda, l.activo,
			(SELECT count(*) FROM listas_precios_items i WHERE i.empresa_id = l.empresa_id AND i.lista = l.codigo)
		FROM listas_precios l WHERE l.empresa_id=$1 AND (NOT $2 OR l.activo) ORDER BY l.codigo`, empresa, soloActivas)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[ListaPrecios])
}

func (s *Service) GuardarListaPrecios(ctx context.Context, empresa int, l ListaPrecios) error {
	l.Codigo = strings.ToUpper(strings.TrimSpace(l.Codigo))
	l.Descripcion = strings.TrimSpace(l.Descripcion)
	if l.Codigo == "" || l.Descripcion == "" {
		return contab.ValidationError{"código y descripción son obligatorios"}
	}
	if l.Moneda == "" {
		l.Moneda = "PEN"
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO listas_precios (empresa_id, codigo, descripcion, moneda, activo) VALUES ($1,$2,$3,$4,$5)
		ON CONFLICT (empresa_id, codigo) DO UPDATE SET descripcion=EXCLUDED.descripcion, moneda=EXCLUDED.moneda, activo=EXCLUDED.activo`,
		empresa, l.Codigo, l.Descripcion, l.Moneda, l.Activo)
	return err
}

func (s *Service) EliminarListaPrecios(ctx context.Context, empresa int, codigo string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM listas_precios WHERE empresa_id=$1 AND codigo=$2`, empresa, codigo)
	return err
}

// PrecioLista is an active item with its value in a price list (empty
// when the list does not have it: the item's own value applies).
type PrecioLista struct {
	Producto, Descripcion, Unidad string
	ValorBase, MonedaBase         string
	Valor                         string
}

func (s *Service) PreciosDeLista(ctx context.Context, empresa int, lista string) ([]PrecioLista, error) {
	rows, err := s.pool.Query(ctx, `SELECT p.codigo, p.descripcion, p.unidad, trim_scale(p.valor_unitario)::text, p.moneda,
			COALESCE(trim_scale(i.valor_unitario)::text, '')
		FROM productos p LEFT JOIN listas_precios_items i ON i.empresa_id = p.empresa_id AND i.lista = $2 AND i.producto = p.codigo
		WHERE p.empresa_id=$1 AND (p.activo OR i.producto IS NOT NULL) ORDER BY p.codigo`, empresa, lista)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[PrecioLista])
}

// GuardarPrecios replaces the values of a list: an empty value takes the
// item out of the list.
func (s *Service) GuardarPrecios(ctx context.Context, empresa int, lista string, valores map[string]string) error {
	var errs contab.ValidationError
	for prod, v := range valores {
		if v = strings.TrimSpace(v); v != "" && !decimalValido(v) {
			errs = append(errs, fmt.Sprintf("%s: valor inválido %q", prod, v))
		}
	}
	if len(errs) > 0 {
		return errs
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var existe bool
	tx.QueryRow(ctx, `SELECT true FROM listas_precios WHERE empresa_id=$1 AND codigo=$2`, empresa, lista).Scan(&existe)
	if !existe {
		return contab.ValidationError{"la lista de precios no existe"}
	}
	for prod, v := range valores {
		v = strings.TrimSpace(v)
		if v == "" {
			_, err = tx.Exec(ctx, `DELETE FROM listas_precios_items WHERE empresa_id=$1 AND lista=$2 AND producto=$3`, empresa, lista, prod)
		} else {
			_, err = tx.Exec(ctx, `INSERT INTO listas_precios_items (empresa_id, lista, producto, valor_unitario) VALUES ($1,$2,$3,$4)
				ON CONFLICT (empresa_id, lista, producto) DO UPDATE SET valor_unitario=EXCLUDED.valor_unitario`, empresa, lista, prod, v)
		}
		if err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// ---- importar productos ----

// columnasProductoCSV are the columns of the catalogue's spreadsheet.
var columnasProductoCSV = []string{"codigo", "descripcion", "tipo", "unidad", "categoria", "marca", "valor_venta", "valor_compra", "moneda",
	"tipo_igv", "codigo_sunat", "cuenta_ventas", "cuenta_compras", "inventariable", "tipo_existencia", "detraccion", "activo",
	"stock_minimo", "lotes", "series", "codigo_barras", "area", "almacen_venta"}

var aliasProducto = map[string]string{"producto": "codigo", "codigo_producto": "codigo", "nombre": "descripcion", "unidad_medida": "unidad",
	"precio_venta": "valor_venta", "valor_unitario": "valor_venta", "precio_compra": "valor_compra", "costo": "valor_compra",
	"familia": "categoria", "codigo_sunat_producto": "codigo_sunat", "afectacion_igv": "tipo_igv"}

// PlantillaProductos is the import template, with one example row.
func PlantillaProductos() []byte {
	return contab.HojaCSV([][]string{columnasProductoCSV,
		{"P001", "BORRE ESTA FILA - PRODUCTO DE EJEMPLO", "B", "NIU", "", "", "100.00", "70.00", "PEN", "1", "", "", "", "N", "01", "", "S",
			"0", "N", "N", "", "", ""}})
}

// CatalogoCSV is the catalogue as a spreadsheet, to change and import back.
func (s *Service) CatalogoCSV(ctx context.Context, empresa int) ([]byte, error) {
	list, err := s.Catalogo(ctx, empresa, FiltroProductos{})
	if err != nil {
		return nil, err
	}
	sn := map[bool]string{true: "S", false: "N"}
	filas := [][]string{columnasProductoCSV}
	for _, p := range list {
		filas = append(filas, []string{p.Codigo, p.Descripcion, p.Tipo, p.Unidad, p.Categoria, p.Marca, p.ValorUnitario, p.ValorCompra,
			p.Moneda, fmt.Sprint(p.TipoIGV), p.CodigoSunat, p.CuentaVentas, p.CuentaCompras, sn[p.Inventariable], p.TipoExistencia,
			p.Detraccion, sn[p.Activo], p.StockMinimo, sn[p.Lotes], sn[p.Series], p.CodigoBarras, p.Area, p.AlmacenVenta})
	}
	return contab.HojaCSV(filas), nil
}

// ImportarProductos creates or updates the items of a spreadsheet. Every
// row is checked first: with any error nothing is saved and the rows with
// errors are returned.
func (s *Service) ImportarProductos(ctx context.Context, empresa int, filas [][]string) (int, []contab.ErrorFila, error) {
	datos, numeros, ok := contab.TablaImportada(filas, "codigo", aliasProducto)
	if !ok {
		return 0, nil, contab.ValidationError{"el archivo no tiene la columna codigo: use la plantilla"}
	}
	if len(datos) == 0 {
		return 0, nil, contab.ValidationError{"el archivo no tiene productos"}
	}
	var cuentas []string
	for _, m := range datos {
		cuentas = append(cuentas, m["cuenta_ventas"], m["cuenta_compras"])
	}
	r, err := s.cargarRefs(ctx, empresa, cuentas)
	if err != nil {
		return 0, nil, err
	}
	// the point-of-sale columns change only when the file has them, so an
	// older spreadsheet keeps what each item had
	tiene := map[string]bool{}
	for _, m := range datos {
		for _, k := range []string{"codigo_barras", "area", "almacen_venta"} {
			if _, ok := m[k]; ok {
				tiene[k] = true
			}
		}
	}
	pos := tiene["codigo_barras"] || tiene["area"] || tiene["almacen_venta"]
	var malas []contab.ErrorFila
	prods := make([]Producto, len(datos))
	vistos := map[string]int{}
	barras := map[string]int{}
	for i, m := range datos {
		p := Producto{Codigo: m["codigo"], Descripcion: m["descripcion"], Tipo: strings.ToUpper(m["tipo"]), Unidad: m["unidad"],
			Categoria: m["categoria"], Marca: m["marca"], ValorUnitario: contab.NumeroImportado(m["valor_venta"]),
			ValorCompra: contab.NumeroImportado(m["valor_compra"]), Moneda: strings.ToUpper(m["moneda"]), CodigoSunat: m["codigo_sunat"],
			CuentaVentas: m["cuenta_ventas"], CuentaCompras: m["cuenta_compras"], Inventariable: contab.SiNo(m["inventariable"], false),
			TipoExistencia: m["tipo_existencia"], Detraccion: m["detraccion"], Activo: contab.SiNo(m["activo"], true),
			StockMinimo: contab.NumeroImportado(m["stock_minimo"]), Lotes: contab.SiNo(m["lotes"], false),
			Series: contab.SiNo(m["series"], false)}
		var errs []string
		if t := strings.TrimSpace(m["tipo_igv"]); t != "" {
			if _, err := fmt.Sscan(t, &p.TipoIGV); err != nil {
				errs = append(errs, "tipo de IGV inválido")
			}
		}
		if p.TipoExistencia != "" && len(p.TipoExistencia) == 1 {
			p.TipoExistencia = "0" + p.TipoExistencia // Excel drops the leading zero
		}
		if p.Moneda != "" && p.Moneda != "PEN" && p.Moneda != "USD" && p.Moneda != "EUR" && p.Moneda != "GBP" {
			errs = append(errs, "la moneda es PEN, USD, EUR o GBP")
		}
		errs = append(errs, p.normalizar(r)...)
		if pos {
			actual, _ := s.Producto(ctx, empresa, p.Codigo)
			p.CodigoBarras, p.Area, p.AlmacenVenta = actual.CodigoBarras, actual.Area, actual.AlmacenVenta
			if tiene["codigo_barras"] {
				p.CodigoBarras = m["codigo_barras"]
			}
			if tiene["area"] {
				p.Area = m["area"]
			}
			if tiene["almacen_venta"] {
				p.AlmacenVenta = m["almacen_venta"]
			}
			errs = append(errs, s.validarVentaPOS(ctx, empresa, &p)...)
			if j, ok := barras[p.CodigoBarras]; ok && p.CodigoBarras != "" {
				errs = append(errs, fmt.Sprintf("el código de barras se repite en la fila %d", numeros[j]))
			}
			barras[p.CodigoBarras] = i
		}
		if j, ok := vistos[p.Codigo]; ok && p.Codigo != "" {
			errs = append(errs, fmt.Sprintf("el código se repite en la fila %d", numeros[j]))
		}
		vistos[p.Codigo] = i
		if len(errs) > 0 {
			malas = append(malas, contab.ErrorFila{Fila: numeros[i], Documento: p.Codigo, Errores: errs})
		}
		prods[i] = p
	}
	if len(malas) > 0 {
		return 0, malas, nil
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, nil, err
	}
	defer tx.Rollback(ctx)
	for _, p := range prods {
		if _, err := tx.Exec(ctx, productoUpsert, productoArgs(empresa, p)...); err != nil {
			return 0, nil, err
		}
	}
	if pos {
		// barcodes move between items in one go: clear them first
		for _, p := range prods {
			if _, err := tx.Exec(ctx, `UPDATE productos SET codigo_barras='' WHERE empresa_id=$1 AND codigo=$2`, empresa, p.Codigo); err != nil {
				return 0, nil, err
			}
		}
		for _, p := range prods {
			_, err := tx.Exec(ctx, `UPDATE productos SET area=$3, almacen_venta=$4, codigo_barras=$5 WHERE empresa_id=$1 AND codigo=$2`,
				empresa, p.Codigo, p.Area, p.AlmacenVenta, p.CodigoBarras)
			if err != nil && strings.Contains(err.Error(), "productos_codigo_barras") {
				return 0, nil, contab.ValidationError{"el código de barras " + p.CodigoBarras + " ya es de otro producto"}
			}
			if err != nil {
				return 0, nil, err
			}
		}
	}
	return len(prods), nil, tx.Commit(ctx)
}

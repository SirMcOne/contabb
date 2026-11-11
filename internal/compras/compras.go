// Package compras keeps purchase orders: sent to the supplier and later
// registered as a purchase with the supplier's invoice, which posts the
// entry and feeds the purchase register.
package compras

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"contabb/internal/contab"
	"contabb/internal/localization/pe/cpe"
	"contabb/internal/money"
)

type Service struct {
	pool   *pgxpool.Pool
	contab *contab.Service
}

func New(pool *pgxpool.Pool, c *contab.Service) *Service { return &Service{pool: pool, contab: c} }

// ---- configuración ----

// Config is the company's purchasing setup.
type Config struct {
	Inventario    bool // keeps inventories: goods can be stocked
	Subdiario     string
	CtaPagarMN    string // 4212
	CtaPagarME    string
	CtaIGV        string // 40111
	CtaCompras    string // for items with no account of their own or of their category
	CondicionPago string
}

func (s *Service) Config(ctx context.Context, empresa int) (Config, error) {
	var c Config
	err := s.pool.QueryRow(ctx, `SELECT inventario, subdiario, cta_pagar_mn, cta_pagar_me, cta_igv, cta_compras, condicion_pago
		FROM compras_config WHERE empresa_id=$1`, empresa).Scan(&c.Inventario, &c.Subdiario, &c.CtaPagarMN, &c.CtaPagarME, &c.CtaIGV,
		&c.CtaCompras, &c.CondicionPago)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, nil
	}
	return c, err
}

func (s *Service) GuardarConfig(ctx context.Context, empresa int, c Config) error {
	c.Subdiario, c.CondicionPago = strings.TrimSpace(c.Subdiario), strings.TrimSpace(c.CondicionPago)
	var errs contab.ValidationError
	if c.Subdiario != "" {
		var ok bool
		s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM tablas_generales WHERE empresa_id=$1 AND tabla=$2 AND clave=$3)`,
			empresa, contab.TablaSubdiarios, c.Subdiario).Scan(&ok)
		if !ok {
			errs = append(errs, fmt.Sprintf("el subdiario %s no existe", c.Subdiario))
		}
	}
	for _, x := range []struct {
		cta     *string
		prefijo string
		nombre  string
	}{{&c.CtaPagarMN, "42", "cuentas por pagar en soles"}, {&c.CtaPagarME, "42", "cuentas por pagar en dólares"},
		{&c.CtaIGV, "40", "IGV"}, {&c.CtaCompras, "6", "compras"}} {
		*x.cta = strings.TrimSpace(*x.cta)
		if *x.cta == "" {
			continue
		}
		if !strings.HasPrefix(*x.cta, x.prefijo) {
			errs = append(errs, fmt.Sprintf("la cuenta de %s debe ser de la %s", x.nombre, x.prefijo))
			continue
		}
		if m := s.cuentaImputable(ctx, empresa, *x.cta); m != "" {
			errs = append(errs, m)
		}
	}
	if !c.Inventario {
		var n int
		s.pool.QueryRow(ctx, `SELECT count(*) FROM productos WHERE empresa_id=$1 AND inventariable`, empresa).Scan(&n)
		if n > 0 {
			errs = append(errs, fmt.Sprintf("hay %d productos inventariables: desmárquelos antes de desactivar los inventarios", n))
		}
	}
	if len(errs) > 0 {
		return errs
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO compras_config (empresa_id, inventario, subdiario, cta_pagar_mn, cta_pagar_me, cta_igv, cta_compras,
			condicion_pago) VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
		ON CONFLICT (empresa_id) DO UPDATE SET inventario=EXCLUDED.inventario, subdiario=EXCLUDED.subdiario,
			cta_pagar_mn=EXCLUDED.cta_pagar_mn, cta_pagar_me=EXCLUDED.cta_pagar_me, cta_igv=EXCLUDED.cta_igv,
			cta_compras=EXCLUDED.cta_compras, condicion_pago=EXCLUDED.condicion_pago`,
		empresa, c.Inventario, c.Subdiario, c.CtaPagarMN, c.CtaPagarME, c.CtaIGV, c.CtaCompras, c.CondicionPago)
	return err
}

// cuentaImputable says why an account cannot take entries ("" when it can).
func (s *Service) cuentaImputable(ctx context.Context, empresa int, cuenta string) string {
	var imputable, activo bool
	err := s.pool.QueryRow(ctx, `SELECT imputable, activo FROM cuentas WHERE empresa_id=$1 AND codigo=$2`, empresa, cuenta).Scan(&imputable, &activo)
	switch {
	case err != nil:
		return fmt.Sprintf("la cuenta %s no existe", cuenta)
	case !imputable || !activo:
		return fmt.Sprintf("la cuenta %s no admite movimiento", cuenta)
	}
	return ""
}

// ---- órdenes de compra ----

// States of a purchase order.
const (
	Emitida    = "emitida"    // sent or to send; still to be registered
	Registrada = "registrada" // its purchase is posted
	Anulada    = "anulada"
)

// estado derives the state of an order (o) joined to its entry (c): voiding
// the entry leaves the order to be registered again.
const estado = `CASE WHEN o.anulada THEN 'anulada' WHEN c.id IS NOT NULL AND c.estado = 'V' THEN 'registrada' ELSE 'emitida' END`

// Linea is a line of a purchase order.
type Linea struct {
	Producto, Descripcion, Unidad string
	Cantidad, ValorUnitario       string // before IGV
	TipoIGV                       int    // 1 taxed, 8 exempt, 9 unaffected
	Cuenta, CentroCosto           string // empty account: the item's, its category's or the setup's
	Subtotal, IGV, Total          money.Amount
}

// Orden is a purchase order.
type Orden struct {
	ID                              int64
	Numero                          int
	Fecha                           time.Time
	ProveedorTipoDoc, ProveedorDoc  string
	ProveedorNombre, ProveedorEmail string
	Moneda, CondicionPago           string
	FechaEntrega                    time.Time
	LugarEntrega, Observaciones     string
	Gravada, NoGravada, IGV, Total  money.Amount
	Estado                          string
	ComprobanteID                   int64 // the purchase entry, while registered
	DocTipo, DocNumero              string
	Enviada                         time.Time
	EnviadaA                        string
	Lineas                          []Linea
}

// Codigo is the order's printed number.
func (o Orden) Codigo() string { return fmt.Sprintf("OC-%06d", o.Numero) }

// Editable tells whether the order can still be changed, voided or registered.
func (o Orden) Editable() bool { return o.Estado == Emitida }

const ordenSelect = `SELECT o.id, o.numero, o.fecha, o.proveedor_tipo_doc, o.proveedor_doc, o.proveedor_nombre, o.proveedor_email,
		o.moneda, o.condicion_pago, o.fecha_entrega, o.lugar_entrega, o.observaciones, o.gravada, o.no_gravada,
		o.igv, o.total, ` + estado + `, CASE WHEN c.estado = 'V' THEN c.id ELSE 0 END, o.doc_tipo, o.doc_numero,
		o.enviada, o.enviada_a
	FROM ordenes_compra o LEFT JOIN comprobantes c ON c.id = o.comprobante_id`

func scanOrden(r pgx.CollectableRow) (Orden, error) {
	var o Orden
	var entrega, enviada *time.Time
	err := r.Scan(&o.ID, &o.Numero, &o.Fecha, &o.ProveedorTipoDoc, &o.ProveedorDoc, &o.ProveedorNombre, &o.ProveedorEmail, &o.Moneda,
		&o.CondicionPago, &entrega, &o.LugarEntrega, &o.Observaciones, &o.Gravada, &o.NoGravada, &o.IGV, &o.Total, &o.Estado,
		&o.ComprobanteID, &o.DocTipo, &o.DocNumero, &enviada, &o.EnviadaA)
	if entrega != nil {
		o.FechaEntrega = *entrega
	}
	if enviada != nil {
		o.Enviada = *enviada
	}
	return o, err
}

// Filtro narrows the list of orders.
type Filtro struct {
	Anio, Mes int    // month 0: the whole year
	Estado    string // empty: all
	Texto     string // supplier's name or document
}

// Ordenes lists purchase orders, newest first.
func (s *Service) Ordenes(ctx context.Context, empresa int, f Filtro) ([]Orden, error) {
	rows, err := s.pool.Query(ctx, ordenSelect+` WHERE o.empresa_id=$1 AND extract(year FROM o.fecha)=$2
			AND ($3 = 0 OR extract(month FROM o.fecha)=$3) AND ($4 = '' OR `+estado+` = $4)
			AND ($5 = '' OR o.proveedor_doc LIKE $5 || '%' OR upper(o.proveedor_nombre) LIKE '%' || $5 || '%')
		ORDER BY o.numero DESC`, empresa, f.Anio, f.Mes, f.Estado, strings.ToUpper(strings.TrimSpace(f.Texto)))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanOrden)
}

// Orden reads a purchase order with its lines.
func (s *Service) Orden(ctx context.Context, empresa int, id int64) (Orden, error) {
	rows, err := s.pool.Query(ctx, ordenSelect+` WHERE o.id=$1 AND o.empresa_id=$2`, id, empresa)
	if err != nil {
		return Orden{}, err
	}
	o, err := pgx.CollectExactlyOneRow(rows, scanOrden)
	if errors.Is(err, pgx.ErrNoRows) {
		return o, contab.ValidationError{"la orden de compra no existe"}
	}
	if err != nil {
		return o, err
	}
	rows, err = s.pool.Query(ctx, `SELECT producto, descripcion, unidad, trim_scale(cantidad)::text, trim_scale(valor_unitario)::text,
			tipo_igv, cuenta, centro_costo, subtotal, igv, total
		FROM ordenes_compra_lineas WHERE orden_id=$1 ORDER BY linea`, id)
	if err != nil {
		return o, err
	}
	o.Lineas, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Linea])
	return o, err
}

// calcular checks an order and computes its amounts.
func (s *Service) calcular(ctx context.Context, empresa int, o *Orden) error {
	o.ProveedorNombre = strings.ToUpper(strings.TrimSpace(o.ProveedorNombre))
	o.ProveedorDoc = strings.TrimSpace(o.ProveedorDoc)
	o.ProveedorEmail = strings.TrimSpace(o.ProveedorEmail)
	var errs contab.ValidationError
	if o.ProveedorNombre == "" {
		errs = append(errs, "indique el proveedor")
	}
	if o.ProveedorTipoDoc == "6" && len(o.ProveedorDoc) != 11 {
		errs = append(errs, "el RUC del proveedor tiene 11 dígitos")
	}
	if o.Fecha.IsZero() {
		errs = append(errs, "indique la fecha")
	}
	if o.Moneda == "" {
		o.Moneda = "PEN"
	}
	if o.Moneda != "PEN" && o.Moneda != "USD" {
		errs = append(errs, "la moneda es soles o dólares")
	}
	if !o.FechaEntrega.IsZero() && o.FechaEntrega.Before(o.Fecha) {
		errs = append(errs, "la fecha de entrega es anterior a la de la orden")
	}
	var lineas []Linea
	for _, l := range o.Lineas {
		l.Producto = strings.ToUpper(strings.TrimSpace(l.Producto))
		l.Descripcion, l.Cuenta, l.CentroCosto = strings.TrimSpace(l.Descripcion), strings.TrimSpace(l.Cuenta), strings.TrimSpace(l.CentroCosto)
		if l.Producto == "" && l.Descripcion == "" && strings.TrimSpace(l.ValorUnitario) == "" {
			continue // an empty row of the form
		}
		lineas = append(lineas, l)
	}
	if len(lineas) == 0 {
		errs = append(errs, "la orden necesita al menos una línea")
	}
	v := cpe.Comprobante{Tipo: cpe.Factura, Moneda: o.Moneda, PorcentajeIGV: "18.00", Operacion: 1}
	for i := range lineas {
		l := &lineas[i]
		n := i + 1
		if l.Producto != "" {
			var desc, unidad string
			err := s.pool.QueryRow(ctx, `SELECT descripcion, unidad FROM productos WHERE empresa_id=$1 AND codigo=$2`, empresa, l.Producto).
				Scan(&desc, &unidad)
			if err != nil {
				errs = append(errs, fmt.Sprintf("línea %d: el producto %s no existe", n, l.Producto))
			} else {
				l.Descripcion = firstNonEmpty(l.Descripcion, desc)
				l.Unidad = firstNonEmpty(l.Unidad, unidad)
			}
		}
		l.Unidad = strings.ToUpper(firstNonEmpty(strings.TrimSpace(l.Unidad), "NIU"))
		if l.TipoIGV == 0 {
			l.TipoIGV = cpe.IGVGravado
		}
		if l.TipoIGV != cpe.IGVGravado && l.TipoIGV != cpe.IGVExonerado && l.TipoIGV != cpe.IGVInafecto {
			errs = append(errs, fmt.Sprintf("línea %d: el IGV es gravado, exonerado o inafecto", n))
		}
		if l.Cuenta != "" {
			if m := s.cuentaImputable(ctx, empresa, l.Cuenta); m != "" {
				errs = append(errs, fmt.Sprintf("línea %d: %s", n, m))
			}
		}
		v.Items = append(v.Items, cpe.Item{Descripcion: l.Descripcion, Unidad: l.Unidad, Cantidad: strings.TrimSpace(l.Cantidad),
			ValorUnitario: strings.TrimSpace(l.ValorUnitario), TipoIGV: l.TipoIGV})
	}
	if len(lineas) > 0 {
		if err := cpe.Calcular(&v); err != nil {
			var ce cpe.Errores
			if errors.As(err, &ce) {
				for _, m := range ce {
					errs = append(errs, strings.Replace(m, "ítem", "línea", 1))
				}
			} else {
				errs = append(errs, err.Error())
			}
		}
	}
	if len(errs) > 0 {
		return errs
	}
	amt := func(s string) money.Amount {
		a, _ := money.ParseAmount(s)
		return a
	}
	for i := range lineas {
		it := v.Items[i]
		lineas[i].Subtotal, lineas[i].IGV, lineas[i].Total = amt(it.Subtotal), amt(it.IGV), amt(it.Total)
	}
	t := v.Totales
	o.Lineas = lineas
	o.Gravada, o.NoGravada, o.IGV, o.Total = amt(t.Gravada), amt(t.Exonerada)+amt(t.Inafecta), amt(t.IGV), amt(t.Total)
	return nil
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func nullFecha(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t
}

// Guardar creates (ID 0) or changes a purchase order still to be
// registered. New orders take the company's next number.
func (s *Service) Guardar(ctx context.Context, empresa, usuario int, o Orden) (int64, error) {
	if err := s.calcular(ctx, empresa, &o); err != nil {
		return 0, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	id := o.ID
	if id == 0 {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(7106, $1)`, empresa); err != nil {
			return 0, err
		}
		var uid any
		if usuario != 0 {
			uid = usuario
		}
		err = tx.QueryRow(ctx, `INSERT INTO ordenes_compra (empresa_id, numero, fecha, proveedor_tipo_doc, proveedor_doc, proveedor_nombre,
				proveedor_email, moneda, condicion_pago, fecha_entrega, lugar_entrega, observaciones, gravada, no_gravada, igv, total, usuario_id)
			SELECT $1, COALESCE(max(numero), 0) + 1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16
			FROM ordenes_compra WHERE empresa_id=$1 RETURNING id`,
			empresa, o.Fecha, o.ProveedorTipoDoc, o.ProveedorDoc, o.ProveedorNombre, o.ProveedorEmail, o.Moneda, o.CondicionPago,
			nullFecha(o.FechaEntrega), o.LugarEntrega, o.Observaciones, o.Gravada, o.NoGravada, o.IGV, o.Total, uid).Scan(&id)
		if err != nil {
			return 0, err
		}
	} else {
		var est string
		if err := tx.QueryRow(ctx, `SELECT `+estado+` FROM ordenes_compra o LEFT JOIN comprobantes c ON c.id = o.comprobante_id
			WHERE o.id=$1 AND o.empresa_id=$2 FOR UPDATE OF o`, id, empresa).Scan(&est); err != nil {
			return 0, contab.ValidationError{"la orden de compra no existe"}
		}
		if est != Emitida {
			return 0, contab.ValidationError{"solo se modifican las órdenes por registrar"}
		}
		if _, err := tx.Exec(ctx, `UPDATE ordenes_compra SET fecha=$3, proveedor_tipo_doc=$4, proveedor_doc=$5, proveedor_nombre=$6,
				proveedor_email=$7, moneda=$8, condicion_pago=$9, fecha_entrega=$10, lugar_entrega=$11, observaciones=$12, gravada=$13,
				no_gravada=$14, igv=$15, total=$16, modificado=now() WHERE id=$1 AND empresa_id=$2`,
			id, empresa, o.Fecha, o.ProveedorTipoDoc, o.ProveedorDoc, o.ProveedorNombre, o.ProveedorEmail, o.Moneda, o.CondicionPago,
			nullFecha(o.FechaEntrega), o.LugarEntrega, o.Observaciones, o.Gravada, o.NoGravada, o.IGV, o.Total); err != nil {
			return 0, err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM ordenes_compra_lineas WHERE orden_id=$1`, id); err != nil {
			return 0, err
		}
	}
	for i, l := range o.Lineas {
		if _, err := tx.Exec(ctx, `INSERT INTO ordenes_compra_lineas (orden_id, linea, producto, descripcion, unidad, cantidad, valor_unitario,
				tipo_igv, cuenta, centro_costo, subtotal, igv, total) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`,
			id, i+1, l.Producto, l.Descripcion, l.Unidad, strings.TrimSpace(l.Cantidad), strings.TrimSpace(l.ValorUnitario), l.TipoIGV,
			l.Cuenta, l.CentroCosto, l.Subtotal, l.IGV, l.Total); err != nil {
			return 0, err
		}
	}
	return id, tx.Commit(ctx)
}

// Anular voids an order still to be registered.
func (s *Service) Anular(ctx context.Context, empresa int, id int64) error {
	o, err := s.Orden(ctx, empresa, id)
	if err != nil {
		return err
	}
	if !o.Editable() {
		return contab.ValidationError{"solo se anulan las órdenes por registrar"}
	}
	_, err = s.pool.Exec(ctx, `UPDATE ordenes_compra SET anulada=true, modificado=now() WHERE id=$1 AND empresa_id=$2`, id, empresa)
	return err
}

// MarcarEnviada records that the order was mailed to the supplier.
func (s *Service) MarcarEnviada(ctx context.Context, empresa int, id int64, para string) error {
	_, err := s.pool.Exec(ctx, `UPDATE ordenes_compra SET enviada=now(), enviada_a=$3 WHERE id=$1 AND empresa_id=$2`, id, empresa, para)
	return err
}

// ---- registrar la compra ----

// Factura is the supplier's invoice that registers an order as a purchase.
type Factura struct {
	TipoDoc       string    // general table of document types (FT, BV…)
	Numero        string    // serie-número, as F001-123
	Emision       time.Time // the invoice's date
	Vencimiento   time.Time
	FechaContable time.Time // zero: the issue date
	TipoCambio    string    // empty: the day's selling rate
}

// Registrar posts the purchase of an order with its supplier's invoice, in
// the purchasing subdiario: each line's account (its own, the item's, its
// category's or the setup's, with its cost center) and the IGV against the
// payable to the supplier, so the purchase register gets the document. It
// returns the entry and any notice from posting it.
func (s *Service) Registrar(ctx context.Context, empresa, usuario int, id int64, f Factura) (int64, string, error) {
	o, err := s.Orden(ctx, empresa, id)
	if err != nil {
		return 0, "", err
	}
	if !o.Editable() {
		return 0, "", contab.ValidationError{"la orden ya está " + o.Estado}
	}
	cfg, err := s.Config(ctx, empresa)
	if err != nil {
		return 0, "", err
	}
	var errs contab.ValidationError
	if cfg.Subdiario == "" || cfg.CtaPagarMN == "" || (o.IGV != 0 && cfg.CtaIGV == "") {
		errs = append(errs, "complete el subdiario y las cuentas en la configuración de compras")
	}
	f.TipoDoc = strings.ToUpper(strings.TrimSpace(f.TipoDoc))
	f.Numero = strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(f.Numero), " ", ""))
	serie, numero, ok := strings.Cut(f.Numero, "-")
	numero = strings.TrimLeft(numero, "0")
	if !ok || serie == "" || numero == "" {
		errs = append(errs, "escriba el número del comprobante como serie-número, por ejemplo F001-123")
	}
	if f.TipoDoc == "" {
		errs = append(errs, "elija el tipo de comprobante")
	}
	if f.Emision.IsZero() {
		errs = append(errs, "indique la fecha de emisión del comprobante")
	}
	if !f.Vencimiento.IsZero() && f.Vencimiento.Before(f.Emision) {
		errs = append(errs, "el vencimiento es anterior a la emisión")
	}
	if o.ProveedorDoc == "" {
		errs = append(errs, "la orden no tiene el documento del proveedor; modifíquela antes de registrarla")
	}
	if len(errs) > 0 {
		return 0, "", errs
	}
	var repetido string
	s.pool.QueryRow(ctx, `SELECT r.anio || '-' || lpad(r.mes::text, 2, '0') FROM registros r
		LEFT JOIN comprobantes c ON c.id = r.comprobante_id
		WHERE r.empresa_id=$1 AND r.libro='C' AND r.doc_identidad=$2 AND r.tipo_doc=$3 AND r.serie=$4 AND ltrim(r.numero, '0')=$5
			AND COALESCE(c.estado, 'V') = 'V' LIMIT 1`, empresa, o.ProveedorDoc, f.TipoDoc, serie, numero).Scan(&repetido)
	if repetido != "" {
		return 0, "", contab.ValidationError{fmt.Sprintf("el comprobante %s del proveedor ya está en el registro de compras (%s)", f.Numero, repetido)}
	}

	moneda := map[string]string{"PEN": "MN", "USD": "US"}[o.Moneda]
	pagar := cfg.CtaPagarMN
	if moneda == "US" && cfg.CtaPagarME != "" {
		pagar = cfg.CtaPagarME
	}
	var tipoAnexo string
	var exigeVenc bool
	s.pool.QueryRow(ctx, `SELECT tipo_anexo, requiere_venc FROM cuentas WHERE empresa_id=$1 AND codigo=$2`, empresa, pagar).Scan(&tipoAnexo, &exigeVenc)
	anexo := ""
	if tipoAnexo != "" {
		anexo = o.ProveedorDoc
		if _, err := s.pool.Exec(ctx, `INSERT INTO anexos (empresa_id, tipo, codigo, descripcion, ruc, email) VALUES ($1,$2,$3,$4,$5,$6)
			ON CONFLICT (empresa_id, tipo, codigo) DO UPDATE SET email=COALESCE(NULLIF(anexos.email, ''), EXCLUDED.email)`,
			empresa, tipoAnexo, anexo, o.ProveedorNombre, map[bool]string{true: o.ProveedorDoc}[o.ProveedorTipoDoc == "6"], o.ProveedorEmail); err != nil {
			return 0, "", err
		}
	}
	vence := f.Vencimiento
	if vence.IsZero() && exigeVenc {
		vence = f.Emision
	}
	numDoc := serie + "-" + numero

	// each line's account: its own, the item's, its category's, the setup's
	type clave struct{ cuenta, centro string }
	gastos := map[clave]money.Amount{}
	var orden []clave
	for i, l := range o.Lineas {
		cuenta := l.Cuenta
		if cuenta == "" && l.Producto != "" {
			s.pool.QueryRow(ctx, `SELECT COALESCE(NULLIF(p.cuenta_compras, ''), c.cuenta_compras, '')
				FROM productos p LEFT JOIN catalogo_categorias c ON c.empresa_id = p.empresa_id AND c.codigo = p.categoria
				WHERE p.empresa_id=$1 AND p.codigo=$2`, empresa, l.Producto).Scan(&cuenta)
		}
		if cuenta == "" {
			cuenta = cfg.CtaCompras
		}
		if cuenta == "" {
			return 0, "", contab.ValidationError{fmt.Sprintf("línea %d: indique la cuenta de compras (en la línea, el producto, su categoría o la configuración)", i+1)}
		}
		k := clave{cuenta, l.CentroCosto}
		if _, ok := gastos[k]; !ok {
			orden = append(orden, k)
		}
		gastos[k] += l.Subtotal
	}
	glosa := recortar(o.ProveedorNombre, 30)
	var lines []contab.LineInput
	for _, k := range orden {
		if gastos[k] > 0 {
			lines = append(lines, contab.LineInput{Cuenta: k.cuenta, CentroCosto: k.centro, DH: "D", Importe: gastos[k], Glosa: glosa})
		}
	}
	if o.IGV > 0 {
		lines = append(lines, contab.LineInput{Cuenta: cfg.CtaIGV, DH: "D", Importe: o.IGV, Glosa: "IGV"})
	}
	lines = append(lines, contab.LineInput{Cuenta: pagar, AnexoCodigo: anexo, DH: "H", Importe: o.Total, TipoDoc: f.TipoDoc, NumDoc: numDoc,
		FechaDoc: f.Emision, FechaVen: vence, Glosa: glosa})

	fecha := f.FechaContable
	if fecha.IsZero() {
		fecha = f.Emision
	}
	in := contab.VoucherInput{Subdiario: cfg.Subdiario, Fecha: fecha, Moneda: moneda, Conversion: contab.ConvVenta,
		Glosa: recortar(fmt.Sprintf("%s %s %s", f.TipoDoc, numDoc, o.ProveedorNombre), 40), Lines: lines}
	if t := strings.TrimSpace(f.TipoCambio); t != "" {
		tc, err := money.ParseRate(t)
		if err != nil || tc <= 0 {
			return 0, "", contab.ValidationError{"tipo de cambio inválido"}
		}
		in.Conversion, in.TipoCambio = contab.ConvEspecial, tc
	}
	vid, aviso, err := s.contab.SaveWithNotice(ctx, empresa, usuario, in)
	if err != nil {
		return 0, "", err
	}
	if _, err := s.pool.Exec(ctx, `UPDATE ordenes_compra SET comprobante_id=$3, doc_tipo=$4, doc_numero=$5, modificado=now()
		WHERE id=$1 AND empresa_id=$2`, id, empresa, vid, f.TipoDoc, numDoc); err != nil {
		return 0, "", err
	}
	return vid, aviso, nil
}

func recortar(s string, n int) string {
	r := []rune(strings.ToUpper(strings.TrimSpace(s)))
	if len(r) > n {
		r = r[:n]
	}
	return string(r)
}

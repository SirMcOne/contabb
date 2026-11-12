// Package crm follows the company's sales from the first contact to the
// collection: leads, opportunities in a pipeline, activities, sales
// quotations turned into sales orders, salespeople and their commissions,
// customers' credit lines, the receivables with their aging and collection
// follow-up, and customer receipts. Receivables are read from the ledger
// (accounts 12 and 13), like the payables of the purchasing module.
package crm

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"contabb/internal/contab"
	"contabb/internal/facturacion"
	"contabb/internal/money"
)

type Service struct {
	pool   *pgxpool.Pool
	contab *contab.Service
	fac    *facturacion.Service
}

func New(pool *pgxpool.Pool, c *contab.Service, f *facturacion.Service) *Service {
	return &Service{pool: pool, contab: c, fac: f}
}

// hoy is today's date in Peru, as a calendar date comparable with date columns.
func hoy() time.Time {
	t := time.Now().In(time.FixedZone("PET", -5*3600))
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

func recortar(s string, n int) string {
	r := []rune(strings.ToUpper(strings.TrimSpace(s)))
	if len(r) > n {
		r = r[:n]
	}
	return string(r)
}

func nullFecha(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

func fechaDe(p *time.Time) time.Time {
	if p == nil {
		return time.Time{}
	}
	return *p
}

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

// ---- configuración ----

// Config is the company's sales setup.
type Config struct {
	SubdiarioCobros   string
	CtaRetenciones    string // IGV withheld by customers
	CtaDetracciones   string // where customers deposit the SPOT
	BloquearCredito   bool   // refuse, not only warn, orders over the credit line
	ValidezCotizacion int    // days
}

func (s *Service) Config(ctx context.Context, empresa int) (Config, error) {
	c := Config{BloquearCredito: true, ValidezCotizacion: 15}
	err := s.pool.QueryRow(ctx, `SELECT subdiario_cobros, cta_retenciones, cta_detracciones, bloquear_credito, validez_cotizacion
		FROM ventas_config WHERE empresa_id=$1`, empresa).Scan(&c.SubdiarioCobros, &c.CtaRetenciones, &c.CtaDetracciones, &c.BloquearCredito,
		&c.ValidezCotizacion)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, nil
	}
	return c, err
}

func (s *Service) GuardarConfig(ctx context.Context, empresa int, c Config) error {
	c.SubdiarioCobros = strings.TrimSpace(c.SubdiarioCobros)
	var errs contab.ValidationError
	if c.SubdiarioCobros != "" {
		var ok bool
		s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM tablas_generales WHERE empresa_id=$1 AND tabla=$2 AND clave=$3)`,
			empresa, contab.TablaSubdiarios, c.SubdiarioCobros).Scan(&ok)
		if !ok {
			errs = append(errs, fmt.Sprintf("el subdiario %s no existe", c.SubdiarioCobros))
		}
	}
	if c.ValidezCotizacion < 1 || c.ValidezCotizacion > 365 {
		errs = append(errs, "la validez de las cotizaciones es de 1 a 365 días")
	}
	for _, x := range []struct {
		cta             *string
		prefijo, nombre string
	}{{&c.CtaRetenciones, "40", "retenciones del IGV"}, {&c.CtaDetracciones, "10", "detracciones"}} {
		*x.cta = strings.TrimSpace(*x.cta)
		if *x.cta == "" {
			continue
		}
		if !strings.HasPrefix(*x.cta, x.prefijo) {
			errs = append(errs, fmt.Sprintf("la cuenta de %s debe ser de la %s", x.nombre, x.prefijo))
		} else if m := s.cuentaImputable(ctx, empresa, *x.cta); m != "" {
			errs = append(errs, m)
		}
	}
	if len(errs) > 0 {
		return errs
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO ventas_config (empresa_id, subdiario_cobros, cta_retenciones, cta_detracciones, bloquear_credito,
			validez_cotizacion) VALUES ($1,$2,$3,$4,$5,$6)
		ON CONFLICT (empresa_id) DO UPDATE SET subdiario_cobros=EXCLUDED.subdiario_cobros, cta_retenciones=EXCLUDED.cta_retenciones,
			cta_detracciones=EXCLUDED.cta_detracciones, bloquear_credito=EXCLUDED.bloquear_credito,
			validez_cotizacion=EXCLUDED.validez_cotizacion`,
		empresa, c.SubdiarioCobros, c.CtaRetenciones, c.CtaDetracciones, c.BloquearCredito, c.ValidezCotizacion)
	return err
}

// ---- vendedores ----

// Vendedor is a salesperson, paid a commission on the sales value.
type Vendedor struct {
	Codigo, Nombre, Email string
	UsuarioID             int
	Usuario               string
	Comision              money.Amount // % with two decimals: 250 is 2.50 %
	Meta                  money.Amount // monthly sales target in soles
	Activo                bool
}

// Vendedores lists the company's salespeople (only the active ones when activos).
func (s *Service) Vendedores(ctx context.Context, empresa int, activos bool) ([]Vendedor, error) {
	rows, err := s.pool.Query(ctx, `SELECT v.codigo, v.nombre, v.email, COALESCE(v.usuario_id, 0), COALESCE(u.nombre, ''), v.comision, v.meta, v.activo
		FROM vendedores v LEFT JOIN usuarios u ON u.id = v.usuario_id
		WHERE v.empresa_id=$1 AND (v.activo OR NOT $2) ORDER BY v.nombre`, empresa, activos)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Vendedor])
}

// VendedorDe is the salesperson linked to a user, if any.
func (s *Service) VendedorDe(ctx context.Context, empresa, usuario int) string {
	var c string
	s.pool.QueryRow(ctx, `SELECT codigo FROM vendedores WHERE empresa_id=$1 AND usuario_id=$2 AND activo LIMIT 1`, empresa, usuario).Scan(&c)
	return c
}

// GuardarVendedor creates or changes a salesperson by its code.
func (s *Service) GuardarVendedor(ctx context.Context, empresa int, v Vendedor) error {
	v.Codigo, v.Nombre = strings.ToUpper(strings.TrimSpace(v.Codigo)), strings.TrimSpace(v.Nombre)
	v.Email = strings.TrimSpace(v.Email)
	var errs contab.ValidationError
	if v.Codigo == "" || len(v.Codigo) > 10 {
		errs = append(errs, "el código del vendedor tiene de 1 a 10 caracteres")
	}
	if v.Nombre == "" {
		errs = append(errs, "indique el nombre del vendedor")
	}
	if v.Comision < 0 || v.Comision > 10000 {
		errs = append(errs, "la comisión es de 0 a 100 %")
	}
	if v.Meta < 0 {
		errs = append(errs, "la meta no puede ser negativa")
	}
	if len(errs) > 0 {
		return errs
	}
	var usuario *int
	if v.UsuarioID != 0 {
		usuario = &v.UsuarioID
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO vendedores (empresa_id, codigo, nombre, email, usuario_id, comision, meta, activo)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
		ON CONFLICT (empresa_id, codigo) DO UPDATE SET nombre=EXCLUDED.nombre, email=EXCLUDED.email, usuario_id=EXCLUDED.usuario_id,
			comision=EXCLUDED.comision, meta=EXCLUDED.meta, activo=EXCLUDED.activo`,
		empresa, v.Codigo, v.Nombre, v.Email, usuario, v.Comision, v.Meta, v.Activo)
	return err
}

// vendedorValido checks a salesperson's code (empty is valid: none).
func (s *Service) vendedorValido(ctx context.Context, empresa int, codigo string) string {
	if codigo == "" {
		return ""
	}
	var ok bool
	s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM vendedores WHERE empresa_id=$1 AND codigo=$2)`, empresa, codigo).Scan(&ok)
	if !ok {
		return fmt.Sprintf("el vendedor %s no existe", codigo)
	}
	return ""
}

// ---- clientes y líneas de crédito ----

// Cliente is a customer's credit line and salesperson, with its use.
type Cliente struct {
	Doc, Nombre   string
	Limite        money.Amount // in soles; 0: no credit
	Dias          int
	Vendedor      string
	Bloqueado     bool
	Observaciones string
	Deuda         money.Amount // open receivables, in soles
	Pedidos       money.Amount // sales orders not invoiced yet, in soles
}

// Usado is the part of the line in use.
func (c Cliente) Usado() money.Amount { return c.Deuda + c.Pedidos }

// Disponible is what is left of the line.
func (c Cliente) Disponible() money.Amount { return c.Limite - c.Usado() }

// Excedido tells whether the customer owes more than its line.
func (c Cliente) Excedido() bool { return c.Limite > 0 && c.Usado() > c.Limite }

// clienteSelect reads the customers with what they owe: their open
// receivables in soles at the rates they were posted with, and their sales
// orders still to be invoiced, the ones in dollars at the latest rate.
const clienteSelect = `WITH deuda AS (
		SELECT l.anexo_codigo AS doc, sum(CASE WHEN l.dh='D' THEN l.importe_mn ELSE -l.importe_mn END) AS mn
		FROM comprobante_lineas l JOIN comprobantes c ON c.id = l.comprobante_id
		WHERE l.empresa_id=$1 AND c.estado='V' AND (l.cuenta LIKE '12%' OR l.cuenta LIKE '13%')
		GROUP BY 1
	), pedidos AS (
		SELECT o.cliente_doc AS doc, sum(l.total * (l.cantidad - COALESCE(f.q, 0)) / l.cantidad
			* CASE WHEN o.moneda = 'USD' THEN COALESCE((SELECT t.venta FROM tipos_cambio t
			WHERE t.moneda = 'US' ORDER BY t.fecha DESC LIMIT 1), 1) ELSE 1 END) AS mn
		FROM ordenes_venta o JOIN ordenes_venta_lineas l ON l.orden_id = o.id
			LEFT JOIN LATERAL (SELECT sum(c.cantidad) AS q FROM ordenes_venta_canjes c JOIN cpe v ON v.id = c.cpe_id
				WHERE c.orden_id = o.id AND c.linea = l.linea AND v.estado NOT IN ('anulado', 'rechazado', 'borrador')) f ON true
		WHERE o.empresa_id=$1 AND NOT o.anulada AND NOT o.cerrada AND l.cantidad > 0
		GROUP BY 1
	)
	SELECT k.cliente_doc, k.cliente_nombre, k.limite, k.dias, k.vendedor, k.bloqueado, k.observaciones,
		GREATEST(COALESCE(d.mn, 0), 0)::numeric(14, 2), COALESCE(p.mn, 0)::numeric(14, 2)
	FROM clientes_credito k LEFT JOIN deuda d ON d.doc = k.cliente_doc LEFT JOIN pedidos p ON p.doc = k.cliente_doc
	WHERE k.empresa_id=$1`

// Clientes lists the customers with a credit line or salesperson.
func (s *Service) Clientes(ctx context.Context, empresa int, texto, vendedor string) ([]Cliente, error) {
	rows, err := s.pool.Query(ctx, clienteSelect+` AND ($2 = '' OR k.cliente_doc LIKE $2 || '%' OR upper(k.cliente_nombre) LIKE '%' || $2 || '%')
		AND ($3 = '' OR k.vendedor = $3) ORDER BY k.cliente_nombre`, empresa, strings.ToUpper(strings.TrimSpace(texto)), vendedor)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Cliente])
}

// Cliente reads a customer's credit line; ok is false when it has none.
func (s *Service) Cliente(ctx context.Context, empresa int, doc string) (Cliente, bool, error) {
	rows, err := s.pool.Query(ctx, clienteSelect+` AND k.cliente_doc=$2`, empresa, strings.TrimSpace(doc))
	if err != nil {
		return Cliente{}, false, err
	}
	c, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[Cliente])
	if errors.Is(err, pgx.ErrNoRows) {
		return c, false, nil
	}
	return c, err == nil, err
}

// GuardarCliente creates or changes a customer's credit line.
func (s *Service) GuardarCliente(ctx context.Context, empresa int, c Cliente) error {
	c.Doc, c.Nombre = strings.TrimSpace(c.Doc), strings.TrimSpace(c.Nombre)
	c.Vendedor, c.Observaciones = strings.ToUpper(strings.TrimSpace(c.Vendedor)), strings.TrimSpace(c.Observaciones)
	var errs contab.ValidationError
	if c.Doc == "" {
		errs = append(errs, "indique el RUC o documento del cliente")
	}
	if c.Nombre == "" {
		errs = append(errs, "indique el nombre del cliente")
	}
	if c.Limite < 0 {
		errs = append(errs, "la línea de crédito no puede ser negativa")
	}
	if c.Dias < 0 || c.Dias > 365 {
		errs = append(errs, "el plazo de crédito es de 0 a 365 días")
	}
	if m := s.vendedorValido(ctx, empresa, c.Vendedor); m != "" {
		errs = append(errs, m)
	}
	if len(errs) > 0 {
		return errs
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO clientes_credito (empresa_id, cliente_doc, cliente_nombre, limite, dias, vendedor, bloqueado, observaciones)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
		ON CONFLICT (empresa_id, cliente_doc) DO UPDATE SET cliente_nombre=EXCLUDED.cliente_nombre, limite=EXCLUDED.limite, dias=EXCLUDED.dias,
			vendedor=EXCLUDED.vendedor, bloqueado=EXCLUDED.bloqueado, observaciones=EXCLUDED.observaciones, modificado=now()`,
		empresa, c.Doc, c.Nombre, c.Limite, c.Dias, c.Vendedor, c.Bloqueado, c.Observaciones)
	return err
}

// VerificarCredito checks a new sales order of a customer for monto soles
// (its own amount, when it changes a saved order, already counted in the
// customer's pending orders, goes in previo). A customer without a credit
// line passes; a blocked one, or one going over its line, is refused when
// the company blocks credit and warned of otherwise: aviso is the warning.
func (s *Service) VerificarCredito(ctx context.Context, empresa int, doc string, monto, previo money.Amount) (aviso string, err error) {
	c, ok, err := s.Cliente(ctx, empresa, doc)
	if err != nil || !ok {
		return "", err
	}
	cfg, err := s.Config(ctx, empresa)
	if err != nil {
		return "", err
	}
	var m string
	switch {
	case c.Bloqueado:
		m = fmt.Sprintf("el cliente %s tiene el crédito bloqueado", c.Nombre)
	case c.Limite > 0 && c.Usado()-previo+monto > c.Limite:
		m = fmt.Sprintf("la orden excede la línea de crédito de %s: S/ %s, usado S/ %s, disponible S/ %s", c.Nombre, c.Limite.Display(),
			(c.Usado() - previo).Display(), (c.Disponible() + previo).Display())
	}
	if m == "" {
		return "", nil
	}
	if cfg.BloquearCredito {
		return "", contab.ValidationError{m}
	}
	return "Atención: " + m + ".", nil
}

// EnSoles converts an amount of a currency (PEN, USD) at the latest selling rate.
func (s *Service) EnSoles(ctx context.Context, monto money.Amount, moneda string) money.Amount {
	if moneda == "" || moneda == "PEN" || moneda == "MN" {
		return monto
	}
	var tc money.Rate
	s.pool.QueryRow(ctx, `SELECT venta FROM tipos_cambio WHERE moneda='US' ORDER BY fecha DESC LIMIT 1`).Scan(&tc)
	if tc == 0 {
		return monto
	}
	return monto.Mul(tc)
}

// VincularOrden records the salesperson of a sales order and the quotation it came from.
func (s *Service) VincularOrden(ctx context.Context, empresa int, orden int64, vendedor string, cotizacion int64) error {
	vendedor = strings.ToUpper(strings.TrimSpace(vendedor))
	if m := s.vendedorValido(ctx, empresa, vendedor); m != "" {
		return contab.ValidationError{m}
	}
	_, err := s.pool.Exec(ctx, `UPDATE ordenes_venta SET vendedor=$3, cotizacion_id=COALESCE(NULLIF($4, 0), cotizacion_id)
		WHERE id=$1 AND empresa_id=$2`, orden, empresa, vendedor, cotizacion)
	return err
}

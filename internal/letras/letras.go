// Package letras keeps bills of exchange receivable (12) and payable
// (42): documents of a customer or supplier are swapped for a schedule of
// bills whose interest is deferred (37 for payables, 49 for receivables)
// and recognised (67 / 77) as each bill falls due; receivables go through
// collection, bank discount, renewal and protest, and every change of
// state that moves money or accounts posts its voucher. Amounts are in
// national currency.
package letras

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"contabb/internal/contab"
	"contabb/internal/etiquetas"
	"contabb/internal/money"
)

type Service struct {
	pool   *pgxpool.Pool
	contab *contab.Service
}

func New(pool *pgxpool.Pool, c *contab.Service) *Service { return &Service{pool: pool, contab: c} }

// Kinds of bill.
const (
	Cobrar = "cobrar"
	Pagar  = "pagar"
)

// States of a bill. Receivables start in Cartera, payables Aceptada.
const (
	Cartera          = "cartera"
	CobranzaLibre    = "cobranza_libre"
	CobranzaGarantia = "cobranza_garantia"
	Descuento        = "descuento"
	Aceptada         = "aceptada"
	Pagada           = "pagada"
	Renovada         = "renovada"
	Protestada       = "protestada"
)

// Events of a bill besides the states they lead to.
const (
	EvCancelacionBanco = "cancelacion_banco" // the customer paid the bank a discounted bill
	EvDevolucionBanco  = "devolucion_banco"  // the bank charged back an unpaid discounted bill
	EvPago             = "pago"
	EvRenovacion       = "renovacion"
	EvProtesto         = "protesto"
)

// DiasProtesto is the term to protest an unpaid bill after it falls due
// (Ley de Títulos Valores N° 27287, art. 72).
const DiasProtesto = 8

var nombresEstado = map[string]string{Cartera: "En cartera", CobranzaLibre: "En cobranza libre", CobranzaGarantia: "En cobranza garantía",
	Descuento: "En descuento", Aceptada: "Aceptada", Pagada: "Pagada", Renovada: "Renovada", Protestada: "Protestada"}

// NombreEstado is a state in words.
func NombreEstado(e string) string {
	if n, ok := nombresEstado[e]; ok {
		return n
	}
	return e
}

// Config holds the subdiario, the document type of bills and the accounts.
type Config struct {
	Subdiario         string
	TipoDocumento     string
	CtaCartera        string
	CtaCobranza       string
	CtaDescuento      string
	CtaFinanciamiento string
	CtaPagar          string
	CtaIntDifPagar    string
	CtaIntDifCobrar   string
	CtaGastoInteres   string
	CtaIngresoInteres string
	TasaMoratoria     money.Rate // TEA %
}

func (s *Service) Config(ctx context.Context, empresa int) (Config, error) {
	c := Config{TipoDocumento: "LE"}
	err := s.pool.QueryRow(ctx, `SELECT subdiario, tipo_documento, cta_cartera, cta_cobranza, cta_descuento, cta_financiamiento, cta_pagar,
			cta_int_dif_pagar, cta_int_dif_cobrar, cta_gasto_interes, cta_ingreso_interes, tasa_moratoria
		FROM letras_config WHERE empresa_id=$1`, empresa).Scan(&c.Subdiario, &c.TipoDocumento, &c.CtaCartera, &c.CtaCobranza, &c.CtaDescuento,
		&c.CtaFinanciamiento, &c.CtaPagar, &c.CtaIntDifPagar, &c.CtaIntDifCobrar, &c.CtaGastoInteres, &c.CtaIngresoInteres, &c.TasaMoratoria)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, nil
	}
	return c, err
}

// GuardarConfig validates the accounts against the plan and the PCGE
// elements they belong to.
func (s *Service) GuardarConfig(ctx context.Context, empresa int, c Config) error {
	for _, p := range []*string{&c.Subdiario, &c.TipoDocumento, &c.CtaCartera, &c.CtaCobranza, &c.CtaDescuento, &c.CtaFinanciamiento,
		&c.CtaPagar, &c.CtaIntDifPagar, &c.CtaIntDifCobrar, &c.CtaGastoInteres, &c.CtaIngresoInteres} {
		*p = strings.TrimSpace(*p)
	}
	c.TipoDocumento = strings.ToUpper(c.TipoDocumento)
	var errs contab.ValidationError
	existe := func(tabla, clave, msg string) {
		var ok bool
		s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM tablas_generales WHERE empresa_id=$1 AND tabla=$2 AND clave=$3)`,
			empresa, tabla, clave).Scan(&ok)
		if !ok {
			errs = append(errs, msg)
		}
	}
	if c.Subdiario != "" {
		existe(contab.TablaSubdiarios, c.Subdiario, fmt.Sprintf("el subdiario %s no existe", c.Subdiario))
	}
	if c.TipoDocumento == "" {
		errs = append(errs, "indique el tipo de documento de las letras")
	} else {
		existe(contab.TablaTiposDocumento, c.TipoDocumento, fmt.Sprintf("el tipo de documento %s no existe", c.TipoDocumento))
	}
	for _, x := range []struct{ cta, prefijo, nombre string }{{c.CtaCartera, "12", "letras en cartera"}, {c.CtaCobranza, "12", "letras en cobranza"},
		{c.CtaDescuento, "12", "letras en descuento"}, {c.CtaFinanciamiento, "4", "obligación por letras descontadas"},
		{c.CtaPagar, "42", "letras por pagar"}, {c.CtaIntDifPagar, "37", "intereses diferidos por pagar"},
		{c.CtaIntDifCobrar, "49", "intereses diferidos por cobrar"}, {c.CtaGastoInteres, "67", "gasto por intereses"},
		{c.CtaIngresoInteres, "77", "ingreso por intereses"}} {
		if x.cta == "" {
			continue
		}
		if !strings.HasPrefix(x.cta, x.prefijo) {
			errs = append(errs, fmt.Sprintf("la cuenta de %s debe ser de la %s", x.nombre, x.prefijo))
			continue
		}
		errs = append(errs, s.cuentaImputable(ctx, empresa, x.cta)...)
	}
	if c.TasaMoratoria < 0 {
		errs = append(errs, "la tasa moratoria no puede ser negativa")
	}
	if len(errs) > 0 {
		return errs
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO letras_config (empresa_id, subdiario, tipo_documento, cta_cartera, cta_cobranza, cta_descuento,
			cta_financiamiento, cta_pagar, cta_int_dif_pagar, cta_int_dif_cobrar, cta_gasto_interes, cta_ingreso_interes, tasa_moratoria)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)
		ON CONFLICT (empresa_id) DO UPDATE SET subdiario=EXCLUDED.subdiario, tipo_documento=EXCLUDED.tipo_documento,
			cta_cartera=EXCLUDED.cta_cartera, cta_cobranza=EXCLUDED.cta_cobranza, cta_descuento=EXCLUDED.cta_descuento,
			cta_financiamiento=EXCLUDED.cta_financiamiento, cta_pagar=EXCLUDED.cta_pagar, cta_int_dif_pagar=EXCLUDED.cta_int_dif_pagar,
			cta_int_dif_cobrar=EXCLUDED.cta_int_dif_cobrar, cta_gasto_interes=EXCLUDED.cta_gasto_interes,
			cta_ingreso_interes=EXCLUDED.cta_ingreso_interes, tasa_moratoria=EXCLUDED.tasa_moratoria, modificado=now()`,
		empresa, c.Subdiario, c.TipoDocumento, c.CtaCartera, c.CtaCobranza, c.CtaDescuento, c.CtaFinanciamiento, c.CtaPagar,
		c.CtaIntDifPagar, c.CtaIntDifCobrar, c.CtaGastoInteres, c.CtaIngresoInteres, c.TasaMoratoria)
	return err
}

func (s *Service) cuentaImputable(ctx context.Context, empresa int, cuenta string) []string {
	var imputable, activo bool
	err := s.pool.QueryRow(ctx, `SELECT imputable, activo FROM cuentas WHERE empresa_id=$1 AND codigo=$2`, empresa, cuenta).Scan(&imputable, &activo)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return []string{fmt.Sprintf("la cuenta %s no existe en el plan de cuentas", cuenta)}
	case err != nil:
		return []string{err.Error()}
	case !imputable || !activo:
		return []string{fmt.Sprintf("la cuenta %s no admite movimiento", cuenta)}
	}
	return nil
}

// cuentaDe is the account that holds a bill in a state: receivables move
// between cartera, collection and discount accounts (the latter two fall
// back to the previous one when not configured).
func (c Config) cuentaDe(tipo, estado string) string {
	if tipo == Pagar {
		return c.CtaPagar
	}
	cobranza := c.CtaCobranza
	if cobranza == "" {
		cobranza = c.CtaCartera
	}
	switch estado {
	case CobranzaLibre, CobranzaGarantia:
		return cobranza
	case Descuento:
		if c.CtaDescuento != "" {
			return c.CtaDescuento
		}
		return cobranza
	}
	return c.CtaCartera
}

// Letra is a bill of exchange.
type Letra struct {
	ID          int64
	CanjeID     int64
	Tipo        string
	Numero      string
	AnexoCodigo string
	AnexoNombre string
	FechaGiro   time.Time
	Vencimiento time.Time
	Principal   money.Amount
	Interes     money.Amount
	Importe     money.Amount
	Estado      string
	Banco       string
	NumeroUnico string
	RenovadaDe  int64
	Devengado   bool
	DevengoAnio int
	DevengoMes  int
	DevengoID   int64
}

// Pendiente tells whether the bill is still owed (not paid nor renewed).
func (l Letra) Pendiente() bool { return l.Estado != Pagada && l.Estado != Renovada }

// DiasVencida is how many days past due the bill is at fecha (negative:
// days left).
func (l Letra) DiasVencida(fecha time.Time) int { return int(fecha.Sub(l.Vencimiento).Hours() / 24) }

// NombreEstado is the state in words.
func (l Letra) NombreEstado() string { return NombreEstado(l.Estado) }

const letraCols = `l.id, l.canje_id, l.tipo, l.numero, l.anexo_codigo, c.anexo_nombre, l.fecha_giro, l.vencimiento, l.principal, l.interes,
	l.importe, l.estado, l.banco, l.numero_unico, COALESCE(l.renovada_de, 0), l.devengo_comprobante_id IS NOT NULL,
	COALESCE(l.devengo_anio, 0), COALESCE(l.devengo_mes, 0), COALESCE(l.devengo_comprobante_id, 0)
	FROM letras l JOIN letras_canjes c ON c.id = l.canje_id`

func scanLetra(r pgx.Row) (Letra, error) {
	var l Letra
	err := r.Scan(&l.ID, &l.CanjeID, &l.Tipo, &l.Numero, &l.AnexoCodigo, &l.AnexoNombre, &l.FechaGiro, &l.Vencimiento, &l.Principal,
		&l.Interes, &l.Importe, &l.Estado, &l.Banco, &l.NumeroUnico, &l.RenovadaDe, &l.Devengado, &l.DevengoAnio, &l.DevengoMes, &l.DevengoID)
	return l, err
}

// Filtro narrows the bills listed.
type Filtro struct {
	Tipo        string
	Texto       string // number, customer or supplier
	Estado      string // a state, or "pendientes"
	CanjeID     int64
	VencenHasta time.Time
	Etiqueta    int // only the bills that carry this tag
}

func (s *Service) Letras(ctx context.Context, empresa int, f Filtro) ([]Letra, error) {
	hasta := f.VencenHasta
	if hasta.IsZero() {
		hasta = time.Date(9999, 12, 31, 0, 0, 0, 0, time.UTC)
	}
	rows, err := s.pool.Query(ctx, `SELECT `+letraCols+` WHERE l.empresa_id=$1 AND ($2 = '' OR l.tipo = $2)
			AND ($3 = '' OR l.numero ILIKE '%' || $3 || '%' OR l.anexo_codigo ILIKE '%' || $3 || '%' OR c.anexo_nombre ILIKE '%' || $3 || '%')
			AND ($4 = '' OR l.estado = $4 OR ($4 = 'pendientes' AND l.estado NOT IN ('pagada', 'renovada')))
			AND ($5 = 0 OR l.canje_id = $5) AND l.vencimiento <= $6 AND `+etiquetas.FiltroObjeto(etiquetas.Letra, "l.id", 7)+`
		ORDER BY l.vencimiento, l.numero`, empresa, f.Tipo, strings.TrimSpace(f.Texto), f.Estado, f.CanjeID, hasta, f.Etiqueta)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Letra, error) { return scanLetra(r) })
}

func (s *Service) Letra(ctx context.Context, empresa int, id int64) (Letra, error) {
	l, err := scanLetra(s.pool.QueryRow(ctx, `SELECT `+letraCols+` WHERE l.id=$1 AND l.empresa_id=$2`, id, empresa))
	if errors.Is(err, pgx.ErrNoRows) {
		return l, contab.ValidationError{"la letra no existe"}
	}
	return l, err
}

// Evento is a change in a bill's life.
type Evento struct {
	ID             int64
	LetraID        int64
	Fecha          time.Time
	Tipo           string
	EstadoAnterior string
	Importe        money.Amount
	Interes        money.Amount
	Cuenta         string
	CuentaAnexo    string // the cash or bank account's anexo, when it requires one (not stored)
	Banco          string
	NumeroUnico    string
	Glosa          string
	NuevaLetraID   int64
	NuevaLetra     string
	ComprobanteID  int64
	Comprobante    string
}

var nombresEvento = map[string]string{CobranzaLibre: "Envío a cobranza libre", CobranzaGarantia: "Envío a cobranza garantía",
	Cartera: "Retorno a cartera", Descuento: "Descuento bancario", EvCancelacionBanco: "Cancelada por el aceptante al banco",
	EvDevolucionBanco: "Devuelta por el banco sin pagar", EvPago: "Pago", EvRenovacion: "Renovación", EvProtesto: "Protesto"}

// NombreEvento is an event in words.
func (e Evento) NombreEvento() string {
	if n, ok := nombresEvento[e.Tipo]; ok {
		return n
	}
	return e.Tipo
}

func (s *Service) Eventos(ctx context.Context, empresa int, letra int64) ([]Evento, error) {
	rows, err := s.pool.Query(ctx, `SELECT e.id, e.letra_id, e.fecha, e.tipo, e.estado_anterior, e.importe, e.interes, e.cuenta, e.banco,
			e.numero_unico, e.glosa, COALESCE(e.nueva_letra_id, 0), COALESCE(n.numero, ''), COALESCE(e.comprobante_id, 0),
			COALESCE(k.subdiario || '-' || k.numero, '')
		FROM letras_eventos e LEFT JOIN letras n ON n.id = e.nueva_letra_id LEFT JOIN comprobantes k ON k.id = e.comprobante_id
		WHERE e.empresa_id=$1 AND e.letra_id=$2 ORDER BY e.fecha, e.id`, empresa, letra)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Evento, error) {
		var e Evento
		err := r.Scan(&e.ID, &e.LetraID, &e.Fecha, &e.Tipo, &e.EstadoAnterior, &e.Importe, &e.Interes, &e.Cuenta, &e.Banco, &e.NumeroUnico,
			&e.Glosa, &e.NuevaLetraID, &e.NuevaLetra, &e.ComprobanteID, &e.Comprobante)
		return e, err
	})
}

// ActualizarDatos changes the bank and the bank's code of a bill; its
// number is fixed (the vouchers carry it).
func (s *Service) ActualizarDatos(ctx context.Context, empresa int, id int64, banco, numeroUnico string) error {
	_, err := s.pool.Exec(ctx, `UPDATE letras SET banco=$3, numero_unico=$4 WHERE id=$1 AND empresa_id=$2`, id, empresa,
		strings.ToUpper(strings.TrimSpace(banco)), strings.ToUpper(strings.TrimSpace(numeroUnico)))
	return err
}

func nullID(id int64) any {
	if id == 0 {
		return nil
	}
	return id
}

func nullUsuario(id int) any {
	if id == 0 {
		return nil
	}
	return id
}

func recortar(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// Package pos is the point of sale: tills, shifts with their cash count,
// and quick sales issued as boletas or facturas. Stock and the sales entry
// follow from the voucher; the payments are posted as receipts when the
// shift closes.
package pos

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"contabb/internal/contab"
	"contabb/internal/crm"
	"contabb/internal/facturacion"
	"contabb/internal/inventario"
	"contabb/internal/localization/pe/cpe"
	"contabb/internal/money"
)

type Service struct {
	pool     *pgxpool.Pool
	contab   *contab.Service
	fac      *facturacion.Service
	crm      *crm.Service
	inv      *inventario.Service
	consulta Consulta     // optional: looks up a customer not registered yet
	hab      Habitaciones // optional: the hotel, for the charges to a room
}

// Consulta looks up a RUC in SUNAT or a DNI in RENIEC: the name and the
// address.
type Consulta func(ctx context.Context, doc string) (nombre, direccion string, err error)

// UsarConsulta sets the lookup of the customers not registered yet.
func (s *Service) UsarConsulta(c Consulta) { s.consulta = c }

// Cliente is a customer as the till shows it: from the company's annexes
// or, when not registered and a lookup is set, from SUNAT or RENIEC.
func (s *Service) Cliente(ctx context.Context, empresa int, doc string) (nombre, direccion, email, origen string, err error) {
	doc = strings.TrimSpace(doc)
	err = s.pool.QueryRow(ctx, `SELECT descripcion, direccion, email FROM anexos WHERE empresa_id=$1 AND codigo=$2 AND activo
		ORDER BY direccion = '', tipo LIMIT 1`, empresa, doc).Scan(&nombre, &direccion, &email)
	if err == nil {
		if direccion == "" && len(doc) == 11 && s.consulta != nil {
			// a factura needs the address the record lacks
			if _, d, err := s.consulta(ctx, doc); err == nil {
				direccion = d
			}
		}
		return nombre, direccion, email, "registrado", nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return "", "", "", "", err
	}
	if s.consulta == nil || (len(doc) != 8 && len(doc) != 11) {
		return "", "", "", "", contab.ValidationError{"el cliente " + doc + " no está registrado"}
	}
	nombre, direccion, err = s.consulta(ctx, doc)
	origen = map[bool]string{true: "SUNAT", false: "RENIEC"}[len(doc) == 11]
	return nombre, direccion, "", origen, err
}

func New(pool *pgxpool.Pool, cs *contab.Service, fac *facturacion.Service, cr *crm.Service, inv *inventario.Service) *Service {
	return &Service{pool: pool, contab: cs, fac: fac, crm: cr, inv: inv}
}

var peru = time.FixedZone("PET", -5*3600)

func hoy() time.Time {
	t := time.Now().In(peru)
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

func nullUsuario(id int) *int {
	if id == 0 {
		return nil
	}
	return &id
}

// MedioPago is a way a customer pays and what the till does with it: a
// new one (a hotel's charge to the room) is one more row of MediosPago.
type MedioPago struct {
	Codigo, Nombre string
	Moneda         string // of the money: PEN or USD
	Efectivo       bool   // it goes into the drawer, and the cash count expects it
	Pantalla       bool   // a field of its own on the sale screen, for every cashier
	Cobranza       bool   // its payments become receipts at the close; if not, the voucher stays owed
	// the cash or bank account its receipts go to: the till's cash, or one
	// of the setup's
	Cuenta func(c Caja, cfg Config) (cuenta, anexo string)
}

// MediosPago are the means of payment, in the order the screen shows them.
// Only cash goes into the drawer (soles and dollars apart), and the cash
// count expects it. The means in dollars land in accounts in foreign
// currency: the till's dollar cash (1012) and the setup's bank accounts.
var MediosPago = []MedioPago{
	{Codigo: "efectivo", Nombre: "Efectivo", Moneda: "PEN", Efectivo: true, Pantalla: true, Cobranza: true,
		Cuenta: func(c Caja, _ Config) (string, string) { return c.CtaEfectivo, c.AnexoEfectivo }},
	{Codigo: "tarjeta", Nombre: "Tarjeta", Moneda: "PEN", Pantalla: true, Cobranza: true,
		Cuenta: func(_ Caja, cfg Config) (string, string) { return cfg.CtaTarjeta, cfg.AnexoTarjeta }},
	{Codigo: "billetera", Nombre: "Yape / Plin", Moneda: "PEN", Pantalla: true, Cobranza: true,
		Cuenta: func(_ Caja, cfg Config) (string, string) { return cfg.CtaBilletera, cfg.AnexoBilletera }},
	{Codigo: "transferencia", Nombre: "Transferencia", Moneda: "PEN", Pantalla: true, Cobranza: true,
		Cuenta: func(_ Caja, cfg Config) (string, string) { return cfg.CtaTransferencia, cfg.AnexoTransferencia }},
	{Codigo: "efectivo_usd", Nombre: "Efectivo en dólares", Moneda: "USD", Efectivo: true, Pantalla: true, Cobranza: true,
		Cuenta: func(c Caja, _ Config) (string, string) { return c.CtaEfectivoME, c.AnexoEfectivoME }},
	{Codigo: "tarjeta_usd", Nombre: "Tarjeta en dólares", Moneda: "USD", Pantalla: true, Cobranza: true,
		Cuenta: func(_ Caja, cfg Config) (string, string) { return cfg.CtaTarjetaME, cfg.AnexoTarjetaME }},
	{Codigo: "transferencia_usd", Nombre: "Transferencia en dólares", Moneda: "USD", Pantalla: true, Cobranza: true,
		Cuenta: func(_ Caja, cfg Config) (string, string) { return cfg.CtaTransferenciaME, cfg.AnexoTransferenciaME }},
	// what the customer owes: it needs the pos_credito permission and a
	// credit line
	{Codigo: MedioCredito, Nombre: "Crédito", Moneda: "PEN"},
	// what a hotel guest signs to the room's folio: invoiced at check-out
	{Codigo: MedioHabitacion, Nombre: "Cargo a habitación", Moneda: "PEN"},
}

// MonedaMedio is the currency of a means of payment.
var MonedaMedio = func() map[string]string {
	m := map[string]string{}
	for _, x := range MediosPago {
		m[x.Codigo] = x.Moneda
	}
	return m
}()

// MedioCredito is what the customer owes on credit.
const MedioCredito = "credito"

// Medios are the codes of the means with a field of their own on the sale
// screen, and NombreMedio the name of every means.
var Medios, NombreMedio = func() ([]string, map[string]string) {
	var cod []string
	nom := map[string]string{}
	for _, m := range MediosPago {
		if m.Pantalla {
			cod = append(cod, m.Codigo)
		}
		nom[m.Codigo] = m.Nombre
	}
	return cod, nom
}()

// medio is a means of payment by its code.
func medio(codigo string) (MedioPago, bool) {
	for _, m := range MediosPago {
		if m.Codigo == codigo {
			return m, true
		}
	}
	return MedioPago{}, false
}

// sinCobranza lists, for SQL, the means whose payments get no receipt.
var sinCobranza = func() string {
	var l []string
	for _, m := range MediosPago {
		if !m.Cobranza {
			l = append(l, "'"+m.Codigo+"'")
		}
	}
	return strings.Join(l, ", ")
}()

// ---- configuración y cajas ----

// Config holds the accounts where the payments other than cash land, those
// of the cash count difference and how a sale treats missing stock.
type Config struct {
	CtaTarjeta, CtaBilletera, CtaTransferencia       string
	AnexoTarjeta, AnexoBilletera, AnexoTransferencia string // when the account asks for one
	CtaTarjetaME, CtaTransferenciaME                 string // the bank accounts in dollars (104) where cards and transfers in dollars land
	AnexoTarjetaME, AnexoTransferenciaME             string
	CtaFaltante, CtaSobrante                         string // cash short (659 or 141) and over (759) at the count
	Stock                                            string // StockPermitir, StockAvisar or StockBloquear
	CtaAnticipos                                     string // advances from customers (122): sales orders paid before their voucher
	NotasVenta                                       bool   // the tills may issue sales orders instead of vouchers
	ProductoRecargo                                  string // a service added to delivery orders
	Descargo                                         string // DescargoNo or DescargoCierre: recipes discharged at the close
}

// How a sale treats a stocked good it leaves below zero.
const (
	StockPermitir = "permitir"
	StockAvisar   = "avisar"
	StockBloquear = "bloquear"
)

func (s *Service) Config(ctx context.Context, empresa int) (Config, error) {
	c := Config{Stock: StockPermitir, Descargo: DescargoNo}
	err := s.pool.QueryRow(ctx, `SELECT cta_tarjeta, cta_billetera, cta_transferencia, anexo_tarjeta, anexo_billetera, anexo_transferencia,
			cta_faltante, cta_sobrante, stock, cta_anticipos, notas_venta, producto_recargo, descargo_recetas, cta_tarjeta_me, anexo_tarjeta_me,
			cta_transferencia_me, anexo_transferencia_me
		FROM pos_config WHERE empresa_id=$1`, empresa).
		Scan(&c.CtaTarjeta, &c.CtaBilletera, &c.CtaTransferencia, &c.AnexoTarjeta, &c.AnexoBilletera, &c.AnexoTransferencia,
			&c.CtaFaltante, &c.CtaSobrante, &c.Stock, &c.CtaAnticipos, &c.NotasVenta, &c.ProductoRecargo, &c.Descargo, &c.CtaTarjetaME,
			&c.AnexoTarjetaME, &c.CtaTransferenciaME, &c.AnexoTransferenciaME)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, nil
	}
	return c, err
}

// cuentaCaja checks a cash or bank account of the chart.
func (s *Service) cuentaCaja(ctx context.Context, empresa int, cuenta, nombre string) string {
	if cuenta == "" {
		return ""
	}
	var ok bool
	s.pool.QueryRow(ctx, `SELECT imputable FROM cuentas WHERE empresa_id=$1 AND codigo=$2`, empresa, cuenta).Scan(&ok)
	if !ok || !strings.HasPrefix(cuenta, "10") {
		return fmt.Sprintf("%s: la cuenta %s no es una cuenta imputable de caja o bancos (10)", nombre, cuenta)
	}
	return ""
}

func (s *Service) GuardarConfig(ctx context.Context, empresa int, c Config) error {
	c.CtaTarjeta, c.CtaBilletera, c.CtaTransferencia = strings.TrimSpace(c.CtaTarjeta), strings.TrimSpace(c.CtaBilletera), strings.TrimSpace(c.CtaTransferencia)
	var errs contab.ValidationError
	c.CtaTarjetaME, c.CtaTransferenciaME = strings.TrimSpace(c.CtaTarjetaME), strings.TrimSpace(c.CtaTransferenciaME)
	for _, x := range [][2]string{{c.CtaTarjeta, "tarjeta"}, {c.CtaBilletera, "billetera"}, {c.CtaTransferencia, "transferencia"},
		{c.CtaTarjetaME, "tarjeta en dólares"}, {c.CtaTransferenciaME, "transferencia en dólares"}} {
		if m := s.cuentaCaja(ctx, empresa, x[0], x[1]); m != "" {
			errs = append(errs, m)
		}
	}
	c.CtaFaltante, c.CtaSobrante = strings.TrimSpace(c.CtaFaltante), strings.TrimSpace(c.CtaSobrante)
	c.CtaAnticipos = strings.TrimSpace(c.CtaAnticipos)
	for _, x := range [][2]string{{c.CtaFaltante, "faltante"}, {c.CtaSobrante, "sobrante"}, {c.CtaAnticipos, "anticipos"}} {
		if m := s.cuentaImputable(ctx, empresa, x[0], x[1]); m != "" {
			errs = append(errs, m)
		}
	}
	if c.Stock == "" {
		c.Stock = StockPermitir
	}
	if c.ProductoRecargo = strings.ToUpper(strings.TrimSpace(c.ProductoRecargo)); c.ProductoRecargo != "" {
		var ok bool
		s.pool.QueryRow(ctx, `SELECT activo FROM productos WHERE empresa_id=$1 AND codigo=$2`, empresa, c.ProductoRecargo).Scan(&ok)
		if !ok {
			errs = append(errs, "el producto del recargo de delivery "+c.ProductoRecargo+" no existe o no está activo")
		}
	}
	if c.Descargo != DescargoCierre {
		c.Descargo = DescargoNo
	}
	if c.Stock != StockPermitir && c.Stock != StockAvisar && c.Stock != StockBloquear {
		errs = append(errs, "elija cómo tratar la venta sin stock")
	}
	if len(errs) > 0 {
		return errs
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO pos_config (empresa_id, cta_tarjeta, cta_billetera, cta_transferencia, anexo_tarjeta, anexo_billetera,
			anexo_transferencia, cta_faltante, cta_sobrante, stock, cta_anticipos, notas_venta, producto_recargo, descargo_recetas, cta_tarjeta_me,
			anexo_tarjeta_me, cta_transferencia_me, anexo_transferencia_me)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18)
		ON CONFLICT (empresa_id) DO UPDATE SET cta_tarjeta=EXCLUDED.cta_tarjeta, cta_billetera=EXCLUDED.cta_billetera,
			cta_transferencia=EXCLUDED.cta_transferencia, anexo_tarjeta=EXCLUDED.anexo_tarjeta, anexo_billetera=EXCLUDED.anexo_billetera,
			anexo_transferencia=EXCLUDED.anexo_transferencia, cta_faltante=EXCLUDED.cta_faltante, cta_sobrante=EXCLUDED.cta_sobrante,
			stock=EXCLUDED.stock, cta_anticipos=EXCLUDED.cta_anticipos, notas_venta=EXCLUDED.notas_venta,
			producto_recargo=EXCLUDED.producto_recargo, descargo_recetas=EXCLUDED.descargo_recetas, cta_tarjeta_me=EXCLUDED.cta_tarjeta_me,
			anexo_tarjeta_me=EXCLUDED.anexo_tarjeta_me, cta_transferencia_me=EXCLUDED.cta_transferencia_me,
			anexo_transferencia_me=EXCLUDED.anexo_transferencia_me`, empresa, c.CtaTarjeta, c.CtaBilletera, c.CtaTransferencia,
		strings.ToUpper(strings.TrimSpace(c.AnexoTarjeta)), strings.ToUpper(strings.TrimSpace(c.AnexoBilletera)),
		strings.ToUpper(strings.TrimSpace(c.AnexoTransferencia)), c.CtaFaltante, c.CtaSobrante, c.Stock, c.CtaAnticipos, c.NotasVenta, c.ProductoRecargo, c.Descargo,
		c.CtaTarjetaME, strings.ToUpper(strings.TrimSpace(c.AnexoTarjetaME)), c.CtaTransferenciaME, strings.ToUpper(strings.TrimSpace(c.AnexoTransferenciaME)))
	return err
}

// Caja is a till: where it sells from, its series and its cash account.
type Caja struct {
	ID                         int
	Codigo, Nombre             string
	SerieBoleta, SerieFactura  string
	Lista                      string // price list
	CtaEfectivo, AnexoEfectivo string
	Almacen                    string   // where its stocked goods leave from; empty: the inventory setup's
	Vista                      string   // VistaLista or VistaCuadricula
	AnchoTicket                int      // 80 or 58 mm
	Modalidades                []string // what it offers: directa, llevar, delivery, salon
	Envio                      string   // EnvioFirmar or EnvioDirecto, with the direct channel to SUNAT
	CargoHabitacion            bool     // it may charge a sale to a hotel room
	Activo                     bool
	Turno                      int64 // the shift open, if any
	// the drawer's dollar cash: its account in foreign currency (1012)
	CtaEfectivoME, AnexoEfectivoME string
}

const cajaSelect = `SELECT c.id, c.codigo, c.nombre, c.serie_boleta, c.serie_factura, c.lista, c.cta_efectivo, c.anexo_efectivo, c.almacen, c.vista, c.ancho_ticket, c.modalidades, c.envio,
		c.cargo_habitacion, c.activo, COALESCE((SELECT t.id FROM pos_turnos t WHERE t.caja_id = c.id AND t.cerrado IS NULL), 0),
		c.cta_efectivo_me, c.anexo_efectivo_me
	FROM pos_cajas c`

func (s *Service) Cajas(ctx context.Context, empresa int, soloActivas bool) ([]Caja, error) {
	rows, err := s.pool.Query(ctx, cajaSelect+` WHERE c.empresa_id=$1 AND (c.activo OR NOT $2) ORDER BY c.codigo`, empresa, soloActivas)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Caja])
}

func (s *Service) Caja(ctx context.Context, empresa, id int) (Caja, error) {
	rows, err := s.pool.Query(ctx, cajaSelect+` WHERE c.id=$1 AND c.empresa_id=$2`, id, empresa)
	if err != nil {
		return Caja{}, err
	}
	c, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[Caja])
	if errors.Is(err, pgx.ErrNoRows) {
		return c, contab.ValidationError{"la caja no existe"}
	}
	return c, err
}

func (s *Service) serieActiva(ctx context.Context, empresa int, serie, tipo string) bool {
	var ok bool
	s.pool.QueryRow(ctx, `SELECT activo FROM series WHERE empresa_id=$1 AND serie=$2 AND tipo=$3`, empresa, serie, tipo).Scan(&ok)
	return ok
}

// GuardarCaja creates a till (ID 0) or changes one.
func (s *Service) GuardarCaja(ctx context.Context, empresa int, c Caja) (int, error) {
	c.Codigo, c.Nombre = strings.ToUpper(strings.TrimSpace(c.Codigo)), strings.TrimSpace(c.Nombre)
	c.SerieBoleta, c.SerieFactura = strings.ToUpper(strings.TrimSpace(c.SerieBoleta)), strings.ToUpper(strings.TrimSpace(c.SerieFactura))
	c.CtaEfectivo, c.Lista, c.AnexoEfectivo = strings.TrimSpace(c.CtaEfectivo), strings.TrimSpace(c.Lista), strings.ToUpper(strings.TrimSpace(c.AnexoEfectivo))
	c.Almacen = strings.ToUpper(strings.TrimSpace(c.Almacen))
	if c.Vista != VistaCuadricula {
		c.Vista = VistaLista
	}
	if c.AnchoTicket != 58 {
		c.AnchoTicket = 80
	}
	var mods []string
	for _, m := range Modalidades {
		if slices.Contains(c.Modalidades, m) {
			mods = append(mods, m)
		}
	}
	if len(mods) == 0 {
		mods = []string{ModalidadDirecta}
	}
	c.Modalidades = mods
	if c.Envio != EnvioDirecto {
		c.Envio = EnvioFirmar
	}
	var errs contab.ValidationError
	if c.Codigo == "" || c.Nombre == "" {
		errs = append(errs, "indique el código y el nombre de la caja")
	}
	if !s.serieActiva(ctx, empresa, c.SerieBoleta, cpe.Boleta) {
		errs = append(errs, "la serie de boletas "+c.SerieBoleta+" no está habilitada en facturación")
	}
	if c.SerieFactura != "" && !s.serieActiva(ctx, empresa, c.SerieFactura, cpe.Factura) {
		errs = append(errs, "la serie de facturas "+c.SerieFactura+" no está habilitada en facturación")
	}
	if c.CtaEfectivo == "" {
		errs = append(errs, "indique la cuenta de caja del efectivo")
	} else if m := s.cuentaCaja(ctx, empresa, c.CtaEfectivo, "efectivo"); m != "" {
		errs = append(errs, m)
	}
	c.CtaEfectivoME, c.AnexoEfectivoME = strings.TrimSpace(c.CtaEfectivoME), strings.ToUpper(strings.TrimSpace(c.AnexoEfectivoME))
	if m := s.cuentaCaja(ctx, empresa, c.CtaEfectivoME, "efectivo en dólares"); m != "" {
		errs = append(errs, m)
	}
	if c.Almacen != "" && !s.almacenActivo(ctx, empresa, c.Almacen) {
		errs = append(errs, "el almacén "+c.Almacen+" no existe o no está activo")
	}
	if len(errs) > 0 {
		return 0, errs
	}
	var err error
	if c.ID == 0 {
		err = s.pool.QueryRow(ctx, `INSERT INTO pos_cajas (empresa_id, codigo, nombre, serie_boleta, serie_factura, lista, cta_efectivo, anexo_efectivo,
				activo, almacen, vista, ancho_ticket, modalidades, envio, cargo_habitacion, cta_efectivo_me, anexo_efectivo_me)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17) RETURNING id`, empresa, c.Codigo, c.Nombre, c.SerieBoleta, c.SerieFactura, c.Lista,
			c.CtaEfectivo, c.AnexoEfectivo, c.Activo, c.Almacen, c.Vista, c.AnchoTicket, c.Modalidades, c.Envio, c.CargoHabitacion, c.CtaEfectivoME,
			c.AnexoEfectivoME).Scan(&c.ID)
	} else {
		_, err = s.pool.Exec(ctx, `UPDATE pos_cajas SET codigo=$3, nombre=$4, serie_boleta=$5, serie_factura=$6, lista=$7, cta_efectivo=$8,
			anexo_efectivo=$9, activo=$10, almacen=$11, vista=$12, ancho_ticket=$13, modalidades=$14, envio=$15, cargo_habitacion=$16,
			cta_efectivo_me=$17, anexo_efectivo_me=$18
			WHERE id=$1 AND empresa_id=$2`, c.ID,
			empresa, c.Codigo, c.Nombre, c.SerieBoleta, c.SerieFactura, c.Lista, c.CtaEfectivo, c.AnexoEfectivo, c.Activo, c.Almacen, c.Vista,
			c.AnchoTicket, c.Modalidades, c.Envio, c.CargoHabitacion, c.CtaEfectivoME, c.AnexoEfectivoME)
	}
	if err != nil && strings.Contains(err.Error(), "pos_cajas_empresa_id_codigo_key") {
		return 0, contab.ValidationError{"ya hay una caja con el código " + c.Codigo}
	}
	return c.ID, err
}

// ---- turnos ----

// AbrirTurno opens a shift on a till with the change fund in soles in the
// drawer.
func (s *Service) AbrirTurno(ctx context.Context, empresa, usuario, caja int, fondo money.Amount) (int64, error) {
	return s.AbrirTurnoMonedas(ctx, empresa, usuario, caja, fondo, 0)
}

// AbrirTurnoMonedas opens a shift with the change funds in soles and in
// dollars in the drawer.
func (s *Service) AbrirTurnoMonedas(ctx context.Context, empresa, usuario, caja int, fondo, fondoUSD money.Amount) (int64, error) {
	c, err := s.Caja(ctx, empresa, caja)
	if err != nil {
		return 0, err
	}
	switch {
	case !c.Activo:
		return 0, contab.ValidationError{"la caja no está activa"}
	case c.Turno != 0:
		return 0, contab.ValidationError{"la caja ya tiene un turno abierto"}
	case fondo < 0 || fondoUSD < 0:
		return 0, contab.ValidationError{"el fondo no puede ser negativo"}
	case fondoUSD > 0 && c.CtaEfectivoME == "":
		return 0, contab.ValidationError{"la caja no tiene cuenta de efectivo en dólares: indíquela en su configuración"}
	}
	var id int64
	err = s.pool.QueryRow(ctx, `INSERT INTO pos_turnos (empresa_id, caja_id, usuario_id, fondo, fondo_usd) VALUES ($1,$2,$3,$4,$5) RETURNING id`,
		empresa, caja, nullUsuario(usuario), fondo, fondoUSD).Scan(&id)
	if err != nil && strings.Contains(err.Error(), "pos_turnos_abierto") {
		return 0, contab.ValidationError{"la caja ya tiene un turno abierto"}
	}
	return id, err
}

// Turno is a shift of a till.
type Turno struct {
	ID                int64
	CajaID            int
	Caja, CajaCodigo  string
	Usuario           string
	Abierto           time.Time
	Fondo             money.Amount
	Cerrado           *time.Time
	Contado           *money.Amount
	Observaciones     string
	Ventas            int
	Total             money.Amount
	PorContabilizar   int    // sales whose payments are not posted yet
	PorAplicar        int    // payments of sales orders posted as advances, not applied to their voucher yet
	PorEnviar         int    // vouchers signed and not sent to SUNAT yet
	AsientoDiferencia *int64 // the entry of the cash short or over, once posted
	Descargos         int    // inventory movements of the recipes discharged, not voided
	// the dollars in the drawer: the fund, the count and the entry of its short or over
	FondoUSD             money.Amount
	ContadoUSD           *money.Amount
	AsientoDiferenciaUSD *int64
	TotalUSD             money.Amount // of the sales in dollars; Total, of those in soles
}

func (t Turno) Abierta() bool { return t.Cerrado == nil }

var turnoSelect = `SELECT t.id, t.caja_id, c.nombre, c.codigo, COALESCE(u.alias, ''), t.abierto, t.fondo, t.cerrado, t.contado, t.observaciones,
		(SELECT count(*) FROM pos_ventas v WHERE v.turno_id = t.id)::int,
		COALESCE((SELECT sum(v.total) FROM pos_ventas v WHERE v.turno_id = t.id AND v.moneda = 'PEN'), 0),
		(SELECT count(*) FROM pos_ventas v WHERE v.turno_id = t.id AND EXISTS (SELECT 1 FROM pos_pagos p WHERE p.venta_id = v.id AND ` + pagoPorRegistrar + `))::int,
		(SELECT count(*) FROM pos_ventas v JOIN pos_pagos p ON p.venta_id = v.id WHERE v.turno_id = t.id AND p.anticipo_id IS NOT NULL
			AND p.aplicacion_id IS NULL)::int,
		(SELECT count(*) FROM cpe c WHERE c.estado = 'firmado' AND c.id IN (` + cpesDelTurno + `))::int,
		t.diferencia_comprobante_id,
		(SELECT count(*) FROM pos_descargos d JOIN inventario_movimientos m ON m.id = d.movimiento_id WHERE d.turno_id = t.id AND NOT m.anulado)::int,
		t.fondo_usd, t.contado_usd, t.diferencia_usd_comprobante_id,
		COALESCE((SELECT sum(v.total) FROM pos_ventas v WHERE v.turno_id = t.id AND v.moneda = 'USD'), 0)
	FROM pos_turnos t JOIN pos_cajas c ON c.id = t.caja_id LEFT JOIN usuarios u ON u.id = t.usuario_id`

func (s *Service) Turnos(ctx context.Context, empresa, limite int) ([]Turno, error) {
	rows, err := s.pool.Query(ctx, turnoSelect+` WHERE t.empresa_id=$1 ORDER BY t.abierto DESC LIMIT $2`, empresa, limite)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Turno])
}

// pagoPorRegistrar is a payment with no receipt and no advance posted yet;
// what is owed on credit has neither.
var pagoPorRegistrar = `p.cobranza_id IS NULL AND p.anticipo_id IS NULL AND p.medio NOT IN (` + sinCobranza + `)`

// VentaFila is a sale of a shift: a voucher or a sales order.
type VentaFila struct {
	ID, CpeID int64
	OrdenID   int64
	Documento string
	Cliente   string
	Estado    string // of the voucher or the order
	Total     money.Amount
	Recibido  money.Amount
	Creado    time.Time
	Pagos     string // the means, for the list
	Cobrado   bool
	Moneda    string // of the total
}

// Movimiento is cash put in or taken out of the till, in soles or dollars.
type Movimiento struct {
	ID      int64
	Tipo    string // ingreso or retiro
	Importe money.Amount
	Motivo  string
	Creado  time.Time
	Moneda  string // PEN or USD
	CpeID   int64  // a withdrawal that gives back this credit note: posted against it at the close
}

// Resumen is a shift with its sales, totals by means of payment and the
// cash expected in the drawer, in soles and in dollars.
type Resumen struct {
	Turno
	PorMedio          map[string]money.Amount // what came in by each means in soles, in soles
	PorMedioMoneda    map[string]money.Amount // what came in by each means in dollars, in dollars
	Ventas            []VentaFila
	Movimientos       []Movimiento
	Ingresos, Retiros money.Amount
	PorDocumento      []Desglose
	PorAlmacen        []Desglose
	PorArea           []Desglose
	// change handed in one currency out of a payment in the other: the
	// soles given back for dollars
	VueltoSoles, VueltoDolares money.Amount
	IngresosUSD, RetirosUSD    money.Amount
}

// EfectivoEsperado is the fund in soles plus the cash sales and money put
// in, less the money taken out and the soles given back for dollars.
func (r Resumen) EfectivoEsperado() money.Amount {
	return r.Fondo + r.PorMedio["efectivo"] + r.Ingresos - r.Retiros - r.VueltoSoles
}

// Diferencia is the cash counted less the expected: negative is missing.
func (r Resumen) Diferencia() money.Amount {
	if r.Contado == nil {
		return 0
	}
	return *r.Contado - r.EfectivoEsperado()
}

// EfectivoEsperadoUSD is the dollars expected in the drawer: the fund, the
// dollar cash taken (net of the change in dollars) and the dollars put in,
// less those taken out.
func (r Resumen) EfectivoEsperadoUSD() money.Amount {
	return r.FondoUSD + r.PorMedioMoneda["efectivo_usd"] + r.IngresosUSD - r.RetirosUSD - r.VueltoDolares
}

// DiferenciaUSD is the dollars counted less the expected.
func (r Resumen) DiferenciaUSD() money.Amount {
	if r.ContadoUSD == nil {
		return 0
	}
	return *r.ContadoUSD - r.EfectivoEsperadoUSD()
}

// ConDolares tells whether the shift handled dollars in the drawer.
func (r Resumen) ConDolares() bool {
	return r.FondoUSD != 0 || r.PorMedioMoneda["efectivo_usd"] != 0 || r.IngresosUSD != 0 || r.RetirosUSD != 0 || r.ContadoUSD != nil && *r.ContadoUSD != 0
}

func (s *Service) Turno(ctx context.Context, empresa int, id int64) (Resumen, error) {
	rows, err := s.pool.Query(ctx, turnoSelect+` WHERE t.id=$1 AND t.empresa_id=$2`, id, empresa)
	if err != nil {
		return Resumen{}, err
	}
	t, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[Turno])
	if errors.Is(err, pgx.ErrNoRows) {
		return Resumen{}, contab.ValidationError{"el turno no existe"}
	}
	if err != nil {
		return Resumen{}, err
	}
	r := Resumen{Turno: t, PorMedio: map[string]money.Amount{}, PorMedioMoneda: map[string]money.Amount{}}
	// what came in, in each means' own currency, whatever the sale's
	rows, err = s.pool.Query(ctx, `SELECT p.medio, sum(p.importe_moneda),
			COALESCE(sum(p.vuelto) FILTER (WHERE p.vuelto_moneda = 'PEN'), 0), COALESCE(sum(p.vuelto) FILTER (WHERE p.vuelto_moneda = 'USD'), 0)
		FROM pos_pagos p JOIN pos_ventas v ON v.id = p.venta_id
		WHERE v.turno_id=$1 GROUP BY 1`, id)
	if err != nil {
		return r, err
	}
	for rows.Next() {
		var m string
		var a, vs, vd money.Amount
		rows.Scan(&m, &a, &vs, &vd)
		if MonedaMedio[m] == "USD" {
			r.PorMedioMoneda[m] = a
		} else {
			r.PorMedio[m] = a
		}
		r.VueltoSoles += vs
		r.VueltoDolares += vd
	}
	rows.Close()
	rows, err = s.pool.Query(ctx, `SELECT v.id, COALESCE(v.cpe_id, 0), COALESCE(v.orden_id, 0),
			CASE WHEN v.anticipo_doc <> '' THEN 'ADELANTO ' || v.anticipo_doc
				WHEN v.orden_id IS NULL THEN c.serie || '-' || COALESCE(c.numero::text, '(borrador)') ELSE 'OV-' || lpad(o.numero::text, 6, '0') END,
			COALESCE(c.cliente_nombre, o.cliente_nombre, v.cliente_nombre),
			CASE WHEN v.anticipo_doc <> '' THEN CASE WHEN v.aplica_cpe_id IS NULL THEN 'por aplicar' ELSE 'aplicado' END
				WHEN v.orden_id IS NULL THEN c.estado WHEN o.anulada THEN 'anulada'
				WHEN EXISTS (SELECT 1 FROM ordenes_venta_canjes k WHERE k.orden_id = o.id) THEN 'canjeada'
				WHEN EXISTS (SELECT 1 FROM pos_pagos p WHERE p.venta_id = v.id AND p.medio = '`+MedioHabitacion+`') THEN 'cargo a habitación'
				ELSE 'nota de venta' END,
			v.total, v.recibido, v.creado,
			(SELECT string_agg(p.medio, ', ' ORDER BY p.medio) FROM pos_pagos p WHERE p.venta_id = v.id),
			NOT EXISTS (SELECT 1 FROM pos_pagos p WHERE p.venta_id = v.id AND `+pagoPorRegistrar+`), v.moneda
		FROM pos_ventas v LEFT JOIN cpe c ON c.id = v.cpe_id LEFT JOIN ordenes_venta o ON o.id = v.orden_id
		WHERE v.turno_id=$1 ORDER BY v.id DESC`, id)
	if err != nil {
		return r, err
	}
	r.Ventas, err = pgx.CollectRows(rows, pgx.RowToStructByPos[VentaFila])
	if err != nil {
		return r, err
	}
	rows, err = s.pool.Query(ctx, `SELECT id, tipo, importe, motivo, creado, moneda, COALESCE(cpe_id, 0) FROM pos_movimientos
		WHERE turno_id=$1 ORDER BY id`, id)
	if err != nil {
		return r, err
	}
	r.Movimientos, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Movimiento])
	if err != nil {
		return r, err
	}
	for _, m := range r.Movimientos {
		switch {
		case m.Moneda == "USD" && m.Tipo == "ingreso":
			r.IngresosUSD += m.Importe
		case m.Moneda == "USD":
			r.RetirosUSD += m.Importe
		case m.Tipo == "ingreso":
			r.Ingresos += m.Importe
		default:
			r.Retiros += m.Importe
		}
	}
	return r, s.desglosar(ctx, empresa, &r)
}

func (s *Service) abierto(ctx context.Context, empresa int, turno int64) error {
	var cerrado *time.Time
	if err := s.pool.QueryRow(ctx, `SELECT cerrado FROM pos_turnos WHERE id=$1 AND empresa_id=$2`, turno, empresa).Scan(&cerrado); err != nil {
		return contab.ValidationError{"el turno no existe"}
	}
	if cerrado != nil {
		return contab.ValidationError{"el turno ya está cerrado"}
	}
	return nil
}

// Mover records cash put in or taken out of the till.
func (s *Service) Mover(ctx context.Context, empresa, usuario int, turno int64, m Movimiento) error {
	if err := s.abierto(ctx, empresa, turno); err != nil {
		return err
	}
	m.Motivo = strings.TrimSpace(m.Motivo)
	var errs contab.ValidationError
	if m.Tipo != "ingreso" && m.Tipo != "retiro" {
		errs = append(errs, "elija si es un ingreso o un retiro")
	}
	if m.Importe <= 0 {
		errs = append(errs, "el importe debe ser mayor que cero")
	}
	if m.Motivo == "" {
		errs = append(errs, "indique el motivo")
	}
	if m.Moneda == "" {
		m.Moneda = "PEN"
	}
	if m.Moneda != "PEN" && m.Moneda != "USD" {
		errs = append(errs, "el movimiento es en soles o en dólares")
	}
	if m.CpeID != 0 && m.Tipo != "retiro" {
		errs = append(errs, "una nota de crédito se devuelve con un retiro")
	}
	if len(errs) > 0 {
		return errs
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO pos_movimientos (turno_id, tipo, importe, motivo, usuario_id, moneda, cpe_id)
		VALUES ($1,$2,$3,$4,$5,$6,NULLIF($7, 0))`, turno, m.Tipo, m.Importe, m.Motivo, nullUsuario(usuario), m.Moneda, m.CpeID)
	return err
}

// ---- ventas ----

// ItemVenta is a product sold (its code or barcode) and how many.
type ItemVenta struct {
	Producto string
	Cantidad string
	Almacen  string // chosen by a cashier allowed to; empty: the usual one
	Linea    int    // the line of the order it charges, if any
}

// Pago is what the customer pays by one means. Typed, Importe is in the
// means' currency; applied (CobroEn), Importe is what it pays of the sale
// (in the sale's currency), ImporteMoneda what came in its own currency
// (cash net of the change in that currency) at the commercial rate TC, and
// Vuelto the change handed out of it in VueltoMoneda (the soles given back
// for dollars).
type Pago struct {
	Medio         string
	Importe       money.Amount
	Referencia    string
	Moneda        string
	ImporteMoneda money.Amount
	TC            money.Rate
	Vuelto        money.Amount
	VueltoMoneda  string
}

// Venta is a sale as typed at the till.
type Venta struct {
	Tipo                           string // 03 boleta or 01 factura
	ClienteDoc, ClienteNombre      string
	ClienteDireccion, ClienteEmail string
	Items                          []ItemVenta
	Pagos                          []Pago // the cash one is what the customer handed over
	Lista                          string // a price list other than the till's, chosen by a cashier allowed to
	PedidoID                       int64  // the order on hold it charges, if any
	Referencia                     string // who an order on hold is for
	Documento                      string // DocComprobante, DocNota or DocHabitacion
	PuedeCredito                   bool   // the cashier may sell on credit or leave a sales order unpaid
	EstadiaID                      int64  // the hotel stay a DocHabitacion charges
	Folio                          string // and the folio of the stay, A or B
	VueltoMoneda                   string // the currency the change is handed in; "": as CobroEn says
	Moneda                         string // of the voucher: PEN (also "") or USD, sold in cash only
}

// What a sale issues.
const (
	DocComprobante = ""           // a boleta or factura, sent right away
	DocNota        = "nota"       // a sales order, exchanged later for its voucher
	DocHabitacion  = "habitacion" // a sales order charged to a hotel room's folio, unpaid
)

// How a till issues its vouchers with the direct channel to SUNAT.
const (
	EnvioFirmar  = "firmar" // signed when charged; sent at the close or from «Pendientes de envío»
	EnvioDirecto = "enviar" // signed and sent when charged
)

// Modalidades are the ways a till serves, in the order the screens show them.
var Modalidades = []string{ModalidadDirecta, ModalidadLlevar, ModalidadDelivery, ModalidadSalon}

const (
	ModalidadDirecta  = "directa"  // at the counter, charged right away
	ModalidadLlevar   = "llevar"   // to take away, with the customer's name
	ModalidadDelivery = "delivery" // sent to the customer's address
	ModalidadSalon    = "salon"    // at a table
)

var NombreModalidad = map[string]string{ModalidadDirecta: "Mostrador", ModalidadLlevar: "Para llevar", ModalidadDelivery: "Delivery",
	ModalidadSalon: "Mesas"}

// Ofrece tells whether the till serves in a way.
func (c Caja) Ofrece(modalidad string) bool { return slices.Contains(c.Modalidades, modalidad) }

// Views of the sale screen.
const (
	VistaLista      = "lista"
	VistaCuadricula = "cuadricula"
)

// Preparar builds the voucher of a sale with the till's series and price
// list, computed. A voucher in dollars converts the prices in soles at the
// commercial buying rate (what the customer pays in dollars for them) and
// carries SUNAT's selling rate, the one its entry and register use.
func (s *Service) Preparar(ctx context.Context, empresa int, c Caja, v Venta) (cpe.Comprobante, error) {
	var errs contab.ValidationError
	comp := cpe.Comprobante{Tipo: v.Tipo, FechaEmision: hoy().Format("2006-01-02"), Moneda: "PEN", Operacion: 1, PorcentajeIGV: s.fac.TasaIGV(ctx, empresa, hoy()),
		FormatoPDF: "TICKET", ClienteNombre: strings.TrimSpace(v.ClienteNombre), ClienteDireccion: strings.TrimSpace(v.ClienteDireccion),
		ClienteEmail: strings.TrimSpace(v.ClienteEmail), MedioPago: "CONTADO"}
	var tc facturacion.TipoCambio
	switch v.Moneda {
	case "", "PEN":
	case "USD":
		var err error
		if tc, err = s.fac.TipoCambioComercial(ctx, empresa, hoy()); err != nil {
			return comp, err
		}
		_, venta, err := s.fac.TipoCambioSUNAT(ctx, hoy())
		if err != nil {
			return comp, contab.ValidationError{"no hay tipo de cambio de SUNAT para el comprobante en dólares: " + err.Error()}
		}
		comp.Moneda, comp.TipoCambio = "USD", venta.Display()
	default:
		return comp, contab.ValidationError{"el comprobante es en soles o en dólares"}
	}
	doc := strings.TrimSpace(v.ClienteDoc)
	switch v.Tipo {
	case cpe.Boleta:
		comp.Serie = c.SerieBoleta
	case cpe.Factura:
		comp.Serie = c.SerieFactura
		if comp.Serie == "" {
			errs = append(errs, "la caja no emite facturas")
		}
		if len(doc) != 11 {
			errs = append(errs, "la factura requiere el RUC del cliente")
		}
	default:
		errs = append(errs, "elija boleta o factura")
	}
	switch len(doc) {
	case 0:
		comp.ClienteTipoDoc, comp.ClienteDoc, comp.ClienteNombre = "-", "-", "CLIENTES VARIOS"
	case 8:
		comp.ClienteTipoDoc, comp.ClienteDoc = "1", doc
	case 11:
		comp.ClienteTipoDoc, comp.ClienteDoc = "6", doc
	default:
		comp.ClienteTipoDoc, comp.ClienteDoc = "4", doc // carné de extranjería
	}
	if comp.ClienteDoc != "-" && (comp.ClienteNombre == "" || comp.ClienteDireccion == "") {
		// a known customer: the name and address of its record
		var nombre, direccion string
		s.pool.QueryRow(ctx, `SELECT descripcion, direccion FROM anexos WHERE empresa_id=$1 AND codigo=$2 ORDER BY direccion = '', tipo LIMIT 1`,
			empresa, comp.ClienteDoc).Scan(&nombre, &direccion)
		if comp.ClienteNombre == "" {
			comp.ClienteNombre = nombre
		}
		if comp.ClienteDireccion == "" {
			comp.ClienteDireccion = direccion
		}
	}
	if comp.ClienteDoc != "-" && (comp.ClienteNombre == "" || comp.ClienteDireccion == "" && comp.ClienteTipoDoc == "6") && s.consulta != nil {
		// not registered: SUNAT or RENIEC
		if nombre, direccion, err := s.consulta(ctx, comp.ClienteDoc); err == nil {
			comp.ClienteNombre = primero(comp.ClienteNombre, nombre)
			comp.ClienteDireccion = primero(comp.ClienteDireccion, direccion)
		}
	}
	if comp.ClienteDoc != "-" && comp.ClienteNombre == "" {
		errs = append(errs, "indique el nombre del cliente")
	}
	areas, err := s.areasPorCodigo(ctx, empresa)
	if err != nil {
		return comp, err
	}
	lista := c.Lista
	if v.Lista = strings.ToUpper(strings.TrimSpace(v.Lista)); v.Lista != "" && v.Lista != c.Lista {
		var ok bool
		s.pool.QueryRow(ctx, `SELECT activo FROM listas_precios WHERE empresa_id=$1 AND codigo=$2`, empresa, v.Lista).Scan(&ok)
		if !ok {
			return comp, contab.ValidationError{"la lista de precios " + v.Lista + " no existe o no está activa"}
		}
		lista = v.Lista
	}
	for i, it := range v.Items {
		codigo := strings.ToUpper(strings.TrimSpace(it.Producto))
		if codigo == "" {
			continue
		}
		n := fmt.Sprintf("ítem %d: ", i+1)
		ps, err := s.fac.ProductosParaVender(ctx, empresa, codigo, lista)
		if err != nil {
			return comp, err
		}
		var p *facturacion.Producto
		for j := range ps {
			if ps[j].Codigo == codigo || p == nil && ps[j].CodigoBarras == codigo {
				p = &ps[j]
			}
		}
		switch {
		case p == nil:
			errs = append(errs, n+"el producto "+codigo+" no existe o no está activo")
			continue
		case p.Moneda == "USD" && comp.Moneda != "USD":
			errs = append(errs, n+p.Codigo+" tiene precio en dólares: véndalo en un comprobante en dólares")
			continue
		case p.Moneda != "PEN" && p.Moneda != "" && p.Moneda != "USD":
			errs = append(errs, n+p.Codigo+" tiene precio en otra moneda: véndalo desde facturación")
			continue
		case p.Series:
			errs = append(errs, n+p.Codigo+" se controla por número de serie: véndalo desde facturación")
			continue
		}
		cant := strings.TrimSpace(it.Cantidad)
		if cant == "" {
			cant = "1"
		}
		valor := p.ValorUnitario
		if comp.Moneda == "USD" && p.Moneda != "USD" {
			valor = EnDolares(valor, tc.Compra)
		}
		item := cpe.Item{Producto: p.Codigo, Unidad: p.Unidad, CodigoSunat: p.CodigoSunat, Descripcion: p.Descripcion,
			Cantidad: cant, ValorUnitario: valor, TipoIGV: p.TipoIGV, CuentaVentas: p.CuentaVentas}
		a := areas[p.Area]
		item.Area, item.CentroCosto = a.Codigo, a.CentroCosto
		if p.Inventariable {
			// the cashier's choice, else the item's, its area's or the till's
			item.Almacen = strings.ToUpper(strings.TrimSpace(it.Almacen))
			if item.Almacen != "" && !s.almacenActivo(ctx, empresa, item.Almacen) {
				errs = append(errs, n+"el almacén "+item.Almacen+" no existe o no está activo")
				continue
			}
			item.Almacen = primero(item.Almacen, p.AlmacenVenta, a.Almacen, c.Almacen)
		}
		comp.Items = append(comp.Items, item)
	}
	if len(comp.Items) == 0 && len(errs) == 0 {
		errs = append(errs, "agregue al menos un producto")
	}
	if len(errs) > 0 {
		return comp, errs
	}
	tasa, err := s.fac.TasaComprobante(ctx, empresa, comp.FechaEmision, comp.Items)
	if err != nil {
		return comp, err
	}
	comp.PorcentajeIGV = tasa
	if err := cpe.Calcular(&comp); err != nil {
		return comp, err
	}
	return comp, cpe.Validar(&comp)
}

// EnDolares converts a value in soles, with its decimals, to dollars at a
// rate, to ten decimals.
func EnDolares(valor string, tc money.Rate) string {
	r, ok := new(big.Rat).SetString(valor)
	if !ok || tc <= 0 {
		return valor
	}
	r.Quo(r, big.NewRat(int64(tc), 1_000_000))
	return strings.TrimRight(strings.TrimRight(r.FloatString(10), "0"), ".")
}

// Cobro splits what the customer paid in soles: the amount applied by each
// means (the cash one net of change), the cash handed over and the change.
func Cobro(total money.Amount, pagos []Pago) (aplicado []Pago, recibido, vuelto money.Amount, err error) {
	c, err := CobroMonedas(total, pagos, nil, "")
	return c.Pagos, c.Recibido, c.Vuelto, err
}

// Resultado is what the till shows after a sale.
type Resultado struct {
	VentaID, CpeID int64
	OrdenID        int64 // the sales order issued instead of a voucher
	Firmado        bool  // signed but not sent: printable, to send later
	Total, Vuelto  money.Amount
	VueltoMoneda   string       // the change's currency: PEN or USD
	VueltoSoles    money.Amount // the change's value in soles
	Aviso          string
	Moneda         string // of the total: PEN or USD
}

// Vender issues a sale of an open shift: a voucher stored and sent right
// away (if it cannot be sent it stays as a draft, to send from invoicing)
// or a sales order that keeps the customer's account until it is exchanged.
func (s *Service) Vender(ctx context.Context, empresa, usuario int, turno int64, v Venta) (Resultado, error) {
	if err := s.abierto(ctx, empresa, turno); err != nil {
		return Resultado{}, err
	}
	var caja int
	s.pool.QueryRow(ctx, `SELECT caja_id FROM pos_turnos WHERE id=$1`, turno).Scan(&caja)
	c, err := s.Caja(ctx, empresa, caja)
	if err != nil {
		return Resultado{}, err
	}
	if v.PedidoID != 0 {
		if err := s.pedidoAbierto(ctx, empresa, c.ID, v.PedidoID); err != nil {
			return Resultado{}, err
		}
		if err := s.cobroDePedido(ctx, empresa, v); err != nil {
			return Resultado{}, err
		}
	}
	nota := v.Documento == DocNota
	cargo := v.Documento == DocHabitacion
	var hab Habitacion
	switch {
	case nota:
		cfg, err := s.Config(ctx, empresa)
		if err != nil {
			return Resultado{}, err
		}
		if !cfg.NotasVenta {
			return Resultado{}, contab.ValidationError{"el punto de venta no emite notas de venta: actívelas en su configuración"}
		}
		v.Tipo = cpe.Boleta // the voucher is chosen when the order is exchanged
	case cargo:
		if !c.CargoHabitacion || s.hab == nil {
			return Resultado{}, contab.ValidationError{"la caja no carga consumos a las habitaciones: actívelo en su configuración"}
		}
		if hab, err = s.hab.HabitacionPOS(ctx, empresa, v.EstadiaID, v.Folio); err != nil {
			return Resultado{}, err
		}
		// the folio's customer, until the check-out invoices it
		v.Tipo, v.ClienteDoc, v.ClienteNombre, v.ClienteDireccion, v.ClienteEmail = cpe.Boleta, hab.ClienteDoc, hab.ClienteNombre, "", ""
	}
	if v.Moneda == "USD" && (nota || cargo) {
		return Resultado{}, contab.ValidationError{"las notas de venta y los cargos a habitación son en soles: en dólares se emite la boleta o la factura"}
	}
	comp, err := s.Preparar(ctx, empresa, c, v)
	if err != nil {
		return Resultado{}, err
	}
	sinStock, err := s.controlStock(ctx, empresa, comp)
	if err != nil {
		return Resultado{}, err
	}
	total, _ := money.ParseAmount(comp.Totales.Total)
	var pagos []Pago
	var cob Cobrado
	if cargo {
		// nothing is paid: the guest signs the charge slip
		pagos = []Pago{{Medio: MedioHabitacion, Importe: total}}
		comp.Observaciones = fmt.Sprintf("Cargo a la habitación %s · estadía %s · folio %s", hab.Habitacion, hab.Estadia, hab.Folio)
	} else {
		tc, err := s.tcPara(ctx, empresa, comp.Moneda, v.Pagos)
		if err != nil {
			return Resultado{}, err
		}
		if cob, err = CobroEn(comp.Moneda, total, v.Pagos, tc, v.VueltoMoneda); err != nil {
			return Resultado{}, err
		}
		pagos = cob.Pagos
	}
	var credito money.Amount
	for _, p := range pagos {
		switch m, _ := medio(p.Medio); {
		case m.Efectivo, p.Medio == MedioHabitacion:
		case p.Medio == MedioCredito:
			credito = p.Importe
		default:
			comp.MedioPago = strings.ToUpper(NombreMedio[p.Medio])
		}
	}
	avisoCredito := ""
	if credito > 0 {
		dias, aviso, err := s.verificarCredito(ctx, empresa, comp, credito, v.PuedeCredito)
		if err != nil {
			return Resultado{}, err
		}
		avisoCredito = aviso
		if !nota {
			// the receivable falls due when the credit line says
			comp.MedioPago = "CREDITO"
			comp.Cuotas = []cpe.Cuota{{Fecha: hoy().AddDate(0, 0, dias).Format("2006-01-02"), Importe: credito.String()}}
			if err := cpe.Validar(&comp); err != nil {
				return Resultado{}, err
			}
		}
	}
	r := Resultado{Total: total, Vuelto: cob.Vuelto, VueltoMoneda: cob.VueltoMoneda, VueltoSoles: cob.VueltoSoles, Moneda: comp.Moneda}
	if nota || cargo {
		r.OrdenID, err = s.fac.GuardarOrden(ctx, empresa, usuario, 0, comp, primero(v.Lista, c.Lista))
	} else {
		r.CpeID, err = s.fac.Guardar(ctx, empresa, usuario, 0, comp)
	}
	if err != nil {
		return Resultado{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return r, err
	}
	defer tx.Rollback(ctx)
	var pedido, cpeID, ordenID *int64
	if v.PedidoID != 0 {
		pedido = &v.PedidoID
	}
	if r.CpeID != 0 {
		cpeID = &r.CpeID
	}
	if r.OrdenID != 0 {
		ordenID = &r.OrdenID
	}
	if err := tx.QueryRow(ctx, `INSERT INTO pos_ventas (empresa_id, turno_id, cpe_id, orden_id, total, recibido, pedido_id, lista, recibido_usd, moneda)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) RETURNING id`, empresa, turno, cpeID, ordenID, total, cob.Recibido, pedido, v.Lista, cob.RecibidoUSD,
		comp.Moneda).
		Scan(&r.VentaID); err != nil {
		return r, err
	}
	if pedido != nil {
		// each item that comes from a line of the order charges part of it;
		// the order is charged once nothing is left
		k := 0
		for _, it := range v.Items {
			if strings.TrimSpace(it.Producto) == "" {
				continue
			}
			if it.Linea != 0 && k < len(comp.Items) {
				if _, err := tx.Exec(ctx, `UPDATE pos_pedido_lineas SET cobrada = cobrada + $3 WHERE pedido_id=$1 AND linea=$2`,
					v.PedidoID, it.Linea, comp.Items[k].Cantidad); err != nil {
					return r, err
				}
			}
			k++
		}
		if _, err := tx.Exec(ctx, `UPDATE pos_pedidos SET estado='cobrado', cerrado=now() WHERE id=$1 AND empresa_id=$2
			AND NOT EXISTS (SELECT 1 FROM pos_pedido_lineas WHERE pedido_id=$1 AND NOT anulada AND cobrada < cantidad)`, v.PedidoID, empresa); err != nil {
			return r, err
		}
	}
	if err := insertarPagos(ctx, tx, r.VentaID, pagos); err != nil {
		return r, err
	}
	if cargo {
		err = s.hab.CargarPOS(ctx, tx, empresa, usuario, v.EstadiaID, r.OrdenID, hab.Folio, c.Nombre+": "+resumenItems(comp.Items), total)
		if err == nil {
			err = tx.Commit(ctx)
		}
		if err != nil {
			// the folio did not take it: its order goes
			s.fac.AnularOrden(ctx, empresa, r.OrdenID)
			return Resultado{}, err
		}
		r.Aviso = strings.TrimSpace(sinStock + fmt.Sprintf(" Cargado a la habitación %s (%s, folio %s): imprima el vale de cargo para la firma del huésped.",
			hab.Habitacion, hab.Huesped, hab.Folio))
		return r, nil
	}
	if err := tx.Commit(ctx); err != nil {
		return r, err
	}
	avisos := strings.TrimSpace(sinStock + " " + avisoCredito)
	if nota {
		o, _ := s.fac.Orden(ctx, empresa, r.OrdenID)
		r.Aviso = strings.TrimSpace(avisos + " Nota de venta " + o.Codigo() + ": se canjea después por su boleta o factura.")
		return r, nil
	}
	s.emitir(ctx, empresa, usuario, c, &r, avisos)
	return r, nil
}

// emitir sends a sale's voucher (or only signs it, as its till says) and
// tells the cashier how it went. A voucher that cannot be sent stays signed
// (printable) or, if it could not even be signed, as a draft.
func (s *Service) emitir(ctx context.Context, empresa, usuario int, c Caja, r *Resultado, avisos string) {
	aviso, firmado, err := s.fac.EmitirOFirmar(ctx, empresa, usuario, r.CpeID, c.Envio == EnvioDirecto)
	if firmado && err == nil {
		r.Firmado = true
		r.Aviso = strings.TrimSpace(avisos + " Comprobante firmado: se envía a SUNAT al cerrar el turno.")
		return
	}
	if err != nil {
		m := err.Error()
		var ve contab.ValidationError
		if errors.As(err, &ve) {
			m = ve.Error()
		}
		if firmado {
			// numbered and signed: the ticket prints, SUNAT gets it later
			r.Firmado = true
			r.Aviso = strings.TrimSpace(avisos + " No se pudo enviar a SUNAT (" + m + "). El comprobante quedó firmado: imprima el ticket y " +
				"envíelo desde Facturación → Pendientes de envío dentro del plazo.")
			return
		}
		r.Aviso = strings.TrimSpace(avisos + " El comprobante quedó en borrador; reintente el envío desde Facturación → Comprobantes electrónicos: " + m)
		return
	}
	r.Aviso = strings.TrimSpace(avisos + " " + aviso)
}

// ---- cierre ----

// Cierre is what the cashier says when closing a shift.
type Cierre struct {
	Contado       money.Amount
	ContadoUSD    money.Amount // the dollars counted
	Observaciones string
	DejarPedidos  bool // leave the orders on hold for the next shift of the till
	CanjearNotas  bool // issue now the boleta or factura of the sales orders paid in full
	NoEnviar      bool // leave the signed vouchers to send later from «Pendientes de envío»
}

// CerrarTurno closes a shift with the cash counted and posts its payments.
// The orders on hold belong to the till: they stop the closing unless the
// cashier leaves them for the next shift.
func (s *Service) CerrarTurno(ctx context.Context, empresa, usuario int, turno int64, k Cierre) (string, error) {
	contado, obs, dejarPedidos := k.Contado, k.Observaciones, k.DejarPedidos
	if err := s.abierto(ctx, empresa, turno); err != nil {
		return "", err
	}
	if contado < 0 || k.ContadoUSD < 0 {
		return "", contab.ValidationError{"el efectivo contado no puede ser negativo"}
	}
	var enEspera int
	s.pool.QueryRow(ctx, `SELECT count(*) FROM pos_pedidos p JOIN pos_turnos t ON t.caja_id = p.caja_id
		WHERE t.id=$1 AND p.estado = 'abierto'`, turno).Scan(&enEspera)
	if enEspera > 0 && !dejarPedidos {
		return "", contab.ValidationError{fmt.Sprintf("la caja tiene %d cuentas en espera: cóbrelas, anúlelas o márquelas para dejarlas al siguiente turno", enEspera)}
	}
	if _, err := s.pool.Exec(ctx, `UPDATE pos_turnos SET cerrado=now(), cerrado_por=$3, contado=$4, observaciones=$5, contado_usd=$6
		WHERE id=$1 AND empresa_id=$2`, turno, empresa, nullUsuario(usuario), contado, strings.TrimSpace(obs), k.ContadoUSD); err != nil {
		return "", err
	}
	dif, err := s.ContabilizarDiferencia(ctx, empresa, usuario, turno)
	if err != nil {
		return "", err
	}
	if k.CanjearNotas {
		// before the receipts, so they go straight to the new vouchers
		canje, err := s.CanjearNotas(ctx, empresa, usuario, turno)
		if err != nil {
			return "", err
		}
		dif = strings.TrimSpace(canje + " " + dif)
	}
	if !k.NoEnviar {
		// the vouchers signed at the till go to SUNAT before their receipts
		envio, err := s.EnviarFirmados(ctx, empresa, usuario, turno)
		if err != nil {
			return "", err
		}
		dif = strings.TrimSpace(envio + " " + dif)
	}
	n, pendientes, err := s.Contabilizar(ctx, empresa, usuario, turno)
	descargo, errD := s.DescargarRecetas(ctx, empresa, usuario, turno)
	if errD != nil {
		return "", errD
	}
	dif = strings.TrimSpace(dif + " " + descargo)
	aviso := ""
	switch {
	case n == 1:
		aviso = "Se registró 1 recibo de cobranza."
	case n > 1:
		aviso = fmt.Sprintf("Se registraron %d recibos de cobranza.", n)
	}
	aviso = strings.TrimSpace(aviso + " " + dif)
	if err != nil {
		m, ok := err.(contab.ValidationError)
		if !ok {
			return aviso, err
		}
		return strings.TrimSpace(aviso + " Los cobros no se registraron: " + m.Error() + "."), nil
	}
	if pendientes > 0 {
		if pendientes == 1 {
			aviso = strings.TrimSpace(aviso + " 1 venta aún no tiene su comprobante aceptado: registre su cobro cuando lo tenga.")
		} else {
			aviso = strings.TrimSpace(aviso + fmt.Sprintf(" %d ventas aún no tienen su comprobante aceptado: registre sus cobros cuando lo tengan.", pendientes))
		}
	}
	return aviso, nil
}

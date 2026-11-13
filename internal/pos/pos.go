// Package pos is the point of sale: tills, shifts with their cash count,
// and quick sales issued as boletas or facturas. Stock and the sales entry
// follow from the voucher; the payments are posted as receipts when the
// shift closes.
package pos

import (
	"context"
	"errors"
	"fmt"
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
	pool   *pgxpool.Pool
	contab *contab.Service
	fac    *facturacion.Service
	crm    *crm.Service
	inv    *inventario.Service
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

// Medios are the ways a customer pays, in the order the screen shows them.
var Medios = []string{"efectivo", "tarjeta", "billetera", "transferencia"}

var NombreMedio = map[string]string{"efectivo": "Efectivo", "tarjeta": "Tarjeta", "billetera": "Yape / Plin", "transferencia": "Transferencia"}

// ---- configuración y cajas ----

// Config holds the accounts where the payments other than cash land, those
// of the cash count difference and how a sale treats missing stock.
type Config struct {
	CtaTarjeta, CtaBilletera, CtaTransferencia       string
	AnexoTarjeta, AnexoBilletera, AnexoTransferencia string // when the account asks for one
	CtaFaltante, CtaSobrante                         string // cash short (659 or 141) and over (759) at the count
	Stock                                            string // StockPermitir, StockAvisar or StockBloquear
}

// How a sale treats a stocked good it leaves below zero.
const (
	StockPermitir = "permitir"
	StockAvisar   = "avisar"
	StockBloquear = "bloquear"
)

func (s *Service) Config(ctx context.Context, empresa int) (Config, error) {
	c := Config{Stock: StockPermitir}
	err := s.pool.QueryRow(ctx, `SELECT cta_tarjeta, cta_billetera, cta_transferencia, anexo_tarjeta, anexo_billetera, anexo_transferencia,
			cta_faltante, cta_sobrante, stock
		FROM pos_config WHERE empresa_id=$1`, empresa).
		Scan(&c.CtaTarjeta, &c.CtaBilletera, &c.CtaTransferencia, &c.AnexoTarjeta, &c.AnexoBilletera, &c.AnexoTransferencia,
			&c.CtaFaltante, &c.CtaSobrante, &c.Stock)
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
	for _, x := range [][2]string{{c.CtaTarjeta, "tarjeta"}, {c.CtaBilletera, "billetera"}, {c.CtaTransferencia, "transferencia"}} {
		if m := s.cuentaCaja(ctx, empresa, x[0], x[1]); m != "" {
			errs = append(errs, m)
		}
	}
	c.CtaFaltante, c.CtaSobrante = strings.TrimSpace(c.CtaFaltante), strings.TrimSpace(c.CtaSobrante)
	for _, x := range [][2]string{{c.CtaFaltante, "faltante"}, {c.CtaSobrante, "sobrante"}} {
		if m := s.cuentaImputable(ctx, empresa, x[0], x[1]); m != "" {
			errs = append(errs, m)
		}
	}
	if c.Stock == "" {
		c.Stock = StockPermitir
	}
	if c.Stock != StockPermitir && c.Stock != StockAvisar && c.Stock != StockBloquear {
		errs = append(errs, "elija cómo tratar la venta sin stock")
	}
	if len(errs) > 0 {
		return errs
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO pos_config (empresa_id, cta_tarjeta, cta_billetera, cta_transferencia, anexo_tarjeta, anexo_billetera,
			anexo_transferencia, cta_faltante, cta_sobrante, stock) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
		ON CONFLICT (empresa_id) DO UPDATE SET cta_tarjeta=EXCLUDED.cta_tarjeta, cta_billetera=EXCLUDED.cta_billetera,
			cta_transferencia=EXCLUDED.cta_transferencia, anexo_tarjeta=EXCLUDED.anexo_tarjeta, anexo_billetera=EXCLUDED.anexo_billetera,
			anexo_transferencia=EXCLUDED.anexo_transferencia, cta_faltante=EXCLUDED.cta_faltante, cta_sobrante=EXCLUDED.cta_sobrante,
			stock=EXCLUDED.stock`, empresa, c.CtaTarjeta, c.CtaBilletera, c.CtaTransferencia,
		strings.ToUpper(strings.TrimSpace(c.AnexoTarjeta)), strings.ToUpper(strings.TrimSpace(c.AnexoBilletera)),
		strings.ToUpper(strings.TrimSpace(c.AnexoTransferencia)), c.CtaFaltante, c.CtaSobrante, c.Stock)
	return err
}

// Caja is a till: where it sells from, its series and its cash account.
type Caja struct {
	ID                         int
	Codigo, Nombre             string
	SerieBoleta, SerieFactura  string
	Lista                      string // price list
	CtaEfectivo, AnexoEfectivo string
	Almacen                    string // where its stocked goods leave from; empty: the inventory setup's
	Activo                     bool
	Turno                      int64 // the shift open, if any
}

const cajaSelect = `SELECT c.id, c.codigo, c.nombre, c.serie_boleta, c.serie_factura, c.lista, c.cta_efectivo, c.anexo_efectivo, c.almacen, c.activo,
		COALESCE((SELECT t.id FROM pos_turnos t WHERE t.caja_id = c.id AND t.cerrado IS NULL), 0)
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
	if c.Almacen != "" && !s.almacenActivo(ctx, empresa, c.Almacen) {
		errs = append(errs, "el almacén "+c.Almacen+" no existe o no está activo")
	}
	if len(errs) > 0 {
		return 0, errs
	}
	var err error
	if c.ID == 0 {
		err = s.pool.QueryRow(ctx, `INSERT INTO pos_cajas (empresa_id, codigo, nombre, serie_boleta, serie_factura, lista, cta_efectivo, anexo_efectivo,
				activo, almacen)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) RETURNING id`, empresa, c.Codigo, c.Nombre, c.SerieBoleta, c.SerieFactura, c.Lista, c.CtaEfectivo,
			c.AnexoEfectivo, c.Activo, c.Almacen).Scan(&c.ID)
	} else {
		_, err = s.pool.Exec(ctx, `UPDATE pos_cajas SET codigo=$3, nombre=$4, serie_boleta=$5, serie_factura=$6, lista=$7, cta_efectivo=$8,
			anexo_efectivo=$9, activo=$10, almacen=$11 WHERE id=$1 AND empresa_id=$2`, c.ID, empresa, c.Codigo, c.Nombre, c.SerieBoleta, c.SerieFactura,
			c.Lista, c.CtaEfectivo, c.AnexoEfectivo, c.Activo, c.Almacen)
	}
	if err != nil && strings.Contains(err.Error(), "pos_cajas_empresa_id_codigo_key") {
		return 0, contab.ValidationError{"ya hay una caja con el código " + c.Codigo}
	}
	return c.ID, err
}

// ---- turnos ----

// AbrirTurno opens a shift on a till with the change fund in the drawer.
func (s *Service) AbrirTurno(ctx context.Context, empresa, usuario, caja int, fondo money.Amount) (int64, error) {
	c, err := s.Caja(ctx, empresa, caja)
	if err != nil {
		return 0, err
	}
	switch {
	case !c.Activo:
		return 0, contab.ValidationError{"la caja no está activa"}
	case c.Turno != 0:
		return 0, contab.ValidationError{"la caja ya tiene un turno abierto"}
	case fondo < 0:
		return 0, contab.ValidationError{"el fondo no puede ser negativo"}
	}
	var id int64
	err = s.pool.QueryRow(ctx, `INSERT INTO pos_turnos (empresa_id, caja_id, usuario_id, fondo) VALUES ($1,$2,$3,$4) RETURNING id`,
		empresa, caja, nullUsuario(usuario), fondo).Scan(&id)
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
	AsientoDiferencia *int64 // the entry of the cash short or over, once posted
}

func (t Turno) Abierta() bool { return t.Cerrado == nil }

const turnoSelect = `SELECT t.id, t.caja_id, c.nombre, c.codigo, COALESCE(u.alias, ''), t.abierto, t.fondo, t.cerrado, t.contado, t.observaciones,
		(SELECT count(*) FROM pos_ventas v WHERE v.turno_id = t.id)::int,
		COALESCE((SELECT sum(v.total) FROM pos_ventas v WHERE v.turno_id = t.id), 0),
		(SELECT count(*) FROM pos_ventas v WHERE v.turno_id = t.id AND EXISTS (SELECT 1 FROM pos_pagos p WHERE p.venta_id = v.id AND p.cobranza_id IS NULL))::int,
		t.diferencia_comprobante_id
	FROM pos_turnos t JOIN pos_cajas c ON c.id = t.caja_id LEFT JOIN usuarios u ON u.id = t.usuario_id`

func (s *Service) Turnos(ctx context.Context, empresa, limite int) ([]Turno, error) {
	rows, err := s.pool.Query(ctx, turnoSelect+` WHERE t.empresa_id=$1 ORDER BY t.abierto DESC LIMIT $2`, empresa, limite)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Turno])
}

// VentaFila is a sale of a shift.
type VentaFila struct {
	ID, CpeID int64
	Documento string
	Cliente   string
	Estado    string // of the voucher
	Total     money.Amount
	Recibido  money.Amount
	Creado    time.Time
	Pagos     string // the means, for the list
	Cobrado   bool
}

// Movimiento is cash put in or taken out of the till.
type Movimiento struct {
	ID      int64
	Tipo    string // ingreso or retiro
	Importe money.Amount
	Motivo  string
	Creado  time.Time
}

// Resumen is a shift with its sales, totals by means of payment and the
// cash expected in the drawer.
type Resumen struct {
	Turno
	PorMedio          map[string]money.Amount
	Ventas            []VentaFila
	Movimientos       []Movimiento
	Ingresos, Retiros money.Amount
	PorDocumento      []Desglose
	PorAlmacen        []Desglose
	PorArea           []Desglose
}

// EfectivoEsperado is the fund plus the cash sales and money put in, less
// the money taken out.
func (r Resumen) EfectivoEsperado() money.Amount {
	return r.Fondo + r.PorMedio["efectivo"] + r.Ingresos - r.Retiros
}

// Diferencia is the cash counted less the expected: negative is missing.
func (r Resumen) Diferencia() money.Amount {
	if r.Contado == nil {
		return 0
	}
	return *r.Contado - r.EfectivoEsperado()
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
	r := Resumen{Turno: t, PorMedio: map[string]money.Amount{}}
	rows, err = s.pool.Query(ctx, `SELECT p.medio, sum(p.importe) FROM pos_pagos p JOIN pos_ventas v ON v.id = p.venta_id
		WHERE v.turno_id=$1 GROUP BY 1`, id)
	if err != nil {
		return r, err
	}
	for rows.Next() {
		var m string
		var a money.Amount
		rows.Scan(&m, &a)
		r.PorMedio[m] = a
	}
	rows.Close()
	rows, err = s.pool.Query(ctx, `SELECT v.id, v.cpe_id, c.serie || '-' || COALESCE(c.numero::text, '(borrador)'), c.cliente_nombre, c.estado,
			v.total, v.recibido, v.creado,
			(SELECT string_agg(p.medio, ', ' ORDER BY p.medio) FROM pos_pagos p WHERE p.venta_id = v.id),
			NOT EXISTS (SELECT 1 FROM pos_pagos p WHERE p.venta_id = v.id AND p.cobranza_id IS NULL)
		FROM pos_ventas v JOIN cpe c ON c.id = v.cpe_id WHERE v.turno_id=$1 ORDER BY v.id DESC`, id)
	if err != nil {
		return r, err
	}
	r.Ventas, err = pgx.CollectRows(rows, pgx.RowToStructByPos[VentaFila])
	if err != nil {
		return r, err
	}
	rows, err = s.pool.Query(ctx, `SELECT id, tipo, importe, motivo, creado FROM pos_movimientos WHERE turno_id=$1 ORDER BY id`, id)
	if err != nil {
		return r, err
	}
	r.Movimientos, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Movimiento])
	if err != nil {
		return r, err
	}
	for _, m := range r.Movimientos {
		if m.Tipo == "ingreso" {
			r.Ingresos += m.Importe
		} else {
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
	if len(errs) > 0 {
		return errs
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO pos_movimientos (turno_id, tipo, importe, motivo, usuario_id) VALUES ($1,$2,$3,$4,$5)`,
		turno, m.Tipo, m.Importe, m.Motivo, nullUsuario(usuario))
	return err
}

// ---- ventas ----

// ItemVenta is a product sold (its code or barcode) and how many.
type ItemVenta struct {
	Producto string
	Cantidad string
	Almacen  string // chosen by a cashier allowed to; empty: the usual one
}

// Pago is what the customer pays by one means.
type Pago struct {
	Medio      string
	Importe    money.Amount
	Referencia string
}

// Venta is a sale as typed at the till.
type Venta struct {
	Tipo                           string // 03 boleta or 01 factura
	ClienteDoc, ClienteNombre      string
	ClienteDireccion, ClienteEmail string
	Items                          []ItemVenta
	Pagos                          []Pago // the cash one is what the customer handed over
}

// Preparar builds the voucher of a sale with the till's series and price
// list, computed.
func (s *Service) Preparar(ctx context.Context, empresa int, c Caja, v Venta) (cpe.Comprobante, error) {
	var errs contab.ValidationError
	comp := cpe.Comprobante{Tipo: v.Tipo, FechaEmision: hoy().Format("2006-01-02"), Moneda: "PEN", Operacion: 1, PorcentajeIGV: "18.00",
		FormatoPDF: "TICKET", ClienteNombre: strings.TrimSpace(v.ClienteNombre), ClienteDireccion: strings.TrimSpace(v.ClienteDireccion),
		ClienteEmail: strings.TrimSpace(v.ClienteEmail), MedioPago: "CONTADO"}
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
	if comp.ClienteDoc != "-" && comp.ClienteNombre == "" {
		errs = append(errs, "indique el nombre del cliente")
	}
	areas, err := s.areasPorCodigo(ctx, empresa)
	if err != nil {
		return comp, err
	}
	for i, it := range v.Items {
		codigo := strings.ToUpper(strings.TrimSpace(it.Producto))
		if codigo == "" {
			continue
		}
		n := fmt.Sprintf("ítem %d: ", i+1)
		ps, err := s.fac.ProductosParaVender(ctx, empresa, codigo, c.Lista)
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
		case p.Moneda != "PEN" && p.Moneda != "":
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
		item := cpe.Item{Producto: p.Codigo, Unidad: p.Unidad, CodigoSunat: p.CodigoSunat, Descripcion: p.Descripcion,
			Cantidad: cant, ValorUnitario: p.ValorUnitario, TipoIGV: p.TipoIGV, CuentaVentas: p.CuentaVentas}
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
	if err := cpe.Calcular(&comp); err != nil {
		return comp, err
	}
	return comp, cpe.Validar(&comp)
}

// Cobro splits what the customer paid: the amount applied by each means
// (the cash one net of change), the cash handed over and the change.
func Cobro(total money.Amount, pagos []Pago) (aplicado []Pago, recibido, vuelto money.Amount, err error) {
	var otros money.Amount
	vistos := map[string]bool{}
	var errs contab.ValidationError
	for _, p := range pagos {
		if p.Importe == 0 {
			continue
		}
		switch {
		case NombreMedio[p.Medio] == "":
			errs = append(errs, "medio de pago no válido")
			continue
		case p.Importe < 0:
			errs = append(errs, "los pagos no pueden ser negativos")
			continue
		case vistos[p.Medio]:
			errs = append(errs, NombreMedio[p.Medio]+" se repite")
			continue
		}
		vistos[p.Medio] = true
		if p.Medio == "efectivo" {
			recibido = p.Importe
			continue
		}
		otros += p.Importe
		aplicado = append(aplicado, Pago{Medio: p.Medio, Importe: p.Importe, Referencia: strings.TrimSpace(p.Referencia)})
	}
	if otros > total {
		errs = append(errs, fmt.Sprintf("los pagos con tarjeta, billetera o transferencia (%s) superan el total (%s)", otros.Display(), total.Display()))
	}
	efectivo := total - otros
	if len(pagos) == 0 || !vistos["efectivo"] && otros < total {
		// nothing typed in cash: the rest is paid in cash, exactly
		recibido = max(efectivo, 0)
	}
	if efectivo > 0 && recibido < efectivo {
		errs = append(errs, fmt.Sprintf("faltan %s: el cliente entregó %s en efectivo", (efectivo-recibido).Display(), recibido.Display()))
	}
	if len(errs) > 0 {
		return nil, 0, 0, errs
	}
	if efectivo > 0 {
		aplicado = append([]Pago{{Medio: "efectivo", Importe: efectivo}}, aplicado...)
		vuelto = recibido - efectivo
	} else {
		recibido = 0
	}
	return aplicado, recibido, vuelto, nil
}

// Resultado is what the till shows after a sale.
type Resultado struct {
	VentaID, CpeID int64
	Total, Vuelto  money.Amount
	Aviso          string
}

// Vender issues a sale of an open shift: the voucher is stored and sent
// right away. If it cannot be sent, the sale stays with its voucher as a
// draft, to send from invoicing.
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
	comp, err := s.Preparar(ctx, empresa, c, v)
	if err != nil {
		return Resultado{}, err
	}
	sinStock, err := s.controlStock(ctx, empresa, comp)
	if err != nil {
		return Resultado{}, err
	}
	total, _ := money.ParseAmount(comp.Totales.Total)
	pagos, recibido, vuelto, err := Cobro(total, v.Pagos)
	if err != nil {
		return Resultado{}, err
	}
	for _, p := range pagos {
		if p.Medio != "efectivo" {
			comp.MedioPago = strings.ToUpper(NombreMedio[p.Medio])
		}
	}
	id, err := s.fac.Guardar(ctx, empresa, usuario, 0, comp)
	if err != nil {
		return Resultado{}, err
	}
	r := Resultado{CpeID: id, Total: total, Vuelto: vuelto}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return r, err
	}
	defer tx.Rollback(ctx)
	if err := tx.QueryRow(ctx, `INSERT INTO pos_ventas (empresa_id, turno_id, cpe_id, total, recibido) VALUES ($1,$2,$3,$4,$5) RETURNING id`,
		empresa, turno, id, total, recibido).Scan(&r.VentaID); err != nil {
		return r, err
	}
	for _, p := range pagos {
		if _, err := tx.Exec(ctx, `INSERT INTO pos_pagos (venta_id, medio, importe, referencia) VALUES ($1,$2,$3,$4)`,
			r.VentaID, p.Medio, p.Importe, p.Referencia); err != nil {
			return r, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return r, err
	}
	aviso, err := s.fac.Emitir(ctx, empresa, usuario, id)
	if err != nil {
		m := err.Error()
		var ve contab.ValidationError
		if errors.As(err, &ve) {
			m = ve.Error()
		}
		r.Aviso = strings.TrimSpace(sinStock + " El comprobante quedó en borrador; envíelo desde Facturación → Pendientes de envío: " + m)
		return r, nil
	}
	r.Aviso = strings.TrimSpace(sinStock + " " + aviso)
	return r, nil
}

// ---- cierre ----

// CerrarTurno closes a shift with the cash counted and posts its payments.
func (s *Service) CerrarTurno(ctx context.Context, empresa, usuario int, turno int64, contado money.Amount, obs string) (string, error) {
	if err := s.abierto(ctx, empresa, turno); err != nil {
		return "", err
	}
	if contado < 0 {
		return "", contab.ValidationError{"el efectivo contado no puede ser negativo"}
	}
	if _, err := s.pool.Exec(ctx, `UPDATE pos_turnos SET cerrado=now(), cerrado_por=$3, contado=$4, observaciones=$5 WHERE id=$1 AND empresa_id=$2`,
		turno, empresa, nullUsuario(usuario), contado, strings.TrimSpace(obs)); err != nil {
		return "", err
	}
	dif, err := s.ContabilizarDiferencia(ctx, empresa, usuario, turno)
	if err != nil {
		return "", err
	}
	n, pendientes, err := s.Contabilizar(ctx, empresa, usuario, turno)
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

// pagoPendiente is a payment of a sale not posted yet, with the receivable
// line of its voucher.
type pagoPendiente struct {
	venta                          int64
	medio                          string
	importe                        money.Amount
	fecha                          time.Time
	cuenta, anexo, tipoDoc, numDoc string
}

// Contabilizar posts the payments of a closed shift not posted yet: one
// receipt per means of payment and day, against the receivable of each
// voucher. Sales whose voucher has no sales entry yet (not accepted) wait.
func (s *Service) Contabilizar(ctx context.Context, empresa, usuario int, turno int64) (recibos, pendientes int, err error) {
	var cerrado *time.Time
	var cajaCta, cajaAnexo, cajaCodigo string
	if err := s.pool.QueryRow(ctx, `SELECT t.cerrado, c.cta_efectivo, c.anexo_efectivo, c.codigo FROM pos_turnos t JOIN pos_cajas c ON c.id = t.caja_id
		WHERE t.id=$1 AND t.empresa_id=$2`, turno, empresa).Scan(&cerrado, &cajaCta, &cajaAnexo, &cajaCodigo); err != nil {
		return 0, 0, contab.ValidationError{"el turno no existe"}
	}
	if cerrado == nil {
		return 0, 0, contab.ValidationError{"cierre el turno antes de registrar sus cobros"}
	}
	cfg, err := s.Config(ctx, empresa)
	if err != nil {
		return 0, 0, err
	}
	cuentas := map[string][2]string{"efectivo": {cajaCta, cajaAnexo}, "tarjeta": {cfg.CtaTarjeta, cfg.AnexoTarjeta},
		"billetera": {cfg.CtaBilletera, cfg.AnexoBilletera}, "transferencia": {cfg.CtaTransferencia, cfg.AnexoTransferencia}}
	rows, err := s.pool.Query(ctx, `SELECT v.id, p.medio, p.importe, c.fecha_emision, COALESCE(l.cuenta, ''), COALESCE(l.anexo_codigo, ''),
			COALESCE(l.tipo_doc, ''), COALESCE(l.num_doc, '')
		FROM pos_ventas v JOIN pos_pagos p ON p.venta_id = v.id JOIN cpe c ON c.id = v.cpe_id
		LEFT JOIN LATERAL (SELECT x.cuenta, x.anexo_codigo, x.tipo_doc, x.num_doc FROM comprobante_lineas x JOIN comprobantes k ON k.id = x.comprobante_id
			WHERE x.comprobante_id = c.comprobante_id AND k.estado = 'V' ORDER BY x.secuencia LIMIT 1) l ON true
		WHERE v.turno_id=$1 AND p.cobranza_id IS NULL ORDER BY v.id`, turno)
	if err != nil {
		return 0, 0, err
	}
	var pend []pagoPendiente
	for rows.Next() {
		var p pagoPendiente
		if err := rows.Scan(&p.venta, &p.medio, &p.importe, &p.fecha, &p.cuenta, &p.anexo, &p.tipoDoc, &p.numDoc); err != nil {
			rows.Close()
			return 0, 0, err
		}
		pend = append(pend, p)
	}
	rows.Close()
	// a receipt per means of payment and day
	type clave struct {
		medio string
		fecha time.Time
	}
	grupos := map[clave][]pagoPendiente{}
	var orden []clave
	sinAsiento := map[int64]bool{}
	for _, p := range pend {
		if p.cuenta == "" {
			sinAsiento[p.venta] = true
			continue
		}
		k := clave{p.medio, p.fecha}
		if _, ok := grupos[k]; !ok {
			orden = append(orden, k)
		}
		grupos[k] = append(grupos[k], p)
	}
	for _, k := range orden {
		cuenta, anexo := cuentas[k.medio][0], cuentas[k.medio][1]
		if cuenta == "" {
			return recibos, len(sinAsiento), contab.ValidationError{"indique la cuenta de " + strings.ToLower(NombreMedio[k.medio]) +
				" en la configuración del punto de venta"}
		}
		if anexo == "" {
			// the anexo last used with the account
			s.pool.QueryRow(ctx, `SELECT anexo_codigo FROM comprobante_lineas WHERE empresa_id=$1 AND cuenta=$2 AND anexo_codigo <> ''
				ORDER BY comprobante_id DESC LIMIT 1`, empresa, cuenta).Scan(&anexo)
		}
		c := crm.Cobranza{Fecha: k.fecha, Moneda: "MN", CuentaCaja: cuenta, AnexoCaja: anexo,
			Referencia: fmt.Sprintf("Caja %s · turno %d · %s", cajaCodigo, turno, strings.ToLower(NombreMedio[k.medio]))}
		for _, p := range grupos[k] {
			c.Lineas = append(c.Lineas, crm.CobroLinea{Cuenta: p.cuenta, Anexo: p.anexo, TipoDoc: p.tipoDoc, NumDoc: p.numDoc, Importe: p.importe})
		}
		id, _, err := s.crm.Cobrar(ctx, empresa, usuario, c)
		if err != nil {
			return recibos, len(sinAsiento), err
		}
		recibos++
		for _, p := range grupos[k] {
			if _, err := s.pool.Exec(ctx, `UPDATE pos_pagos SET cobranza_id=$3 WHERE venta_id=$1 AND medio=$2`, p.venta, p.medio, id); err != nil {
				return recibos, len(sinAsiento), err
			}
		}
	}
	return recibos, len(sinAsiento), nil
}

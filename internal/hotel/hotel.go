// Package hotel runs a lodging establishment: room types and rooms, rates
// by season, bookings with their availability, the stays with their guests
// and folio, and the check-out. What is charged is invoiced through sales
// orders and vouchers, and charged at a till of the point of sale, as the
// rest of the ERP does.
package hotel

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
	"contabb/internal/pos"
)

type Service struct {
	pool *pgxpool.Pool
	fac  *facturacion.Service // the folio's lines are sales orders
	pos  *pos.Service         // deposits and check-outs are charged at the reception till
}

func New(pool *pgxpool.Pool, fac *facturacion.Service, ps *pos.Service) *Service {
	return &Service{pool: pool, fac: fac, pos: ps}
}

var peru = time.FixedZone("PET", -5*3600)

// Hoy is today's date in Peru.
func Hoy() time.Time {
	t := time.Now().In(peru)
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

// ---- configuración ----

// Config is a company's hotel setup.
type Config struct {
	HoraCheckin, HoraCheckout string
	ProductoAlojamiento       string   // the service the nights are invoiced with
	DiasTentativa             int      // a tentative booking lapses after these days unless confirmed
	CajaID                    int      // the till where deposits and check-outs are charged
	ProductoAnticipo          string   // the service a deposit's voucher is issued with
	ProductoPenalidad         string   // the service a cancelled booking's penalty is invoiced with
	EdadNinoDesde             int      // a minor this old (whole years) is a child; younger, an infant
	EdadAdultoDesde           int      // from this age a guest is an adult
	InfanteAforo              bool     // an infant takes a place of the room's capacity
	Politica                  Politica // of the rack rate
}

func (s *Service) Config(ctx context.Context, empresa int) (Config, error) {
	c := Config{HoraCheckin: "14:00", HoraCheckout: "12:00", DiasTentativa: 2, EdadNinoDesde: 3, EdadAdultoDesde: 12,
		Politica: Politica{PenalidadTipo: "noches", Penalidad: 100}}
	p := &c.Politica
	err := s.pool.QueryRow(ctx, `SELECT hora_checkin, hora_checkout, producto_alojamiento, dias_tentativa, COALESCE(caja_id, 0), producto_anticipo,
			producto_penalidad, edad_nino_desde, edad_adulto_desde, infante_aforo, dias_cancelacion, penalidad_tipo, penalidad, adelanto_porcentaje
		FROM hot_config WHERE empresa_id=$1`, empresa).Scan(&c.HoraCheckin, &c.HoraCheckout, &c.ProductoAlojamiento, &c.DiasTentativa, &c.CajaID,
		&c.ProductoAnticipo, &c.ProductoPenalidad, &c.EdadNinoDesde, &c.EdadAdultoDesde, &c.InfanteAforo, &p.DiasCancelacion, &p.PenalidadTipo,
		&p.Penalidad, &p.AdelantoPorcentaje)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, nil
	}
	return c, err
}

func horaValida(h string) bool {
	_, err := time.Parse("15:04", h)
	return err == nil
}

func (s *Service) GuardarConfig(ctx context.Context, empresa int, c Config) error {
	c.HoraCheckin, c.HoraCheckout = strings.TrimSpace(c.HoraCheckin), strings.TrimSpace(c.HoraCheckout)
	c.ProductoAlojamiento = strings.ToUpper(strings.TrimSpace(c.ProductoAlojamiento))
	c.ProductoAnticipo = strings.ToUpper(strings.TrimSpace(c.ProductoAnticipo))
	c.ProductoPenalidad = strings.ToUpper(strings.TrimSpace(c.ProductoPenalidad))
	c.Politica.NoReembolsable = false
	errs := c.Politica.normalizar()
	if !horaValida(c.HoraCheckin) || !horaValida(c.HoraCheckout) {
		errs = append(errs, "las horas de check-in y check-out van como 14:00")
	}
	if c.DiasTentativa < 0 {
		errs = append(errs, "los días de una reserva tentativa no pueden ser negativos")
	}
	if c.EdadNinoDesde == 0 && c.EdadAdultoDesde == 0 {
		c.EdadNinoDesde, c.EdadAdultoDesde = 3, 12
	}
	if c.EdadNinoDesde < 0 || c.EdadAdultoDesde <= c.EdadNinoDesde || c.EdadAdultoDesde > 18 {
		errs = append(errs, "la edad de niño debe ser menor que la de adulto, y la de adulto no mayor de 18")
	}
	if m := s.servicio(ctx, empresa, c.ProductoAlojamiento); m != "" {
		errs = append(errs, m)
	}
	if m := s.productoAnticipo(ctx, empresa, c.ProductoAnticipo); c.ProductoAnticipo != "" && m != "" {
		errs = append(errs, m)
	}
	if m := s.productoPenalidad(ctx, empresa, c.ProductoPenalidad); c.ProductoPenalidad != "" && m != "" {
		errs = append(errs, m)
	}
	if c.CajaID != 0 {
		if k, err := s.pos.Caja(ctx, empresa, c.CajaID); err != nil || !k.Activo {
			errs = append(errs, "la caja de la recepción no existe o no está activa")
		}
	}
	if len(errs) > 0 {
		return errs
	}
	var caja *int
	if c.CajaID != 0 {
		caja = &c.CajaID
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO hot_config (empresa_id, hora_checkin, hora_checkout, producto_alojamiento, dias_tentativa, caja_id,
			producto_anticipo, producto_penalidad, edad_nino_desde, edad_adulto_desde, infante_aforo, dias_cancelacion, penalidad_tipo, penalidad,
			adelanto_porcentaje)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)
		ON CONFLICT (empresa_id) DO UPDATE SET hora_checkin=EXCLUDED.hora_checkin, hora_checkout=EXCLUDED.hora_checkout,
			producto_alojamiento=EXCLUDED.producto_alojamiento, dias_tentativa=EXCLUDED.dias_tentativa, caja_id=EXCLUDED.caja_id,
			producto_anticipo=EXCLUDED.producto_anticipo, producto_penalidad=EXCLUDED.producto_penalidad,
			edad_nino_desde=EXCLUDED.edad_nino_desde, edad_adulto_desde=EXCLUDED.edad_adulto_desde, infante_aforo=EXCLUDED.infante_aforo,
			dias_cancelacion=EXCLUDED.dias_cancelacion, penalidad_tipo=EXCLUDED.penalidad_tipo, penalidad=EXCLUDED.penalidad,
			adelanto_porcentaje=EXCLUDED.adelanto_porcentaje`,
		empresa, c.HoraCheckin, c.HoraCheckout, c.ProductoAlojamiento, c.DiasTentativa, caja, c.ProductoAnticipo, c.ProductoPenalidad,
		c.EdadNinoDesde, c.EdadAdultoDesde, c.InfanteAforo, c.Politica.DiasCancelacion, c.Politica.PenalidadTipo, c.Politica.Penalidad,
		c.Politica.AdelantoPorcentaje)
	return err
}

// productoAnticipo checks the service deposits are invoiced with: active,
// taxed with IGV and posted to the advances account of the invoicing setup,
// so its voucher credits 122 and the check-out's deducts it from there.
func (s *Service) productoAnticipo(ctx context.Context, empresa int, codigo string) string {
	if codigo == "" {
		return "indique el producto de anticipo en la configuración del hotel: los adelantos salen con su comprobante"
	}
	var tipo, cuenta string
	var tipoIGV int
	var activo bool
	if err := s.pool.QueryRow(ctx, `SELECT tipo, tipo_igv, cuenta_ventas, activo FROM productos WHERE empresa_id=$1 AND codigo=$2`,
		empresa, codigo).Scan(&tipo, &tipoIGV, &cuenta, &activo); err != nil {
		return "el producto de anticipo " + codigo + " no existe"
	}
	if tipo != "S" || !activo || tipoIGV != 1 {
		return "el producto de anticipo debe ser un servicio activo gravado con el IGV: " + codigo + " no lo es"
	}
	fc, err := s.fac.Config(ctx, empresa)
	if err != nil || fc.CtaAnticipos == "" {
		return "indique la cuenta de anticipos (122) en Facturación → Configuración"
	}
	if cuenta != fc.CtaAnticipos {
		return fmt.Sprintf("la cuenta de ventas del producto de anticipo %s debe ser la de anticipos de la facturación (%s), no %q", codigo,
			fc.CtaAnticipos, cuenta)
	}
	return ""
}

// servicio checks the lodging service of the catalogue, when given.
func (s *Service) servicio(ctx context.Context, empresa int, codigo string) string {
	if codigo == "" {
		return ""
	}
	var tipo string
	var activo bool
	if err := s.pool.QueryRow(ctx, `SELECT tipo, activo FROM productos WHERE empresa_id=$1 AND codigo=$2`, empresa, codigo).Scan(&tipo, &activo); err != nil {
		return "el producto " + codigo + " no existe"
	}
	if tipo != "S" || !activo {
		return "el alojamiento se factura con un servicio activo del catálogo: " + codigo + " no lo es"
	}
	return ""
}

// ---- tipos de habitación ----

// Tipo is a room type: who fits and its rack rate.
type Tipo struct {
	ID                                                        int
	Codigo, Descripcion                                       string
	Adultos, Ninos                                            int
	Camas                                                     string
	Precio                                                    money.Amount // rack rate per night, with IGV
	Producto                                                  string       // its own lodging service; empty: the setup's
	Categoria                                                 string       // its class in MINCETUR's monthly statistics: simple, doble, suite, triple, bungalo, otra
	SinBano                                                   bool         // its rooms have no bathroom of their own
	Plazas                                                    int          // beds for one person (a double bed counts two)
	MaxAdicionales                                            int          // extra beds over the base occupancy (Adultos and Ninos)
	AforoMaximo                                               int          // most people it takes; 0: base and extras
	MaxInfantes                                               int          // cots
	PrecioAdultoAdicional, PrecioNinoAdicional, PrecioInfante money.Amount // per night, with IGV
	Activo                                                    bool
	Habitaciones                                              int
}

// Categorias are the classes of room of MINCETUR's monthly statistics
// (form T-1).
var Categorias = []struct{ Codigo, Nombre string }{{"simple", "Individuales o simples"}, {"doble", "Dobles y matrimoniales"},
	{"suite", "Suites"}, {"triple", "Triples"}, {"bungalo", "Bungalós"}, {"otra", "Otras"}}

// NombreCategoria names a class of room.
var NombreCategoria = func() map[string]string {
	m := map[string]string{}
	for _, c := range Categorias {
		m[c.Codigo] = c.Nombre
	}
	return m
}()

func (s *Service) Tipos(ctx context.Context, empresa int, soloActivos bool) ([]Tipo, error) {
	rows, err := s.pool.Query(ctx, `SELECT t.id, t.codigo, t.descripcion, t.adultos, t.ninos, t.camas, t.precio, t.producto, t.categoria, NOT t.con_bano,
			t.plazas, t.max_adicionales, t.aforo_maximo, t.max_infantes, t.precio_adulto_adicional, t.precio_nino_adicional, t.precio_infante, t.activo,
			(SELECT count(*) FROM hot_habitaciones h WHERE h.tipo_id = t.id AND h.activo)::int
		FROM hot_tipos t WHERE t.empresa_id=$1 AND (t.activo OR NOT $2) ORDER BY t.codigo`, empresa, soloActivos)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Tipo])
}

// GuardarTipo creates a type (ID 0, or a code not used yet) or changes one.
func (s *Service) GuardarTipo(ctx context.Context, empresa int, t Tipo) error {
	t.Codigo, t.Descripcion, t.Camas = strings.ToUpper(strings.TrimSpace(t.Codigo)), strings.TrimSpace(t.Descripcion), strings.TrimSpace(t.Camas)
	t.Producto = strings.ToUpper(strings.TrimSpace(t.Producto))
	var errs contab.ValidationError
	if t.Codigo == "" || t.Descripcion == "" {
		errs = append(errs, "indique el código y la descripción del tipo de habitación")
	}
	if t.Adultos < 1 || t.Ninos < 0 {
		errs = append(errs, "el tipo admite al menos un adulto")
	}
	if t.Precio < 0 {
		errs = append(errs, "la tarifa no puede ser negativa")
	}
	if t.Categoria == "" {
		t.Categoria = "doble"
	}
	if NombreCategoria[t.Categoria] == "" {
		errs = append(errs, "elija la clase de habitación de la estadística de MINCETUR")
	}
	if t.Plazas <= 0 {
		t.Plazas = t.Adultos + t.Ninos
	}
	if t.MaxAdicionales < 0 || t.AforoMaximo < 0 || t.MaxInfantes < 0 || t.PrecioAdultoAdicional < 0 || t.PrecioNinoAdicional < 0 || t.PrecioInfante < 0 {
		errs = append(errs, "los adicionales, el aforo, las cunas y sus precios no pueden ser negativos")
	}
	if t.AforoMaximo != 0 && t.AforoMaximo < t.Adultos+t.Ninos {
		errs = append(errs, "el aforo máximo no puede ser menor que la ocupación base")
	}
	if m := s.servicio(ctx, empresa, t.Producto); m != "" {
		errs = append(errs, m)
	}
	if len(errs) > 0 {
		return errs
	}
	var err error
	if t.ID == 0 {
		_, err = s.pool.Exec(ctx, `INSERT INTO hot_tipos (empresa_id, codigo, descripcion, adultos, ninos, camas, precio, producto, activo,
				categoria, con_bano, plazas, max_adicionales, aforo_maximo, max_infantes, precio_adulto_adicional, precio_nino_adicional, precio_infante)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18)
			ON CONFLICT (empresa_id, codigo) DO UPDATE SET descripcion=EXCLUDED.descripcion, adultos=EXCLUDED.adultos, ninos=EXCLUDED.ninos,
				camas=EXCLUDED.camas, precio=EXCLUDED.precio, producto=EXCLUDED.producto, activo=EXCLUDED.activo, categoria=EXCLUDED.categoria,
				con_bano=EXCLUDED.con_bano, plazas=EXCLUDED.plazas, max_adicionales=EXCLUDED.max_adicionales, aforo_maximo=EXCLUDED.aforo_maximo,
				max_infantes=EXCLUDED.max_infantes, precio_adulto_adicional=EXCLUDED.precio_adulto_adicional,
				precio_nino_adicional=EXCLUDED.precio_nino_adicional, precio_infante=EXCLUDED.precio_infante`,
			empresa, t.Codigo, t.Descripcion, t.Adultos, t.Ninos, t.Camas, t.Precio, t.Producto, t.Activo, t.Categoria, !t.SinBano, t.Plazas,
			t.MaxAdicionales, t.AforoMaximo, t.MaxInfantes, t.PrecioAdultoAdicional, t.PrecioNinoAdicional, t.PrecioInfante)
	} else {
		_, err = s.pool.Exec(ctx, `UPDATE hot_tipos SET codigo=$3, descripcion=$4, adultos=$5, ninos=$6, camas=$7, precio=$8, producto=$9, activo=$10,
				categoria=$11, con_bano=$12, plazas=$13, max_adicionales=$14, aforo_maximo=$15, max_infantes=$16, precio_adulto_adicional=$17,
				precio_nino_adicional=$18, precio_infante=$19
			WHERE id=$1 AND empresa_id=$2`, t.ID, empresa, t.Codigo, t.Descripcion, t.Adultos, t.Ninos, t.Camas, t.Precio, t.Producto, t.Activo,
			t.Categoria, !t.SinBano, t.Plazas, t.MaxAdicionales, t.AforoMaximo, t.MaxInfantes, t.PrecioAdultoAdicional, t.PrecioNinoAdicional,
			t.PrecioInfante)
	}
	if err != nil && strings.Contains(err.Error(), "hot_tipos_empresa_id_codigo_key") {
		return contab.ValidationError{"ya hay un tipo con el código " + t.Codigo}
	}
	return err
}

// ---- habitaciones ----

// Habitacion is a room, with its cleaning state and an out-of-order block.
type Habitacion struct {
	ID                         int
	Numero, Piso               string
	TipoID                     int
	Tipo                       string // the type's code
	EstadoLimpieza             string
	BloqueoDesde, BloqueoHasta *time.Time
	BloqueoMotivo              string
	Activo                     bool
}

// Bloqueada tells whether the room is out of order on a date.
func (h Habitacion) Bloqueada(d time.Time) bool {
	return h.BloqueoDesde != nil && h.BloqueoHasta != nil && !d.Before(*h.BloqueoDesde) && !d.After(*h.BloqueoHasta)
}

const habitacionSelect = `SELECT h.id, h.numero, h.piso, h.tipo_id, t.codigo, h.estado_limpieza, h.bloqueo_desde, h.bloqueo_hasta, h.bloqueo_motivo,
		h.activo
	FROM hot_habitaciones h JOIN hot_tipos t ON t.id = h.tipo_id`

// Habitaciones lists the rooms by type and number.
func (s *Service) Habitaciones(ctx context.Context, empresa int, soloActivas bool) ([]Habitacion, error) {
	rows, err := s.pool.Query(ctx, habitacionSelect+` WHERE h.empresa_id=$1 AND (h.activo OR NOT $2) ORDER BY t.codigo, h.piso, h.numero`,
		empresa, soloActivas)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Habitacion])
}

// GuardarHabitacion creates a room (ID 0, or a number not used yet) or
// changes one.
func (s *Service) GuardarHabitacion(ctx context.Context, empresa int, h Habitacion) error {
	h.Numero, h.Piso, h.BloqueoMotivo = strings.ToUpper(strings.TrimSpace(h.Numero)), strings.TrimSpace(h.Piso), strings.TrimSpace(h.BloqueoMotivo)
	var errs contab.ValidationError
	if h.Numero == "" {
		errs = append(errs, "indique el número de la habitación")
	}
	var ok bool
	s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM hot_tipos WHERE id=$1 AND empresa_id=$2)`, h.TipoID, empresa).Scan(&ok)
	if !ok {
		errs = append(errs, "elija el tipo de habitación")
	}
	switch {
	case (h.BloqueoDesde == nil) != (h.BloqueoHasta == nil):
		errs = append(errs, "un bloqueo necesita la fecha de inicio y la de fin")
	case h.BloqueoDesde != nil && h.BloqueoHasta.Before(*h.BloqueoDesde):
		errs = append(errs, "el bloqueo termina antes de empezar")
	case h.BloqueoDesde != nil && h.BloqueoMotivo == "":
		errs = append(errs, "indique el motivo del bloqueo")
	}
	if len(errs) > 0 {
		return errs
	}
	if h.BloqueoDesde != nil {
		if r := s.reservaEnHabitacion(ctx, empresa, h.ID, *h.BloqueoDesde, h.BloqueoHasta.AddDate(0, 0, 1), 0); r != "" && h.ID != 0 {
			return contab.ValidationError{"la habitación está tomada por " + r + " en esas fechas: reasígnela antes de bloquearla"}
		}
	} else {
		h.BloqueoMotivo = ""
	}
	var err error
	if h.ID == 0 {
		_, err = s.pool.Exec(ctx, `INSERT INTO hot_habitaciones (empresa_id, numero, piso, tipo_id, bloqueo_desde, bloqueo_hasta, bloqueo_motivo, activo)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
			ON CONFLICT (empresa_id, numero) DO UPDATE SET piso=EXCLUDED.piso, tipo_id=EXCLUDED.tipo_id, bloqueo_desde=EXCLUDED.bloqueo_desde,
				bloqueo_hasta=EXCLUDED.bloqueo_hasta, bloqueo_motivo=EXCLUDED.bloqueo_motivo, activo=EXCLUDED.activo`,
			empresa, h.Numero, h.Piso, h.TipoID, h.BloqueoDesde, h.BloqueoHasta, h.BloqueoMotivo, h.Activo)
	} else {
		_, err = s.pool.Exec(ctx, `UPDATE hot_habitaciones SET numero=$3, piso=$4, tipo_id=$5, bloqueo_desde=$6, bloqueo_hasta=$7, bloqueo_motivo=$8,
			activo=$9 WHERE id=$1 AND empresa_id=$2`, h.ID, empresa, h.Numero, h.Piso, h.TipoID, h.BloqueoDesde, h.BloqueoHasta, h.BloqueoMotivo, h.Activo)
	}
	if err != nil && strings.Contains(err.Error(), "hot_habitaciones_empresa_id_numero_key") {
		return contab.ValidationError{"ya hay una habitación " + h.Numero}
	}
	return err
}

// ---- tarifas ----

// Tarifa is a rate of a room type for a season and some weekdays: of the
// rack, or of a plan (its own calendar, not derived from the rack). Its
// extras' prices replace the type's; nil keeps the type's.
type Tarifa struct {
	ID                                                        int
	TipoID                                                    int
	Tipo                                                      string
	Nombre                                                    string
	Desde, Hasta                                              time.Time
	Dias                                                      string // ISO weekdays, 1 Monday … 7 Sunday
	Precio                                                    money.Amount
	EstanciaMinima                                            int
	Activo                                                    bool
	PlanID                                                    int
	Plan                                                      string // its code; "" the rack
	PrecioAdultoAdicional, PrecioNinoAdicional, PrecioInfante *money.Amount
	Moneda                                                    string // its plan's
}

const tarifaSelect = `SELECT r.id, r.tipo_id, t.codigo, r.nombre, r.desde, r.hasta, r.dias, r.precio, r.estancia_minima, r.activo,
		COALESCE(r.plan_id, 0), COALESCE(p.codigo, ''), r.precio_adulto_adicional, r.precio_nino_adicional, r.precio_infante,
		COALESCE(p.moneda, 'PEN')
	FROM hot_tarifas r JOIN hot_tipos t ON t.id = r.tipo_id LEFT JOIN hot_planes p ON p.id = r.plan_id`

// Aplica tells whether the rate covers a night (the date it starts).
func (t Tarifa) Aplica(noche time.Time) bool {
	if !t.Activo || noche.Before(t.Desde) || noche.After(t.Hasta) {
		return false
	}
	d := int(noche.Weekday())
	if d == 0 {
		d = 7
	}
	return strings.ContainsRune(t.Dias, rune('0'+d))
}

func (s *Service) Tarifas(ctx context.Context, empresa int) ([]Tarifa, error) {
	rows, err := s.pool.Query(ctx, tarifaSelect+` WHERE r.empresa_id=$1 ORDER BY t.codigo, p.codigo NULLS FIRST, r.desde, r.nombre`, empresa)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Tarifa])
}

// GuardarTarifa creates a rate (ID 0) or changes one.
func (s *Service) GuardarTarifa(ctx context.Context, empresa int, t Tarifa) error {
	t.Nombre = strings.TrimSpace(t.Nombre)
	var dias strings.Builder
	for _, c := range "1234567" {
		if strings.ContainsRune(t.Dias, c) {
			dias.WriteRune(c)
		}
	}
	t.Dias = dias.String()
	var errs contab.ValidationError
	var ok bool
	s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM hot_tipos WHERE id=$1 AND empresa_id=$2)`, t.TipoID, empresa).Scan(&ok)
	switch {
	case !ok:
		errs = append(errs, "elija el tipo de habitación")
	case t.Nombre == "":
		errs = append(errs, "indique el nombre de la tarifa")
	case t.Desde.IsZero() || t.Hasta.IsZero() || t.Hasta.Before(t.Desde):
		errs = append(errs, "indique las fechas de la temporada, la de fin no antes que la de inicio")
	case t.Dias == "":
		errs = append(errs, "elija al menos un día de la semana")
	case t.Precio < 0:
		errs = append(errs, "el precio no puede ser negativo")
	}
	for _, p := range []*money.Amount{t.PrecioAdultoAdicional, t.PrecioNinoAdicional, t.PrecioInfante} {
		if p != nil && *p < 0 {
			errs = append(errs, "los precios de adicionales no pueden ser negativos")
			break
		}
	}
	if t.PlanID != 0 {
		s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM hot_planes WHERE id=$1 AND empresa_id=$2)`, t.PlanID, empresa).Scan(&ok)
		if !ok {
			errs = append(errs, "el plan tarifario no existe")
		}
	}
	if t.EstanciaMinima < 1 {
		t.EstanciaMinima = 1
	}
	if len(errs) > 0 {
		return errs
	}
	var err error
	if t.ID == 0 {
		_, err = s.pool.Exec(ctx, `INSERT INTO hot_tarifas (empresa_id, tipo_id, nombre, desde, hasta, dias, precio, estancia_minima, activo, plan_id,
				precio_adulto_adicional, precio_nino_adicional, precio_infante)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,NULLIF($10, 0),$11,$12,$13)`, empresa, t.TipoID, t.Nombre, t.Desde, t.Hasta, t.Dias, t.Precio,
			t.EstanciaMinima, t.Activo, t.PlanID, t.PrecioAdultoAdicional, t.PrecioNinoAdicional, t.PrecioInfante)
	} else {
		_, err = s.pool.Exec(ctx, `UPDATE hot_tarifas SET tipo_id=$3, nombre=$4, desde=$5, hasta=$6, dias=$7, precio=$8, estancia_minima=$9, activo=$10,
				plan_id=NULLIF($11, 0), precio_adulto_adicional=$12, precio_nino_adicional=$13, precio_infante=$14
			WHERE id=$1 AND empresa_id=$2`, t.ID, empresa, t.TipoID, t.Nombre, t.Desde, t.Hasta, t.Dias, t.Precio, t.EstanciaMinima, t.Activo,
			t.PlanID, t.PrecioAdultoAdicional, t.PrecioNinoAdicional, t.PrecioInfante)
	}
	return err
}

// Noche is the price of one night of a stay and the rate it comes from.
type Noche struct {
	Fecha     time.Time
	Tarifa    string       // "" for the type's rack rate
	Base      money.Amount // the room at its base occupancy
	Adicional money.Amount // the extras of the occupancy
	Ajuste    money.Amount // the plan's adjustment over the rack, or the package's share
	Descuento money.Amount // the promotions'
	Precio    money.Amount // what the night costs, with IGV: base, extras and adjustment, less the discount
}

// Cotizacion prices each night of a stay of a room type in a plan: the
// most specific season of the plan's own that covers it (the shortest; a
// tie, the cheapest) whose minimum stay the stay meets; else the rack's
// night (its most specific season, or the type's rate) with the extras,
// adjusted by the plan; less the promotions. A package adds its components
// and, with a price of its own, shares it out among them and the nights.
// Promedio is the price per night it suggests for the booking (nights and
// components).
type Cotizacion struct {
	Noches      []Noche
	Total       money.Amount
	Promedio    money.Amount
	Adicionales Adicionales
	Plan        Plan
	Paquete     *Paquete
	Componentes []ComponenteCotizado
	Promociones []PromoAplicada
	Moneda      string // the plan's: PEN or USD
}

// Pedido is what is quoted: a stay of a room type in a plan or a package,
// for some people (nil: its base occupancy), booked on a day (zero: today)
// with a promotional code. Salvo is the booking being changed, whose own
// promotions do not use their quota.
type Pedido struct {
	Tipo, Plan, Paquete int
	Llegada, Salida     time.Time
	Ocupantes           *Ocupantes
	Codigo              string
	Reservado           time.Time
	Salvo               int64
}

// Cotizar prices a stay of a room type at its base occupancy.
func (s *Service) Cotizar(ctx context.Context, empresa, tipo int, llegada, salida time.Time) (Cotizacion, error) {
	return s.CotizarOcupacion(ctx, empresa, tipo, llegada, salida, nil)
}

// CotizarOcupacion prices a stay of a room type at its rack for some people
// (nil: its base occupancy).
func (s *Service) CotizarOcupacion(ctx context.Context, empresa, tipo int, llegada, salida time.Time, o *Ocupantes) (Cotizacion, error) {
	return s.CotizarPlan(ctx, empresa, tipo, 0, llegada, salida, o)
}

// CotizarPlan prices a stay of a room type in a plan (0: the rack) for some
// people (nil: its base occupancy), booked today with no promotional code.
func (s *Service) CotizarPlan(ctx context.Context, empresa, tipo, plan int, llegada, salida time.Time, o *Ocupantes) (Cotizacion, error) {
	return s.CotizarPedido(ctx, empresa, Pedido{Tipo: tipo, Plan: plan, Llegada: llegada, Salida: salida, Ocupantes: o, Salvo: -1})
}

// CotizarPedido prices a stay: each night's rate plus the extras over the
// base, at the season's extras' prices when it has them, in its plan (the
// package's, if it has one); a package's components; and the promotions
// that hold, unless the package has a price of its own.
func (s *Service) CotizarPedido(ctx context.Context, empresa int, p Pedido) (Cotizacion, error) {
	var c Cotizacion
	tipo, plan, llegada, salida, o := p.Tipo, p.Plan, p.Llegada, p.Salida, p.Ocupantes
	if !llegada.Before(salida) {
		return c, contab.ValidationError{"la salida debe ser después de la llegada"}
	}
	t, err := s.tipo(ctx, empresa, tipo)
	if err != nil {
		return c, err
	}
	if p.Paquete != 0 {
		q, err := s.paquete(ctx, empresa, p.Paquete)
		if err != nil {
			return c, err
		}
		c.Paquete = &q
		if q.PlanID != 0 {
			plan = q.PlanID
		}
	}
	if c.Plan, err = s.plan(ctx, empresa, plan); err != nil {
		return c, err
	}
	c.Moneda = c.Plan.Moneda
	usd := c.Moneda == "USD"
	if usd && c.Paquete != nil {
		return c, contab.ValidationError{"un paquete se vende en soles: el plan " + c.Plan.Codigo + " es en dólares"}
	}
	if o != nil {
		cfg, err := s.Config(ctx, empresa)
		if err != nil {
			return c, err
		}
		if c.Adicionales, err = t.Acomodar(cfg, *o); err != nil {
			return c, err
		}
	}
	rows, err := s.pool.Query(ctx, tarifaSelect+` WHERE r.empresa_id=$1 AND r.tipo_id=$2 AND r.activo AND r.desde < $4 AND r.hasta >= $3
			AND (r.plan_id IS NULL OR r.plan_id = $5)
		ORDER BY r.hasta - r.desde, r.precio`, empresa, tipo, llegada, salida, plan)
	if err != nil {
		return c, err
	}
	tarifas, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Tarifa])
	if err != nil {
		return c, err
	}
	a := c.Adicionales
	precio := func(p *money.Amount, def money.Amount) money.Amount {
		if p != nil {
			return *p
		}
		return def
	}
	noches := int(salida.Sub(llegada).Hours() / 24)
	for d := llegada; d.Before(salida); d = d.AddDate(0, 0, 1) {
		n := Noche{Fecha: d, Base: t.Precio}
		pa, pn, pi := t.PrecioAdultoAdicional, t.PrecioNinoAdicional, t.PrecioInfante
		propia := false
		// the plan's own seasons first, then the rack's (never for a plan in
		// dollars: it is not derived from the rack, in soles)
		for _, dePlan := range []bool{true, false} {
			if dePlan && plan == 0 || !dePlan && usd {
				continue
			}
			for _, r := range tarifas {
				if (r.PlanID != 0) == dePlan && r.Aplica(d) && noches >= r.EstanciaMinima {
					n.Tarifa, n.Base = r.Nombre, r.Precio
					pa, pn, pi = precio(r.PrecioAdultoAdicional, pa), precio(r.PrecioNinoAdicional, pn), precio(r.PrecioInfante, pi)
					propia = dePlan
					break
				}
			}
			if n.Tarifa != "" {
				break
			}
		}
		if usd {
			if !propia {
				return c, contab.ValidationError{"el plan " + c.Plan.Codigo + " (en dólares) no tiene tarifa para la noche del " + fecha(d) +
					": créele una temporada"}
			}
			// the type's extras are in soles: a season in dollars brings its own
			// (a free infant needs none)
			r := temporadaDe(tarifas, d, noches, plan)
			if a.Adultos > 0 && r.PrecioAdultoAdicional == nil || a.Ninos > 0 && r.PrecioNinoAdicional == nil ||
				a.Infantes > 0 && r.PrecioInfante == nil && t.PrecioInfante != 0 {
				return c, contab.ValidationError{"la temporada " + n.Tarifa + " del plan " + c.Plan.Codigo +
					" (en dólares) no tiene el precio en dólares de los adicionales"}
			}
			if a.Infantes > 0 && r.PrecioInfante == nil {
				pi = 0
			}
		}
		n.Adicional = money.Amount(a.Adultos)*pa + money.Amount(a.Ninos)*pn + money.Amount(a.Infantes)*pi
		if plan != 0 && !propia {
			n.Ajuste = c.Plan.Ajuste(n.Base + n.Adicional)
		}
		n.Precio = n.Base + n.Adicional + n.Ajuste
		c.Noches = append(c.Noches, n)
	}
	fijo := false
	if q := c.Paquete; q != nil {
		gente := Ocupantes{Adultos: t.Adultos, Ninos: t.Ninos}
		if o != nil {
			gente = *o
		}
		if c.Componentes, err = s.componentes(ctx, empresa, *q, llegada, salida, gente); err != nil {
			return c, err
		}
		if q.PrecioNoche != nil {
			fijo = true
			repartir(*q.PrecioNoche*money.Amount(noches), c.Noches, c.Componentes)
			for i := range c.Noches {
				n := &c.Noches[i]
				n.Precio = n.Base + n.Adicional + n.Ajuste
			}
		}
	}
	if !fijo {
		reservado := p.Reservado
		if reservado.IsZero() {
			reservado = Hoy()
		}
		promos, err := s.promociones(ctx, empresa, true, p.Salvo)
		if err != nil {
			return c, err
		}
		var valen []Promocion
		for _, x := range promos {
			if x.Aplica(tipo, plan, llegada, salida, reservado, p.Codigo) {
				valen = append(valen, x)
			}
		}
		c.Promociones = aplicarPromociones(c.Noches, valen)
	}
	for _, n := range c.Noches {
		c.Total += n.Precio
	}
	for _, x := range c.Componentes {
		c.Total += x.Importe
	}
	c.Promedio = money.Amount((int64(c.Total) + int64(noches)/2) / int64(noches))
	return c, nil
}

// temporadaDe is the season of a plan that prices a night, or nil.
func temporadaDe(tarifas []Tarifa, d time.Time, noches, plan int) *Tarifa {
	for i, r := range tarifas {
		if r.PlanID == plan && r.Aplica(d) && noches >= r.EstanciaMinima {
			return &tarifas[i]
		}
	}
	return nil
}

// tipo reads a room type.
func (s *Service) tipo(ctx context.Context, empresa, id int) (Tipo, error) {
	tipos, err := s.Tipos(ctx, empresa, false)
	if err != nil {
		return Tipo{}, err
	}
	for _, t := range tipos {
		if t.ID == id {
			return t, nil
		}
	}
	return Tipo{}, contab.ValidationError{"elija el tipo de habitación"}
}

// fecha writes a date as the screens show it.
func fecha(t time.Time) string { return t.Format("02/01/2006") }

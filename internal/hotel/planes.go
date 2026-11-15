package hotel

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"contabb/internal/contab"
	"contabb/internal/money"
)

// ---- políticas de cancelación ----

// Politica is what cancelling costs and what confirming asks: free
// cancellation until DiasCancelacion days before the arrival (never, when
// not refundable), then the penalty: a percentage of the stay or some
// nights. Percentages and nights are kept in hundredths (10.00 % -> 1000).
type Politica struct {
	DiasCancelacion    int
	NoReembolsable     bool
	PenalidadTipo      string       // "porcentaje" or "noches"
	Penalidad          money.Amount // percentage or nights, in hundredths
	AdelantoPorcentaje money.Amount // of the stay, to confirm the booking; in hundredths
}

// pctDe is a percentage (in hundredths) of an amount, to the cent.
func pctDe(a, pct money.Amount) money.Amount {
	n := int64(a) * int64(pct)
	if n < 0 {
		return -money.Amount((-n + 5000) / 10000)
	}
	return money.Amount((n + 5000) / 10000)
}

func (p *Politica) normalizar() contab.ValidationError {
	var errs contab.ValidationError
	if p.PenalidadTipo == "" {
		p.PenalidadTipo = "noches"
	}
	if p.PenalidadTipo != "noches" && p.PenalidadTipo != "porcentaje" {
		errs = append(errs, "la penalidad va en noches o en porcentaje de la estadía")
	}
	if p.DiasCancelacion < 0 || p.Penalidad < 0 {
		errs = append(errs, "los días de cancelación y la penalidad no pueden ser negativos")
	}
	if p.PenalidadTipo == "porcentaje" && p.Penalidad > 10000 {
		errs = append(errs, "la penalidad no puede pasar del 100 % de la estadía")
	}
	if p.AdelantoPorcentaje < 0 || p.AdelantoPorcentaje > 10000 {
		errs = append(errs, "el adelanto va de 0 % a 100 % de la estadía")
	}
	return errs
}

// Texto writes the policy as the booking shows it.
func (p Politica) Texto() string {
	var pen string
	switch {
	case p.Penalidad == 0:
		pen = "sin penalidad"
	case p.PenalidadTipo == "porcentaje":
		pen = "penalidad del " + entero(p.Penalidad) + " % de la estadía"
	case p.Penalidad == 100:
		pen = "penalidad de 1 noche"
	default:
		pen = "penalidad de " + entero(p.Penalidad) + " noches"
	}
	var t string
	switch {
	case p.NoReembolsable:
		t = "No reembolsable: " + pen
	case p.DiasCancelacion == 0:
		t = "Cancelación gratuita hasta la llegada; sin presentarse, " + pen
	default:
		t = fmt.Sprintf("Cancelación gratuita hasta %d días antes de la llegada; luego, %s", p.DiasCancelacion, pen)
	}
	if p.AdelantoPorcentaje > 0 {
		t += "; adelanto del " + entero(p.AdelantoPorcentaje) + " % para confirmar"
	}
	return t
}

// entero writes a number kept in hundredths without its decimals when it
// is whole (10.00 -> "10").
func entero(a money.Amount) string { return strings.TrimSuffix(a.Display(), ".00") }

// PenalidadPara is the penalty of a room cancelled diasAntes days before
// its arrival (noShow: it did not come), at precio per night for noches.
func (p Politica) PenalidadPara(precio money.Amount, noches, diasAntes int, noShow bool) money.Amount {
	if !p.NoReembolsable && !noShow && diasAntes >= p.DiasCancelacion {
		return 0
	}
	total := precio * money.Amount(noches)
	var pen money.Amount
	if p.PenalidadTipo == "porcentaje" {
		pen = pctDe(total, p.Penalidad)
	} else {
		pen = pctDe(precio, p.Penalidad*100)
	}
	return min(pen, total)
}

// Adelanto is the deposit the policy asks to confirm a stay of that total.
func (p Politica) Adelanto(total money.Amount) money.Amount {
	return pctDe(total, p.AdelantoPorcentaje)
}

// ---- planes tarifarios ----

// Plan is a rate plan over the rack: each night's rack price (base and
// extras, with IGV) plus or minus a percentage and an amount, unless the
// plan has seasons of its own; with its cancellation policy and deposit. A
// plan in dollars is priced only by its own seasons, in dollars, and is
// never derived from the rack, in soles.
type Plan struct {
	ID               int
	Codigo, Nombre   string
	Moneda           string       // PEN or USD
	AjustePorcentaje money.Amount // in hundredths: -10.00 % -> -1000
	AjusteImporte    money.Amount // per night, with IGV
	Incluye          string
	Politica
	Activo bool
	Web    bool // sold on the public booking page
}

// Ajuste is what the plan adds to (or takes from) a night of the rack at
// precio, to the cent; a night never goes below zero.
func (p Plan) Ajuste(precio money.Amount) money.Amount {
	a := pctDe(precio, p.AjustePorcentaje) + p.AjusteImporte
	return max(a, -precio)
}

// Derivacion writes how the plan derives from the rack.
func (p Plan) Derivacion() string {
	var partes []string
	if p.AjustePorcentaje != 0 {
		partes = append(partes, strings.TrimSuffix(fmt.Sprintf("%+.2f", float64(p.AjustePorcentaje)/100), ".00")+" %")
	}
	if p.AjusteImporte != 0 {
		partes = append(partes, fmt.Sprintf("%+.2f por noche", float64(p.AjusteImporte)/100))
	}
	if len(partes) == 0 {
		return "como el rack"
	}
	return strings.Join(partes, " y ")
}

const planSelect = `SELECT id, codigo, nombre, moneda, ajuste_porcentaje, ajuste_importe, incluye, dias_cancelacion, no_reembolsable, penalidad_tipo, penalidad,
		adelanto_porcentaje, activo, web
	FROM hot_planes`

func scanPlan(row pgx.CollectableRow) (Plan, error) {
	var p Plan
	return p, row.Scan(&p.ID, &p.Codigo, &p.Nombre, &p.Moneda, &p.AjustePorcentaje, &p.AjusteImporte, &p.Incluye, &p.DiasCancelacion, &p.NoReembolsable,
		&p.PenalidadTipo, &p.Penalidad, &p.AdelantoPorcentaje, &p.Activo, &p.Web)
}

func (s *Service) Planes(ctx context.Context, empresa int, soloActivos bool) ([]Plan, error) {
	rows, err := s.pool.Query(ctx, planSelect+` WHERE empresa_id=$1 AND (activo OR NOT $2) ORDER BY codigo`, empresa, soloActivos)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanPlan)
}

// plan reads a plan; 0 is the rack, with the setup's policy.
func (s *Service) plan(ctx context.Context, empresa, id int) (Plan, error) {
	if id == 0 {
		cfg, err := s.Config(ctx, empresa)
		return Plan{Nombre: "Rack", Moneda: "PEN", Politica: cfg.Politica, Activo: true}, err
	}
	rows, err := s.pool.Query(ctx, planSelect+` WHERE id=$1 AND empresa_id=$2`, id, empresa)
	if err != nil {
		return Plan{}, err
	}
	p, err := pgx.CollectExactlyOneRow(rows, scanPlan)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, contab.ValidationError{"el plan tarifario no existe"}
	}
	return p, err
}

// GuardarPlan creates a plan (a code not used yet) or changes the one of
// that code.
func (s *Service) GuardarPlan(ctx context.Context, empresa int, p Plan) error {
	p.Codigo, p.Nombre, p.Incluye = strings.ToUpper(strings.TrimSpace(p.Codigo)), strings.TrimSpace(p.Nombre), strings.TrimSpace(p.Incluye)
	errs := p.Politica.normalizar()
	if p.Codigo == "" || p.Nombre == "" {
		errs = append(errs, "indique el código y el nombre del plan")
	}
	if p.AjustePorcentaje < -10000 {
		errs = append(errs, "el plan no puede bajar más del 100 % del rack")
	}
	if p.Moneda == "" {
		p.Moneda = "PEN"
	}
	switch {
	case SimboloMoneda[p.Moneda] == "":
		errs = append(errs, "el plan va en soles o en dólares")
	case p.Moneda == "USD" && (p.AjustePorcentaje != 0 || p.AjusteImporte != 0):
		errs = append(errs, "un plan en dólares no se deriva del rack (en soles): deje el ajuste en blanco y créele sus temporadas en dólares")
	}
	// its seasons are in its currency: it changes only while it has none
	var antes string
	var temporadas bool
	s.pool.QueryRow(ctx, `SELECT p.moneda, EXISTS (SELECT 1 FROM hot_tarifas r WHERE r.plan_id = p.id) FROM hot_planes p
		WHERE p.empresa_id=$1 AND p.codigo=$2`, empresa, p.Codigo).Scan(&antes, &temporadas)
	if antes != "" && antes != p.Moneda && temporadas {
		errs = append(errs, "el plan "+p.Codigo+" tiene temporadas en "+SimboloMoneda[antes]+": no cambia de moneda")
	}
	if len(errs) > 0 {
		return errs
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO hot_planes (empresa_id, codigo, nombre, ajuste_porcentaje, ajuste_importe, incluye, dias_cancelacion,
			no_reembolsable, penalidad_tipo, penalidad, adelanto_porcentaje, activo, moneda, web)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)
		ON CONFLICT (empresa_id, codigo) DO UPDATE SET nombre=EXCLUDED.nombre, moneda=EXCLUDED.moneda, ajuste_porcentaje=EXCLUDED.ajuste_porcentaje,
			ajuste_importe=EXCLUDED.ajuste_importe, incluye=EXCLUDED.incluye, dias_cancelacion=EXCLUDED.dias_cancelacion,
			no_reembolsable=EXCLUDED.no_reembolsable, penalidad_tipo=EXCLUDED.penalidad_tipo, penalidad=EXCLUDED.penalidad,
			adelanto_porcentaje=EXCLUDED.adelanto_porcentaje, activo=EXCLUDED.activo, web=EXCLUDED.web`,
		empresa, p.Codigo, p.Nombre, p.AjustePorcentaje, p.AjusteImporte, p.Incluye, p.DiasCancelacion, p.NoReembolsable, p.PenalidadTipo,
		p.Penalidad, p.AdelantoPorcentaje, p.Activo, p.Moneda, p.Web)
	return err
}

// ---- restricciones de venta ----

// Restriccion closes some days of a room type (TipoID 0: all) to sales,
// to arrivals or to departures, or bounds the stay of an arrival on them.
type Restriccion struct {
	ID                             int
	TipoID                         int
	Tipo                           string // its code; "" all
	Desde, Hasta                   time.Time
	Cerrado, CerradoLlegada        bool
	CerradoSalida                  bool
	EstanciaMinima, EstanciaMaxima int // 0: none
	Motivo                         string
}

// Cubre tells whether the restriction holds on a day.
func (r Restriccion) Cubre(d time.Time) bool { return !d.Before(r.Desde) && !d.After(r.Hasta) }

func (s *Service) Restricciones(ctx context.Context, empresa int) ([]Restriccion, error) {
	rows, err := s.pool.Query(ctx, `SELECT r.id, COALESCE(r.tipo_id, 0), COALESCE(t.codigo, ''), r.desde, r.hasta, r.cerrado, r.cerrado_llegada,
			r.cerrado_salida, r.estancia_minima, r.estancia_maxima, r.motivo
		FROM hot_restricciones r LEFT JOIN hot_tipos t ON t.id = r.tipo_id WHERE r.empresa_id=$1 ORDER BY r.desde, t.codigo NULLS FIRST`, empresa)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Restriccion])
}

func (s *Service) GuardarRestriccion(ctx context.Context, empresa int, r Restriccion) error {
	r.Motivo = strings.TrimSpace(r.Motivo)
	var errs contab.ValidationError
	if r.Desde.IsZero() || r.Hasta.IsZero() || r.Hasta.Before(r.Desde) {
		errs = append(errs, "indique las fechas de la restricción, la de fin no antes que la de inicio")
	}
	if !r.Cerrado && !r.CerradoLlegada && !r.CerradoSalida && r.EstanciaMinima == 0 && r.EstanciaMaxima == 0 {
		errs = append(errs, "elija qué se restringe: la venta, la llegada, la salida o la estancia")
	}
	if r.EstanciaMinima < 0 || r.EstanciaMaxima < 0 || r.EstanciaMaxima != 0 && r.EstanciaMaxima < r.EstanciaMinima {
		errs = append(errs, "la estancia máxima no puede ser menor que la mínima")
	}
	if r.TipoID != 0 {
		var ok bool
		s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM hot_tipos WHERE id=$1 AND empresa_id=$2)`, r.TipoID, empresa).Scan(&ok)
		if !ok {
			errs = append(errs, "el tipo de habitación no existe")
		}
	}
	if len(errs) > 0 {
		return errs
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO hot_restricciones (empresa_id, tipo_id, desde, hasta, cerrado, cerrado_llegada, cerrado_salida,
			estancia_minima, estancia_maxima, motivo)
		VALUES ($1, NULLIF($2, 0), $3, $4, $5, $6, $7, $8, $9, $10)`, empresa, r.TipoID, r.Desde, r.Hasta, r.Cerrado, r.CerradoLlegada,
		r.CerradoSalida, r.EstanciaMinima, r.EstanciaMaxima, r.Motivo)
	return err
}

func (s *Service) EliminarRestriccion(ctx context.Context, empresa, id int) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM hot_restricciones WHERE id=$1 AND empresa_id=$2`, id, empresa)
	return err
}

// RevisarRestricciones tells why a stay of a room type cannot be sold: a
// night closed to sales, an arrival or a departure on a closed day, or a
// stay shorter or longer than an arrival on that day allows.
func (s *Service) RevisarRestricciones(ctx context.Context, empresa, tipo int, llegada, salida time.Time) error {
	rows, err := s.pool.Query(ctx, `SELECT r.id, COALESCE(r.tipo_id, 0), '', r.desde, r.hasta, r.cerrado, r.cerrado_llegada, r.cerrado_salida,
			r.estancia_minima, r.estancia_maxima, r.motivo
		FROM hot_restricciones r WHERE r.empresa_id=$1 AND (r.tipo_id IS NULL OR r.tipo_id = $2) AND r.desde <= $4 AND r.hasta >= $3
		ORDER BY r.desde`, empresa, tipo, llegada, salida)
	if err != nil {
		return err
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Restriccion])
	if err != nil {
		return err
	}
	motivo := func(r Restriccion) string {
		if r.Motivo == "" {
			return ""
		}
		return " (" + r.Motivo + ")"
	}
	noches := int(salida.Sub(llegada).Hours() / 24)
	var errs contab.ValidationError
	for _, r := range list {
		for d := llegada; d.Before(salida); d = d.AddDate(0, 0, 1) {
			if r.Cerrado && r.Cubre(d) {
				errs = append(errs, "cerrado a la venta la noche del "+fecha(d)+motivo(r))
				break
			}
		}
		if !r.Cubre(llegada) {
			if r.CerradoSalida && r.Cubre(salida) {
				errs = append(errs, "no se admiten salidas el "+fecha(salida)+motivo(r))
			}
			continue
		}
		switch {
		case r.CerradoLlegada:
			errs = append(errs, "no se admiten llegadas el "+fecha(llegada)+motivo(r))
		case r.EstanciaMinima > noches:
			errs = append(errs, fmt.Sprintf("una llegada el %s pide al menos %d noches%s", fecha(llegada), r.EstanciaMinima, motivo(r)))
		case r.EstanciaMaxima != 0 && noches > r.EstanciaMaxima:
			errs = append(errs, fmt.Sprintf("una llegada el %s admite hasta %d noches%s", fecha(llegada), r.EstanciaMaxima, motivo(r)))
		}
		if r.CerradoSalida && r.Cubre(salida) {
			errs = append(errs, "no se admiten salidas el "+fecha(salida)+motivo(r))
		}
	}
	if len(errs) > 0 {
		return errs
	}
	return nil
}

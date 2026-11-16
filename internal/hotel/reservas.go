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

// ---- reservas ----

// States of a booking.
const (
	Tentativa  = "tentativa"
	Confirmada = "confirmada"
	EnCasa     = "en_casa"
	Salida     = "salida"
	Cancelada  = "cancelada"
	NoShow     = "no_show"
)

var NombreEstado = map[string]string{Tentativa: "Tentativa", Confirmada: "Confirmada", EnCasa: "En casa", Salida: "Salida",
	Cancelada: "Cancelada", NoShow: "No se presentó"}

// Canales are where a booking comes from.
var Canales = []string{"directo", "telefono", "correo", "web", "agencia", "ota", "otro"}

var NombreCanal = map[string]string{"directo": "Directo", "telefono": "Teléfono", "correo": "Correo", "web": "Web", "agencia": "Agencia",
	"ota": "OTA", "otro": "Otro"}

// ocupa lists, for SQL, the states that hold rooms.
const ocupa = `('tentativa', 'confirmada', 'en_casa')`

// Reserva is a booking: a customer, the dates and the rooms it takes.
type Reserva struct {
	ID                        int64
	Numero                    int
	ClienteDoc, ClienteNombre string
	Telefono, Correo          string
	Llegada, Salida           time.Time
	Canal, Estado             string
	Observaciones, Motivo     string
	Usuario                   string
	Creado                    time.Time
	Penalidad                 money.Amount // what its policy gave when cancelled or not shown
	CodigoPromocional         string
	Moneda                    string // PEN or USD: its rooms' plans, total, deposit asked and penalty
	Calendario                string // the OTA's calendar it comes from
	Lineas                    []LineaReserva
	Promociones               []PromoReserva      // read with the booking alone
	Componentes               []ComponenteReserva // read with the booking alone

	calendario int    // saved from an OTA's calendar: its ID
	uid        string // and the event's
}

// PromoReserva is a promotion a room of a booking got.
type PromoReserva struct {
	Linea     int
	Nombre    string
	Descuento money.Amount
}

// ComponenteReserva is a component of a room's package, at its allocated
// price; Cargado when charged to the stay.
type ComponenteReserva struct {
	Linea       int
	Fecha       *time.Time
	Descripcion string
	Cantidad    string
	Importe     money.Amount
	Cargado     bool
}

// Simbolo is the symbol of the booking's currency.
func (r Reserva) Simbolo() string { return SimboloMoneda[r.Moneda] }

// Codigo is the booking's printed number.
func (r Reserva) Codigo() string { return fmt.Sprintf("R-%06d", r.Numero) }

// Noches is how many nights the booking takes.
func (r Reserva) Noches() int { return int(r.Salida.Sub(r.Llegada).Hours() / 24) }

// Editable tells whether the booking can still change.
func (r Reserva) Editable() bool { return r.Estado == Tentativa || r.Estado == Confirmada }

// Total is what the booking's rooms cost for all its nights.
func (r Reserva) Total() money.Amount {
	var t money.Amount
	for _, l := range r.Lineas {
		t += l.Precio * money.Amount(r.Noches())
	}
	return t
}

// TotalLinea is what a room of the booking costs for all its nights.
func (r Reserva) TotalLinea(l LineaReserva) money.Amount { return l.Precio * money.Amount(r.Noches()) }

// Adelanto is the deposit the policies of its rooms ask to confirm it.
func (r Reserva) Adelanto() money.Amount {
	var t money.Amount
	for _, l := range r.Lineas {
		t += l.Politica.Adelanto(l.Precio * money.Amount(r.Noches()))
	}
	return t
}

// PenalidadSegun is the penalty the policies of its rooms give when it is
// cancelled on a day, or not shown.
func (r Reserva) PenalidadSegun(dia time.Time, noShow bool) money.Amount {
	antes := int(r.Llegada.Sub(dia).Hours() / 24)
	var t money.Amount
	for _, l := range r.Lineas {
		t += l.Politica.PenalidadPara(l.Precio, r.Noches(), antes, noShow)
	}
	return t
}

// LineaReserva is a room of a booking: its type and, once assigned, the room.
type LineaReserva struct {
	Linea          int
	TipoID         int
	Tipo           string
	HabitacionID   int // 0: not assigned yet
	Habitacion     string
	Adultos, Ninos int
	Precio         money.Amount // agreed per night, with IGV; the average when the nights differ
	Huesped        string
	Edades         string // of the minors, "5, 2"; Ninos is how many they are
	PlanID         int    // 0: the rack
	Plan           string // its name when saved
	Politica              // the plan's when saved
	PaqueteID      int    // 0: none
	Paquete        string // its name when saved

	noches      []Noche // the nights priced when saving
	componentes []ComponenteCotizado
	promociones []PromoAplicada
}

const reservaSelect = `SELECT r.id, r.numero, r.cliente_doc, r.cliente_nombre, r.telefono, r.correo, r.llegada, r.salida, r.canal, r.estado,
		r.observaciones, r.motivo, COALESCE(u.alias, ''), r.creado, r.penalidad, r.codigo_promocional, r.moneda,
		COALESCE(c.nombre, '')
	FROM hot_reservas r LEFT JOIN usuarios u ON u.id = r.usuario_id LEFT JOIN hot_calendarios c ON c.id = r.calendario_id`

func scanReserva(row pgx.CollectableRow) (Reserva, error) {
	var r Reserva
	return r, row.Scan(&r.ID, &r.Numero, &r.ClienteDoc, &r.ClienteNombre, &r.Telefono, &r.Correo, &r.Llegada, &r.Salida, &r.Canal, &r.Estado,
		&r.Observaciones, &r.Motivo, &r.Usuario, &r.Creado, &r.Penalidad, &r.CodigoPromocional, &r.Moneda,
		&r.Calendario)
}

func (s *Service) lineasReserva(ctx context.Context, id int64) ([]LineaReserva, error) {
	rows, err := s.pool.Query(ctx, `SELECT l.linea, l.tipo_id, t.codigo, COALESCE(l.habitacion_id, 0), COALESCE(h.numero, ''), l.adultos, l.ninos,
			l.precio, l.huesped, l.edades, COALESCE(l.plan_id, 0), l.plan, l.dias_cancelacion, l.no_reembolsable, l.penalidad_tipo, l.penalidad,
			l.adelanto_porcentaje, COALESCE(l.paquete_id, 0), l.paquete
		FROM hot_reserva_habitaciones l JOIN hot_tipos t ON t.id = l.tipo_id LEFT JOIN hot_habitaciones h ON h.id = l.habitacion_id
		WHERE l.reserva_id=$1 ORDER BY l.linea`, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[LineaReserva])
}

// Reserva reads a booking with its rooms.
func (s *Service) Reserva(ctx context.Context, empresa int, id int64) (Reserva, error) {
	rows, err := s.pool.Query(ctx, reservaSelect+` WHERE r.id=$1 AND r.empresa_id=$2`, id, empresa)
	if err != nil {
		return Reserva{}, err
	}
	r, err := pgx.CollectExactlyOneRow(rows, scanReserva)
	if errors.Is(err, pgx.ErrNoRows) {
		return r, contab.ValidationError{"la reserva no existe"}
	}
	if err != nil {
		return r, err
	}
	if r.Lineas, err = s.lineasReserva(ctx, id); err != nil {
		return r, err
	}
	rows, err = s.pool.Query(ctx, `SELECT linea, nombre, descuento FROM hot_reserva_promociones WHERE reserva_id=$1 ORDER BY linea, nombre`, id)
	if err != nil {
		return r, err
	}
	if r.Promociones, err = pgx.CollectRows(rows, pgx.RowToStructByPos[PromoReserva]); err != nil {
		return r, err
	}
	rows, err = s.pool.Query(ctx, `SELECT linea, fecha, descripcion, trim_scale(cantidad)::text, importe, cargo_id IS NOT NULL
		FROM hot_reserva_componentes WHERE reserva_id=$1 ORDER BY linea, fecha NULLS FIRST, id`, id)
	if err != nil {
		return r, err
	}
	r.Componentes, err = pgx.CollectRows(rows, pgx.RowToStructByPos[ComponenteReserva])
	return r, err
}

// FiltroReservas narrows the list of bookings.
type FiltroReservas struct {
	Desde, Hasta time.Time // stays that touch these dates
	Estado       string    // "" all
	Texto        string    // customer, document or number
}

// Reservas lists the bookings, by arrival.
func (s *Service) Reservas(ctx context.Context, empresa int, f FiltroReservas) ([]Reserva, error) {
	if err := s.vencerTentativas(ctx, empresa); err != nil {
		return nil, err
	}
	texto := strings.ToUpper(strings.TrimSpace(f.Texto))
	rows, err := s.pool.Query(ctx, reservaSelect+` WHERE r.empresa_id=$1 AND r.salida > $2 AND r.llegada <= $3 AND ($4 = '' OR r.estado = $4)
			AND ($5 = '' OR upper(r.cliente_nombre) LIKE '%' || $5 || '%' OR r.cliente_doc = $5 OR 'R-' || lpad(r.numero::text, 6, '0') = $5)
		ORDER BY r.llegada, r.numero LIMIT 500`, empresa, f.Desde, f.Hasta, f.Estado, texto)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, scanReserva)
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].Lineas, err = s.lineasReserva(ctx, list[i].ID); err != nil {
			return nil, err
		}
	}
	return list, nil
}

// vencerTentativas cancels the tentative bookings not confirmed in the days
// the setup gives, and those of the booking page whose hold ended with no
// payment evidence.
func (s *Service) vencerTentativas(ctx context.Context, empresa int) error {
	if _, err := s.pool.Exec(ctx, `UPDATE hot_reservas SET estado='cancelada', motivo='Venció sin constancia de pago', modificado=now(),
			retenida_hasta=NULL
		WHERE empresa_id=$1 AND estado='tentativa' AND retenida_hasta < now()`, empresa); err != nil {
		return err
	}
	cfg, err := s.Config(ctx, empresa)
	if err != nil || cfg.DiasTentativa == 0 {
		return err
	}
	_, err = s.pool.Exec(ctx, `UPDATE hot_reservas SET estado='cancelada', motivo='Venció sin confirmarse', modificado=now()
		WHERE empresa_id=$1 AND estado='tentativa' AND creado < now() - make_interval(days => $2)`, empresa, cfg.DiasTentativa)
	return err
}

// reservaEnHabitacion is the code of another booking (or of a stay with no
// booking) that holds a room some night between llegada and salida (salida
// not included), or "".
func (s *Service) reservaEnHabitacion(ctx context.Context, empresa, habitacion int, llegada, salida time.Time, salvo int64) string {
	var codigo string
	err := s.pool.QueryRow(ctx, `SELECT 'R-' || lpad(r.numero::text, 6, '0') FROM hot_reserva_habitaciones l JOIN hot_reservas r ON r.id = l.reserva_id
		WHERE r.empresa_id=$1 AND l.habitacion_id=$2 AND r.estado IN `+ocupa+` AND r.llegada < $4 AND r.salida > $3 AND r.id <> $5
		UNION ALL
		SELECT 'la estadía E-' || lpad(e.numero::text, 6, '0') FROM hot_estadias e
		WHERE e.empresa_id=$1 AND e.habitacion_id=$2 AND e.estado = 'en_casa' AND e.reserva_id IS NULL AND e.llegada < $4 AND e.salida_prevista > $3
		LIMIT 1`, empresa, habitacion, llegada, salida, salvo).Scan(&codigo)
	if err != nil {
		return ""
	}
	return codigo
}

// GuardarReserva creates a booking (ID 0) or changes one still tentative or
// confirmed. A room assigned must be of its type, not blocked and free;
// a type cannot take more rooms than it has free any night, nor be sold
// against the restrictions of its days, unless sobreventa (the
// hotel_sobreventa permission) allows it. A room with no agreed price takes
// its plan's quote; each keeps the plan's policy as it is now.
func (s *Service) GuardarReserva(ctx context.Context, empresa, usuario int, r Reserva, sobreventa bool) (int64, error) {
	r.ClienteDoc, r.ClienteNombre = strings.ToUpper(strings.TrimSpace(r.ClienteDoc)), strings.TrimSpace(r.ClienteNombre)
	r.Telefono, r.Correo, r.Observaciones = strings.TrimSpace(r.Telefono), strings.TrimSpace(r.Correo), strings.TrimSpace(r.Observaciones)
	r.CodigoPromocional = strings.ToUpper(strings.TrimSpace(r.CodigoPromocional))
	if r.Canal == "" {
		r.Canal = "directo"
	}
	var errs contab.ValidationError
	if r.ClienteNombre == "" {
		errs = append(errs, "indique el nombre del cliente")
	}
	if r.Llegada.IsZero() || r.Salida.IsZero() || !r.Llegada.Before(r.Salida) {
		errs = append(errs, "indique la llegada y la salida, después de la llegada")
	}
	if NombreCanal[r.Canal] == "" {
		errs = append(errs, "canal no válido")
	}
	if r.Moneda == "" {
		r.Moneda = "PEN"
	}
	if SimboloMoneda[r.Moneda] == "" {
		errs = append(errs, "la reserva va en soles o en dólares")
	}
	estado := Tentativa
	var ant Reserva
	if r.ID != 0 {
		var err error
		ant, err = s.Reserva(ctx, empresa, r.ID)
		if err != nil {
			return 0, err
		}
		if !ant.Editable() {
			return 0, contab.ValidationError{"la reserva está " + strings.ToLower(NombreEstado[ant.Estado]) + ": ya no se cambia"}
		}
		estado = ant.Estado
		if ant.Moneda != r.Moneda {
			if lista, err := s.AdelantosReserva(ctx, empresa, r.ID); err != nil {
				return 0, err
			} else if len(lista) > 0 {
				errs = append(errs, "la reserva tiene adelantos: no cambia de moneda")
			}
		}
	}
	if r.ID == 0 && r.calendario != 0 { // the OTA already sold it
		estado = Confirmada
	}
	if len(errs) > 0 {
		return 0, errs
	}
	tipos, err := s.Tipos(ctx, empresa, true)
	if err != nil {
		return 0, err
	}
	porID := map[int]Tipo{}
	for _, t := range tipos {
		porID[t.ID] = t
	}
	habs, err := s.Habitaciones(ctx, empresa, true)
	if err != nil {
		return 0, err
	}
	habPorID := map[int]Habitacion{}
	for _, h := range habs {
		habPorID[h.ID] = h
	}
	var lineas []LineaReserva
	usadas := map[int]bool{}
	cfg, err := s.Config(ctx, empresa)
	if err != nil {
		return 0, err
	}
	for _, l := range r.Lineas {
		if l.TipoID == 0 && l.HabitacionID == 0 {
			continue
		}
		n := fmt.Sprintf("habitación %d: ", len(lineas)+1)
		if h, ok := habPorID[l.HabitacionID]; l.HabitacionID != 0 && ok && l.TipoID == 0 {
			l.TipoID = h.TipoID
		}
		t, ok := porID[l.TipoID]
		if !ok {
			errs = append(errs, n+"elija el tipo de habitación")
			continue
		}
		if l.Adultos < 1 {
			l.Adultos = 1
		}
		edades, err := LeerEdades(l.Edades)
		if err != nil {
			errs = append(errs, n+err.Error())
			continue
		}
		o := cfg.Clasificar(l.Adultos, edades)
		if len(edades) == 0 && l.Ninos > 0 { // children counted without their ages
			o.Ninos = l.Ninos
		} else {
			l.Ninos = len(edades)
			l.Edades = strings.Trim(strings.Join(strings.Fields(fmt.Sprint(edades)), ", "), "[]")
		}
		if _, err := t.Acomodar(cfg, o); err != nil {
			errs = append(errs, n+err.Error())
			continue
		}
		if r.calendario != 0 {
			// a booking from an OTA's calendar keeps its room's plan and price
			// (none when it comes): the OTA sold it, with no quote nor restrictions
			for d := r.Llegada; d.Before(r.Salida); d = d.AddDate(0, 0, 1) {
				l.noches = append(l.noches, Noche{Fecha: d, Tarifa: "pactado", Base: l.Precio, Precio: l.Precio})
			}
		} else {
			l.Paquete = ""
			if l.PaqueteID != 0 {
				q, err := s.paquete(ctx, empresa, l.PaqueteID)
				if err == nil && !q.Activo {
					err = contab.ValidationError{"el paquete " + q.Codigo + " no está activo"}
				}
				if err != nil {
					errs = append(errs, n+err.Error())
					continue
				}
				l.Paquete = q.Nombre
				if q.PlanID != 0 { // the package's plan prices the room and gives the policy
					l.PlanID = q.PlanID
				}
			}
			p, err := s.plan(ctx, empresa, l.PlanID)
			if err == nil && !p.Activo {
				err = contab.ValidationError{"el plan " + p.Codigo + " no está activo"}
			}
			if err != nil {
				errs = append(errs, n+err.Error())
				continue
			}
			if p.Moneda != r.Moneda {
				errs = append(errs, fmt.Sprintf("%sla reserva es en %s y el plan %s en %s: elija un plan en la moneda de la reserva", n,
					SimboloMoneda[r.Moneda], primero(p.Codigo, p.Nombre), SimboloMoneda[p.Moneda]))
				continue
			}
			l.Plan, l.Politica = p.Nombre, p.Politica
			// a stay already sold keeps its days: the restrictions hold for new dates and types
			nueva := r.ID == 0 || !r.Llegada.Equal(ant.Llegada) || !r.Salida.Equal(ant.Salida)
			if !nueva {
				nueva = true
				for _, x := range ant.Lineas {
					if x.TipoID == t.ID {
						nueva = false
					}
				}
			}
			if !sobreventa && r.Llegada.Before(r.Salida) && nueva {
				if err := s.RevisarRestricciones(ctx, empresa, t.ID, r.Llegada, r.Salida); err != nil {
					errs = append(errs, n+err.Error())
					continue
				}
			}
			if l.Precio < 0 {
				errs = append(errs, n+"el precio no puede ser negativo")
			}
			if r.Llegada.Before(r.Salida) {
				reservado := Hoy()
				if r.ID != 0 {
					reservado = ant.Creado
				}
				c, err := s.CotizarPedido(ctx, empresa, Pedido{Tipo: t.ID, Plan: l.PlanID, Paquete: l.PaqueteID, Llegada: r.Llegada, Salida: r.Salida,
					Ocupantes: &o, Codigo: r.CodigoPromocional, Reservado: time.Date(reservado.Year(), reservado.Month(), reservado.Day(), 0, 0, 0, 0, time.UTC),
					Salvo: r.ID})
				if err != nil {
					errs = append(errs, n+err.Error())
					continue
				}
				// a package always goes at its quote; a price agreed by hand goes for every night, with no promotion
				if l.Precio == 0 || l.Precio == c.Promedio || l.PaqueteID != 0 {
					l.Precio, l.noches, l.componentes, l.promociones = c.Promedio, c.Noches, c.Componentes, c.Promociones
				} else {
					for _, x := range c.Noches {
						l.noches = append(l.noches, Noche{Fecha: x.Fecha, Tarifa: "pactado", Base: l.Precio, Precio: l.Precio})
					}
				}
			}
		}
		if l.HabitacionID != 0 {
			h, ok := habPorID[l.HabitacionID]
			switch {
			case !ok:
				errs = append(errs, n+"la habitación no existe o no está activa")
			case h.TipoID != t.ID:
				errs = append(errs, fmt.Sprintf("%sla habitación %s no es del tipo %s", n, h.Numero, t.Codigo))
			case usadas[h.ID]:
				errs = append(errs, n+"la habitación "+h.Numero+" se repite")
			default:
				usadas[h.ID] = true
				for d := r.Llegada; d.Before(r.Salida); d = d.AddDate(0, 0, 1) {
					if h.Bloqueada(d) {
						errs = append(errs, fmt.Sprintf("%sla habitación %s está bloqueada el %s (%s)", n, h.Numero, fecha(d), h.BloqueoMotivo))
						break
					}
				}
				if otra := s.reservaEnHabitacion(ctx, empresa, h.ID, r.Llegada, r.Salida, r.ID); otra != "" {
					errs = append(errs, fmt.Sprintf("%sla habitación %s ya está tomada en esas fechas por %s", n, h.Numero, otra))
				}
			}
		}
		l.Huesped = strings.TrimSpace(l.Huesped)
		l.Linea = len(lineas) + 1
		lineas = append(lineas, l)
	}
	if len(lineas) == 0 && len(errs) == 0 {
		errs = append(errs, "agregue al menos una habitación")
	}
	if len(errs) > 0 {
		return 0, errs
	}
	if err := s.vencerTentativas(ctx, empresa); err != nil {
		return 0, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	// one booking at a time per company, so availability holds
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(7150, $1)`, empresa); err != nil {
		return 0, err
	}
	if !sobreventa {
		pide := map[int]int{}
		for _, l := range lineas {
			pide[l.TipoID]++
		}
		d, err := s.disponibles(ctx, tx, empresa, r.Llegada, r.Salida, r.ID)
		if err != nil {
			return 0, err
		}
		// what the booking held before stays its own: only what it adds
		// needs free rooms
		tenia := func(tipo int, noche time.Time) int {
			if noche.Before(ant.Llegada) || !noche.Before(ant.Salida) {
				return 0
			}
			n := 0
			for _, l := range ant.Lineas {
				if l.TipoID == tipo {
					n++
				}
			}
			return n
		}
		for tipo, n := range pide {
			for i, libres := range d[tipo] {
				if libres < n && n > tenia(tipo, r.Llegada.AddDate(0, 0, i)) {
					return 0, contab.ValidationError{fmt.Sprintf("no hay %d habitaciones %s libres la noche del %s (quedan %d)", n, porID[tipo].Codigo,
						fecha(r.Llegada.AddDate(0, 0, i)), max(libres, 0))}
				}
			}
		}
	}
	id := r.ID
	if id == 0 {
		err = tx.QueryRow(ctx, `INSERT INTO hot_reservas (empresa_id, numero, cliente_doc, cliente_nombre, telefono, correo, llegada, salida, canal, estado,
				observaciones, usuario_id, codigo_promocional, moneda, calendario_id, uid)
			SELECT $1, COALESCE(max(numero), 0) + 1, $2, $3, $4, $5, $6, $7, $8, $9, $10, NULLIF($11, 0), $12, $13, NULLIF($14, 0), $15
			FROM hot_reservas WHERE empresa_id=$1
			RETURNING id`, empresa, r.ClienteDoc, r.ClienteNombre, r.Telefono, r.Correo, r.Llegada, r.Salida, r.Canal, estado, r.Observaciones,
			usuario, r.CodigoPromocional, r.Moneda, r.calendario, r.uid).Scan(&id)
	} else {
		_, err = tx.Exec(ctx, `UPDATE hot_reservas SET cliente_doc=$3, cliente_nombre=$4, telefono=$5, correo=$6, llegada=$7, salida=$8, canal=$9,
				observaciones=$10, modificado=now() WHERE id=$1 AND empresa_id=$2`, id, empresa, r.ClienteDoc, r.ClienteNombre, r.Telefono, r.Correo,
			r.Llegada, r.Salida, r.Canal, r.Observaciones)
		if err == nil {
			_, err = tx.Exec(ctx, `UPDATE hot_reservas SET codigo_promocional=$2, moneda=$3 WHERE id=$1`, id, r.CodigoPromocional, r.Moneda)
		}
		for _, t := range []string{"hot_reserva_promociones", "hot_reserva_componentes", "hot_reserva_habitaciones"} {
			if err == nil {
				_, err = tx.Exec(ctx, `DELETE FROM `+t+` WHERE reserva_id=$1`, id)
			}
		}
		if err == nil {
			_, err = tx.Exec(ctx, `DELETE FROM hot_reserva_noches WHERE reserva_id=$1`, id)
		}
	}
	if err != nil {
		return 0, err
	}
	for _, l := range lineas {
		var hab *int
		if l.HabitacionID != 0 {
			hab = &l.HabitacionID
		}
		p := l.Politica
		if _, err := tx.Exec(ctx, `INSERT INTO hot_reserva_habitaciones (reserva_id, linea, tipo_id, habitacion_id, adultos, ninos, precio, huesped,
				edades, plan_id, plan, dias_cancelacion, no_reembolsable, penalidad_tipo, penalidad, adelanto_porcentaje, paquete_id, paquete)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,NULLIF($10, 0),$11,$12,$13,$14,$15,$16,NULLIF($17, 0),$18)`, id, l.Linea, l.TipoID, hab, l.Adultos,
			l.Ninos, l.Precio, l.Huesped, l.Edades, l.PlanID, l.Plan, p.DiasCancelacion, p.NoReembolsable, p.PenalidadTipo, p.Penalidad,
			p.AdelantoPorcentaje, l.PaqueteID, l.Paquete); err != nil {
			return 0, err
		}
		for _, x := range l.promociones {
			if _, err := tx.Exec(ctx, `INSERT INTO hot_reserva_promociones (reserva_id, linea, promocion_id, nombre, descuento) VALUES ($1,$2,$3,$4,$5)`,
				id, l.Linea, x.ID, x.Nombre, x.Descuento); err != nil {
				return 0, err
			}
		}
		for _, x := range l.componentes {
			if _, err := tx.Exec(ctx, `INSERT INTO hot_reserva_componentes (reserva_id, linea, fecha, producto, descripcion, cantidad, importe,
					alimentacion, centro_costo)
				VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`, id, l.Linea, x.Fecha, x.Producto, x.Descripcion, x.Cantidad, x.Importe, x.Alimentacion,
				x.CentroCosto); err != nil {
				return 0, err
			}
		}
		// each night's price stays as quoted now: a later change of the rates does not touch it
		for _, x := range l.noches {
			if _, err := tx.Exec(ctx, `INSERT INTO hot_reserva_noches (reserva_id, linea, fecha, tarifa, base, adicional, ajuste, descuento)
				VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`, id, l.Linea, x.Fecha, x.Tarifa, x.Base, x.Adicional, x.Ajuste, x.Descuento); err != nil {
				return 0, err
			}
		}
	}
	return id, tx.Commit(ctx)
}

// Confirmar confirms a tentative booking, once it has the deposit its
// policies ask.
func (s *Service) Confirmar(ctx context.Context, empresa int, id int64) error {
	r, err := s.Reserva(ctx, empresa, id)
	if err != nil {
		return err
	}
	if pide := r.Adelanto(); pide > 0 && r.Estado == Tentativa {
		lista, err := s.AdelantosReserva(ctx, empresa, id)
		if err != nil {
			return err
		}
		// the deposits in the booking's currency, and those in the other one
		// at the hotel's rate of today: dollars at its buying rate, soles at
		// its selling rate
		var recibido money.Amount
		var tc *TipoCambio
		for _, a := range lista {
			if a.Moneda == r.Moneda {
				recibido += a.Importe
				continue
			}
			if tc == nil {
				x, err := s.TipoCambioHotel(ctx, empresa, Hoy())
				if err != nil {
					return err
				}
				tc = &x
			}
			if a.Moneda == "USD" {
				recibido += tc.ValorDolares(a.Importe)
			} else {
				recibido += a.Importe.Div(tc.Venta)
			}
		}
		if recibido < pide {
			return contab.ValidationError{fmt.Sprintf("la política de la reserva pide un adelanto de %s %s para confirmarla; recibido %s %s",
				r.Simbolo(), pide.Display(), r.Simbolo(), recibido.Display())}
		}
	}
	t, err := s.pool.Exec(ctx, `UPDATE hot_reservas SET estado='confirmada', modificado=now() WHERE id=$1 AND empresa_id=$2 AND estado='tentativa'`,
		id, empresa)
	if err == nil && t.RowsAffected() == 0 {
		return contab.ValidationError{"solo se confirma una reserva tentativa"}
	}
	return err
}

// Cancelar cancels a booking not checked in yet, with its reason, and
// keeps the penalty its policies give today.
func (s *Service) Cancelar(ctx context.Context, empresa int, id int64, motivo string) error {
	motivo = strings.TrimSpace(motivo)
	if motivo == "" {
		return contab.ValidationError{"indique el motivo de la cancelación"}
	}
	r, err := s.Reserva(ctx, empresa, id)
	if err != nil {
		return err
	}
	t, err := s.pool.Exec(ctx, `UPDATE hot_reservas SET estado='cancelada', motivo=$3, penalidad=$4, modificado=now()
		WHERE id=$1 AND empresa_id=$2 AND estado IN ('tentativa', 'confirmada')`, id, empresa, motivo, r.PenalidadSegun(Hoy(), false))
	if err == nil && t.RowsAffected() == 0 {
		return contab.ValidationError{"solo se cancela una reserva tentativa o confirmada"}
	}
	return err
}

// ---- disponibilidad y calendario ----

type consultor interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// disponibles counts, by type and night from llegada to salida (not
// included), the rooms not blocked and not held by a booking other than
// salvo.
func (s *Service) disponibles(ctx context.Context, q consultor, empresa int, llegada, salida time.Time, salvo int64) (map[int][]int, error) {
	rows, err := q.Query(ctx, `WITH noches AS (SELECT generate_series($2::date, $3::date - 1, '1 day')::date AS d)
		SELECT t.id, n.d,
			(SELECT count(*) FROM hot_habitaciones h WHERE h.tipo_id = t.id AND h.activo
				AND NOT (h.bloqueo_desde IS NOT NULL AND n.d BETWEEN h.bloqueo_desde AND h.bloqueo_hasta))
			- (SELECT count(*) FROM hot_reserva_habitaciones l JOIN hot_reservas r ON r.id = l.reserva_id
				WHERE l.tipo_id = t.id AND r.estado IN `+ocupa+` AND r.llegada <= n.d AND r.salida > n.d AND r.id <> $4)
			-- the stays with no booking (walk-ins) until their expected departure
			- (SELECT count(*) FROM hot_estadias e JOIN hot_habitaciones h ON h.id = e.habitacion_id
				WHERE h.tipo_id = t.id AND e.reserva_id IS NULL AND e.estado = 'en_casa' AND e.llegada <= n.d AND e.salida_prevista > n.d)
		FROM hot_tipos t CROSS JOIN noches n WHERE t.empresa_id=$1 AND t.activo ORDER BY t.id, n.d`, empresa, llegada, salida, salvo)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int][]int{}
	for rows.Next() {
		var tipo, libres int
		var d time.Time
		if err := rows.Scan(&tipo, &d, &libres); err != nil {
			return nil, err
		}
		out[tipo] = append(out[tipo], libres)
	}
	return out, rows.Err()
}

// Celda is a night of a room in the calendar.
type Celda struct {
	EstadiaID int64 // a stay with no booking
	ReservaID int64
	Codigo    string // the booking's
	Cliente   string
	Estado    string
	Inicio    bool // the booking's first night shown
	Bloqueo   string
}

// FilaCalendario is a room and its nights.
type FilaCalendario struct {
	Habitacion Habitacion
	Celdas     []Celda
}

// DisponibilidadTipo is how many rooms of a type are free each night.
type DisponibilidadTipo struct {
	Tipo   Tipo
	Libres []int
}

// Calendario is the rooms by night over some days, the rooms free by type,
// and the bookings in those days with rooms not assigned yet.
type Calendario struct {
	Dias       []time.Time
	Filas      []FilaCalendario
	Tipos      []DisponibilidadTipo
	SinAsignar []Reserva
}

func (s *Service) Calendario(ctx context.Context, empresa int, desde time.Time, dias int) (Calendario, error) {
	if dias < 1 || dias > 62 {
		dias = 14
	}
	hasta := desde.AddDate(0, 0, dias)
	var c Calendario
	for d := desde; d.Before(hasta); d = d.AddDate(0, 0, 1) {
		c.Dias = append(c.Dias, d)
	}
	if err := s.vencerTentativas(ctx, empresa); err != nil {
		return c, err
	}
	habs, err := s.Habitaciones(ctx, empresa, true)
	if err != nil {
		return c, err
	}
	fila := map[int]int{}
	for i, h := range habs {
		f := FilaCalendario{Habitacion: h, Celdas: make([]Celda, dias)}
		for j, d := range c.Dias {
			if h.Bloqueada(d) {
				f.Celdas[j].Bloqueo = h.BloqueoMotivo
			}
		}
		c.Filas = append(c.Filas, f)
		fila[h.ID] = i
	}
	reservas, err := s.Reservas(ctx, empresa, FiltroReservas{Desde: desde, Hasta: hasta.AddDate(0, 0, -1)})
	if err != nil {
		return c, err
	}
	for _, r := range reservas {
		if r.Estado != Tentativa && r.Estado != Confirmada && r.Estado != EnCasa {
			continue
		}
		sinAsignar := false
		for _, l := range r.Lineas {
			i, ok := fila[l.HabitacionID]
			if !ok {
				sinAsignar = true
				continue
			}
			for j, d := range c.Dias {
				if !d.Before(r.Llegada) && d.Before(r.Salida) {
					c.Filas[i].Celdas[j] = Celda{ReservaID: r.ID, Codigo: r.Codigo(), Cliente: r.ClienteNombre, Estado: r.Estado,
						Inicio: d.Equal(r.Llegada) || j == 0, Bloqueo: c.Filas[i].Celdas[j].Bloqueo}
				}
			}
		}
		if sinAsignar {
			c.SinAsignar = append(c.SinAsignar, r)
		}
	}
	// the stays with no booking
	rows, err := s.pool.Query(ctx, `SELECT e.id, e.numero, e.habitacion_id, e.cliente_nombre, e.llegada, e.salida_prevista FROM hot_estadias e
		WHERE e.empresa_id=$1 AND e.estado = 'en_casa' AND e.reserva_id IS NULL AND e.llegada < $3 AND e.salida_prevista > $2`, empresa, desde, hasta)
	if err != nil {
		return c, err
	}
	for rows.Next() {
		var id int64
		var numero, hab int
		var cliente string
		var llegada, salida time.Time
		if err := rows.Scan(&id, &numero, &hab, &cliente, &llegada, &salida); err != nil {
			rows.Close()
			return c, err
		}
		i, ok := fila[hab]
		if !ok {
			continue
		}
		for j, d := range c.Dias {
			if !d.Before(llegada) && d.Before(salida) {
				c.Filas[i].Celdas[j] = Celda{EstadiaID: id, Codigo: fmt.Sprintf("E-%06d", numero), Cliente: cliente, Estado: EnCasa,
					Inicio: d.Equal(llegada) || j == 0}
			}
		}
	}
	rows.Close()
	tipos, err := s.Tipos(ctx, empresa, true)
	if err != nil {
		return c, err
	}
	d, err := s.disponibles(ctx, s.pool, empresa, desde, hasta, 0)
	if err != nil {
		return c, err
	}
	for _, t := range tipos {
		c.Tipos = append(c.Tipos, DisponibilidadTipo{Tipo: t, Libres: d[t.ID]})
	}
	return c, nil
}

package hotel

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"contabb/internal/contab"
	"contabb/internal/facturacion"
	"contabb/internal/localization/pe/cpe"
	"contabb/internal/money"
)

// ---- huéspedes ----

// TiposDoc are the identity documents a guest shows (SUNAT table 2).
var TiposDoc = []struct{ Codigo, Nombre string }{{"1", "DNI"}, {"4", "Carné de extranjería"}, {"7", "Pasaporte"}, {"0", "Otro"}}

var nombreDoc = map[string]string{"1": "DNI", "4": "CE", "7": "Pasaporte", "0": "Doc."}

// Huesped is a guest's record, as the guest register asks for it.
type Huesped struct {
	ID                           int
	TipoDoc, NumeroDoc           string
	Nombres, Apellidos           string
	Nacionalidad, PaisResidencia string
	FechaNacimiento              *time.Time
	Sexo                         string
	Telefono, Correo             string
	Procedencia, Profesion       string
	MotivoViaje                  string
	TarjetaAndina                string
	IngresoPais                  *time.Time
	Titular                      bool // of the stay it is read with
}

// Nombre is the guest's full name.
func (h Huesped) Nombre() string { return strings.TrimSpace(h.Nombres + " " + h.Apellidos) }

// Documento is the guest's document as the screens show it.
func (h Huesped) Documento() string { return nombreDoc[h.TipoDoc] + " " + h.NumeroDoc }

const huespedSelect = `SELECT h.id, h.tipo_doc, h.numero_doc, h.nombres, h.apellidos, h.nacionalidad, h.pais_residencia, h.fecha_nacimiento, h.sexo,
		h.telefono, h.correo, h.procedencia, h.profesion, h.motivo_viaje, h.tarjeta_andina, h.ingreso_pais`

func scanHuesped(r pgx.CollectableRow) (Huesped, error) {
	var h Huesped
	return h, r.Scan(&h.ID, &h.TipoDoc, &h.NumeroDoc, &h.Nombres, &h.Apellidos, &h.Nacionalidad, &h.PaisResidencia, &h.FechaNacimiento, &h.Sexo,
		&h.Telefono, &h.Correo, &h.Procedencia, &h.Profesion, &h.MotivoViaje, &h.TarjetaAndina, &h.IngresoPais)
}

// BuscarHuesped reads the record of a guest who stayed before, by document.
func (s *Service) BuscarHuesped(ctx context.Context, empresa int, tipo, numero string) (Huesped, bool, error) {
	rows, err := s.pool.Query(ctx, huespedSelect+` FROM hot_huespedes h WHERE h.empresa_id=$1 AND h.tipo_doc=$2 AND h.numero_doc=$3`,
		empresa, tipo, strings.ToUpper(strings.TrimSpace(numero)))
	if err != nil {
		return Huesped{}, false, err
	}
	h, err := pgx.CollectExactlyOneRow(rows, scanHuesped)
	if errors.Is(err, pgx.ErrNoRows) {
		return h, false, nil
	}
	return h, err == nil, err
}

// validarHuesped checks what the guest register needs of a guest.
func validarHuesped(h *Huesped, n string) contab.ValidationError {
	h.NumeroDoc = strings.ToUpper(strings.TrimSpace(h.NumeroDoc))
	h.Nombres, h.Apellidos = strings.ToUpper(strings.TrimSpace(h.Nombres)), strings.ToUpper(strings.TrimSpace(h.Apellidos))
	h.Nacionalidad, h.PaisResidencia = strings.ToUpper(strings.TrimSpace(h.Nacionalidad)), strings.ToUpper(strings.TrimSpace(h.PaisResidencia))
	h.Procedencia, h.Profesion = strings.TrimSpace(h.Procedencia), strings.TrimSpace(h.Profesion)
	h.MotivoViaje, h.TarjetaAndina = strings.TrimSpace(h.MotivoViaje), strings.ToUpper(strings.TrimSpace(h.TarjetaAndina))
	h.Telefono, h.Correo, h.Sexo = strings.TrimSpace(h.Telefono), strings.TrimSpace(h.Correo), strings.ToUpper(strings.TrimSpace(h.Sexo))
	var errs contab.ValidationError
	if nombreDoc[h.TipoDoc] == "" {
		errs = append(errs, n+"elija el tipo de documento")
	}
	if h.NumeroDoc == "" || h.Nombres == "" {
		errs = append(errs, n+"indique el documento y el nombre")
	}
	if h.TipoDoc == "1" && (len(h.NumeroDoc) != 8 || strings.Trim(h.NumeroDoc, "0123456789") != "") {
		errs = append(errs, n+"el DNI tiene 8 dígitos")
	}
	if h.Nacionalidad == "" {
		h.Nacionalidad = map[bool]string{true: "PERUANA"}[h.TipoDoc == "1"]
		if h.Nacionalidad == "" {
			errs = append(errs, n+"indique la nacionalidad")
		}
	}
	if h.PaisResidencia == "" {
		h.PaisResidencia = map[bool]string{true: "PERÚ"}[h.TipoDoc == "1"]
	}
	if h.Sexo != "" && h.Sexo != "F" && h.Sexo != "M" {
		errs = append(errs, n+"el sexo es F o M")
	}
	return errs
}

// guardarHuesped creates or updates a guest's record by document.
func guardarHuesped(ctx context.Context, tx pgx.Tx, empresa int, h Huesped) (int, error) {
	var id int
	err := tx.QueryRow(ctx, `INSERT INTO hot_huespedes (empresa_id, tipo_doc, numero_doc, nombres, apellidos, nacionalidad, pais_residencia,
			fecha_nacimiento, sexo, telefono, correo, procedencia, profesion, motivo_viaje, tarjeta_andina, ingreso_pais)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)
		ON CONFLICT (empresa_id, tipo_doc, numero_doc) DO UPDATE SET nombres=EXCLUDED.nombres, apellidos=EXCLUDED.apellidos,
			nacionalidad=EXCLUDED.nacionalidad, pais_residencia=EXCLUDED.pais_residencia,
			fecha_nacimiento=COALESCE(EXCLUDED.fecha_nacimiento, hot_huespedes.fecha_nacimiento), sexo=EXCLUDED.sexo,
			telefono=EXCLUDED.telefono, correo=EXCLUDED.correo, procedencia=EXCLUDED.procedencia, profesion=EXCLUDED.profesion,
			motivo_viaje=EXCLUDED.motivo_viaje, tarjeta_andina=EXCLUDED.tarjeta_andina, ingreso_pais=EXCLUDED.ingreso_pais
		RETURNING id`, empresa, h.TipoDoc, h.NumeroDoc, h.Nombres, h.Apellidos, h.Nacionalidad, h.PaisResidencia, h.FechaNacimiento, h.Sexo,
		h.Telefono, h.Correo, h.Procedencia, h.Profesion, h.MotivoViaje, h.TarjetaAndina, h.IngresoPais).Scan(&id)
	return id, err
}

// ---- estadías ----

// Estadia is a room occupied: from its check-in to its check-out, with its
// guests and its folio.
type Estadia struct {
	ID                        int64
	Numero                    int
	ReservaID                 int64
	Reserva                   string
	Moneda                    string // of its price: its booking's (the nights in dollars are charged in soles)
	HabitacionID              int
	Habitacion, Tipo          string
	Llegada, SalidaPrevista   time.Time
	Checkin                   time.Time
	Checkout                  *time.Time
	Precio                    money.Amount
	ClienteTipo               string
	ClienteDoc, ClienteNombre string
	Estado                    string
	Observaciones             string
	Usuario                   string
	Huespedes                 []Huesped
	Cargos                    []Cargo
}

// Codigo is the stay's printed number.
func (e Estadia) Codigo() string { return fmt.Sprintf("E-%06d", e.Numero) }

// Titular is the stay's main guest.
func (e Estadia) Titular() Huesped {
	for _, h := range e.Huespedes {
		if h.Titular {
			return h
		}
	}
	if len(e.Huespedes) > 0 {
		return e.Huespedes[0]
	}
	return Huesped{}
}

// Total is what the folio adds up, its voided lines left out.
func (e Estadia) Total() money.Amount {
	var t money.Amount
	for _, c := range e.Cargos {
		if !c.Anulado {
			t += c.Importe
		}
	}
	return t
}

// Cargo is a line of a stay's folio.
type Cargo struct {
	ID          int64
	Fecha       time.Time
	Concepto    string // noche, consumo, servicio or ajuste
	Descripcion string
	Importe     money.Amount // with IGV
	OrdenID     int64
	Orden       string
	Folio       string
	Anulado     bool
	Motivo      string
	Usuario     string
	Creado      time.Time
	CpeID       int64  // the voucher its order was invoiced with, once exchanged
	Cpe         string // its series and number
	// a charge converted from dollars (a night of a booking in dollars):
	// its price in dollars, which a voucher in dollars takes
	MonedaOrigen  string
	ImporteOrigen money.Amount
}

// Facturado tells whether the charge's order is already in a voucher.
func (c Cargo) Facturado() bool { return c.CpeID != 0 }

var NombreConcepto = map[string]string{"noche": "Noche", "consumo": "Consumo", "servicio": "Servicio", "ajuste": "Ajuste", "paquete": "Paquete",
	"alimentacion": "Alimentación (paquete)"}

const estadiaSelect = `SELECT e.id, e.numero, COALESCE(e.reserva_id, 0), COALESCE('R-' || lpad(r.numero::text, 6, '0'), ''), COALESCE(r.moneda, 'PEN'),
		e.habitacion_id, h.numero, t.codigo,
		e.llegada, e.salida_prevista, e.checkin, e.checkout, e.precio, e.cliente_tipo, e.cliente_doc, e.cliente_nombre, e.estado, e.observaciones,
		COALESCE(u.alias, '')
	FROM hot_estadias e JOIN hot_habitaciones h ON h.id = e.habitacion_id JOIN hot_tipos t ON t.id = h.tipo_id
		LEFT JOIN hot_reservas r ON r.id = e.reserva_id LEFT JOIN usuarios u ON u.id = e.usuario_id`

func scanEstadia(row pgx.CollectableRow) (Estadia, error) {
	var e Estadia
	return e, row.Scan(&e.ID, &e.Numero, &e.ReservaID, &e.Reserva, &e.Moneda, &e.HabitacionID, &e.Habitacion, &e.Tipo, &e.Llegada, &e.SalidaPrevista,
		&e.Checkin, &e.Checkout, &e.Precio, &e.ClienteTipo, &e.ClienteDoc, &e.ClienteNombre, &e.Estado, &e.Observaciones, &e.Usuario)
}

func (s *Service) completarEstadia(ctx context.Context, e *Estadia) error {
	rows, err := s.pool.Query(ctx, huespedSelect+`, x.titular FROM hot_estadia_huespedes x JOIN hot_huespedes h ON h.id = x.huesped_id
		WHERE x.estadia_id=$1 ORDER BY x.titular DESC, h.nombres`, e.ID)
	if err != nil {
		return err
	}
	e.Huespedes, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Huesped, error) {
		var h Huesped
		err := r.Scan(&h.ID, &h.TipoDoc, &h.NumeroDoc, &h.Nombres, &h.Apellidos, &h.Nacionalidad, &h.PaisResidencia, &h.FechaNacimiento, &h.Sexo,
			&h.Telefono, &h.Correo, &h.Procedencia, &h.Profesion, &h.MotivoViaje, &h.TarjetaAndina, &h.IngresoPais, &h.Titular)
		return h, err
	})
	if err != nil {
		return err
	}
	rows, err = s.pool.Query(ctx, `SELECT c.id, c.fecha, c.concepto, c.descripcion, c.importe, COALESCE(c.orden_id, 0),
			COALESCE('OV-' || lpad(o.numero::text, 6, '0'), ''), c.folio, c.anulado, c.motivo, COALESCE(u.alias, ''), c.creado,
			COALESCE(v.id, 0), COALESCE(v.serie || '-' || COALESCE(v.numero::text, 'borrador'), ''), c.moneda_origen, COALESCE(c.importe_origen, 0)
		FROM hot_cargos c LEFT JOIN ordenes_venta o ON o.id = c.orden_id LEFT JOIN usuarios u ON u.id = c.usuario_id
			LEFT JOIN LATERAL (SELECT x.id, x.serie, x.numero FROM ordenes_venta_canjes k JOIN cpe x ON x.id = k.cpe_id
				WHERE k.orden_id = c.orden_id AND x.estado NOT IN ('anulado', 'rechazado') ORDER BY x.id DESC LIMIT 1) v ON true
		WHERE c.estadia_id=$1 ORDER BY c.fecha, c.id`, e.ID)
	if err != nil {
		return err
	}
	e.Cargos, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Cargo])
	return err
}

// Estadia reads a stay with its guests and folio.
func (s *Service) Estadia(ctx context.Context, empresa int, id int64) (Estadia, error) {
	rows, err := s.pool.Query(ctx, estadiaSelect+` WHERE e.id=$1 AND e.empresa_id=$2`, id, empresa)
	if err != nil {
		return Estadia{}, err
	}
	e, err := pgx.CollectExactlyOneRow(rows, scanEstadia)
	if errors.Is(err, pgx.ErrNoRows) {
		return e, contab.ValidationError{"la estadía no existe"}
	}
	if err != nil {
		return e, err
	}
	return e, s.completarEstadia(ctx, &e)
}

// EnCasa lists the stays checked in and not checked out, by room.
func (s *Service) EnCasa(ctx context.Context, empresa int) ([]Estadia, error) {
	rows, err := s.pool.Query(ctx, estadiaSelect+` WHERE e.empresa_id=$1 AND e.estado = 'en_casa' ORDER BY h.numero`, empresa)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, scanEstadia)
	if err != nil {
		return nil, err
	}
	for i := range list {
		if err := s.completarEstadia(ctx, &list[i]); err != nil {
			return nil, err
		}
	}
	return list, nil
}

// Llegada is a room of a booking due to check in.
type Llegada struct {
	Reserva Reserva
	Linea   LineaReserva
}

// Llegadas lists the rooms of the bookings due by a date (arriving that day
// or before and still to leave) not checked in yet.
func (s *Service) Llegadas(ctx context.Context, empresa int, fecha time.Time) ([]Llegada, error) {
	list, err := s.Reservas(ctx, empresa, FiltroReservas{Desde: fecha, Hasta: fecha})
	if err != nil {
		return nil, err
	}
	hechas := map[[2]int64]bool{}
	rows, err := s.pool.Query(ctx, `SELECT reserva_id, reserva_linea FROM hot_estadias WHERE empresa_id=$1 AND reserva_id IS NOT NULL`, empresa)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var r int64
		var l int
		rows.Scan(&r, &l)
		hechas[[2]int64{r, int64(l)}] = true
	}
	rows.Close()
	var out []Llegada
	for _, r := range list {
		if r.Estado != Tentativa && r.Estado != Confirmada && r.Estado != EnCasa {
			continue
		}
		for _, l := range r.Lineas {
			if !hechas[[2]int64{r.ID, int64(l.Linea)}] {
				out = append(out, Llegada{Reserva: r, Linea: l})
			}
		}
	}
	return out, nil
}

// Entrada is a check-in: a room of a booking (or a guest with no booking),
// the room given, its guests and who pays.
type Entrada struct {
	ReservaID      int64
	Linea          int
	HabitacionID   int
	SalidaPrevista time.Time    // a walk-in's; a booking's is its departure
	Precio         money.Amount // a walk-in's per night; 0: the rates'
	// who pays a walk-in; empty: the main guest
	ClienteDoc, ClienteNombre string
	Huespedes                 []Huesped
	Observaciones             string
}

func tipoDocCliente(doc string) string {
	switch {
	case doc == "":
		return "-"
	case len(doc) == 11 && strings.Trim(doc, "0123456789") == "":
		return "6"
	case len(doc) == 8 && strings.Trim(doc, "0123456789") == "":
		return "1"
	}
	return "7"
}

// CheckIn opens the stay of a room today: the guests go to the guest
// register, the booking (if any) is in house, and the room is held until
// the check-out. The room must be active, not blocked, clean, free, and not
// held that night by another booking.
func (s *Service) CheckIn(ctx context.Context, empresa, usuario int, in Entrada, sobreventa bool) (int64, error) {
	hoy := Hoy()
	in.Observaciones = strings.TrimSpace(in.Observaciones)
	var errs contab.ValidationError
	var reserva Reserva
	var linea LineaReserva
	salida := in.SalidaPrevista
	precio := in.Precio
	cliTipo, cliDoc, cliNombre := "", strings.ToUpper(strings.TrimSpace(in.ClienteDoc)), strings.TrimSpace(in.ClienteNombre)
	if in.ReservaID != 0 {
		var err error
		if reserva, err = s.Reserva(ctx, empresa, in.ReservaID); err != nil {
			return 0, err
		}
		for _, l := range reserva.Lineas {
			if l.Linea == in.Linea {
				linea = l
			}
		}
		switch {
		case linea.Linea == 0:
			return 0, contab.ValidationError{"la habitación de la reserva no existe"}
		case reserva.Estado != Tentativa && reserva.Estado != Confirmada && reserva.Estado != EnCasa:
			return 0, contab.ValidationError{"la reserva está " + strings.ToLower(NombreEstado[reserva.Estado])}
		case reserva.Llegada.After(hoy):
			return 0, contab.ValidationError{"la reserva llega el " + fecha(reserva.Llegada)}
		case !reserva.Salida.After(hoy):
			return 0, contab.ValidationError{"la reserva ya debía salir el " + fecha(reserva.Salida)}
		}
		var hecha bool
		s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM hot_estadias WHERE reserva_id=$1 AND reserva_linea=$2)`, reserva.ID, linea.Linea).Scan(&hecha)
		if hecha {
			return 0, contab.ValidationError{"esa habitación de la reserva ya hizo el check-in"}
		}
		if in.HabitacionID == 0 {
			in.HabitacionID = linea.HabitacionID
		}
		salida, precio = reserva.Salida, linea.Precio
		cliDoc, cliNombre = reserva.ClienteDoc, reserva.ClienteNombre
	} else if salida.IsZero() || !salida.After(hoy) {
		errs = append(errs, "indique la salida prevista, después de hoy")
	}
	habs, err := s.Habitaciones(ctx, empresa, true)
	if err != nil {
		return 0, err
	}
	var hab Habitacion
	for _, h := range habs {
		if h.ID == in.HabitacionID {
			hab = h
		}
	}
	switch {
	case hab.ID == 0:
		errs = append(errs, "elija la habitación")
	case linea.Linea != 0 && hab.TipoID != linea.TipoID:
		errs = append(errs, fmt.Sprintf("la habitación %s no es del tipo %s de la reserva", hab.Numero, linea.Tipo))
	case hab.Bloqueada(hoy):
		errs = append(errs, "la habitación "+hab.Numero+" está bloqueada: "+hab.BloqueoMotivo)
	case hab.EstadoLimpieza == "mantenimiento":
		errs = append(errs, "la habitación "+hab.Numero+" está en mantenimiento")
	case hab.EstadoLimpieza != "limpia":
		errs = append(errs, "la habitación "+hab.Numero+" está "+strings.ToLower(NombreLimpieza[hab.EstadoLimpieza])+
			": márquela limpia en el tablero de limpieza o elija otra")
	}
	if hab.ID != 0 && !salida.IsZero() {
		if otra := s.reservaEnHabitacion(ctx, empresa, hab.ID, hoy, salida, in.ReservaID); otra != "" {
			errs = append(errs, fmt.Sprintf("la habitación %s está tomada en esas noches por %s", hab.Numero, otra))
		}
	}
	var huespedes []Huesped
	for i, h := range in.Huespedes {
		if strings.TrimSpace(h.NumeroDoc) == "" && strings.TrimSpace(h.Nombres) == "" {
			continue
		}
		errs = append(errs, validarHuesped(&h, fmt.Sprintf("huésped %d: ", i+1))...)
		huespedes = append(huespedes, h)
	}
	if len(huespedes) == 0 {
		errs = append(errs, "registre al menos un huésped con su documento")
	}
	if len(errs) > 0 {
		return 0, errs
	}
	if cliNombre == "" {
		// a walk-in pays for itself
		t := huespedes[0]
		cliNombre, cliDoc = t.Nombre(), t.NumeroDoc
		cliTipo = t.TipoDoc
	}
	if cliTipo == "" {
		cliTipo = tipoDocCliente(cliDoc)
	}
	// the guests must fit the room by their ages on arrival (no birth date: an adult)
	cfg, err := s.Config(ctx, empresa)
	if err != nil {
		return 0, err
	}
	var o Ocupantes
	for _, h := range huespedes {
		edad := cfg.EdadAdultoDesde
		if h.FechaNacimiento != nil {
			edad = Edad(*h.FechaNacimiento, hoy)
		}
		switch cfg.ClaseEdad(edad) {
		case "adulto":
			o.Adultos++
		case "nino":
			o.Ninos++
		default:
			o.Infantes++
		}
	}
	t, err := s.tipo(ctx, empresa, hab.TipoID)
	if err != nil {
		return 0, err
	}
	if _, err := t.Acomodar(cfg, o); err != nil {
		return 0, err
	}
	if precio == 0 && in.ReservaID == 0 {
		c, err := s.CotizarOcupacion(ctx, empresa, hab.TipoID, hoy, salida, &o)
		if err != nil {
			return 0, err
		}
		precio = c.Promedio
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(7150, $1)`, empresa); err != nil {
		return 0, err
	}
	if in.ReservaID == 0 && !sobreventa {
		d, err := s.disponibles(ctx, tx, empresa, hoy, salida, 0)
		if err != nil {
			return 0, err
		}
		for i, libres := range d[hab.TipoID] {
			if libres < 1 {
				return 0, contab.ValidationError{fmt.Sprintf("no quedan habitaciones %s libres la noche del %s", hab.Tipo, fecha(hoy.AddDate(0, 0, i)))}
			}
		}
	}
	var reservaID *int64
	var reservaLinea *int
	if in.ReservaID != 0 {
		reservaID, reservaLinea = &in.ReservaID, &in.Linea
	}
	var id int64
	err = tx.QueryRow(ctx, `INSERT INTO hot_estadias (empresa_id, numero, reserva_id, reserva_linea, habitacion_id, llegada, salida_prevista, precio,
			cliente_tipo, cliente_doc, cliente_nombre, observaciones, usuario_id)
		SELECT $1, COALESCE(max(numero), 0) + 1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, NULLIF($12, 0) FROM hot_estadias WHERE empresa_id=$1
		RETURNING id`, empresa, reservaID, reservaLinea, hab.ID, hoy, salida, precio, cliTipo, cliDoc, cliNombre, in.Observaciones, usuario).Scan(&id)
	if err != nil && strings.Contains(err.Error(), "hot_estadias_habitacion") {
		return 0, contab.ValidationError{"la habitación " + hab.Numero + " está ocupada"}
	}
	if err != nil {
		return 0, err
	}
	vistos := map[int]bool{}
	for i, h := range huespedes {
		hid, err := guardarHuesped(ctx, tx, empresa, h)
		if err != nil {
			return 0, err
		}
		if vistos[hid] {
			continue
		}
		vistos[hid] = true
		if _, err := tx.Exec(ctx, `INSERT INTO hot_estadia_huespedes (estadia_id, huesped_id, titular) VALUES ($1,$2,$3)`, id, hid, i == 0); err != nil {
			return 0, err
		}
	}
	if in.ReservaID != 0 {
		if _, err := tx.Exec(ctx, `UPDATE hot_reserva_habitaciones SET habitacion_id=$3 WHERE reserva_id=$1 AND linea=$2`, in.ReservaID, in.Linea,
			hab.ID); err != nil {
			return 0, err
		}
		if _, err := tx.Exec(ctx, `UPDATE hot_reservas SET estado='en_casa', modificado=now() WHERE id=$1`, in.ReservaID); err != nil {
			return 0, err
		}
	}
	return id, tx.Commit(ctx)
}

// ---- cargos y cierre del día ----

// NuevoCargo is a charge added to a folio: a product of the catalogue, how
// many and, if not the catalogue's, the price with IGV.
type NuevoCargo struct {
	Producto    string
	Cantidad    string
	Precio      money.Amount // per unit, with IGV; 0: the catalogue's
	Concepto    string       // servicio, consumo, ajuste, or a package's paquete or alimentacion
	Descripcion string       // "": the product's
	Folio       string
	CentroCosto string // of its sales line
	// a charge converted from another currency: what it was and the rate
	MonedaOrigen  string
	ImporteOrigen money.Amount
	TCOrigen      money.Rate
}

// valorSinIGV is a price with IGV less the IGV of an item at a rate
// ("10.50"), with the ten decimals a voucher takes, so the voucher adds up
// to the price.
func valorSinIGV(precio money.Amount, tipoIGV int, tasa string) string {
	prueba := cpe.Comprobante{Moneda: "PEN", PorcentajeIGV: tasa, Items: []cpe.Item{{Descripcion: "x", Cantidad: "1", ValorUnitario: "100", TipoIGV: tipoIGV}}}
	cpe.Calcular(&prueba)
	p := new(big.Rat).SetFrac64(int64(precio), 100)
	if prueba.Totales.IGV != "" && prueba.Totales.IGV != "0.00" {
		t, ok := new(big.Rat).SetString(tasa)
		if !ok {
			t = big.NewRat(18, 1)
		}
		p.Quo(p, t.Add(t.Quo(t, big.NewRat(100, 1)), big.NewRat(1, 1)))
	}
	return p.FloatString(10)
}

// cargar adds a line to a stay's folio as a sales order of the stay's
// customer, dated on the hotel day.
func (s *Service) cargar(ctx context.Context, empresa, usuario int, e Estadia, dia time.Time, c NuevoCargo) (int64, error) {
	codigo := strings.ToUpper(strings.TrimSpace(c.Producto))
	ps, err := s.fac.ProductosParaVender(ctx, empresa, codigo, "")
	if err != nil {
		return 0, err
	}
	var p *facturacion.Producto
	for i := range ps {
		if ps[i].Codigo == codigo {
			p = &ps[i]
		}
	}
	if p == nil {
		return 0, contab.ValidationError{"el producto " + codigo + " no existe o no está activo"}
	}
	cant := strings.TrimSpace(c.Cantidad)
	if cant == "" {
		cant = "1"
	}
	item := cpe.Item{Producto: p.Codigo, Unidad: p.Unidad, CodigoSunat: p.CodigoSunat, Descripcion: primero(strings.TrimSpace(c.Descripcion), p.Descripcion),
		Cantidad: cant, ValorUnitario: p.ValorUnitario, TipoIGV: p.TipoIGV, CuentaVentas: p.CuentaVentas, CentroCosto: c.CentroCosto}
	tasa, err := s.fac.TasaComprobante(ctx, empresa, dia.Format("2006-01-02"), []cpe.Item{item})
	if err != nil {
		return 0, err
	}
	if c.Precio > 0 {
		item.ValorUnitario = valorSinIGV(c.Precio, p.TipoIGV, tasa)
	}
	v := cpe.Comprobante{FechaEmision: dia.Format("2006-01-02"), Moneda: "PEN", Operacion: 1, PorcentajeIGV: tasa, ClienteTipoDoc: e.ClienteTipo,
		ClienteDoc: primero(e.ClienteDoc, "-"), ClienteNombre: e.ClienteNombre, Items: []cpe.Item{item},
		Observaciones: fmt.Sprintf("Estadía %s · habitación %s", e.Codigo(), e.Habitacion)}
	calc := v
	calc.Tipo = cpe.Boleta
	if err := cpe.Calcular(&calc); err != nil {
		return 0, contab.ValidationError{"cantidad o precio inválido: " + err.Error()}
	}
	importe, _ := money.ParseAmount(calc.Totales.Total)
	orden, err := s.fac.GuardarOrden(ctx, empresa, usuario, 0, v, "")
	if err != nil {
		return 0, err
	}
	folio := c.Folio
	if folio != "B" {
		folio = "A"
	}
	var id int64
	var origen *money.Amount
	var tc *money.Rate
	if c.MonedaOrigen == "" || c.MonedaOrigen == "PEN" {
		c.MonedaOrigen = "PEN"
	} else {
		origen, tc = &c.ImporteOrigen, &c.TCOrigen
	}
	err = s.pool.QueryRow(ctx, `INSERT INTO hot_cargos (empresa_id, estadia_id, fecha, concepto, descripcion, importe, orden_id, folio, usuario_id,
			moneda_origen, importe_origen, tc_origen)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,NULLIF($9, 0),$10,$11,$12) RETURNING id`, empresa, e.ID, dia, c.Concepto, item.Descripcion, importe, orden, folio,
		usuario, c.MonedaOrigen, origen, tc).Scan(&id)
	if err != nil {
		s.fac.AnularOrden(ctx, empresa, orden)
		if strings.Contains(err.Error(), "hot_cargos_noche") {
			return 0, contab.ValidationError{"esa noche ya está cargada"}
		}
	}
	return id, err
}

// AgregarCargo adds a service, consumption or adjustment to the folio of a
// stay in house, dated today.
func (s *Service) AgregarCargo(ctx context.Context, empresa, usuario int, estadia int64, c NuevoCargo) (int64, error) {
	e, err := s.Estadia(ctx, empresa, estadia)
	if err != nil {
		return 0, err
	}
	if e.Estado != EnCasa {
		return 0, contab.ValidationError{"la estadía ya está cerrada"}
	}
	if c.Concepto != "consumo" && c.Concepto != "ajuste" {
		c.Concepto = "servicio"
	}
	return s.cargar(ctx, empresa, usuario, e, Hoy(), c)
}

// AnularCargo voids a line of a folio not invoiced yet, with its reason;
// it needs the hotel_anular permission.
func (s *Service) AnularCargo(ctx context.Context, empresa, usuario int, cargo int64, motivo string, puede bool) error {
	motivo = strings.TrimSpace(motivo)
	switch {
	case !puede:
		return contab.ValidationError{"anular un cargo requiere el permiso de anular cargos del hotel"}
	case motivo == "":
		return contab.ValidationError{"indique el motivo"}
	}
	var orden *int64
	var anulado bool
	if err := s.pool.QueryRow(ctx, `SELECT orden_id, anulado FROM hot_cargos WHERE id=$1 AND empresa_id=$2`, cargo, empresa).Scan(&orden, &anulado); err != nil {
		return contab.ValidationError{"el cargo no existe"}
	}
	if anulado {
		return contab.ValidationError{"el cargo ya está anulado"}
	}
	var facturado bool
	s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM ordenes_venta_canjes k JOIN cpe x ON x.id = k.cpe_id
		WHERE k.orden_id = $1 AND x.estado NOT IN ('anulado', 'rechazado'))`, orden).Scan(&facturado)
	if facturado {
		return contab.ValidationError{"el cargo ya está facturado: anule su comprobante con una nota de crédito"}
	}
	if orden != nil {
		if err := s.fac.AnularOrden(ctx, empresa, *orden); err != nil {
			return err
		}
	}
	_, err := s.pool.Exec(ctx, `UPDATE hot_cargos SET anulado=true, motivo=$3 WHERE id=$1 AND empresa_id=$2`, cargo, empresa, motivo)
	return err
}

// Dia is a hotel day closed.
type Dia struct {
	Fecha          time.Time
	Noches, NoShow int
	Usuario        string
	Cerrado        time.Time
}

// UltimoDia is the last hotel day closed, if any.
func (s *Service) UltimoDia(ctx context.Context, empresa int) (*Dia, error) {
	var d Dia
	err := s.pool.QueryRow(ctx, `SELECT d.fecha, d.noches, d.no_show, COALESCE(u.alias, ''), d.cerrado FROM hot_dias d
		LEFT JOIN usuarios u ON u.id = d.usuario_id WHERE d.empresa_id=$1 ORDER BY d.fecha DESC LIMIT 1`, empresa).
		Scan(&d.Fecha, &d.Noches, &d.NoShow, &d.Usuario, &d.Cerrado)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &d, err
}

// CerrarDia closes a hotel day (the night audit): it charges that night to
// every stay in house at its price, with the setup's lodging service (or
// the room type's), and marks as no-show the bookings due that day or
// before that did not check in. A day closes once; a night is never
// charged twice.
func (s *Service) CerrarDia(ctx context.Context, empresa, usuario int, dia time.Time) (Dia, error) {
	r := Dia{Fecha: dia}
	if dia.IsZero() || dia.After(Hoy()) {
		return r, contab.ValidationError{"el día a cerrar no puede ser posterior a hoy"}
	}
	var cerrado bool
	s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM hot_dias WHERE empresa_id=$1 AND fecha=$2)`, empresa, dia).Scan(&cerrado)
	if cerrado {
		return r, contab.ValidationError{"el día " + fecha(dia) + " ya está cerrado"}
	}
	cfg, err := s.Config(ctx, empresa)
	if err != nil {
		return r, err
	}
	rows, err := s.pool.Query(ctx, estadiaSelect+` WHERE e.empresa_id=$1 AND e.estado = 'en_casa' AND e.llegada <= $2
			AND NOT EXISTS (SELECT 1 FROM hot_cargos c WHERE c.estadia_id = e.id AND c.fecha = $2 AND c.concepto = 'noche' AND NOT c.anulado)
		ORDER BY h.numero`, empresa, dia)
	if err != nil {
		return r, err
	}
	list, err := pgx.CollectRows(rows, scanEstadia)
	if err != nil {
		return r, err
	}
	for _, e := range list {
		if err := s.cargarNoche(ctx, empresa, usuario, cfg, e, dia); err != nil {
			return r, err
		}
		r.Noches++
	}
	rows, err = s.pool.Query(ctx, `UPDATE hot_reservas r SET estado='no_show', modificado=now()
		WHERE r.empresa_id=$1 AND r.estado IN ('tentativa', 'confirmada') AND r.llegada <= $2
			AND NOT EXISTS (SELECT 1 FROM hot_estadias e WHERE e.reserva_id = r.id)
		RETURNING r.id`, empresa, dia)
	if err != nil {
		return r, err
	}
	noShow, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return r, err
	}
	r.NoShow = len(noShow)
	// each keeps the penalty its policies give for not showing
	for _, id := range noShow {
		res, err := s.Reserva(ctx, empresa, id)
		if err != nil {
			return r, err
		}
		if _, err := s.pool.Exec(ctx, `UPDATE hot_reservas SET penalidad=$2 WHERE id=$1`, id, res.PenalidadSegun(dia, true)); err != nil {
			return r, err
		}
	}
	// the rooms occupied are made up the next morning
	if _, err := s.pool.Exec(ctx, `UPDATE hot_habitaciones h SET estado_limpieza='sucia', limpieza_cambio=now(), limpieza_usuario_id=NULLIF($2, 0)
		WHERE h.empresa_id=$1 AND h.estado_limpieza = 'limpia'
			AND EXISTS (SELECT 1 FROM hot_estadias e WHERE e.habitacion_id = h.id AND e.estado = 'en_casa')`, empresa, usuario); err != nil {
		return r, err
	}
	_, err = s.pool.Exec(ctx, `INSERT INTO hot_dias (empresa_id, fecha, noches, no_show, usuario_id) VALUES ($1,$2,$3,$4,NULLIF($5, 0))`,
		empresa, dia, r.Noches, r.NoShow, usuario)
	return r, err
}

// cargarNoche charges a night to a stay at its price, with its room type's
// lodging service or the setup's.
func (s *Service) cargarNoche(ctx context.Context, empresa, usuario int, cfg Config, e Estadia, dia time.Time) error {
	var producto string
	s.pool.QueryRow(ctx, `SELECT t.producto FROM hot_habitaciones h JOIN hot_tipos t ON t.id = h.tipo_id WHERE h.id=$1`, e.HabitacionID).Scan(&producto)
	producto = primero(producto, cfg.ProductoAlojamiento)
	if producto == "" {
		return contab.ValidationError{"indique el producto del alojamiento en la configuración del hotel"}
	}
	precio := e.Precio
	desc := fmt.Sprintf("Alojamiento hab. %s noche del %s", e.Habitacion, fecha(dia))
	if e.ReservaID != 0 {
		var congelado, descuento money.Amount
		if err := s.pool.QueryRow(ctx, `SELECT n.base + n.adicional + n.ajuste - n.descuento, n.descuento FROM hot_reserva_noches n
				JOIN hot_estadias x ON x.reserva_id = n.reserva_id AND x.reserva_linea = n.linea WHERE x.id=$1 AND n.fecha=$2`, e.ID, dia).
			Scan(&congelado, &descuento); err == nil {
			precio = congelado
			if descuento > 0 { // the discount shows in the voucher
				desc += fmt.Sprintf(" (promoción: -%s)", descuento.Display())
			}
		}
	}
	nc := NuevoCargo{Producto: producto, Precio: precio, Concepto: "noche", Descripcion: desc}
	if e.Moneda == "USD" {
		// a night in dollars is charged in soles at the hotel's selling rate of the day
		tc, err := s.TipoCambioHotel(ctx, empresa, dia)
		if err != nil {
			return err
		}
		nc.MonedaOrigen, nc.ImporteOrigen, nc.TCOrigen = "USD", precio, tc.Venta
		nc.Precio = tc.ASoles(precio)
		nc.Descripcion += fmt.Sprintf(" (US$ %s a %s)", precio.Display(), tc.Venta.Display())
	}
	if _, err := s.cargar(ctx, empresa, usuario, e, dia, nc); err != nil {
		return err
	}
	return s.cargarComponentes(ctx, empresa, usuario, e, dia)
}

// cargarComponentes charges a stay with the components of its booking's
// package that go with a night (those of the stay, with the first night
// charged), each as its own line at its allocated price.
func (s *Service) cargarComponentes(ctx context.Context, empresa, usuario int, e Estadia, dia time.Time) error {
	if e.ReservaID == 0 {
		return nil
	}
	rows, err := s.pool.Query(ctx, `SELECT c.id, c.producto, c.descripcion, trim_scale(c.cantidad)::text, c.importe, c.alimentacion, c.centro_costo
		FROM hot_reserva_componentes c JOIN hot_estadias x ON x.reserva_id = c.reserva_id AND x.reserva_linea = c.linea
		WHERE x.id=$1 AND c.cargo_id IS NULL AND (c.fecha = $2 OR c.fecha IS NULL) ORDER BY c.fecha NULLS FIRST, c.id`, e.ID, dia)
	if err != nil {
		return err
	}
	type componente struct {
		id                       int64
		producto, desc, cantidad string
		importe                  money.Amount
		alimentacion             bool
		centro                   string
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (componente, error) {
		var c componente
		return c, row.Scan(&c.id, &c.producto, &c.desc, &c.cantidad, &c.importe, &c.alimentacion, &c.centro)
	})
	if err != nil {
		return err
	}
	for _, c := range list {
		if c.importe <= 0 {
			continue
		}
		concepto := "paquete"
		if c.alimentacion {
			concepto = "alimentacion"
		}
		desc := c.desc
		if c.cantidad != "1" {
			desc = c.cantidad + " × " + desc
		}
		// one line for the whole quantity, so the allocated price adds up to the cent
		cargo, err := s.cargar(ctx, empresa, usuario, e, dia, NuevoCargo{Producto: c.producto, Precio: c.importe, Concepto: concepto,
			Descripcion: desc + " (paquete)", CentroCosto: c.centro})
		if err != nil {
			return err
		}
		if _, err := s.pool.Exec(ctx, `UPDATE hot_reserva_componentes SET cargo_id=$2 WHERE id=$1`, c.id, cargo); err != nil {
			return err
		}
	}
	return nil
}

func primero(v ...string) string {
	for _, x := range v {
		if x != "" {
			return x
		}
	}
	return ""
}

// ActualizarHuesped corrects the residence and travel data of a guest's
// record: nationality, country of residence, place of origin, reason for
// the trip, Andean card and date of entry into the country (what the
// monthly statistics and an exported lodging use).
func (s *Service) ActualizarHuesped(ctx context.Context, empresa int, h Huesped) error {
	t, err := s.pool.Exec(ctx, `UPDATE hot_huespedes SET nacionalidad=$3, pais_residencia=$4, procedencia=$5, motivo_viaje=$6, tarjeta_andina=$7,
			ingreso_pais=$8
		WHERE id=$1 AND empresa_id=$2`, h.ID, empresa, strings.ToUpper(strings.TrimSpace(h.Nacionalidad)),
		strings.ToUpper(strings.TrimSpace(h.PaisResidencia)), strings.ToUpper(strings.TrimSpace(h.Procedencia)), strings.TrimSpace(h.MotivoViaje),
		strings.ToUpper(strings.TrimSpace(h.TarjetaAndina)), h.IngresoPais)
	if err == nil && t.RowsAffected() == 0 {
		err = contab.ValidationError{"el huésped no existe"}
	}
	return err
}

package hotel

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"contabb/internal/money"
)

// ---- reportes ----

// Ocupacion is the occupancy of a day or a room type: the rooms that could
// be sold (active and not blocked), those sold (nights charged) and what
// the nights brought in, before IGV.
type Ocupacion struct {
	Fecha       time.Time
	Clave       string // the room type's code, by type
	Nombre      string
	Disponibles int
	Vendidas    int
	Ingreso     money.Amount
}

// Porcentaje is the occupancy rate, as a percentage with one decimal.
func (o Ocupacion) Porcentaje() string { return porcentaje(o.Vendidas, o.Disponibles) }

// ADR is the average daily rate: the lodging income per room sold.
func (o Ocupacion) ADR() money.Amount { return dividir(o.Ingreso, o.Vendidas) }

// RevPAR is the lodging income per room available.
func (o Ocupacion) RevPAR() money.Amount { return dividir(o.Ingreso, o.Disponibles) }

func porcentaje(n, d int) string {
	if d == 0 {
		return "0.0"
	}
	return fmt.Sprintf("%.1f", float64(n)*100/float64(d))
}

func dividir(a money.Amount, n int) money.Amount {
	if n == 0 {
		return 0
	}
	return money.Amount((int64(a)*2 + int64(n)) / (int64(n) * 2)) // rounded half up
}

// nochesVendidas lists, for SQL, the nights charged between $2 and $3 with
// their room type and income before IGV (from the lines of their order).
const nochesVendidas = `SELECT c.fecha, h.tipo_id, c.estadia_id,
		(SELECT COALESCE(sum(l.subtotal), 0) FROM ordenes_venta_lineas l WHERE l.orden_id = c.orden_id) AS ingreso
	FROM hot_cargos c JOIN hot_estadias e ON e.id = c.estadia_id JOIN hot_habitaciones h ON h.id = e.habitacion_id
	WHERE c.empresa_id=$1 AND c.concepto = 'noche' AND NOT c.anulado AND c.fecha BETWEEN $2 AND $3`

// disponibles counts, for SQL, the active rooms not blocked on day d.fecha.
const disponibles = `h.empresa_id=$1 AND h.activo AND NOT COALESCE(d.fecha BETWEEN h.bloqueo_desde AND h.bloqueo_hasta, false)`

// OcupacionDiaria is the occupancy of each day between two dates. A day is
// sold once the day close (or the check-out) charged its nights.
func (s *Service) OcupacionDiaria(ctx context.Context, empresa int, desde, hasta time.Time) ([]Ocupacion, error) {
	rows, err := s.pool.Query(ctx, `WITH d AS (SELECT g::date AS fecha FROM generate_series($2::date, $3::date, '1 day') g),
			n AS (`+nochesVendidas+`)
		SELECT d.fecha, '', '', (SELECT count(*) FROM hot_habitaciones h WHERE `+disponibles+`)::int,
			(SELECT count(*) FROM n WHERE n.fecha = d.fecha)::int,
			(SELECT round(COALESCE(sum(n.ingreso), 0), 2) FROM n WHERE n.fecha = d.fecha)
		FROM d ORDER BY d.fecha`, empresa, desde, hasta)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Ocupacion])
}

// OcupacionPorTipo is the occupancy of each room type between two dates.
func (s *Service) OcupacionPorTipo(ctx context.Context, empresa int, desde, hasta time.Time) ([]Ocupacion, error) {
	rows, err := s.pool.Query(ctx, `WITH d AS (SELECT g::date AS fecha FROM generate_series($2::date, $3::date, '1 day') g),
			n AS (`+nochesVendidas+`)
		SELECT $2::date, t.codigo, t.descripcion,
			(SELECT count(*) FROM d, hot_habitaciones h WHERE h.tipo_id = t.id AND `+disponibles+`)::int,
			(SELECT count(*) FROM n WHERE n.tipo_id = t.id)::int,
			(SELECT round(COALESCE(sum(n.ingreso), 0), 2) FROM n WHERE n.tipo_id = t.id)
		FROM hot_tipos t WHERE t.empresa_id=$1 AND (t.activo OR EXISTS (SELECT 1 FROM n WHERE n.tipo_id = t.id)) ORDER BY t.codigo`,
		empresa, desde, hasta)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Ocupacion])
}

// SumarOcupacion adds up the occupancy of several days or types.
func SumarOcupacion(list []Ocupacion) Ocupacion {
	var t Ocupacion
	for _, o := range list {
		t.Disponibles += o.Disponibles
		t.Vendidas += o.Vendidas
		t.Ingreso += o.Ingreso
	}
	return t
}

// Ingreso is what the folios charged between two dates by concept and,
// for the till's consumptions, by area: before IGV and with it.
type Ingreso struct {
	Concepto        string
	Area, Nombre    string
	Cargos          int
	Subtotal, Total money.Amount
}

// Ingresos sums the folio charges not voided between two dates.
func (s *Service) Ingresos(ctx context.Context, empresa int, desde, hasta time.Time) ([]Ingreso, error) {
	rows, err := s.pool.Query(ctx, `SELECT c.concepto, COALESCE(it.x->>'area', ''), COALESCE(a.descripcion, ''), count(DISTINCT c.id)::int,
			round(sum((it.x->>'subtotal')::numeric), 2), round(sum((it.x->>'total')::numeric), 2)
		FROM hot_cargos c JOIN ordenes_venta o ON o.id = c.orden_id CROSS JOIN LATERAL jsonb_array_elements(o.datos->'items') it(x)
			LEFT JOIN pos_areas a ON a.empresa_id = c.empresa_id AND a.codigo = it.x->>'area'
		WHERE c.empresa_id=$1 AND NOT c.anulado AND c.fecha BETWEEN $2 AND $3
		GROUP BY 1, 2, 3 ORDER BY array_position(ARRAY['noche', 'consumo', 'servicio', 'ajuste'], c.concepto), 2`, empresa, desde, hasta)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Ingreso])
}

// Registrado is a guest of the guest register: a stay that overlaps the
// period, and who was in it.
type Registrado struct {
	Estadia                  int
	Habitacion               string
	Ingreso                  time.Time  // the check-in day
	Salida                   *time.Time // the check-out day; nil: still in house
	SalidaPrevista           time.Time
	TipoDoc, NumeroDoc       string
	Nombres, Apellidos       string
	Nacionalidad, Residencia string
	Procedencia              string
	FechaNacimiento          *time.Time
	Sexo, Profesion, Motivo  string
	TarjetaAndina            string
	Titular                  bool
}

// Codigo is the stay's printed number.
func (r Registrado) Codigo() string { return fmt.Sprintf("E-%06d", r.Estadia) }

// Documento is the guest's document, its kind and number.
func (r Registrado) Documento() string { return nombreDoc[r.TipoDoc] + " " + r.NumeroDoc }

// RegistroHuespedes is the guest register of a period: every guest of the
// stays in house some day between two dates, by check-in.
func (s *Service) RegistroHuespedes(ctx context.Context, empresa int, desde, hasta time.Time) ([]Registrado, error) {
	rows, err := s.pool.Query(ctx, `SELECT e.numero, h.numero, e.llegada, (e.checkout AT TIME ZONE 'America/Lima')::date, e.salida_prevista,
			g.tipo_doc, g.numero_doc, g.nombres, g.apellidos, g.nacionalidad, g.pais_residencia, g.procedencia, g.fecha_nacimiento, g.sexo,
			g.profesion, g.motivo_viaje, g.tarjeta_andina, x.titular
		FROM hot_estadias e JOIN hot_habitaciones h ON h.id = e.habitacion_id JOIN hot_estadia_huespedes x ON x.estadia_id = e.id
			JOIN hot_huespedes g ON g.id = x.huesped_id
		WHERE e.empresa_id=$1 AND e.llegada <= $3 AND COALESCE((e.checkout AT TIME ZONE 'America/Lima')::date, $3) >= $2
		ORDER BY e.llegada, e.numero, x.titular DESC, g.nombres`, empresa, desde, hasta)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Registrado])
}

// Origen is a row of the monthly statistics: the guests resident in Peru
// by where they come from, or the non-residents by country of residence.
type Origen struct {
	Residente      bool
	Lugar          string
	Arribos        int // guests who checked in that month
	Pernoctaciones int // guest-nights charged that month
}

// Estadistica is the monthly statistics of arrivals and overnight stays a
// lodging establishment reports: its capacity, its occupancy and its
// guests by residence.
type Estadistica struct {
	Anio, Mes                  int
	Dias, Habitaciones, Plazas int
	Ocupacion                  Ocupacion // the month's rooms
	Origenes                   []Origen
	Nacionales, Extranjeros    Origen // subtotals
}

// Total adds up all the guests.
func (e Estadistica) Total() Origen {
	return Origen{Arribos: e.Nacionales.Arribos + e.Extranjeros.Arribos,
		Pernoctaciones: e.Nacionales.Pernoctaciones + e.Extranjeros.Pernoctaciones}
}

// TasaCamas is the occupancy of the places: guest-nights over the places
// that could be used in the month.
func (e Estadistica) TasaCamas() string { return porcentaje(e.Total().Pernoctaciones, e.Plazas*e.Dias) }

// Permanencia is the average stay, in nights per arrival.
func (o Origen) Permanencia() string {
	if o.Arribos == 0 {
		return "0.00"
	}
	return fmt.Sprintf("%.2f", float64(o.Pernoctaciones)/float64(o.Arribos))
}

// EstadisticaMensual builds the statistics of a month. A guest resides in
// Peru when the country of residence is Peru or empty.
func (s *Service) EstadisticaMensual(ctx context.Context, empresa, anio, mes int) (Estadistica, error) {
	desde := time.Date(anio, time.Month(mes), 1, 0, 0, 0, 0, time.UTC)
	hasta := desde.AddDate(0, 1, -1)
	e := Estadistica{Anio: anio, Mes: mes, Dias: hasta.Day()}
	if err := s.pool.QueryRow(ctx, `SELECT count(*)::int, COALESCE(sum(t.adultos + t.ninos), 0)::int
		FROM hot_habitaciones h JOIN hot_tipos t ON t.id = h.tipo_id WHERE h.empresa_id=$1 AND h.activo`, empresa).
		Scan(&e.Habitaciones, &e.Plazas); err != nil {
		return e, err
	}
	dias, err := s.OcupacionDiaria(ctx, empresa, desde, hasta)
	if err != nil {
		return e, err
	}
	e.Ocupacion = SumarOcupacion(dias)
	rows, err := s.pool.Query(ctx, `WITH g AS (SELECT x.estadia_id, upper(trim(hu.pais_residencia)) AS pais, upper(trim(hu.procedencia)) AS procedencia
				FROM hot_estadia_huespedes x JOIN hot_huespedes hu ON hu.id = x.huesped_id),
			u AS (SELECT g.pais, g.procedencia, 1 AS a, 0 AS p FROM g JOIN hot_estadias e ON e.id = g.estadia_id
					WHERE e.empresa_id=$1 AND e.llegada BETWEEN $2 AND $3
				UNION ALL
				SELECT g.pais, g.procedencia, 0, 1 FROM g JOIN hot_cargos c ON c.estadia_id = g.estadia_id
					WHERE c.empresa_id=$1 AND c.concepto = 'noche' AND NOT c.anulado AND c.fecha BETWEEN $2 AND $3),
			r AS (SELECT pais IN ('', 'PERU', 'PERÚ') AS residente, pais, procedencia, a, p FROM u)
		SELECT residente, CASE WHEN residente THEN COALESCE(NULLIF(procedencia, ''), 'SIN PROCEDENCIA') ELSE pais END, sum(a)::int, sum(p)::int
		FROM r GROUP BY 1, 2 ORDER BY 1 DESC, 2`, empresa, desde, hasta)
	if err != nil {
		return e, err
	}
	if e.Origenes, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Origen]); err != nil {
		return e, err
	}
	e.Nacionales.Residente = true
	for _, o := range e.Origenes {
		t := &e.Extranjeros
		if o.Residente {
			t = &e.Nacionales
		}
		t.Arribos += o.Arribos
		t.Pernoctaciones += o.Pernoctaciones
	}
	return e, nil
}

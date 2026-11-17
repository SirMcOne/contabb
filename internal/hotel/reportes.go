package hotel

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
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
		GROUP BY 1, 2, 3 ORDER BY array_position(ARRAY['noche', 'alimentacion', 'paquete', 'consumo', 'servicio', 'ajuste'], c.concepto), 2`, empresa, desde, hasta)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Ingreso])
}

// Cortes of the income by segment, in the order of the report's selector.
var CortesSegmento = []struct{ Codigo, Nombre string }{{"canal", "Canal"}, {"plan", "Plan tarifario"}, {"paquete", "Paquete"},
	{"promocion", "Promoción"}}

// Segmento is what the nights charged brought in for a channel, a plan, a
// package or a promotion: the rooms sold, the lodging and the package's
// components before IGV, and the promotions' discounts before IGV.
type Segmento struct {
	Clave, Nombre string
	Noches        int
	Alojamiento   money.Amount
	Paquete       money.Amount
	Descuento     money.Amount
}

// ADR is the lodging income per room sold.
func (g Segmento) ADR() money.Amount { return dividir(g.Alojamiento, g.Noches) }

// Total is the lodging and the package's components.
func (g Segmento) Total() money.Amount { return g.Alojamiento + g.Paquete }

// Participacion is the segment's share of the total income, in percent.
func (g Segmento) Participacion(t Segmento) string { return porcentaje(int(g.Total()), int(t.Total())) }

// Segmentos sums the nights charged between two dates, and the components
// of their packages, by channel, plan, package or promotion (corte). A
// stay with no booking is a walk-in at the rack rate, like a booking with
// no plan. A night with two cumulative promotions counts in both, each with its share of the
// discount; the total counts it once.
func (s *Service) Segmentos(ctx context.Context, empresa int, desde, hasta time.Time, corte string) ([]Segmento, Segmento, error) {
	rows, err := s.pool.Query(ctx, `WITH c AS (
			SELECT c.id, c.concepto, c.fecha, c.importe, c.tc_origen, e.reserva_id, e.reserva_linea,
				(SELECT COALESCE(sum(l.subtotal), 0) FROM ordenes_venta_lineas l WHERE l.orden_id = c.orden_id) AS subtotal
			FROM hot_cargos c JOIN hot_estadias e ON e.id = c.estadia_id
			WHERE c.empresa_id=$1 AND NOT c.anulado AND c.concepto IN ('noche', 'paquete', 'alimentacion') AND c.fecha BETWEEN $2 AND $3),
		p AS (SELECT reserva_id, linea, promocion_id, nombre,
				(descuento / NULLIF(sum(descuento) OVER (PARTITION BY reserva_id, linea), 0))::float8 AS parte
			FROM hot_reserva_promociones WHERE reserva_id IN (SELECT reserva_id FROM c))
		SELECT c.id, c.concepto = 'noche', COALESCE(r.canal, ''),
			CASE WHEN l.plan_id IS NULL AND l.plan = 'Rack' THEN '' ELSE COALESCE(l.plan, '') END, COALESCE(l.paquete, ''), c.subtotal,
			CASE WHEN c.concepto = 'noche' THEN COALESCE(round(n.descuento * COALESCE(c.tc_origen, 1) * c.subtotal / NULLIF(c.importe, 0), 2), 0) ELSE 0 END,
			COALESCE(p.promocion_id, 0), COALESCE(p.nombre, ''), COALESCE(p.parte, 1)
		FROM c LEFT JOIN hot_reservas r ON r.id = c.reserva_id
			LEFT JOIN hot_reserva_habitaciones l ON l.reserva_id = c.reserva_id AND l.linea = c.reserva_linea
			LEFT JOIN hot_reserva_noches n ON n.reserva_id = c.reserva_id AND n.linea = c.reserva_linea AND n.fecha = c.fecha
			LEFT JOIN p ON p.reserva_id = c.reserva_id AND p.linea = c.reserva_linea
		ORDER BY c.id, p.promocion_id`, empresa, desde, hasta)
	if err != nil {
		return nil, Segmento{}, err
	}
	defer rows.Close()
	porClave := map[string]*Segmento{}
	var list []*Segmento
	var total Segmento
	var ultimo int64
	for rows.Next() {
		var id int64
		var noche bool
		var canal, plan, paquete, promo string
		var promoID int
		var subtotal, descuento money.Amount
		var parte float64
		if err := rows.Scan(&id, &noche, &canal, &plan, &paquete, &subtotal, &descuento, &promoID, &promo, &parte); err != nil {
			return nil, Segmento{}, err
		}
		sumar := func(g *Segmento, desc money.Amount) {
			if noche {
				g.Noches++
				g.Alojamiento += subtotal
			} else {
				g.Paquete += subtotal
			}
			g.Descuento += desc
		}
		if corte != "promocion" {
			if id == ultimo {
				continue // a charge with several promotions comes once for each
			}
			parte = 1
		}
		if id != ultimo {
			sumar(&total, descuento)
			ultimo = id
		}
		var clave, nombre string
		switch corte {
		case "plan":
			clave, nombre = plan, primero(plan, "Tarifa del hotel")
		case "paquete":
			clave, nombre = paquete, primero(paquete, "Sin paquete")
		case "promocion":
			clave, nombre = fmt.Sprint(promoID), primero(promo, "Sin promoción")
		default:
			clave, nombre = canal, primero(NombreCanal[canal], "Sin reserva (walk-in)")
		}
		g := porClave[clave]
		if g == nil {
			g = &Segmento{Clave: clave, Nombre: nombre}
			porClave[clave] = g
			list = append(list, g)
		}
		sumar(g, money.Amount(math.Round(float64(descuento)*parte)))
	}
	if err := rows.Err(); err != nil {
		return nil, Segmento{}, err
	}
	out := make([]Segmento, len(list))
	for i, g := range list {
		out[i] = *g
	}
	sort.SliceStable(out, func(a, b int) bool {
		if out[a].Total() != out[b].Total() {
			return out[a].Total() > out[b].Total()
		}
		return out[a].Nombre < out[b].Nombre
	})
	return out, total, nil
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

// Estadistica is the month's figures of MINCETUR's monthly survey of
// lodging establishments (form T-1): capacity, rooms used and rate by class
// of room (chapter II), arrivals by day (III), arrivals and nights by
// residence (IV) and by reason for the trip (V).
type Estadistica struct {
	Anio, Mes                  int
	Dias, Habitaciones, Plazas int
	Ocupacion                  Ocupacion // the month's rooms
	Categorias                 []ClaseT1
	ArribosDia                 []int // by day of the month, from the 1st
	Origenes                   []Origen
	Nacionales, Extranjeros    Origen // subtotals
	Motivos                    []MotivoT1
	Edades                     Ocupantes // the arrivals by age on arrival (no birth date: an adult)
}

// ClaseT1 is a class of room in chapter II of form T-1.
type ClaseT1 struct {
	Clave, Nombre                            string
	ConBano, SinBano, Plazas                 int // rooms offered and their beds
	Arribos, HabitacionesNoche, Pernoctacion int
	TarifaConBano, TarifaSinBano             money.Amount // rack rate per night with taxes, in whole soles
}

// MotivoT1 is a reason for the trip in chapter V of form T-1, with the
// arrivals of residents and non-residents.
type MotivoT1 struct {
	Nombre                   string
	Residentes, NoResidentes int
}

// MotivosT1 are the reasons for the trip of form T-1, in its order.
var MotivosT1 = []string{"Vacaciones, recreo y ocio", "Visitar a familiares y amigos", "Educación y formación", "Salud y atención médica",
	"Religión / peregrinaciones", "Compras", "Negocios y motivos profesionales", "Trabajo remunerado en el lugar", "Otros motivos"}

// palabrasMotivo classify the reason a guest gave (in capitals, without
// accents) into a reason of form T-1; the first that matches wins.
var palabrasMotivo = []struct {
	motivo   int
	palabras []string
}{
	{6, []string{"NEGOCIO", "PROFESION", "CONGRESO", "CONFERENCIA", "REUNION", "COMERCIAL", "CORPORATIV", "CAPACITACION DE TRABAJO"}},
	{7, []string{"TRABAJO", "LABORAL", "EMPLEO"}},
	{1, []string{"FAMILIA", "AMIGO", "VISITA"}},
	{2, []string{"ESTUDIO", "EDUCA", "CURSO", "FORMACION", "UNIVERSIDAD", "ACADEMI"}},
	{3, []string{"SALUD", "MEDIC", "CLINICA", "HOSPITAL", "TRATAMIENTO", "TERMAL"}},
	{4, []string{"RELIGI", "PEREGRIN", "FIESTA PATRONAL"}},
	{5, []string{"COMPRA"}},
	{0, []string{"TURISMO", "VACACION", "RECREO", "OCIO", "PASEO", "DESCANSO", "LUNA DE MIEL", "VIAJE DE PLACER", "DEPORTE", "AVENTURA"}},
}

// MotivoT1De is the reason of form T-1 a guest's reason falls in.
func MotivoT1De(motivo string) string {
	m := clavePais(motivo)
	for _, x := range MotivosT1 {
		if m == clavePais(x) {
			return x
		}
	}
	for _, x := range palabrasMotivo {
		for _, w := range x.palabras {
			if strings.Contains(m, w) {
				return MotivosT1[x.motivo]
			}
		}
	}
	return MotivosT1[len(MotivosT1)-1]
}

// Regiones are the regions of residence of form T-1 for guests residing in
// Peru.
var Regiones = []string{"Amazonas", "Áncash", "Apurímac", "Arequipa", "Ayacucho", "Cajamarca", "Callao", "Cusco", "Huancavelica", "Huánuco",
	"Ica", "Junín", "La Libertad", "Lambayeque", "Lima", "Loreto", "Madre de Dios", "Moquegua", "Pasco", "Piura", "Puno", "San Martín",
	"Tacna", "Tumbes", "Ucayali"}

// RegionDe is the region a guest's place of origin names, in capitals: a
// region (or Cuzco, Ancash…) as written, or the place itself when it is not
// one.
func RegionDe(procedencia string) string {
	p := clavePais(procedencia)
	if p == "" {
		return "SIN REGIÓN"
	}
	for _, r := range Regiones {
		if c := clavePais(r); p == c || strings.HasPrefix(p, c+" ") || strings.HasSuffix(p, " "+c) {
			return strings.ToUpper(r)
		}
	}
	if p == "CUZCO" {
		return "CUSCO"
	}
	return p
}

// paisDe is a country of residence as the statistics show it: its name in
// Spanish, in capitals, when it is known.
func paisDe(pais string) (string, bool) {
	c := CodigoPais(pais)
	if c == "" {
		return clavePais(pais), clavePais(pais) == ""
	}
	for _, p := range Paises {
		if p.Codigo == c {
			return strings.ToUpper(p.Nombre), c == "PE"
		}
	}
	return clavePais(pais), false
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
// Peru when the country of residence is Peru or empty; residents go by the
// region of their place of origin, the others by country of residence.
// Rooms out of order the whole month are not offered.
func (s *Service) EstadisticaMensual(ctx context.Context, empresa, anio, mes int) (Estadistica, error) {
	desde := time.Date(anio, time.Month(mes), 1, 0, 0, 0, 0, time.UTC)
	hasta := desde.AddDate(0, 1, -1)
	e := Estadistica{Anio: anio, Mes: mes, Dias: hasta.Day(), ArribosDia: make([]int, hasta.Day())}
	clases := map[string]*ClaseT1{}
	for _, c := range Categorias {
		e.Categorias = append(e.Categorias, ClaseT1{Clave: c.Codigo, Nombre: c.Nombre})
	}
	for i := range e.Categorias {
		clases[e.Categorias[i].Clave] = &e.Categorias[i]
	}
	// capacity, and the rate of the type with most rooms of each class
	rows, err := s.pool.Query(ctx, `SELECT t.categoria, t.con_bano, t.plazas, t.precio, count(*)::int
		FROM hot_habitaciones h JOIN hot_tipos t ON t.id = h.tipo_id
		WHERE h.empresa_id=$1 AND h.activo AND NOT (h.bloqueo_desde IS NOT NULL AND h.bloqueo_desde <= $2 AND h.bloqueo_hasta >= $3)
		GROUP BY t.id ORDER BY count(*) DESC, t.precio`, empresa, desde, hasta)
	if err != nil {
		return e, err
	}
	for rows.Next() {
		var cat string
		var bano bool
		var plazas, n int
		var precio money.Amount
		if err := rows.Scan(&cat, &bano, &plazas, &precio, &n); err != nil {
			rows.Close()
			return e, err
		}
		c := clases[cat]
		if c == nil {
			continue
		}
		soles := (precio + 50) / 100 * 100 // whole soles
		if bano {
			c.ConBano += n
			if c.TarifaConBano == 0 {
				c.TarifaConBano = soles
			}
		} else {
			c.SinBano += n
			if c.TarifaSinBano == 0 {
				c.TarifaSinBano = soles
			}
		}
		c.Plazas += plazas * n
		e.Habitaciones += n
		e.Plazas += plazas * n
	}
	rows.Close()
	dias, err := s.OcupacionDiaria(ctx, empresa, desde, hasta)
	if err != nil {
		return e, err
	}
	e.Ocupacion = SumarOcupacion(dias)

	// each guest's arrival (once, the day the stay began) and nights
	type fila struct {
		arribo                  bool
		cat, pais, proc, motivo string
	}
	cfg, err := s.Config(ctx, empresa)
	if err != nil {
		return e, err
	}
	rows, err = s.pool.Query(ctx, `WITH g AS (SELECT x.estadia_id, hu.pais_residencia, hu.procedencia, hu.motivo_viaje, hu.fecha_nacimiento
				FROM hot_estadia_huespedes x JOIN hot_huespedes hu ON hu.id = x.huesped_id)
		SELECT true, e.llegada, t.categoria, g.pais_residencia, g.procedencia, g.motivo_viaje, g.fecha_nacimiento
		FROM g JOIN hot_estadias e ON e.id = g.estadia_id JOIN hot_habitaciones h ON h.id = e.habitacion_id JOIN hot_tipos t ON t.id = h.tipo_id
		WHERE e.empresa_id=$1 AND e.llegada BETWEEN $2 AND $3
		UNION ALL
		SELECT false, c.fecha, t.categoria, g.pais_residencia, g.procedencia, g.motivo_viaje, g.fecha_nacimiento
		FROM g JOIN hot_cargos c ON c.estadia_id = g.estadia_id JOIN hot_estadias e ON e.id = c.estadia_id
			JOIN hot_habitaciones h ON h.id = e.habitacion_id JOIN hot_tipos t ON t.id = h.tipo_id
		WHERE c.empresa_id=$1 AND c.concepto = 'noche' AND NOT c.anulado AND c.fecha BETWEEN $2 AND $3`, empresa, desde, hasta)
	if err != nil {
		return e, err
	}
	origenes := map[[2]string]*Origen{}
	motivos := map[string]*MotivoT1{}
	for _, m := range MotivosT1 {
		motivos[m] = &MotivoT1{Nombre: m}
	}
	for rows.Next() {
		var f fila
		var noche time.Time
		var nacimiento *time.Time
		if err := rows.Scan(&f.arribo, &noche, &f.cat, &f.pais, &f.proc, &f.motivo, &nacimiento); err != nil {
			rows.Close()
			return e, err
		}
		lugar, residente := paisDe(f.pais)
		if residente {
			lugar = RegionDe(f.proc)
		}
		k := [2]string{map[bool]string{true: "R", false: "N"}[residente], lugar}
		o := origenes[k]
		if o == nil {
			o = &Origen{Residente: residente, Lugar: lugar}
			origenes[k] = o
		}
		c := clases[f.cat]
		if f.arribo {
			o.Arribos++
			if c != nil {
				c.Arribos++
			}
			if d := noche.Day(); d >= 1 && d <= len(e.ArribosDia) {
				e.ArribosDia[d-1]++
			}
			edad := cfg.EdadAdultoDesde
			if nacimiento != nil {
				edad = Edad(*nacimiento, noche)
			}
			switch cfg.ClaseEdad(edad) {
			case "adulto":
				e.Edades.Adultos++
			case "nino":
				e.Edades.Ninos++
			default:
				e.Edades.Infantes++
			}
			m := motivos[MotivoT1De(f.motivo)]
			if residente {
				m.Residentes++
			} else {
				m.NoResidentes++
			}
			continue
		}
		o.Pernoctaciones++
		if c != nil {
			c.Pernoctacion++
		}
	}
	rows.Close()
	// the rooms-night by class: one per night charged
	if err := s.habitacionesNoche(ctx, empresa, desde, hasta, clases); err != nil {
		return e, err
	}
	for _, o := range origenes {
		e.Origenes = append(e.Origenes, *o)
	}
	sort.Slice(e.Origenes, func(i, j int) bool {
		a, b := e.Origenes[i], e.Origenes[j]
		return a.Residente && !b.Residente || a.Residente == b.Residente && a.Lugar < b.Lugar
	})
	e.Nacionales.Residente = true
	for _, o := range e.Origenes {
		t := &e.Extranjeros
		if o.Residente {
			t = &e.Nacionales
		}
		t.Arribos += o.Arribos
		t.Pernoctaciones += o.Pernoctaciones
	}
	for _, m := range MotivosT1 {
		e.Motivos = append(e.Motivos, *motivos[m])
	}
	return e, nil
}

// habitacionesNoche adds up, by class of room, the nights charged in a
// range.
func (s *Service) habitacionesNoche(ctx context.Context, empresa int, desde, hasta time.Time, clases map[string]*ClaseT1) error {
	rows, err := s.pool.Query(ctx, `SELECT t.categoria, count(*)::int FROM hot_cargos c JOIN hot_estadias e ON e.id = c.estadia_id
			JOIN hot_habitaciones h ON h.id = e.habitacion_id JOIN hot_tipos t ON t.id = h.tipo_id
		WHERE c.empresa_id=$1 AND c.concepto = 'noche' AND NOT c.anulado AND c.fecha BETWEEN $2 AND $3 GROUP BY 1`, empresa, desde, hasta)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var cat string
		var n int
		if err := rows.Scan(&cat, &n); err != nil {
			return err
		}
		if c := clases[cat]; c != nil {
			c.HabitacionesNoche += n
		}
	}
	return rows.Err()
}

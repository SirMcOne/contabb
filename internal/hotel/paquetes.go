package hotel

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"contabb/internal/contab"
	"contabb/internal/localization/pe/cpe"
	"contabb/internal/money"
)

// ---- paquetes ----

// Componente is a product of the catalogue a package includes: so much per
// night or per stay, for the room or for each adult, child or guest.
type Componente struct {
	Linea        int
	Producto     string
	Cantidad     string
	Frecuencia   string // "noche" or "estadia"
	Por          string // "habitacion", "adulto", "nino" or "huesped"
	Alimentacion bool   // food, which may go with an exported lodging
	CentroCosto  string // of its sales line
}

// Paquete is lodging with products of the catalogue under one price: each
// night at PrecioNoche (base occupancy, with IGV; the extras on top), the
// price shared out among the room and the components by their own selling
// prices. With no PrecioNoche it costs what its parts cost. Its plan, if
// any, prices the room and gives the policy.
type Paquete struct {
	ID             int
	Codigo, Nombre string
	PlanID         int
	Plan           string // its code
	PrecioNoche    *money.Amount
	Activo         bool
	Web            bool // sold on the public booking page
	Componentes    []Componente
}

var NombreFrecuencia = map[string]string{"noche": "por noche", "estadia": "por estadía"}

var NombrePor = map[string]string{"habitacion": "por habitación", "adulto": "por adulto", "nino": "por niño", "huesped": "por huésped"}

// Texto writes what the package includes.
func (p Paquete) Texto() string {
	var partes []string
	for _, c := range p.Componentes {
		partes = append(partes, fmt.Sprintf("%s × %s %s %s", c.Cantidad, c.Producto, NombreFrecuencia[c.Frecuencia], NombrePor[c.Por]))
	}
	return strings.Join(partes, "; ")
}

func (s *Service) Paquetes(ctx context.Context, empresa int, soloActivos bool) ([]Paquete, error) {
	rows, err := s.pool.Query(ctx, `SELECT q.id, q.codigo, q.nombre, COALESCE(q.plan_id, 0), COALESCE(p.codigo, ''), q.precio_noche, q.activo, q.web
		FROM hot_paquetes q LEFT JOIN hot_planes p ON p.id = q.plan_id WHERE q.empresa_id=$1 AND (q.activo OR NOT $2) ORDER BY q.codigo`,
		empresa, soloActivos)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Paquete, error) {
		var p Paquete
		return p, row.Scan(&p.ID, &p.Codigo, &p.Nombre, &p.PlanID, &p.Plan, &p.PrecioNoche, &p.Activo, &p.Web)
	})
	if err != nil {
		return nil, err
	}
	for i := range list {
		rows, err := s.pool.Query(ctx, `SELECT linea, producto, trim_scale(cantidad)::text, frecuencia, por, alimentacion, centro_costo
			FROM hot_paquete_componentes WHERE paquete_id=$1 ORDER BY linea`, list[i].ID)
		if err != nil {
			return nil, err
		}
		if list[i].Componentes, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Componente]); err != nil {
			return nil, err
		}
	}
	return list, nil
}

// paquete reads a package.
func (s *Service) paquete(ctx context.Context, empresa, id int) (Paquete, error) {
	list, err := s.Paquetes(ctx, empresa, false)
	if err != nil {
		return Paquete{}, err
	}
	for _, p := range list {
		if p.ID == id {
			return p, nil
		}
	}
	return Paquete{}, contab.ValidationError{"el paquete no existe"}
}

// GuardarPaquete creates a package (a code not used yet) or changes the one
// of that code, with its components.
func (s *Service) GuardarPaquete(ctx context.Context, empresa int, p Paquete) error {
	p.Codigo, p.Nombre = strings.ToUpper(strings.TrimSpace(p.Codigo)), strings.TrimSpace(p.Nombre)
	var errs contab.ValidationError
	if p.Codigo == "" || p.Nombre == "" {
		errs = append(errs, "indique el código y el nombre del paquete")
	}
	if p.PrecioNoche != nil && *p.PrecioNoche < 0 {
		errs = append(errs, "el precio del paquete no puede ser negativo")
	}
	if p.PlanID != 0 {
		if _, err := s.plan(ctx, empresa, p.PlanID); err != nil {
			errs = append(errs, "el plan tarifario del paquete no existe")
		}
	}
	var comps []Componente
	for _, c := range p.Componentes {
		c.Producto, c.CentroCosto = strings.ToUpper(strings.TrimSpace(c.Producto)), strings.ToUpper(strings.TrimSpace(c.CentroCosto))
		if c.Producto == "" {
			continue
		}
		n := fmt.Sprintf("componente %d: ", len(comps)+1)
		if strings.TrimSpace(c.Cantidad) == "" {
			c.Cantidad = "1"
		}
		if q, err := money.ParseRate(c.Cantidad); err != nil || q <= 0 {
			errs = append(errs, n+"la cantidad debe ser mayor que cero")
		}
		if c.Frecuencia == "" {
			c.Frecuencia = "noche"
		}
		if c.Por == "" {
			c.Por = "habitacion"
		}
		if NombreFrecuencia[c.Frecuencia] == "" || NombrePor[c.Por] == "" {
			errs = append(errs, n+"elija si va por noche o por estadía, y por habitación, adulto, niño o huésped")
		}
		if pr, err := s.fac.Producto(ctx, empresa, c.Producto); err != nil || !pr.Activo {
			errs = append(errs, n+"el producto "+c.Producto+" no existe o no está activo")
		}
		if c.CentroCosto != "" {
			var ok bool
			s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM tablas_generales WHERE empresa_id=$1 AND tabla=$2 AND clave=$3)`,
				empresa, contab.TablaCentrosCosto, c.CentroCosto).Scan(&ok)
			if !ok {
				errs = append(errs, n+"el centro de costo "+c.CentroCosto+" no existe")
			}
		}
		c.Linea = len(comps) + 1
		comps = append(comps, c)
	}
	if len(comps) == 0 && len(errs) == 0 {
		errs = append(errs, "agregue al menos un componente: un paquete es el alojamiento con productos del catálogo")
	}
	if len(errs) > 0 {
		return errs
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var id int
	if err := tx.QueryRow(ctx, `INSERT INTO hot_paquetes (empresa_id, codigo, nombre, plan_id, precio_noche, activo, web)
		VALUES ($1,$2,$3,NULLIF($4, 0),$5,$6,$7)
		ON CONFLICT (empresa_id, codigo) DO UPDATE SET nombre=EXCLUDED.nombre, plan_id=EXCLUDED.plan_id, precio_noche=EXCLUDED.precio_noche,
			activo=EXCLUDED.activo, web=EXCLUDED.web
		RETURNING id`, empresa, p.Codigo, p.Nombre, p.PlanID, p.PrecioNoche, p.Activo, p.Web).Scan(&id); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM hot_paquete_componentes WHERE paquete_id=$1`, id); err != nil {
		return err
	}
	for _, c := range comps {
		if _, err := tx.Exec(ctx, `INSERT INTO hot_paquete_componentes (paquete_id, linea, producto, cantidad, frecuencia, por, alimentacion, centro_costo)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`, id, c.Linea, c.Producto, c.Cantidad, c.Frecuencia, c.Por, c.Alimentacion, c.CentroCosto); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// ComponenteCotizado is a component of a package in a quote: once for the
// stay (Fecha nil) or with a night, at its share of the package's price.
type ComponenteCotizado struct {
	Fecha        *time.Time
	Producto     string
	Descripcion  string
	Cantidad     string
	Importe      money.Amount // with IGV
	Alimentacion bool
	CentroCosto  string
}

// precioCatalogo is a product's selling price with IGV on a day: what the
// package shares its price by.
func (s *Service) precioCatalogo(ctx context.Context, empresa int, codigo string, dia time.Time) (money.Amount, string, error) {
	p, err := s.fac.Producto(ctx, empresa, codigo)
	if err != nil {
		return 0, "", contab.ValidationError{"el producto " + codigo + " del paquete no existe"}
	}
	item := cpe.Item{Descripcion: p.Descripcion, Cantidad: "1", ValorUnitario: p.ValorUnitario, TipoIGV: p.TipoIGV}
	tasa, err := s.fac.TasaComprobante(ctx, empresa, dia.Format("2006-01-02"), []cpe.Item{item})
	if err != nil {
		return 0, "", err
	}
	v := cpe.Comprobante{Tipo: cpe.Boleta, Moneda: "PEN", Operacion: 1, PorcentajeIGV: tasa, Items: []cpe.Item{item}}
	if err := cpe.Calcular(&v); err != nil {
		return 0, "", err
	}
	total, _ := money.ParseAmount(v.Totales.Total)
	return total, p.Descripcion, nil
}

// componentes prices the components of a package for a stay and its people
// at their catalogue prices.
func (s *Service) componentes(ctx context.Context, empresa int, p Paquete, llegada, salida time.Time, o Ocupantes) ([]ComponenteCotizado, error) {
	var out []ComponenteCotizado
	for _, c := range p.Componentes {
		por := map[string]int{"habitacion": 1, "adulto": o.Adultos, "nino": o.Ninos, "huesped": o.Adultos + o.Ninos}[c.Por]
		if por == 0 {
			continue
		}
		q, err := money.ParseRate(c.Cantidad)
		if err != nil {
			return nil, err
		}
		q *= money.Rate(por)
		precio, desc, err := s.precioCatalogo(ctx, empresa, c.Producto, llegada)
		if err != nil {
			return nil, err
		}
		cc := ComponenteCotizado{Producto: c.Producto, Descripcion: desc, Cantidad: strings.TrimRight(strings.TrimRight(q.String(), "0"), "."),
			Importe: precio.Mul(q), Alimentacion: c.Alimentacion, CentroCosto: c.CentroCosto}
		if c.Frecuencia == "estadia" {
			out = append(out, cc)
			continue
		}
		for d := llegada; d.Before(salida); d = d.AddDate(0, 0, 1) {
			x := cc
			f := d
			x.Fecha = &f
			out = append(out, x)
		}
	}
	return out, nil
}

// repartir shares a package's fixed price out among the room's nights
// (their base and the plan's adjustment; the extras stay apart) and its
// components, in proportion to their own prices (IFRS 15). The rounding
// residue goes to the lodging: its last night.
func repartir(fijo money.Amount, noches []Noche, comps []ComponenteCotizado) {
	var hab, total money.Amount
	for _, n := range noches {
		hab += n.Base + n.Ajuste
	}
	total = hab
	for _, c := range comps {
		total += c.Importe
	}
	parte := func(a money.Amount) money.Amount {
		if total == 0 {
			return 0
		}
		return money.Amount((int64(fijo)*int64(a) + int64(total)/2) / int64(total))
	}
	resto := fijo
	for i := range comps {
		comps[i].Importe = parte(comps[i].Importe)
		resto -= comps[i].Importe
	}
	// the room's share, night by night; the residue to the last
	enHab := resto
	for i := range noches {
		v := resto / money.Amount(len(noches))
		if hab != 0 {
			v = money.Amount((int64(resto)*int64(noches[i].Base+noches[i].Ajuste) + int64(hab)/2) / int64(hab))
		}
		if i == len(noches)-1 {
			v = enHab
		}
		enHab -= v
		noches[i].Ajuste = v - noches[i].Base
	}
}

// ---- promociones ----

// Kinds of promotion.
const (
	PromoCodigo        = "codigo"
	PromoAnticipada    = "anticipada"
	PromoUltimaHora    = "ultima_hora"
	PromoEstanciaLarga = "estancia_larga"
)

var NombreTipoPromocion = map[string]string{PromoCodigo: "Código promocional", PromoAnticipada: "Reserva anticipada",
	PromoUltimaHora: "Última hora", PromoEstanciaLarga: "Estancia larga"}

// Promocion is a discount on the nights of a room: for a promotional code,
// for booking at least Dias ahead (early bird) or at most Dias ahead (last
// minute), as a percentage; or, for a long stay, NochesGratis free nights
// (the cheapest) every NochesMinimas. It holds for bookings made and
// arrivals in its windows, the room types and plans it names (none: all)
// and, with a quota, so many rooms. Not cumulative, the best one wins.
type Promocion struct {
	ID                          int
	Codigo, Nombre, Tipo        string
	DescuentoPorcentaje         money.Amount // in hundredths
	Dias                        int
	NochesMinimas, NochesGratis int
	ReservaDesde, ReservaHasta  *time.Time
	EstadiaDesde, EstadiaHasta  *time.Time
	Tipos, Planes               []int32
	Cupo                        int
	Acumulable, Activo          bool
	Usos                        int // rooms of live bookings that got it
}

// Texto writes what the promotion gives.
func (p Promocion) Texto() string {
	t := NombreTipoPromocion[p.Tipo] + ": "
	switch p.Tipo {
	case PromoEstanciaLarga:
		t += fmt.Sprintf("quédese %d noches, pague %d", p.NochesMinimas, p.NochesMinimas-p.NochesGratis)
	case PromoAnticipada:
		t += fmt.Sprintf("%s %% reservando %d días antes o más", entero(p.DescuentoPorcentaje), p.Dias)
	case PromoUltimaHora:
		t += fmt.Sprintf("%s %% reservando hasta %d días antes", entero(p.DescuentoPorcentaje), p.Dias)
	default:
		t += fmt.Sprintf("%s %% con el código %s", entero(p.DescuentoPorcentaje), p.Codigo)
	}
	if p.Acumulable {
		t += "; acumulable"
	}
	return t
}

const promocionSelect = `SELECT p.id, p.codigo, p.nombre, p.tipo, p.descuento_porcentaje, p.dias, p.noches_minimas, p.noches_gratis, p.reserva_desde,
		p.reserva_hasta, p.estadia_desde, p.estadia_hasta, p.tipos, p.planes, p.cupo, p.acumulable, p.activo,
		(SELECT count(*) FROM hot_reserva_promociones x JOIN hot_reservas r ON r.id = x.reserva_id
			WHERE x.promocion_id = p.id AND r.estado NOT IN ('cancelada') AND r.id <> $2)::int
	FROM hot_promociones p`

func (s *Service) promociones(ctx context.Context, empresa int, soloActivas bool, salvo int64) ([]Promocion, error) {
	rows, err := s.pool.Query(ctx, promocionSelect+` WHERE p.empresa_id=$1 AND (p.activo OR NOT $3) ORDER BY p.codigo`, empresa, salvo, soloActivas)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Promocion])
}

func (s *Service) Promociones(ctx context.Context, empresa int) ([]Promocion, error) {
	return s.promociones(ctx, empresa, false, 0)
}

// GuardarPromocion creates a promotion (a code not used yet) or changes the
// one of that code.
func (s *Service) GuardarPromocion(ctx context.Context, empresa int, p Promocion) error {
	p.Codigo, p.Nombre = strings.ToUpper(strings.TrimSpace(p.Codigo)), strings.TrimSpace(p.Nombre)
	var errs contab.ValidationError
	if p.Codigo == "" || p.Nombre == "" {
		errs = append(errs, "indique el código y el nombre de la promoción")
	}
	switch p.Tipo {
	case PromoEstanciaLarga:
		if p.NochesGratis < 1 || p.NochesMinimas <= p.NochesGratis {
			errs = append(errs, "una estancia larga da noches gratis de menos noches de las que pide: quédese 4, pague 3")
		}
	case PromoCodigo, PromoAnticipada, PromoUltimaHora:
		if p.DescuentoPorcentaje <= 0 || p.DescuentoPorcentaje >= 10000 {
			errs = append(errs, "el descuento va de más de 0 % a menos de 100 %")
		}
	default:
		errs = append(errs, "elija el tipo de promoción")
	}
	if p.Dias < 0 || p.Cupo < 0 {
		errs = append(errs, "los días y el cupo no pueden ser negativos")
	}
	if p.ReservaDesde != nil && p.ReservaHasta != nil && p.ReservaHasta.Before(*p.ReservaDesde) ||
		p.EstadiaDesde != nil && p.EstadiaHasta != nil && p.EstadiaHasta.Before(*p.EstadiaDesde) {
		errs = append(errs, "en las ventanas de reserva y de estadía, la fecha de fin no va antes que la de inicio")
	}
	if len(errs) > 0 {
		return errs
	}
	if p.Tipos == nil {
		p.Tipos = []int32{}
	}
	if p.Planes == nil {
		p.Planes = []int32{}
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO hot_promociones (empresa_id, codigo, nombre, tipo, descuento_porcentaje, dias, noches_minimas, noches_gratis,
			reserva_desde, reserva_hasta, estadia_desde, estadia_hasta, tipos, planes, cupo, acumulable, activo)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17)
		ON CONFLICT (empresa_id, codigo) DO UPDATE SET nombre=EXCLUDED.nombre, tipo=EXCLUDED.tipo, descuento_porcentaje=EXCLUDED.descuento_porcentaje,
			dias=EXCLUDED.dias, noches_minimas=EXCLUDED.noches_minimas, noches_gratis=EXCLUDED.noches_gratis, reserva_desde=EXCLUDED.reserva_desde,
			reserva_hasta=EXCLUDED.reserva_hasta, estadia_desde=EXCLUDED.estadia_desde, estadia_hasta=EXCLUDED.estadia_hasta, tipos=EXCLUDED.tipos,
			planes=EXCLUDED.planes, cupo=EXCLUDED.cupo, acumulable=EXCLUDED.acumulable, activo=EXCLUDED.activo`,
		empresa, p.Codigo, p.Nombre, p.Tipo, p.DescuentoPorcentaje, p.Dias, p.NochesMinimas, p.NochesGratis, p.ReservaDesde, p.ReservaHasta,
		p.EstadiaDesde, p.EstadiaHasta, p.Tipos, p.Planes, p.Cupo, p.Acumulable, p.Activo)
	return err
}

// PromoAplicada is a promotion a room got and its discount, with IGV.
type PromoAplicada struct {
	ID        int
	Nombre    string
	Descuento money.Amount
}

// Aplica tells whether the promotion holds for a stay of a room type in a
// plan booked on a day with a promotional code.
func (p Promocion) Aplica(tipo, plan int, llegada, salida, reservado time.Time, codigo string) bool {
	dentro := func(d time.Time, desde, hasta *time.Time) bool {
		return (desde == nil || !d.Before(*desde)) && (hasta == nil || !d.After(*hasta))
	}
	antes := int(llegada.Sub(reservado).Hours() / 24)
	switch {
	case !p.Activo, p.Cupo > 0 && p.Usos >= p.Cupo:
		return false
	case len(p.Tipos) > 0 && !slices.Contains(p.Tipos, int32(tipo)), len(p.Planes) > 0 && !slices.Contains(p.Planes, int32(plan)):
		return false
	case !dentro(reservado, p.ReservaDesde, p.ReservaHasta) || !dentro(llegada, p.EstadiaDesde, p.EstadiaHasta):
		return false
	}
	switch p.Tipo {
	case PromoCodigo:
		return codigo != "" && strings.EqualFold(strings.TrimSpace(codigo), p.Codigo)
	case PromoAnticipada:
		return antes >= p.Dias
	case PromoUltimaHora:
		return antes <= p.Dias
	case PromoEstanciaLarga:
		return int(salida.Sub(llegada).Hours()/24) >= p.NochesMinimas
	}
	return false
}

// descuentos is what a promotion takes off each night at its price. The
// free nights of a long stay (the cheapest) are shared out among all its
// nights by their prices, so every night keeps a price and is charged.
func (p Promocion) descuentos(noches []Noche) []money.Amount {
	d := make([]money.Amount, len(noches))
	if p.Tipo == PromoEstanciaLarga {
		gratis := len(noches) / p.NochesMinimas * p.NochesGratis
		orden := make([]int, len(noches))
		for i := range orden {
			orden[i] = i
		}
		sort.SliceStable(orden, func(a, b int) bool { return noches[orden[a]].Precio < noches[orden[b]].Precio })
		var libre, total money.Amount
		for k, i := range orden {
			if k < gratis {
				libre += noches[i].Precio
			}
			total += noches[i].Precio
		}
		if total == 0 {
			return d
		}
		resto := libre
		for i, n := range noches {
			d[i] = money.Amount((int64(libre)*int64(n.Precio) + int64(total)/2) / int64(total))
			if i == len(noches)-1 {
				d[i] = resto
			}
			resto -= d[i]
		}
		return d
	}
	for i, n := range noches {
		d[i] = pctDe(n.Precio, p.DescuentoPorcentaje)
	}
	return d
}

// aplicarPromociones takes the promotions that hold off the nights: the
// one that discounts most, or all the cumulative ones together if they
// discount more; a night never goes below zero.
func aplicarPromociones(noches []Noche, promos []Promocion) []PromoAplicada {
	type opcion struct {
		promos []Promocion
		d      []money.Amount
		total  money.Amount
	}
	var opciones []opcion
	acum := opcion{d: make([]money.Amount, len(noches))}
	for _, p := range promos {
		d := p.descuentos(noches)
		if p.Acumulable {
			acum.promos = append(acum.promos, p)
			for i := range d {
				acum.d[i] += d[i]
			}
			continue
		}
		o := opcion{promos: []Promocion{p}, d: d}
		opciones = append(opciones, o)
	}
	if len(acum.promos) > 0 {
		opciones = append(opciones, acum)
	}
	var mejor *opcion
	for i := range opciones {
		o := &opciones[i]
		for j := range o.d {
			o.d[j] = min(o.d[j], max(noches[j].Precio-1, 0)) // a night keeps a price, so it is charged
			o.total += o.d[j]
		}
		if o.total > 0 && (mejor == nil || o.total > mejor.total) {
			mejor = o
		}
	}
	if mejor == nil {
		return nil
	}
	var out []PromoAplicada
	quedan := mejor.total
	for k, p := range mejor.promos {
		var t money.Amount
		for _, x := range p.descuentos(noches) {
			t += x
		}
		t = min(t, quedan)
		if k == len(mejor.promos)-1 {
			t = quedan
		}
		quedan -= t
		out = append(out, PromoAplicada{ID: p.ID, Nombre: p.Nombre, Descuento: t})
	}
	for i := range noches {
		noches[i].Descuento = mejor.d[i]
		noches[i].Precio -= mejor.d[i]
	}
	return out
}

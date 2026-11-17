package hotel

import (
	"fmt"
	"testing"

	"contabb/internal/money"
)

// TestReportes checks the occupancy (a blocked room is not available, the
// nights charged are sold, ADR and RevPAR before IGV), the income by
// concept, the guest register and the monthly statistics by residence.
func TestReportes(t *testing.T) {
	s, _, _, ctx, emp := setupCaja(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	hoy := Hoy()
	must(s.GuardarConfig(ctx, emp, Config{HoraCheckin: "14:00", HoraCheckout: "12:00", ProductoAlojamiento: "ALOJ"}))
	must(s.GuardarTipo(ctx, emp, Tipo{Codigo: "MAT", Descripcion: "Matrimonial", Adultos: 2, Precio: 11800, Activo: true}))
	tipos, _ := s.Tipos(ctx, emp, true)
	for _, n := range []string{"101", "102", "103"} {
		must(s.GuardarHabitacion(ctx, emp, Habitacion{Numero: n, TipoID: tipos[0].ID, Activo: true}))
	}
	habs, _ := s.Habitaciones(ctx, emp, true)
	b := habs[2]
	b.BloqueoDesde, b.BloqueoHasta, b.BloqueoMotivo = &hoy, &hoy, "pintura"
	must(s.GuardarHabitacion(ctx, emp, b))
	salida := hoy.AddDate(0, 0, 2)
	e1, err := s.CheckIn(ctx, emp, 0, Entrada{HabitacionID: habs[0].ID, SalidaPrevista: salida,
		Huespedes: []Huesped{{TipoDoc: "1", NumeroDoc: "44556677", Nombres: "ANA", Apellidos: "RUIZ", Procedencia: "Arequipa"}}}, false)
	must(err)
	_, err = s.CheckIn(ctx, emp, 0, Entrada{HabitacionID: habs[1].ID, SalidaPrevista: salida, Huespedes: []Huesped{
		{TipoDoc: "7", NumeroDoc: "X1", Nombres: "JOHN", Apellidos: "SMITH", Nacionalidad: "ESTADOUNIDENSE", PaisResidencia: "Estados Unidos",
			MotivoViaje: "Turismo"},
		{TipoDoc: "7", NumeroDoc: "X2", Nombres: "JANE", Apellidos: "SMITH", Nacionalidad: "ESTADOUNIDENSE", PaisResidencia: "ESTADOS UNIDOS"}}}, false)
	must(err)
	_, err = s.CerrarDia(ctx, emp, 0, hoy)
	must(err)
	_, err = s.AgregarCargo(ctx, emp, 0, e1, NuevoCargo{Producto: "AGUA", Cantidad: "2", Concepto: "servicio"})
	must(err)
	c, err := s.AgregarCargo(ctx, emp, 0, e1, NuevoCargo{Producto: "AGUA", Concepto: "servicio"})
	must(err)
	must(s.AnularCargo(ctx, emp, 0, c, "error", true))

	dias, err := s.OcupacionDiaria(ctx, emp, hoy, hoy.AddDate(0, 0, 1))
	must(err)
	if len(dias) != 2 {
		t.Fatalf("days %+v", dias)
	}
	d := dias[0]
	if d.Disponibles != 2 || d.Vendidas != 2 || d.Ingreso != 20000 || d.Porcentaje() != "100.0" || d.ADR() != 10000 || d.RevPAR() != 10000 {
		t.Errorf("today %+v %s %v %v", d, d.Porcentaje(), d.ADR(), d.RevPAR())
	}
	if dias[1].Disponibles != 3 || dias[1].Vendidas != 0 || dias[1].Porcentaje() != "0.0" {
		t.Errorf("tomorrow %+v", dias[1])
	}
	if tot := SumarOcupacion(dias); tot.Disponibles != 5 || tot.Porcentaje() != "40.0" || tot.RevPAR() != 4000 {
		t.Errorf("total %+v", tot)
	}
	porTipo, err := s.OcupacionPorTipo(ctx, emp, hoy, hoy.AddDate(0, 0, 1))
	must(err)
	if len(porTipo) != 1 || porTipo[0].Clave != "MAT" || porTipo[0].Disponibles != 5 || porTipo[0].Vendidas != 2 || porTipo[0].Ingreso != 20000 {
		t.Errorf("by type %+v", porTipo)
	}

	ing, err := s.Ingresos(ctx, emp, hoy, hoy)
	must(err)
	if len(ing) != 2 || ing[0].Concepto != "noche" || ing[0].Cargos != 2 || ing[0].Subtotal != 20000 || ing[0].Total != 23600 ||
		ing[1].Concepto != "servicio" || ing[1].Cargos != 1 || ing[1].Subtotal != 200 || ing[1].Total != 236 {
		t.Errorf("income %+v", ing)
	}

	reg, err := s.RegistroHuespedes(ctx, emp, hoy, hoy)
	must(err)
	if len(reg) != 3 || reg[0].Codigo() != "E-000001" || reg[0].Documento() != "DNI 44556677" || reg[0].Salida != nil ||
		reg[1].Habitacion != "102" || !reg[1].Titular || reg[2].Titular {
		t.Errorf("register %+v", reg)
	}
	if reg, _ := s.RegistroHuespedes(ctx, emp, hoy.AddDate(0, 0, -10), hoy.AddDate(0, 0, -1)); len(reg) != 0 {
		t.Errorf("register before the stays %+v", reg)
	}

	est, err := s.EstadisticaMensual(ctx, emp, hoy.Year(), int(hoy.Month()))
	must(err)
	if est.Habitaciones != 3 || est.Plazas != 6 || est.Ocupacion.Vendidas != 2 || len(est.Origenes) != 2 {
		t.Fatalf("statistics %+v", est)
	}
	if o := est.Origenes[0]; !o.Residente || o.Lugar != "AREQUIPA" || o.Arribos != 1 || o.Pernoctaciones != 1 {
		t.Errorf("residents %+v", o)
	}
	if o := est.Origenes[1]; o.Residente || o.Lugar != "ESTADOS UNIDOS" || o.Arribos != 2 || o.Pernoctaciones != 2 || o.Permanencia() != "1.00" {
		t.Errorf("non-residents %+v", o)
	}
	if tot := est.Total(); tot.Arribos != 3 || tot.Pernoctaciones != 3 || est.Nacionales.Arribos != 1 || est.Extranjeros.Pernoctaciones != 2 {
		t.Errorf("totals %+v %+v %+v", tot, est.Nacionales, est.Extranjeros)
	}
	// form T-1: the class of room, arrivals by day and reasons for the trip
	if c := est.Categorias[1]; c.Clave != "doble" || c.ConBano != 3 || c.SinBano != 0 || c.Plazas != 6 || c.Arribos != 3 || c.HabitacionesNoche != 2 ||
		c.Pernoctacion != 3 || c.TarifaConBano != 11800 {
		t.Errorf("class %+v", c)
	}
	if est.Edades != (Ocupantes{Adultos: 3}) {
		t.Errorf("arrivals by age %+v", est.Edades)
	}
	if len(est.ArribosDia) != est.Dias || est.ArribosDia[hoy.Day()-1] != 3 {
		t.Errorf("arrivals by day %v", est.ArribosDia)
	}
	if m := est.Motivos; m[0].NoResidentes != 1 || m[0].Residentes != 0 || m[8].NoResidentes != 1 || m[8].Residentes != 1 {
		t.Errorf("reasons %+v", m)
	}
	for motivo, want := range map[string]string{"negocios": "Negocios y motivos profesionales", "Visita a familiares": "Visitar a familiares y amigos",
		"vacaciones": "Vacaciones, recreo y ocio", "": "Otros motivos", "Salud y atención médica": "Salud y atención médica"} {
		if got := MotivoT1De(motivo); got != want {
			t.Errorf("reason %q: %s", motivo, got)
		}
	}
	for proc, want := range map[string]string{"Arequipa": "AREQUIPA", "cusco": "CUSCO", "Cuzco": "CUSCO", "Lima Metropolitana": "LIMA", "Ancash": "ÁNCASH",
		"": "SIN REGIÓN", "Atlantida": "ATLANTIDA"} {
		if got := RegionDe(proc); got != want {
			t.Errorf("region %q: %s", proc, got)
		}
	}
}

// TestSegmentos sums the nights charged today by channel, plan, package and
// promotion: a booking with a package sold on the web, one by phone with a
// plan and two cumulative promotions, and a walk-in; the lodging adds up to
// the occupancy's income and the discounts are shared between promotions.
func TestSegmentos(t *testing.T) {
	s, ctx, emp := setup(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	hoy := Hoy()
	_, err := s.pool.Exec(ctx, `INSERT INTO productos (empresa_id, codigo, descripcion, unidad, tipo, valor_unitario) VALUES
		($1, 'DESA', 'DESAYUNO', 'ZZ', 'S', 25)`, emp)
	must(err)
	must(s.GuardarConfig(ctx, emp, Config{HoraCheckin: "14:00", HoraCheckout: "12:00", ProductoAlojamiento: "ALOJ"}))
	must(s.GuardarTipo(ctx, emp, Tipo{Codigo: "DBL", Descripcion: "Doble", Adultos: 2, Precio: 20000, Activo: true}))
	tipos, _ := s.Tipos(ctx, emp, true)
	tipo := tipos[0].ID
	for _, n := range []string{"101", "102", "103"} {
		must(s.GuardarHabitacion(ctx, emp, Habitacion{Numero: n, TipoID: tipo, Activo: true}))
	}
	habs, _ := s.Habitaciones(ctx, emp, true)
	trescientos := money.Amount(30000)
	must(s.GuardarPaquete(ctx, emp, Paquete{Codigo: "ROM", Nombre: "Romántico", PrecioNoche: &trescientos, Activo: true, Componentes: []Componente{
		{Producto: "DESA", Cantidad: "1", Frecuencia: "noche", Por: "adulto", Alimentacion: true}}}))
	paquetes, _ := s.Paquetes(ctx, emp, true)
	must(s.GuardarPlan(ctx, emp, Plan{Codigo: "CORP", Nombre: "Corporativo", Moneda: "PEN", AjustePorcentaje: -1000, Activo: true}))
	planes, _ := s.Planes(ctx, emp, true)
	must(s.GuardarPromocion(ctx, emp, Promocion{Codigo: "VERANO", Nombre: "Verano", Tipo: PromoCodigo, DescuentoPorcentaje: 2000, Acumulable: true,
		Activo: true}))
	must(s.GuardarPromocion(ctx, emp, Promocion{Codigo: "ULTIMA", Nombre: "Última hora", Tipo: PromoUltimaHora, DescuentoPorcentaje: 1000, Dias: 3,
		Acumulable: true, Activo: true}))

	r1, err := s.GuardarReserva(ctx, emp, 0, Reserva{ClienteNombre: "PAREJA", Canal: "web", Llegada: hoy, Salida: hoy.AddDate(0, 0, 2),
		Lineas: []LineaReserva{{TipoID: tipo, HabitacionID: habs[0].ID, Adultos: 2, PaqueteID: paquetes[0].ID}}}, false)
	must(err)
	r2, err := s.GuardarReserva(ctx, emp, 0, Reserva{ClienteNombre: "EMPRESA", Canal: "telefono", Llegada: hoy, Salida: hoy.AddDate(0, 0, 2),
		CodigoPromocional: "verano", Lineas: []LineaReserva{{TipoID: tipo, HabitacionID: habs[1].ID, Adultos: 2, PlanID: planes[0].ID}}}, false)
	must(err)
	if r, _ := s.Reserva(ctx, emp, r2); len(r.Promociones) != 2 {
		t.Fatalf("promotions %+v", r.Promociones)
	}
	for _, r := range []int64{r1, r2} {
		_, err = s.CheckIn(ctx, emp, 0, Entrada{ReservaID: r, Linea: 1, Huespedes: []Huesped{{TipoDoc: "1", NumeroDoc: fmt.Sprint(44556670 + r),
			Nombres: "ANA", Apellidos: "RUIZ"}}}, false)
		must(err)
	}
	_, err = s.CheckIn(ctx, emp, 0, Entrada{HabitacionID: habs[2].ID, SalidaPrevista: hoy.AddDate(0, 0, 1),
		Huespedes: []Huesped{{TipoDoc: "1", NumeroDoc: "11223344", Nombres: "LUIS", Apellidos: "PAZ"}}}, false)
	must(err)
	_, err = s.CerrarDia(ctx, emp, 0, hoy)
	must(err)

	occ, _ := s.OcupacionDiaria(ctx, emp, hoy, hoy)
	canal, tot, err := s.Segmentos(ctx, emp, hoy, hoy, "canal")
	must(err)
	if len(canal) != 3 || tot.Noches != 3 || tot.Alojamiento != occ[0].Ingreso || tot.Paquete <= 0 || tot.Descuento <= 0 {
		t.Fatalf("by channel %+v total %+v (occupancy %v)", canal, tot, occ[0].Ingreso)
	}
	nombres := map[string]Segmento{}
	for _, g := range canal {
		nombres[g.Nombre] = g
	}
	if nombres["Web"].Noches != 1 || nombres["Web"].Paquete != tot.Paquete || nombres["Teléfono"].Descuento != tot.Descuento ||
		nombres["Sin reserva (walk-in)"].Noches != 1 || nombres["Sin reserva (walk-in)"].Descuento != 0 {
		t.Errorf("by channel %+v", canal)
	}
	if canal[0].Total() < canal[1].Total() || canal[0].Participacion(tot) == "0.0" {
		t.Errorf("order %+v", canal)
	}
	plan, _, _ := s.Segmentos(ctx, emp, hoy, hoy, "plan")
	if len(plan) != 2 || !(plan[0].Nombre == "Tarifa del hotel" && plan[0].Noches == 2 || plan[1].Nombre == "Tarifa del hotel" && plan[1].Noches == 2) {
		t.Errorf("by plan %+v", plan)
	}
	paq, _, _ := s.Segmentos(ctx, emp, hoy, hoy, "paquete")
	if len(paq) != 2 || paq[0].Nombre != "Sin paquete" || paq[0].Noches != 2 || paq[1].Nombre != "Romántico" || paq[1].Paquete != tot.Paquete {
		t.Errorf("by package %+v", paq)
	}
	promo, _, _ := s.Segmentos(ctx, emp, hoy, hoy, "promocion")
	var noches int
	var desc money.Amount
	for _, g := range promo {
		noches += g.Noches
		desc += g.Descuento
	}
	if len(promo) != 3 || noches != 4 || desc != tot.Descuento || promo[0].Nombre != "Sin promoción" || promo[0].Noches != 2 {
		t.Errorf("by promotion %+v", promo)
	}
}

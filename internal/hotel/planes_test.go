package hotel

import (
	"strings"
	"testing"

	"contabb/internal/money"
)

// TestPolitica checks the penalty of a cancellation and the adjustment of
// a plan, to the cent.
func TestPolitica(t *testing.T) {
	flexible := Politica{DiasCancelacion: 3, PenalidadTipo: "noches", Penalidad: 100}
	nr := Politica{NoReembolsable: true, PenalidadTipo: "porcentaje", Penalidad: 10000, AdelantoPorcentaje: 5000}
	for _, c := range []struct {
		p      Politica
		antes  int
		noShow bool
		want   money.Amount
	}{
		{flexible, 5, false, 0},
		{flexible, 3, false, 0},
		{flexible, 2, false, 20000}, // one night
		{flexible, 0, true, 20000},
		{Politica{PenalidadTipo: "noches", Penalidad: 500}, 0, true, 60000},      // five nights, capped at the stay
		{Politica{PenalidadTipo: "porcentaje", Penalidad: 3333}, 0, true, 19998}, // 33.33 % of 600.00
		{nr, 30, false, 60000},
	} {
		if got := c.p.PenalidadPara(20000, 3, c.antes, c.noShow); got != c.want {
			t.Errorf("%+v %d %v: %d", c.p, c.antes, c.noShow, got)
		}
	}
	if nr.Adelanto(45001) != 22501 {
		t.Errorf("deposit %d", nr.Adelanto(45001))
	}
	if !strings.HasPrefix(nr.Texto(), "No reembolsable") || !strings.Contains(flexible.Texto(), "3 días") {
		t.Errorf("texts %q %q", nr.Texto(), flexible.Texto())
	}
	p := Plan{AjustePorcentaje: -1000}
	if p.Ajuste(24999) != -2500 || (Plan{AjustePorcentaje: -10000, AjusteImporte: -500}).Ajuste(1000) != -1000 {
		t.Errorf("adjustments %d", p.Ajuste(24999))
	}
}

// TestPlanesRestricciones prices stays in plans derived from the rack and
// with seasons of their own, keeps each room's policy, asks the deposit
// to confirm, gives the penalty when cancelled or not shown, and refuses
// the stays the restrictions close.
func TestPlanesRestricciones(t *testing.T) {
	s, ctx, emp := setup(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	hoy := Hoy()
	must(s.GuardarConfig(ctx, emp, Config{HoraCheckin: "14:00", HoraCheckout: "12:00", ProductoAlojamiento: "ALOJ",
		Politica: Politica{DiasCancelacion: 3, PenalidadTipo: "noches", Penalidad: 100}}))
	must(s.GuardarTipo(ctx, emp, Tipo{Codigo: "DBL", Descripcion: "Doble", Adultos: 2, MaxAdicionales: 1, Precio: 20000,
		PrecioAdultoAdicional: 5000, Activo: true}))
	tipos, _ := s.Tipos(ctx, emp, true)
	tipo := tipos[0].ID
	for _, n := range []string{"101", "102", "103"} {
		must(s.GuardarHabitacion(ctx, emp, Habitacion{Numero: n, TipoID: tipo, Activo: true}))
	}
	must(s.GuardarPlan(ctx, emp, Plan{Codigo: "NR", Nombre: "No reembolsable", AjustePorcentaje: -1000,
		Politica: Politica{NoReembolsable: true, PenalidadTipo: "porcentaje", Penalidad: 10000, AdelantoPorcentaje: 5000}, Activo: true}))
	must(s.GuardarPlan(ctx, emp, Plan{Codigo: "DES", Nombre: "Con desayuno", AjusteImporte: 2500, Incluye: "Desayuno", Activo: true}))
	planes, _ := s.Planes(ctx, emp, true)
	plan := map[string]int{}
	for _, p := range planes {
		plan[p.Codigo] = p.ID
	}
	ochenta := money.Amount(8000)
	must(s.GuardarTarifa(ctx, emp, Tarifa{TipoID: tipo, Nombre: "Alta", Desde: hoy.AddDate(0, 0, 20), Hasta: hoy.AddDate(0, 0, 30), Dias: "1234567",
		Precio: 30000, EstanciaMinima: 1, Activo: true, PrecioAdultoAdicional: &ochenta}))
	must(s.GuardarTarifa(ctx, emp, Tarifa{TipoID: tipo, Nombre: "Desayuno feriado", Desde: hoy.AddDate(0, 0, 10), Hasta: hoy.AddDate(0, 0, 12),
		Dias: "1234567", Precio: 26000, EstanciaMinima: 1, Activo: true, PlanID: plan["DES"]}))

	tres := &Ocupantes{Adultos: 3}
	for _, c := range []struct {
		plan     string
		desde, n int
		o        *Ocupantes
		total    money.Amount
	}{
		{"", 1, 2, tres, 50000},     // (200 + 50) × 2
		{"NR", 1, 2, tres, 45000},   // 250 − 10 %
		{"", 20, 1, tres, 38000},    // the season's extra: 300 + 80
		{"NR", 20, 1, tres, 34200},  // 380 − 10 %
		{"DES", 12, 2, nil, 48500},  // its own season 260, then the rack 200 + 25
		{"DES", 10, 1, tres, 31000}, // its own season, with the extra adult at the type's price: 260 + 50
	} {
		got, err := s.CotizarPlan(ctx, emp, tipo, plan[c.plan], hoy.AddDate(0, 0, c.desde), hoy.AddDate(0, 0, c.desde+c.n), c.o)
		must(err)
		if got.Total != c.total {
			t.Errorf("%s from +%d: %d, nights %+v", c.plan, c.desde, got.Total, got.Noches)
		}
	}

	// a non-refundable booking keeps its plan and policy, and asks half the stay to confirm
	r1, err := s.GuardarReserva(ctx, emp, 0, Reserva{ClienteNombre: "ANA", Llegada: hoy.AddDate(0, 0, 1), Salida: hoy.AddDate(0, 0, 3),
		Lineas: []LineaReserva{{TipoID: tipo, Adultos: 3, PlanID: plan["NR"]}}}, false)
	must(err)
	r, _ := s.Reserva(ctx, emp, r1)
	if l := r.Lineas[0]; l.Plan != "No reembolsable" || !l.NoReembolsable || l.Precio != 22500 || r.Adelanto() != 22500 {
		t.Errorf("line %+v, deposit %d", l, r.Adelanto())
	}
	var ajuste string
	s.pool.QueryRow(ctx, `SELECT sum(ajuste)::text FROM hot_reserva_noches WHERE reserva_id=$1`, r1).Scan(&ajuste)
	if ajuste != "-50.00" {
		t.Errorf("adjustment of the nights %s", ajuste)
	}
	if err := s.Confirmar(ctx, emp, r1); err == nil || !strings.Contains(err.Error(), "225.00") {
		t.Errorf("confirmed without its deposit: %v", err)
	}
	must(s.Cancelar(ctx, emp, r1, "cambio de planes"))
	if r, _ = s.Reserva(ctx, emp, r1); r.Penalidad != 45000 {
		t.Errorf("non-refundable penalty %d", r.Penalidad)
	}
	// the rack: free until 3 days before, then a night
	r2, err := s.GuardarReserva(ctx, emp, 0, Reserva{ClienteNombre: "LUIS", Llegada: hoy.AddDate(0, 0, 5), Salida: hoy.AddDate(0, 0, 7),
		Lineas: []LineaReserva{{TipoID: tipo, Adultos: 2}}}, false)
	must(err)
	r3, err := s.GuardarReserva(ctx, emp, 0, Reserva{ClienteNombre: "EVA", Llegada: hoy.AddDate(0, 0, 1), Salida: hoy.AddDate(0, 0, 3),
		Lineas: []LineaReserva{{TipoID: tipo, Adultos: 2}}}, false)
	must(err)
	must(s.Cancelar(ctx, emp, r2, "x"))
	must(s.Cancelar(ctx, emp, r3, "x"))
	a, _ := s.Reserva(ctx, emp, r2)
	b, _ := s.Reserva(ctx, emp, r3)
	if a.Penalidad != 0 || b.Penalidad != 20000 {
		t.Errorf("rack penalties %d %d", a.Penalidad, b.Penalidad)
	}
	// not shown: a night
	r4, err := s.GuardarReserva(ctx, emp, 0, Reserva{ClienteNombre: "NOE", Llegada: hoy, Salida: hoy.AddDate(0, 0, 2),
		Lineas: []LineaReserva{{TipoID: tipo, Adultos: 2}}}, false)
	must(err)
	_, err = s.CerrarDia(ctx, emp, 0, hoy)
	must(err)
	if r, _ = s.Reserva(ctx, emp, r4); r.Estado != NoShow || r.Penalidad != 20000 {
		t.Errorf("no-show %s %d", r.Estado, r.Penalidad)
	}

	// restrictions
	must(s.GuardarRestriccion(ctx, emp, Restriccion{TipoID: tipo, Desde: hoy.AddDate(0, 0, 40), Hasta: hoy.AddDate(0, 0, 40), Cerrado: true, Motivo: "evento"}))
	must(s.GuardarRestriccion(ctx, emp, Restriccion{Desde: hoy.AddDate(0, 0, 50), Hasta: hoy.AddDate(0, 0, 50), CerradoLlegada: true}))
	must(s.GuardarRestriccion(ctx, emp, Restriccion{Desde: hoy.AddDate(0, 0, 60), Hasta: hoy.AddDate(0, 0, 60), EstanciaMinima: 3}))
	must(s.GuardarRestriccion(ctx, emp, Restriccion{Desde: hoy.AddDate(0, 0, 70), Hasta: hoy.AddDate(0, 0, 70), CerradoSalida: true}))
	if err := s.GuardarRestriccion(ctx, emp, Restriccion{Desde: hoy, Hasta: hoy}); err == nil {
		t.Error("a restriction that restricts nothing")
	}
	reservar := func(desde, hasta int, sobreventa bool) error {
		_, err := s.GuardarReserva(ctx, emp, 0, Reserva{ClienteNombre: "R", Llegada: hoy.AddDate(0, 0, desde), Salida: hoy.AddDate(0, 0, hasta),
			Lineas: []LineaReserva{{TipoID: tipo, Adultos: 2}}}, sobreventa)
		return err
	}
	for _, c := range []struct {
		desde, hasta int
		ok           bool
		dice         string
	}{
		{39, 41, false, "cerrado a la venta"},
		{41, 42, true, ""},
		{50, 52, false, "llegadas"},
		{49, 51, true, ""},
		{60, 62, false, "al menos 3 noches"},
		{60, 63, true, ""},
		{68, 70, false, "salidas"},
		{68, 71, true, ""},
	} {
		err := reservar(c.desde, c.hasta, false)
		if (err == nil) != c.ok || err != nil && !strings.Contains(err.Error(), c.dice) {
			t.Errorf("+%d to +%d: %v", c.desde, c.hasta, err)
		}
	}
	if err := reservar(39, 41, true); err != nil {
		t.Errorf("the overbooking permission passes a restriction: %v", err)
	}
	// a booking already sold keeps its days after a stop sell
	r5, err := s.GuardarReserva(ctx, emp, 0, Reserva{ClienteNombre: "ANTES", Llegada: hoy.AddDate(0, 0, 80), Salida: hoy.AddDate(0, 0, 82),
		Lineas: []LineaReserva{{TipoID: tipo, Adultos: 2}}}, false)
	must(err)
	must(s.GuardarRestriccion(ctx, emp, Restriccion{Desde: hoy.AddDate(0, 0, 80), Hasta: hoy.AddDate(0, 0, 81), Cerrado: true}))
	r, _ = s.Reserva(ctx, emp, r5)
	r.Observaciones = "cambiada"
	if _, err := s.GuardarReserva(ctx, emp, 0, r, false); err != nil {
		t.Errorf("a booking sold before the stop sell: %v", err)
	}
}

package hotel

import (
	"strings"
	"testing"

	"contabb/internal/facturacion"
	"contabb/internal/money"
)

// TestConMargen moves SUNAT's rate by the hotel's margins, to three decimals.
func TestConMargen(t *testing.T) {
	if r := facturacion.ConMargen(3_750_000, -100); r != 3_713_000 {
		t.Errorf("buying %d", r)
	}
	if r := facturacion.ConMargen(3_760_000, 100); r != 3_798_000 {
		t.Errorf("selling %d", r)
	}
	tc := TipoCambio{Compra: 3_700_000, Venta: 3_720_000}
	if tc.ASoles(10000) != 37200 || tc.ADolares(37000) != 10000 || tc.ValorDolares(10000) != 37000 {
		t.Errorf("conversions %d %d", tc.ASoles(10000), tc.ADolares(37000))
	}
}

// TestPlanEnDolares prices a stay in a plan in dollars with its own
// seasons, books it in dollars, asks its deposit in soles at the hotel's
// rate and charges its nights in soles keeping the dollars and the rate.
func TestPlanEnDolares(t *testing.T) {
	s, ctx, emp := setup(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	hoy := Hoy()
	// the test rates of SUNAT: 3.70 buying, 3.72 selling
	tc, err := s.TipoCambioHotel(ctx, emp, hoy)
	must(err)
	if tc.Fijado || tc.Compra != 3_700_000 || tc.Venta != 3_720_000 {
		t.Errorf("SUNAT's rate %+v", tc)
	}
	must(s.GuardarConfig(ctx, emp, Config{HoraCheckin: "14:00", HoraCheckout: "12:00", ProductoAlojamiento: "ALOJ"}))
	must(s.fac.GuardarMargenesTC(ctx, emp, 100, 100))
	if tc, _ = s.TipoCambioHotel(ctx, emp, hoy); tc.Compra != 3_663_000 || tc.Venta != 3_757_000 {
		t.Errorf("with margins %+v", tc)
	}
	must(s.fac.GuardarTipoCambioComercial(ctx, emp, TipoCambio{Fecha: hoy, Compra: 3_650_000, Venta: 3_800_000}))
	if tc, _ = s.TipoCambioHotel(ctx, emp, hoy); !tc.Fijado || tc.Venta != 3_800_000 {
		t.Errorf("fixed %+v", tc)
	}
	if err := s.fac.GuardarTipoCambioComercial(ctx, emp, TipoCambio{Fecha: hoy, Compra: 3_900_000, Venta: 3_800_000}); err == nil {
		t.Error("buying above selling")
	}

	must(s.GuardarTipo(ctx, emp, Tipo{Codigo: "DBL", Descripcion: "Doble", Adultos: 2, MaxAdicionales: 1, Precio: 20000, PrecioAdultoAdicional: 5000, Activo: true}))
	tipos, _ := s.Tipos(ctx, emp, true)
	tipo := tipos[0].ID
	must(s.GuardarHabitacion(ctx, emp, Habitacion{Numero: "101", TipoID: tipo, Activo: true}))
	habs, _ := s.Habitaciones(ctx, emp, true)
	if err := s.GuardarPlan(ctx, emp, Plan{Codigo: "OTA", Nombre: "OTA", Moneda: "USD", AjustePorcentaje: -1000, Activo: true}); err == nil {
		t.Error("a plan in dollars derived from the rack")
	}
	must(s.GuardarPlan(ctx, emp, Plan{Codigo: "OTA", Nombre: "OTA en dólares", Moneda: "USD", Activo: true,
		Politica: Politica{PenalidadTipo: "noches", Penalidad: 100, AdelantoPorcentaje: 5000}}))
	planes, _ := s.Planes(ctx, emp, true)
	ota := planes[0].ID
	treinta := money.Amount(3000)
	must(s.GuardarTarifa(ctx, emp, Tarifa{TipoID: tipo, PlanID: ota, Nombre: "Todo el mes", Desde: hoy, Hasta: hoy.AddDate(0, 0, 30), Dias: "1234567",
		Precio: 10000, EstanciaMinima: 1, Activo: true, PrecioAdultoAdicional: &treinta}))
	must(s.GuardarTarifa(ctx, emp, Tarifa{TipoID: tipo, PlanID: ota, Nombre: "Sin adicionales", Desde: hoy.AddDate(0, 0, 50), Hasta: hoy.AddDate(0, 0, 60),
		Dias: "1234567", Precio: 9000, EstanciaMinima: 1, Activo: true}))
	if err := s.GuardarPlan(ctx, emp, Plan{Codigo: "OTA", Nombre: "OTA", Moneda: "PEN", Activo: true}); err == nil {
		t.Error("a plan with seasons changed its currency")
	}

	c, err := s.CotizarPlan(ctx, emp, tipo, ota, hoy.AddDate(0, 0, 1), hoy.AddDate(0, 0, 3), &Ocupantes{Adultos: 3})
	must(err)
	if c.Moneda != "USD" || c.Total != 26000 {
		t.Errorf("quote in dollars %s %d", c.Moneda, c.Total)
	}
	for _, x := range []struct {
		desde int
		o     *Ocupantes
		dice  string
	}{
		{35, nil, "no tiene tarifa"},
		{50, &Ocupantes{Adultos: 3}, "adicionales"},
	} {
		if _, err := s.CotizarPlan(ctx, emp, tipo, ota, hoy.AddDate(0, 0, x.desde), hoy.AddDate(0, 0, x.desde+1), x.o); err == nil ||
			!strings.Contains(err.Error(), x.dice) {
			t.Errorf("+%d: %v", x.desde, err)
		}
	}

	if _, err := s.GuardarReserva(ctx, emp, 0, Reserva{ClienteNombre: "JOHN", Moneda: "USD", Llegada: hoy, Salida: hoy.AddDate(0, 0, 2),
		Lineas: []LineaReserva{{TipoID: tipo, Adultos: 2}}}, false); err == nil || !strings.Contains(err.Error(), "moneda de la reserva") {
		t.Errorf("the rack in a booking in dollars: %v", err)
	}
	id, err := s.GuardarReserva(ctx, emp, 0, Reserva{ClienteNombre: "JOHN", Moneda: "USD", Llegada: hoy, Salida: hoy.AddDate(0, 0, 2),
		Lineas: []LineaReserva{{TipoID: tipo, HabitacionID: habs[0].ID, Adultos: 2, PlanID: ota}}}, false)
	must(err)
	r, _ := s.Reserva(ctx, emp, id)
	if r.Moneda != "USD" || r.Simbolo() != "US$" || r.Total() != 20000 || r.Adelanto() != 10000 {
		t.Errorf("booking %s %d %d", r.Moneda, r.Total(), r.Adelanto())
	}
	// the deposit asked, in soles at the hotel's selling rate of today: 100.00 × 3.80
	if err := s.Confirmar(ctx, emp, id); err == nil || !strings.Contains(err.Error(), "380.00") {
		t.Errorf("deposit in soles: %v", err)
	}
	e, err := s.CheckIn(ctx, emp, 0, Entrada{ReservaID: id, Linea: 1, Huespedes: []Huesped{{TipoDoc: "7", NumeroDoc: "X123", Nombres: "JOHN", Nacionalidad: "ESTADOS UNIDOS",
		Apellidos: "DOE"}}}, false)
	must(err)
	_, err = s.CerrarDia(ctx, emp, 0, hoy)
	must(err)
	est, _ := s.Estadia(ctx, emp, e)
	if est.Moneda != "USD" || len(est.Cargos) != 1 || est.Cargos[0].Importe != 38000 || !strings.Contains(est.Cargos[0].Descripcion, "US$ 100.00 a 3.800") {
		t.Errorf("night in soles %+v", est.Cargos)
	}
	var moneda, origen, tcOrigen string
	s.pool.QueryRow(ctx, `SELECT moneda_origen, importe_origen::text, tc_origen::text FROM hot_cargos WHERE estadia_id=$1`, e).Scan(&moneda, &origen, &tcOrigen)
	if moneda != "USD" || origen != "100.00" || tcOrigen != "3.800000" {
		t.Errorf("original of the charge %s %s %s", moneda, origen, tcOrigen)
	}
}

package hotel

import (
	"strings"
	"testing"

	"contabb/internal/money"
)

// TestEstadias checks in a booking and a walk-in, registers the guests,
// closes two hotel days (each night charged once as a sales order), adds
// and voids folio lines, and marks a booking that never came as no-show.
func TestEstadias(t *testing.T) {
	s, ctx, emp := setup(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	hoy := Hoy()
	must(s.GuardarTipo(ctx, emp, Tipo{Codigo: "MAT", Descripcion: "Matrimonial", Adultos: 2, Precio: 15000, Activo: true}))
	tipos, _ := s.Tipos(ctx, emp, true)
	for _, n := range []string{"101", "102", "103"} {
		must(s.GuardarHabitacion(ctx, emp, Habitacion{Numero: n, TipoID: tipos[0].ID, Activo: true}))
	}
	habs, _ := s.Habitaciones(ctx, emp, true)

	r1, err := s.GuardarReserva(ctx, emp, 0, Reserva{ClienteNombre: "EMPRESA SAC", ClienteDoc: "20100070970", Llegada: hoy, Salida: hoy.AddDate(0, 0, 2),
		Lineas: []LineaReserva{{TipoID: tipos[0].ID, Precio: 17700}}}, false)
	must(err)
	// a booking due later, that will not show up
	r2, err := s.GuardarReserva(ctx, emp, 0, Reserva{ClienteNombre: "NO VINO", Llegada: hoy, Salida: hoy.AddDate(0, 0, 1),
		Lineas: []LineaReserva{{TipoID: tipos[0].ID}}}, false)
	must(err)
	if l, _ := s.Llegadas(ctx, emp, hoy); len(l) != 2 {
		t.Fatalf("arrivals %d", len(l))
	}

	huesped := Huesped{TipoDoc: "7", NumeroDoc: "x1234567", Nombres: "John", Apellidos: "Smith", Nacionalidad: "Estadounidense",
		PaisResidencia: "Estados Unidos", TarjetaAndina: "ta-99"}
	if _, err := s.CheckIn(ctx, emp, 0, Entrada{ReservaID: r1, Linea: 1, HabitacionID: habs[0].ID}, false); err == nil {
		t.Error("a check-in with no guest")
	}
	if _, err := s.CheckIn(ctx, emp, 0, Entrada{ReservaID: r1, Linea: 1, HabitacionID: habs[0].ID,
		Huespedes: []Huesped{{TipoDoc: "7", NumeroDoc: "Z1", Nombres: "ANA"}}}, false); err == nil || !strings.Contains(err.Error(), "nacionalidad") {
		t.Errorf("a foreign guest without nationality: %v", err)
	}
	e1, err := s.CheckIn(ctx, emp, 0, Entrada{ReservaID: r1, Linea: 1, HabitacionID: habs[0].ID, Huespedes: []Huesped{huesped,
		{TipoDoc: "1", NumeroDoc: "12345678", Nombres: "ana", Apellidos: "ruiz"}}}, false)
	must(err)
	if _, err := s.CheckIn(ctx, emp, 0, Entrada{ReservaID: r1, Linea: 1, HabitacionID: habs[1].ID, Huespedes: []Huesped{huesped}}, false); err == nil {
		t.Error("the same room of a booking checked in twice")
	}
	e, err := s.Estadia(ctx, emp, e1)
	must(err)
	if e.Codigo() != "E-000001" || e.Habitacion != "101" || e.Precio != 17700 || e.ClienteNombre != "EMPRESA SAC" || e.ClienteTipo != "6" ||
		len(e.Huespedes) != 2 || e.Titular().NumeroDoc != "X1234567" || e.Huespedes[1].Nacionalidad != "PERUANA" {
		t.Fatalf("stay %+v", e)
	}
	if r, _ := s.Reserva(ctx, emp, r1); r.Estado != EnCasa || r.Lineas[0].Habitacion != "101" {
		t.Errorf("booking after check-in %+v", r)
	}
	if h, ok, _ := s.BuscarHuesped(ctx, emp, "7", "x1234567"); !ok || h.TarjetaAndina != "TA-99" || h.Nombre() != "JOHN SMITH" {
		t.Errorf("guest record %+v", h)
	}
	// a walk-in in the room the booking that did not come still holds
	if _, err := s.CheckIn(ctx, emp, 0, Entrada{HabitacionID: habs[0].ID, SalidaPrevista: hoy.AddDate(0, 0, 1), Huespedes: []Huesped{huesped}}, false); err == nil {
		t.Error("a walk-in into an occupied room")
	}
	e2, err := s.CheckIn(ctx, emp, 0, Entrada{HabitacionID: habs[1].ID, SalidaPrevista: hoy.AddDate(0, 0, 1),
		Huespedes: []Huesped{{TipoDoc: "1", NumeroDoc: "87654321", Nombres: "LUIS", Apellidos: "PAZ"}}}, false)
	must(err)
	// three rooms: two stays and the booking still due fill the type
	if _, err := s.CheckIn(ctx, emp, 0, Entrada{HabitacionID: habs[2].ID, SalidaPrevista: hoy.AddDate(0, 0, 1),
		Huespedes: []Huesped{{TipoDoc: "1", NumeroDoc: "11111111", Nombres: "EVA"}}}, false); err == nil || !strings.Contains(err.Error(), "libres") {
		t.Errorf("a walk-in over the availability: %v", err)
	}
	w, _ := s.Estadia(ctx, emp, e2)
	if w.ClienteNombre != "LUIS PAZ" || w.ClienteTipo != "1" || w.Precio != 15000 {
		t.Errorf("walk-in %+v", w)
	}

	// closing yesterday is fine for nobody was in; today charges both nights
	if _, err := s.CerrarDia(ctx, emp, 0, hoy.AddDate(0, 0, 1)); err == nil {
		t.Error("closed a day of the future")
	}
	if _, err := s.CerrarDia(ctx, emp, 0, hoy); err == nil || !strings.Contains(err.Error(), "producto del alojamiento") {
		t.Errorf("closed without the lodging service: %v", err)
	}
	must(s.GuardarConfig(ctx, emp, Config{HoraCheckin: "14:00", HoraCheckout: "12:00", ProductoAlojamiento: "ALOJ"}))
	d, err := s.CerrarDia(ctx, emp, 0, hoy)
	must(err)
	if d.Noches != 2 || d.NoShow != 1 {
		t.Errorf("day %+v", d)
	}
	if _, err := s.CerrarDia(ctx, emp, 0, hoy); err == nil {
		t.Error("closed a day twice")
	}
	if r, _ := s.Reserva(ctx, emp, r2); r.Estado != NoShow {
		t.Errorf("booking that did not come: %s", r.Estado)
	}
	e, _ = s.Estadia(ctx, emp, e1)
	if len(e.Cargos) != 1 || e.Cargos[0].Importe != 17700 || e.Cargos[0].Concepto != "noche" || !strings.HasPrefix(e.Cargos[0].Orden, "OV-") {
		t.Fatalf("folio %+v", e.Cargos)
	}
	o, err := s.fac.Orden(ctx, emp, e.Cargos[0].OrdenID)
	must(err)
	if o.Datos.ClienteNombre != "EMPRESA SAC" || o.Datos.Totales.Total != "177.00" || o.Datos.Items[0].Producto != "ALOJ" {
		t.Errorf("night's order %+v %+v", o.Datos.ClienteNombre, o.Datos.Totales)
	}
	// a laundry service at 23.60 and a void with its reason
	c, err := s.AgregarCargo(ctx, emp, 0, e1, NuevoCargo{Producto: "aloj", Precio: 2360, Descripcion: "LAVANDERÍA", Cantidad: "2"})
	must(err)
	if e, _ = s.Estadia(ctx, emp, e1); e.Total() != 17700+4720 {
		t.Errorf("folio total %v", e.Total().Display())
	}
	if err := s.AnularCargo(ctx, emp, 0, c, "", true); err == nil {
		t.Error("voided without a reason")
	}
	if err := s.AnularCargo(ctx, emp, 0, c, "error", false); err == nil {
		t.Error("voided without the permission")
	}
	must(s.AnularCargo(ctx, emp, 0, c, "Error de digitación", true))
	if e, _ = s.Estadia(ctx, emp, e1); e.Total() != 17700 {
		t.Errorf("folio total after voiding %v", e.Total().Display())
	}
	var anulada bool
	s.pool.QueryRow(ctx, `SELECT anulada FROM ordenes_venta WHERE id=(SELECT orden_id FROM hot_cargos WHERE id=$1)`, c).Scan(&anulada)
	if !anulada {
		t.Error("the voided charge's order is still open")
	}
	if en, _ := s.EnCasa(ctx, emp); len(en) != 2 {
		t.Errorf("in house %d", len(en))
	}
	if u, _ := s.UltimoDia(ctx, emp); u == nil || !u.Fecha.Equal(hoy) {
		t.Errorf("last day %+v", u)
	}
	_ = money.Amount(0)
}

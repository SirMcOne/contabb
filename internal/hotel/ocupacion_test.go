package hotel

import (
	"testing"
	"time"
)

// TestAcomodar checks the occupancy of a room type with a base of two
// adults and a child, one extra and a capacity of four.
func TestAcomodar(t *testing.T) {
	cfg := Config{EdadNinoDesde: 3, EdadAdultoDesde: 12}
	tipo := Tipo{Descripcion: "Familiar", Adultos: 2, Ninos: 1, MaxAdicionales: 1, AforoMaximo: 4, MaxInfantes: 1,
		PrecioAdultoAdicional: 5000, PrecioNinoAdicional: 3000, PrecioInfante: 1000}
	for _, c := range []struct {
		o       Ocupantes
		ok      bool
		extra   Adicionales
	}{
		{Ocupantes{2, 1, 0}, true, Adicionales{}},
		{Ocupantes{1, 2, 0}, true, Adicionales{}}, // a child takes the free adult place
		{Ocupantes{3, 0, 0}, true, Adicionales{Adultos: 1, PorNoche: 5000}},
		{Ocupantes{2, 2, 0}, true, Adicionales{Ninos: 1, PorNoche: 3000}},
		{Ocupantes{3, 2, 0}, false, Adicionales{}},
		{Ocupantes{2, 1, 1}, true, Adicionales{Infantes: 1, PorNoche: 1000}}, // the infant takes no place
		{Ocupantes{2, 1, 2}, false, Adicionales{}},
	} {
		got, err := tipo.Acomodar(cfg, c.o)
		if (err == nil) != c.ok || c.ok && got != c.extra {
			t.Errorf("%+v: %+v %v", c.o, got, err)
		}
	}
	cfg.InfanteAforo = true
	if _, err := tipo.Acomodar(cfg, Ocupantes{2, 2, 1}); err == nil {
		t.Error("an infant counted in a full room")
	}
	if o := cfg.Clasificar(1, []int{12, 5, 1}); o != (Ocupantes{2, 1, 1}) {
		t.Errorf("classified %+v", o)
	}
	if e, err := LeerEdades("5, 2;10"); err != nil || len(e) != 3 || e[2] != 10 {
		t.Errorf("ages %v %v", e, err)
	}
	if _, err := LeerEdades("cinco"); err == nil {
		t.Error("an age in words")
	}
	nac := time.Date(2014, 11, 15, 0, 0, 0, 0, time.UTC)
	if Edad(nac, time.Date(2026, 11, 14, 0, 0, 0, 0, time.UTC)) != 11 || Edad(nac, time.Date(2026, 11, 15, 0, 0, 0, 0, time.UTC)) != 12 {
		t.Error("age on the birthday")
	}
}

// TestReservaEdades books a room with a child and an extra adult: the
// nights keep the price quoted (rate plus extras) though the rate changes
// later, and the day close charges it.
func TestReservaEdades(t *testing.T) {
	s, ctx, emp := setup(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	hoy := Hoy()
	must(s.GuardarConfig(ctx, emp, Config{HoraCheckin: "14:00", HoraCheckout: "12:00", ProductoAlojamiento: "ALOJ"}))
	must(s.GuardarTipo(ctx, emp, Tipo{Codigo: "FAM", Descripcion: "Familiar", Adultos: 2, Ninos: 1, MaxAdicionales: 1, Precio: 17700,
		PrecioAdultoAdicional: 5900, PrecioNinoAdicional: 3000, Activo: true}))
	tipos, _ := s.Tipos(ctx, emp, true)
	must(s.GuardarHabitacion(ctx, emp, Habitacion{Numero: "201", TipoID: tipos[0].ID, Activo: true}))
	habs, _ := s.Habitaciones(ctx, emp, true)
	linea := LineaReserva{TipoID: tipos[0].ID, HabitacionID: habs[0].ID, Adultos: 3, Edades: "8, 15"}
	if _, err := s.GuardarReserva(ctx, emp, 0, Reserva{ClienteNombre: "FAMILIA", Llegada: hoy, Salida: hoy.AddDate(0, 0, 2),
		Lineas: []LineaReserva{linea}}, false); err == nil {
		t.Error("four adults and a child in a room for three and an extra")
	}
	linea.Adultos = 2 // 2 adults + 15 years (adult) + 8 years (child): an extra adult
	r1, err := s.GuardarReserva(ctx, emp, 0, Reserva{ClienteNombre: "FAMILIA", Llegada: hoy, Salida: hoy.AddDate(0, 0, 2), Lineas: []LineaReserva{linea}}, false)
	must(err)
	r, _ := s.Reserva(ctx, emp, r1)
	if l := r.Lineas[0]; l.Precio != 23600 || l.Ninos != 2 || l.Edades != "8, 15" {
		t.Errorf("line %+v", l)
	}
	var n int
	var total string
	s.pool.QueryRow(ctx, `SELECT count(*), sum(base + adicional)::text FROM hot_reserva_noches WHERE reserva_id=$1`, r1).Scan(&n, &total)
	if n != 2 || total != "472.00" {
		t.Errorf("frozen nights %d %s", n, total)
	}
	// the rate goes up: the booking keeps its price
	tipos[0].Precio = 30000
	must(s.GuardarTipo(ctx, emp, tipos[0]))
	e, err := s.CheckIn(ctx, emp, 0, Entrada{ReservaID: r1, Linea: 1, Huespedes: []Huesped{{TipoDoc: "1", NumeroDoc: "44556677", Nombres: "ANA",
		Apellidos: "RUIZ"}}}, false)
	must(err)
	_, err = s.CerrarDia(ctx, emp, 0, hoy)
	must(err)
	est, _ := s.Estadia(ctx, emp, e)
	if len(est.Cargos) != 1 || est.Cargos[0].Importe != 23600 {
		t.Errorf("night charged %+v", est.Cargos)
	}
	// a price agreed by hand goes for every night
	must(s.GuardarHabitacion(ctx, emp, Habitacion{Numero: "202", TipoID: tipos[0].ID, Activo: true}))
	r2, err := s.GuardarReserva(ctx, emp, 0, Reserva{ClienteNombre: "OTRO", Llegada: hoy.AddDate(0, 0, 3), Salida: hoy.AddDate(0, 0, 5),
		Lineas: []LineaReserva{{TipoID: tipos[0].ID, Adultos: 2, Precio: 18000}}}, false)
	must(err)
	var tarifa string
	s.pool.QueryRow(ctx, `SELECT min(tarifa) || ' ' || sum(base + adicional)::text FROM hot_reserva_noches WHERE reserva_id=$1`, r2).Scan(&tarifa)
	if tarifa != "pactado 360.00" {
		t.Errorf("agreed nights %s", tarifa)
	}
}

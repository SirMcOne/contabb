package hotel

import (
	"testing"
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

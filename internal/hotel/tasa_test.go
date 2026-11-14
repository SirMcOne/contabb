package hotel

import (
	"testing"

	"contabb/internal/facturacion"
	"contabb/internal/money"
)

// TestValorSinIGV checks that a price with IGV is split at the given rate
// with the decimals that make the voucher add up to it.
func TestValorSinIGV(t *testing.T) {
	for _, c := range []struct {
		precio money.Amount
		tipo   int
		tasa   string
		valor  string
	}{{11800, 1, "18.00", "100.0000000000"}, {11050, 1, "10.50", "100.0000000000"}, {15000, 1, "10.50", "135.7466063348"}, {5000, 8, "10.50", "50.0000000000"}} {
		if got := valorSinIGV(c.precio, c.tipo, c.tasa); got != c.valor {
			t.Errorf("%v at %s: %s, want %s", c.precio, c.tasa, got, c.valor)
		}
	}
}

// TestNocheTasaEspecial checks that a night charged under a special IGV
// rate keeps the published price with IGV.
func TestNocheTasaEspecial(t *testing.T) {
	s, _, _, ctx, emp := setupCaja(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	hoy := Hoy()
	must(s.fac.GuardarTramoIGV(ctx, emp, facturacion.TramoIGV{Desde: hoy.AddDate(0, 0, -1), Porcentaje: "10.50"}))
	must(s.GuardarConfig(ctx, emp, Config{HoraCheckin: "14:00", HoraCheckout: "12:00", ProductoAlojamiento: "ALOJ"}))
	must(s.GuardarTipo(ctx, emp, Tipo{Codigo: "MAT", Descripcion: "Matrimonial", Adultos: 2, Precio: 15000, Activo: true}))
	tipos, _ := s.Tipos(ctx, emp, true)
	must(s.GuardarHabitacion(ctx, emp, Habitacion{Numero: "101", TipoID: tipos[0].ID, Activo: true}))
	habs, _ := s.Habitaciones(ctx, emp, true)
	e, err := s.CheckIn(ctx, emp, 0, Entrada{HabitacionID: habs[0].ID, SalidaPrevista: hoy.AddDate(0, 0, 1),
		Huespedes: []Huesped{{TipoDoc: "1", NumeroDoc: "44556677", Nombres: "ANA", Apellidos: "RUIZ"}}}, false)
	must(err)
	_, err = s.CerrarDia(ctx, emp, 0, hoy)
	must(err)
	est, err := s.Estadia(ctx, emp, e)
	must(err)
	if len(est.Cargos) != 1 || est.Cargos[0].Importe != 15000 {
		t.Fatalf("night %+v", est.Cargos)
	}
	o, err := s.fac.Orden(ctx, emp, est.Cargos[0].OrdenID)
	must(err)
	if o.Datos.PorcentajeIGV != "10.50" || o.Datos.Totales.Total != "150.00" || o.Datos.Totales.IGV != "14.25" {
		t.Errorf("order of the night %s %+v", o.Datos.PorcentajeIGV, o.Datos.Totales)
	}
}

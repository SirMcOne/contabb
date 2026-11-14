package hotel

import (
	"strings"
	"testing"
	"time"

	"contabb/internal/money"
)

// TestAplicarPromociones checks that the best promotion wins, that the
// cumulative ones add up when they give more, and that the free night of a
// long stay is shared out among the nights.
func TestAplicarPromociones(t *testing.T) {
	noches := func(precios ...money.Amount) []Noche {
		var n []Noche
		for _, p := range precios {
			n = append(n, Noche{Precio: p})
		}
		return n
	}
	codigo := Promocion{ID: 1, Nombre: "Código", Tipo: PromoCodigo, DescuentoPorcentaje: 1000}
	larga := Promocion{ID: 2, Nombre: "4x3", Tipo: PromoEstanciaLarga, NochesMinimas: 4, NochesGratis: 1}
	n := noches(10000, 10000, 12000, 10000)
	got := aplicarPromociones(n, []Promocion{codigo, larga})
	if len(got) != 1 || got[0].ID != 2 || got[0].Descuento != 10000 {
		t.Fatalf("long stay %+v", got)
	}
	var total money.Amount
	for _, x := range n {
		total += x.Descuento
		if x.Precio <= 0 {
			t.Errorf("a night with no price %+v", x)
		}
	}
	if total != 10000 || n[2].Descuento <= n[0].Descuento {
		t.Errorf("the free night shared %+v", n)
	}
	a := Promocion{ID: 3, Nombre: "A", Tipo: PromoAnticipada, DescuentoPorcentaje: 1000, Acumulable: true}
	b := Promocion{ID: 4, Nombre: "B", Tipo: PromoUltimaHora, DescuentoPorcentaje: 500, Acumulable: true}
	c := Promocion{ID: 5, Nombre: "C", Tipo: PromoCodigo, DescuentoPorcentaje: 1200}
	n = noches(20000, 20000)
	got = aplicarPromociones(n, []Promocion{a, b, c})
	if len(got) != 2 || got[0].Descuento != 4000 || got[1].Descuento != 2000 || n[0].Precio != 17000 {
		t.Errorf("cumulative %+v %+v", got, n)
	}
	if got := aplicarPromociones(noches(20000), nil); got != nil {
		t.Errorf("no promotion %+v", got)
	}
	hoy := time.Date(2026, 11, 14, 0, 0, 0, 0, time.UTC)
	temprano := Promocion{Tipo: PromoAnticipada, Dias: 30, Activo: true, Tipos: []int32{7}}
	if !temprano.Aplica(7, 0, hoy.AddDate(0, 0, 30), hoy.AddDate(0, 0, 32), hoy, "") || temprano.Aplica(7, 0, hoy.AddDate(0, 0, 29), hoy.AddDate(0, 0, 31), hoy, "") ||
		temprano.Aplica(8, 0, hoy.AddDate(0, 0, 40), hoy.AddDate(0, 0, 42), hoy, "") {
		t.Error("early bird by days ahead and room type")
	}
	llena := Promocion{Tipo: PromoCodigo, Codigo: "X", Activo: true, Cupo: 2, Usos: 2}
	if llena.Aplica(1, 0, hoy, hoy.AddDate(0, 0, 1), hoy, "x") {
		t.Error("a promotion over its quota")
	}
}

// TestRepartir shares a package's price among its nights and components by
// their own prices, the residue to the last night.
func TestRepartir(t *testing.T) {
	n := []Noche{{Base: 20000}, {Base: 20000}}
	d1, d2 := time.Now(), time.Now().AddDate(0, 0, 1)
	comps := []ComponenteCotizado{{Fecha: &d1, Importe: 6000}, {Fecha: &d2, Importe: 6000}, {Importe: 10000}}
	repartir(60000, n, comps)
	if comps[0].Importe != 5806 || comps[2].Importe != 9677 || n[0].Base+n[0].Ajuste != 19356 || n[1].Base+n[1].Ajuste != 19355 {
		t.Errorf("shared %+v %+v", n, comps)
	}
}

// TestPaquetesPromociones books a package with its own price and charges
// its components as lines of their own at the day close; and gives the
// best promotion, within its quota.
func TestPaquetesPromociones(t *testing.T) {
	s, ctx, emp := setup(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	hoy := Hoy()
	_, err := s.pool.Exec(ctx, `INSERT INTO productos (empresa_id, codigo, descripcion, unidad, tipo, valor_unitario) VALUES
		($1, 'DESA', 'DESAYUNO', 'ZZ', 'S', 25), ($1, 'SPA', 'MASAJE', 'ZZ', 'S', 85)`, emp)
	must(err)
	_, err = s.pool.Exec(ctx, `INSERT INTO tablas_generales (empresa_id, tabla, clave, descripcion) VALUES ($1, 'centros_costo', 'AYB', 'ALIMENTOS'),
		($1, 'centros_costo', 'SPA', 'SPA')`, emp)
	must(err)
	must(s.GuardarConfig(ctx, emp, Config{HoraCheckin: "14:00", HoraCheckout: "12:00", ProductoAlojamiento: "ALOJ"}))
	must(s.GuardarTipo(ctx, emp, Tipo{Codigo: "DBL", Descripcion: "Doble", Adultos: 2, Precio: 20000, Activo: true}))
	tipos, _ := s.Tipos(ctx, emp, true)
	tipo := tipos[0].ID
	for _, n := range []string{"101", "102", "103", "104"} {
		must(s.GuardarHabitacion(ctx, emp, Habitacion{Numero: n, TipoID: tipo, Activo: true}))
	}
	habs, _ := s.Habitaciones(ctx, emp, true)
	trescientos := money.Amount(30000)
	if err := s.GuardarPaquete(ctx, emp, Paquete{Codigo: "ROM", Nombre: "Romántico", PrecioNoche: &trescientos, Activo: true,
		Componentes: []Componente{{Producto: "NOEXISTE"}}}); err == nil {
		t.Error("a component not in the catalogue")
	}
	must(s.GuardarPaquete(ctx, emp, Paquete{Codigo: "ROM", Nombre: "Romántico", PrecioNoche: &trescientos, Activo: true, Componentes: []Componente{
		{Producto: "DESA", Cantidad: "1", Frecuencia: "noche", Por: "adulto", Alimentacion: true, CentroCosto: "AYB"},
		{Producto: "spa", Frecuencia: "estadia", Por: "habitacion", CentroCosto: "SPA"}}}))
	paquetes, _ := s.Paquetes(ctx, emp, true)
	if len(paquetes) != 1 || len(paquetes[0].Componentes) != 2 || !strings.Contains(paquetes[0].Texto(), "DESA") {
		t.Fatalf("packages %+v", paquetes)
	}
	r1, err := s.GuardarReserva(ctx, emp, 0, Reserva{ClienteNombre: "PAREJA", Llegada: hoy, Salida: hoy.AddDate(0, 0, 2),
		Lineas: []LineaReserva{{TipoID: tipo, HabitacionID: habs[0].ID, Adultos: 2, PaqueteID: paquetes[0].ID, Precio: 12345}}}, false)
	must(err)
	r, _ := s.Reserva(ctx, emp, r1)
	if l := r.Lineas[0]; l.Paquete != "Romántico" || l.Precio != 30000 || len(r.Componentes) != 3 {
		t.Errorf("line %+v, components %+v", l, r.Componentes)
	}
	e, err := s.CheckIn(ctx, emp, 0, Entrada{ReservaID: r1, Linea: 1, Huespedes: []Huesped{{TipoDoc: "1", NumeroDoc: "44556677", Nombres: "ANA",
		Apellidos: "RUIZ"}}}, false)
	must(err)
	_, err = s.CerrarDia(ctx, emp, 0, hoy)
	must(err)
	est, _ := s.Estadia(ctx, emp, e)
	got := map[string]money.Amount{}
	for _, c := range est.Cargos {
		got[c.Concepto] += c.Importe
	}
	if got["noche"] != 19409 || got["alimentacion"] != 5725 || got["paquete"] != 9733 || len(est.Cargos) != 3 {
		t.Errorf("charges %+v", est.Cargos)
	}
	var centro string
	s.pool.QueryRow(ctx, `SELECT string_agg(DISTINCT it->>'centro_costo', ',' ORDER BY it->>'centro_costo') FROM hot_cargos c
		JOIN ordenes_venta o ON o.id = c.orden_id, jsonb_array_elements(o.datos->'items') it WHERE c.estadia_id=$1`, e).Scan(&centro)
	if centro != ",AYB,SPA" && centro != "AYB,SPA" {
		t.Errorf("cost centres of the lines %q", centro)
	}
	// a second close charges no component twice
	if r, _ = s.Reserva(ctx, emp, r1); !r.Componentes[0].Cargado || r.Componentes[2].Cargado {
		t.Errorf("charged components %+v", r.Componentes)
	}

	// promotions: an early bird and a code with a quota of one room
	must(s.GuardarPromocion(ctx, emp, Promocion{Codigo: "TEMPRANO", Nombre: "Temprano", Tipo: PromoAnticipada, DescuentoPorcentaje: 1500,
		Dias: 30, Activo: true}))
	must(s.GuardarPromocion(ctx, emp, Promocion{Codigo: "VERANO", Nombre: "Verano", Tipo: PromoCodigo, DescuentoPorcentaje: 2000, Cupo: 1,
		Activo: true}))
	if err := s.GuardarPromocion(ctx, emp, Promocion{Codigo: "MAL", Nombre: "Mal", Tipo: PromoEstanciaLarga, NochesMinimas: 2, NochesGratis: 2}); err == nil {
		t.Error("a long stay with every night free")
	}
	reservar := func(llegada int, codigo string) Reserva {
		t.Helper()
		id, err := s.GuardarReserva(ctx, emp, 0, Reserva{ClienteNombre: "PROMO", Llegada: hoy.AddDate(0, 0, llegada), Salida: hoy.AddDate(0, 0, llegada+2),
			CodigoPromocional: codigo, Lineas: []LineaReserva{{TipoID: tipo, Adultos: 2}}}, false)
		must(err)
		r, _ := s.Reserva(ctx, emp, id)
		return r
	}
	a := reservar(40, "")       // early bird 15 %
	b := reservar(40, "verano") // the code's 20 % beats it
	c := reservar(41, "VERANO") // quota used: the early bird again
	d := reservar(5, "")        // no promotion
	if a.Lineas[0].Precio != 17000 || b.Lineas[0].Precio != 16000 || c.Lineas[0].Precio != 17000 || d.Lineas[0].Precio != 20000 {
		t.Errorf("prices %d %d %d %d", a.Lineas[0].Precio, b.Lineas[0].Precio, c.Lineas[0].Precio, d.Lineas[0].Precio)
	}
	if len(b.Promociones) != 1 || b.Promociones[0].Nombre != "Verano" || b.Promociones[0].Descuento != 8000 {
		t.Errorf("promotions of the booking %+v", b.Promociones)
	}
	// cancelled, the code frees its quota
	must(s.Cancelar(ctx, emp, b.ID, "x"))
	if e := reservar(42, "VERANO"); e.Lineas[0].Precio != 16000 {
		t.Errorf("the quota freed %d", e.Lineas[0].Precio)
	}
}

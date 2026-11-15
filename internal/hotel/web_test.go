package hotel

import (
	"strings"
	"testing"
	"time"
)

// TestReservaWeb enables the booking page (it needs the complaints book
// and how to pay), searches two rooms with a child, books them in a rate
// it sells (not in one it does not), holds the rooms while the payment
// evidence comes, cancels a hold that ended with none, and takes the
// evidence of another booking for the front desk to review.
func TestReservaWeb(t *testing.T) {
	s, _, _, ctx, emp, _, tipo, plan := setupDolares(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	hoy := Hoy()
	// the rack asks half the stay as a deposit
	cfg, _ := s.Config(ctx, emp)
	cfg.Politica.AdelantoPorcentaje = 5000
	must(s.GuardarConfig(ctx, emp, cfg))
	if err := s.GuardarWeb(ctx, emp, Web{Activo: true, Pago: "BCP 123"}); err == nil || !strings.Contains(err.Error(), "libro de reclamaciones") {
		t.Errorf("a page with no complaints book: %v", err)
	}
	if err := s.GuardarWeb(ctx, emp, Web{Activo: true, LibroURL: "ftp://x", Pago: "BCP 123"}); err == nil || !strings.Contains(err.Error(), "https://") {
		t.Errorf("a complaints book that is not a web address: %v", err)
	}
	must(s.GuardarWeb(ctx, emp, Web{Activo: true, Rack: true, Retencion: 30, LibroURL: "https://libro.example.pe/hotel", Pago: "BCP 123"}))
	w, _ := s.ConfigWeb(ctx, emp)
	if !w.Activo || len(w.Codigo) < 8 || w.Retencion != 30 {
		t.Fatalf("setup %+v", w)
	}
	if e, _, err := s.HotelWeb(ctx, w.Codigo); err != nil || e != emp {
		t.Fatalf("page by its code %d %v", e, err)
	}
	if _, _, err := s.HotelWeb(ctx, "no-existe-x"); err == nil {
		t.Error("a code that does not exist")
	}
	// a plan not marked for the web is not offered
	b := Busqueda{Llegada: hoy.AddDate(0, 0, 3), Salida: hoy.AddDate(0, 0, 5), Habitaciones: []HabitacionBuscada{{Adultos: 2}, {Adultos: 1, Edades: "7"}}}
	ops, err := s.BuscarWeb(ctx, emp, &b)
	must(err)
	if len(ops) != 2 || len(ops[0]) != 1 || ops[0][0].Plan.Nombre != "Rack" || ops[0][0].Cotizacion.Total != 30000 || ops[0][0].Quedan != 2 {
		t.Fatalf("options %+v", ops)
	}
	if b.Moneda != "PEN" {
		t.Errorf("currency %q", b.Moneda)
	}
	usd := b
	usd.Moneda = "USD"
	if ops, _ := s.BuscarWeb(ctx, emp, &usd); len(ops[0]) != 0 {
		t.Errorf("a plan in dollars not sold on the page %+v", ops[0])
	}
	planes, _ := s.Planes(ctx, emp, true)
	p := planes[0]
	p.Web = true
	must(s.GuardarPlan(ctx, emp, p))
	// in dollars: the plan's US$ 100 a night, and its soles at the hotel's selling rate (3.85)
	if ops, _ := s.BuscarWeb(ctx, emp, &usd); len(ops[0]) != 1 || ops[0][0].Cotizacion.Total != 20000 || ops[0][0].Soles != 77000 {
		t.Errorf("options in dollars %+v", ops[0])
	}
	if _, err := s.BuscarWeb(ctx, emp, &Busqueda{Llegada: hoy.AddDate(0, 0, -1), Salida: hoy, Habitaciones: []HabitacionBuscada{{Adultos: 2}}}); err == nil {
		t.Error("an arrival before today")
	}

	rw := ReservaWeb{Busqueda: b, Elegidas: []string{ops[0][0].Clave, ops[1][0].Clave}, ClienteDoc: "12345678", ClienteNombre: "Ana Ruiz",
		Correo: "ana@example.pe", Telefono: "999111222"}
	if _, _, err := s.ReservarWeb(ctx, emp, rw); err == nil || !strings.Contains(err.Error(), "términos") {
		t.Errorf("a booking without consent: %v", err)
	}
	rw.Consentimiento = true
	otra := rw
	otra.Elegidas = []string{clave(tipo, plan, 0), ops[1][0].Clave} // the plan in dollars, in a search in soles
	if _, _, err := s.ReservarWeb(ctx, emp, otra); err == nil || !strings.Contains(err.Error(), "ya no se vende") {
		t.Errorf("a rate the search does not sell: %v", err)
	}
	id, enlace, err := s.ReservarWeb(ctx, emp, rw)
	must(err)
	r, empresa, hasta, err := s.ReservaWebPorEnlace(ctx, enlace)
	must(err)
	if empresa != emp || r.ID != id || r.Canal != "web" || r.Estado != Tentativa || len(r.Lineas) != 2 || r.ClienteNombre != "ANA RUIZ" ||
		r.Total() != 60000 || r.Adelanto() != 30000 || hasta == nil || hasta.Sub(time.Now()) < 29*time.Minute {
		t.Fatalf("booking %+v %v", r, hasta)
	}
	// both rooms of the type are held: nothing is left
	if ops, _ := s.BuscarWeb(ctx, emp, &Busqueda{Llegada: b.Llegada, Salida: b.Salida, Habitaciones: []HabitacionBuscada{{Adultos: 2}}}); len(ops[0]) != 0 {
		t.Errorf("rooms held %+v", ops[0])
	}
	if _, _, err := s.ReservarWeb(ctx, emp, rw); err == nil || !strings.Contains(err.Error(), "ya no quedan") {
		t.Errorf("a booking with no rooms left: %v", err)
	}
	// the hold ends with no evidence: the booking is cancelled and the rooms are free again
	_, err = s.pool.Exec(ctx, `UPDATE hot_reservas SET retenida_hasta = now() - interval '1 minute' WHERE id=$1`, id)
	must(err)
	if r, _, _, _ := s.ReservaWebPorEnlace(ctx, enlace); r.Estado != Cancelada || r.Motivo != "Venció sin constancia de pago" {
		t.Errorf("hold ended %s %q", r.Estado, r.Motivo)
	}
	id2, enlace2, err := s.ReservarWeb(ctx, emp, rw)
	must(err)
	pdf := []byte("%PDF-1.4 constancia")
	if err := s.RegistrarConstancia(ctx, emp, id2, Constancia{Fecha: hoy, Importe: 30000, Medio: "Yape"}, nil); err == nil {
		t.Error("evidence with no file")
	}
	if err := s.RegistrarConstancia(ctx, emp, id2, Constancia{Fecha: hoy, Importe: 30000, Medio: "Yape"}, []byte("hola")); err == nil {
		t.Error("evidence that is not an image or a PDF")
	}
	must(s.RegistrarConstancia(ctx, emp, id2, Constancia{Fecha: hoy, Importe: 30000, Medio: "Yape", Operacion: "OP-1", ArchivoNombre: "yape.pdf"}, pdf))
	// the evidence ends the hold: the booking waits for the front desk
	if _, _, hasta, _ := s.ReservaWebPorEnlace(ctx, enlace2); hasta != nil {
		t.Errorf("still held until %v", hasta)
	}
	cs, err := s.Constancias(ctx, emp, id2)
	must(err)
	if len(cs) != 1 || cs[0].Estado != "pendiente" || cs[0].Moneda != "PEN" || cs[0].ArchivoNombre != "yape.pdf" {
		t.Fatalf("evidence %+v", cs)
	}
	if _, tipo, datos, err := s.ArchivoConstancia(ctx, emp, id2, cs[0].ID); err != nil || tipo != "application/pdf" || string(datos) != string(pdf) {
		t.Errorf("file %s %v", tipo, err)
	}
	if err := s.RevisarConstancia(ctx, emp, 0, id2, cs[0].ID, false, ""); err == nil {
		t.Error("a rejection with no reason")
	}
	must(s.RevisarConstancia(ctx, emp, 0, id2, cs[0].ID, true, ""))
	if err := s.RevisarConstancia(ctx, emp, 0, id2, cs[0].ID, true, ""); err == nil {
		t.Error("evidence reviewed twice")
	}
	// a page disabled takes no bookings
	w.Activo = false
	must(s.GuardarWeb(ctx, emp, w))
	if _, _, err := s.HotelWeb(ctx, w.Codigo); err == nil {
		t.Error("a disabled page found")
	}
	if _, _, err := s.ReservarWeb(ctx, emp, rw); err == nil {
		t.Error("a booking on a disabled page")
	}
}

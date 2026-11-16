package hotel

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// TestICal links room 101 with an OTA's calendar: the room's calendar
// closes the nights a booking with no room takes (the first free room keeps
// it), the OTA's events come as confirmed bookings with no price (not the
// cancelled ones, nor the past, nor one that collides with the room's
// booking), the booking follows its event when it moves and is cancelled
// when it leaves, another OTA of the room gets those nights closed and a
// calendar address cannot reach the server's own network.
func TestICal(t *testing.T) {
	s, _, _, ctx, emp, _, tipo, _ := setupDolares(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	hoy := Hoy()
	dia := func(n int) string { return hoy.AddDate(0, 0, n).Format("20060102") }
	habs, _ := s.Habitaciones(ctx, emp, true)
	h101, h102 := habs[0], habs[1]
	if _, err := s.GuardarCanalICal(ctx, emp, CanalICal{HabitacionID: h101.ID, Importar: "http://ota.example/a.ics", Activo: true}); err == nil ||
		!strings.Contains(err.Error(), "nombre") || !strings.Contains(err.Error(), "https://") {
		t.Errorf("a listing with no name and a plain address: %v", err)
	}
	if _, err := s.GuardarCanalICal(ctx, emp, CanalICal{Nombre: "Airbnb", Activo: true}); err == nil || !strings.Contains(err.Error(), "habitación") {
		t.Errorf("a listing with no room: %v", err)
	}
	id, err := s.GuardarCanalICal(ctx, emp, CanalICal{HabitacionID: h101.ID, Nombre: "Airbnb", Importar: "https://ota.example/a.ics", Activo: true})
	must(err)
	if _, err := s.GuardarCanalICal(ctx, emp, CanalICal{HabitacionID: h101.ID, Nombre: "Airbnb", Activo: true}); err == nil {
		t.Error("the same listing twice")
	}
	otra, err := s.GuardarCanalICal(ctx, emp, CanalICal{HabitacionID: h101.ID, Nombre: "Booking.com", Activo: true})
	must(err)
	cal102, err := s.GuardarCanalICal(ctx, emp, CanalICal{HabitacionID: h102.ID, Nombre: "Airbnb", Activo: true})
	must(err)
	canales, _ := s.CanalesICal(ctx, emp)
	tok := map[int]string{}
	for _, c := range canales {
		tok[c.ID] = c.Token
	}
	exportar := func(cal int) string {
		t.Helper()
		b, err := s.ExportarICal(ctx, tok[cal])
		must(err)
		return string(b)
	}
	if x := exportar(id); !strings.HasPrefix(x, "BEGIN:VCALENDAR") || strings.Contains(x, "VEVENT") {
		t.Errorf("a free room %s", x)
	}
	if _, err := s.ExportarICal(ctx, "no-existe-no-existe"); err == nil {
		t.Error("a token that does not exist")
	}
	// a booking with no room: 101 keeps it, 102 stays open
	_, err = s.GuardarReserva(ctx, emp, 0, Reserva{ClienteNombre: "Sin asignar", Llegada: hoy.AddDate(0, 0, 3), Salida: hoy.AddDate(0, 0, 5),
		Lineas: []LineaReserva{{TipoID: tipo, Adultos: 2}}}, false)
	must(err)
	if x := exportar(id); !strings.Contains(x, "DTSTART;VALUE=DATE:"+dia(3)+"\r\nDTEND;VALUE=DATE:"+dia(5)) {
		t.Errorf("101 keeps the booking with no room %s", x)
	}
	if x := exportar(cal102); strings.Contains(x, "VEVENT") {
		t.Errorf("102 open %s", x)
	}
	// a booking of room 101 that an event collides with
	_, err = s.GuardarReserva(ctx, emp, 0, Reserva{ClienteNombre: "En la 101", Llegada: hoy.AddDate(0, 0, 30), Salida: hoy.AddDate(0, 0, 32),
		Lineas: []LineaReserva{{TipoID: tipo, HabitacionID: h101.ID, Adultos: 2}}}, false)
	must(err)

	feed := ""
	defer func(d func(context.Context, string) ([]byte, error)) { descargar = d }(descargar)
	descargar = func(_ context.Context, url string) ([]byte, error) {
		if url != "https://ota.example/a.ics" {
			return nil, errors.New("otra dirección " + url)
		}
		return []byte(feed), nil
	}
	evento := func(uid, desde, hasta string, extra string) string {
		return "BEGIN:VEVENT\r\nUID:" + uid + "\r\nDTSTART" + desde + "\r\nDTEND" + hasta + "\r\n" + extra + "END:VEVENT\r\n"
	}
	calendario := func(eventos ...string) string {
		return "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//OTA//ES\r\n" + strings.Join(eventos, "") + "END:VCALENDAR\r\n"
	}
	// a1 in times (UTC, 14:00 and 11:00 in Peru) with a folded description
	a1 := evento("a1@ota", ":"+dia(10)+"T190000Z", ":"+dia(12)+"T160000Z", "SUMMARY:Reserved\r\nDESCRIPTION:Reservation URL: https://ota.exa\r\n mple/r/HM123\\nPhone: 4321\r\n")
	feed = calendario(a1,
		evento("pasado", ";VALUE=DATE:"+dia(-5), ";VALUE=DATE:"+dia(-3), "SUMMARY:Reserved\r\n"),
		evento("cancelado", ";VALUE=DATE:"+dia(20), ";VALUE=DATE:"+dia(21), "STATUS:CANCELLED\r\n"),
		evento("choca", ";VALUE=DATE:"+dia(31), ";VALUE=DATE:"+dia(33), "SUMMARY:Reserved\r\n"))
	must(s.SincronizarCanalICal(ctx, emp, id))
	c, _ := s.canalICal(ctx, emp, id)
	if c.Leido == nil || c.Eventos != 3 || !strings.HasPrefix(c.Resultado, "3 eventos; 1 nuevas, 0 cambiadas, 0 canceladas. Revise: la reserva del ") ||
		!strings.Contains(c.Resultado, "ya está tomada") {
		t.Fatalf("result %+v", c)
	}
	var rid int64
	must(s.pool.QueryRow(ctx, `SELECT id FROM hot_reservas WHERE calendario_id=$1 AND uid='a1@ota'`, id).Scan(&rid))
	r, err := s.Reserva(ctx, emp, rid)
	must(err)
	if r.Estado != Confirmada || r.Canal != "ota" || r.Calendario != "Airbnb" || r.ClienteNombre != "AIRBNB (POR COMPLETAR)" ||
		!r.Llegada.Equal(hoy.AddDate(0, 0, 10)) || !r.Salida.Equal(hoy.AddDate(0, 0, 12)) || r.Total() != 0 || len(r.Lineas) != 1 ||
		r.Lineas[0].HabitacionID != h101.ID || r.Lineas[0].Plan != "Airbnb" || !strings.Contains(r.Observaciones, "https://ota.example/r/HM123 Phone: 4321") {
		t.Fatalf("booking %+v", r)
	}
	// the OTA's own booking is not sent back to it; the other OTA of the room gets it
	if x := exportar(id); strings.Contains(x, dia(10)) {
		t.Errorf("sent back to the OTA %s", x)
	}
	if x := exportar(otra); !strings.Contains(x, "DTSTART;VALUE=DATE:"+dia(10)+"\r\nDTEND;VALUE=DATE:"+dia(12)) {
		t.Errorf("the other OTA %s", x)
	}
	// reading again changes nothing
	must(s.SincronizarCanalICal(ctx, emp, id))
	if c, _ := s.canalICal(ctx, emp, id); !strings.HasPrefix(c.Resultado, "3 eventos; 0 nuevas, 0 cambiadas, 0 canceladas") {
		t.Errorf("read again %s", c.Resultado)
	}
	// the front desk completes it; the OTA moves it a night: the customer and the price stay
	r.ClienteDoc, r.ClienteNombre = "12345678", "Ana Ruiz"
	r.Lineas[0].Precio = 20000
	_, err = s.GuardarReserva(ctx, emp, 0, r, false)
	must(err)
	feed = calendario(evento("a1@ota", ";VALUE=DATE:"+dia(11), ";VALUE=DATE:"+dia(13), "SUMMARY:Reserved\r\n"))
	must(s.SincronizarCanalICal(ctx, emp, id))
	r, _ = s.Reserva(ctx, emp, rid)
	if !r.Llegada.Equal(hoy.AddDate(0, 0, 11)) || r.ClienteNombre != "Ana Ruiz" || r.Total() != 40000 || r.Estado != Confirmada {
		t.Errorf("moved %+v", r)
	}
	// it leaves the calendar: cancelled with no penalty
	feed = calendario()
	must(s.SincronizarCanalICal(ctx, emp, id))
	r, _ = s.Reserva(ctx, emp, rid)
	if r.Estado != Cancelada || r.Motivo != "Ya no figura en el calendario de Airbnb" || r.Penalidad != 0 {
		t.Errorf("cancelled %s %q %v", r.Estado, r.Motivo, r.Penalidad)
	}
	// a calendar that cannot be read keeps why
	feed = "<html>"
	if err := s.SincronizarCanalICal(ctx, emp, id); err == nil {
		t.Error("not a calendar")
	}
	if c, _ := s.canalICal(ctx, emp, id); !strings.HasPrefix(c.Resultado, "No se pudo leer: ") {
		t.Errorf("failed read %q", c.Resultado)
	}
	if err := s.SincronizarCanalICal(ctx, emp, otra); err == nil {
		t.Error("a listing that only exports")
	}
	for _, a := range []string{"127.0.0.1:443", "10.0.0.5:443", "169.254.169.254:80", "[::1]:443", "100.64.0.1:443", "192.168.1.1:443"} {
		if soloPublicas("tcp", a, nil) == nil {
			t.Errorf("%s allowed", a)
		}
	}
	if err := soloPublicas("tcp", "8.8.8.8:443", nil); err != nil {
		t.Errorf("a public address %v", err)
	}
	must(s.EliminarCanalICal(ctx, emp, id))
	if r, _ := s.Reserva(ctx, emp, rid); r.Calendario != "" {
		t.Errorf("still linked %q", r.Calendario)
	}
}

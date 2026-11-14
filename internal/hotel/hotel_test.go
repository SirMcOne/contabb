package hotel

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"os"
	"strings"
	"testing"
	"time"

	"contabb/internal/contab"
	"contabb/internal/crm"
	"contabb/internal/db"
	"contabb/internal/facturacion"
	"contabb/internal/inventario"
	_ "contabb/internal/localization/pe"
	"contabb/internal/localization/pe/cpe"
	"contabb/internal/pos"
	"contabb/internal/secreto"
)

// aceptaTodo answers like an OSE that accepts every voucher.
type aceptaTodo struct{}

func (aceptaTodo) Emitir(ctx context.Context, v *cpe.Comprobante) (facturacion.Resultado, error) {
	return facturacion.Resultado{Estado: facturacion.Aceptado, PDF: "https://ose/cpe.pdf"}, nil
}
func (aceptaTodo) Consultar(ctx context.Context, tipo, serie string, n int) (facturacion.Resultado, error) {
	return facturacion.Resultado{Estado: facturacion.Aceptado}, nil
}
func (aceptaTodo) Anular(ctx context.Context, v *cpe.Comprobante, m, idBaja string) (facturacion.Resultado, error) {
	return facturacion.Resultado{Estado: facturacion.Anulado}, nil
}
func (aceptaTodo) ConsultarAnulacion(ctx context.Context, v *cpe.Comprobante, ticket string) (facturacion.Resultado, error) {
	return facturacion.Resultado{Estado: facturacion.Anulado}, nil
}

func setup(t *testing.T) (*Service, context.Context, int) {
	s, _, _, ctx, emp := setupCaja(t)
	return s, ctx, emp
}

// setupCaja is a company with invoicing (an OSE that accepts everything),
// series B001 and F001, the CRM and the point of sale.
func setupCaja(t *testing.T) (*Service, *pos.Service, *crm.Service, context.Context, int) {
	t.Helper()
	url := os.Getenv("CONTABB_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("CONTABB_TEST_DATABASE_URL no definido")
	}
	ctx := context.Background()
	owner, err := db.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(owner.Close)
	if _, err := owner.Exec(ctx, `DROP SCHEMA public CASCADE; CREATE SCHEMA public;
		DO $$ BEGIN IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = '`+db.AppRole+`') THEN CREATE ROLE `+db.AppRole+` NOLOGIN; END IF; END $$`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx, owner); err != nil {
		t.Fatal(err)
	}
	if err := db.GrantApp(ctx, owner); err != nil {
		t.Fatal(err)
	}
	var lic int
	owner.QueryRow(ctx, `INSERT INTO licencias (codigo, nombre) VALUES ('prueba','PRUEBA') RETURNING id`).Scan(&lic)
	pool, err := db.Open(ctx, url, db.AppRole)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	ctx = db.ConLicencia(ctx, lic)
	cs := contab.New(pool)
	emp, err := cs.CrearEmpresaConPlan(ctx, "0001", "HOTEL", "20101710913", "PE", "completo")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO productos (empresa_id, codigo, descripcion, unidad, tipo, valor_unitario) VALUES
		($1, 'ALOJ', 'ALOJAMIENTO', 'ZZ', 'S', 0), ($1, 'AGUA', 'AGUA', 'NIU', 'B', 1)`, emp); err != nil {
		t.Fatal(err)
	}
	k := make([]byte, 32)
	rand.Read(k)
	caja, _ := secreto.New(base64.StdEncoding.EncodeToString(k))
	if _, err := pool.Exec(ctx, `INSERT INTO tipos_cambio (moneda, fecha, compra, venta)
		SELECT 'US', d, 3.70, 3.72 FROM generate_series('2025-01-01'::date, '2028-12-31', '1 day') d`); err != nil {
		t.Fatal(err)
	}
	fac := facturacion.New(pool, cs, caja)
	fac.UsarCanal(aceptaTodo{})
	if err := fac.GuardarConfig(ctx, facturacion.Config{EmpresaID: emp, Canal: "nubefact", NubefactRuta: "https://api.nubefact.com/api/v1/x",
		Subdiario: "02", CtaCobrarMN: "121201", CtaIGV: "401111", CtaVentas: "701111"}, facturacion.Credenciales{NubefactToken: "tk"}); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE facturacion_config SET ambiente = 'produccion' WHERE empresa_id=$1`, emp); err != nil {
		t.Fatal(err)
	}
	for _, x := range []facturacion.Serie{{Serie: "B001", Tipo: cpe.Boleta, Activo: true}, {Serie: "F001", Tipo: cpe.Factura, Activo: true}} {
		if err := fac.GuardarSerie(ctx, emp, x); err != nil {
			t.Fatal(err)
		}
	}
	cr := crm.New(pool, cs, fac)
	if err := cr.GuardarConfig(ctx, emp, crm.Config{SubdiarioCobros: "02", ValidezCotizacion: 10}); err != nil {
		t.Fatal(err)
	}
	ps := pos.New(pool, cs, fac, cr, inventario.New(pool, cs))
	return New(pool, fac, ps), ps, cr, ctx, emp
}

func dia(s string) time.Time {
	d, _ := time.Parse("2006-01-02", s)
	return d
}

func TestReservas(t *testing.T) {
	s, ctx, emp := setup(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := s.GuardarConfig(ctx, emp, Config{HoraCheckin: "14:00", HoraCheckout: "12:00", ProductoAlojamiento: "AGUA"}); err == nil {
		t.Error("lodging invoiced with a good")
	}
	must(s.GuardarConfig(ctx, emp, Config{HoraCheckin: "15:00", HoraCheckout: "11:00", ProductoAlojamiento: "aloj", DiasTentativa: 2}))
	must(s.GuardarTipo(ctx, emp, Tipo{Codigo: "mat", Descripcion: "Matrimonial", Adultos: 2, Ninos: 1, Precio: 15000, Activo: true}))
	must(s.GuardarTipo(ctx, emp, Tipo{Codigo: "SUITE", Descripcion: "Suite", Adultos: 3, Precio: 30000, Activo: true}))
	tipos, _ := s.Tipos(ctx, emp, true)
	mat, suite := tipos[0], tipos[1]
	for _, n := range []string{"101", "102"} {
		must(s.GuardarHabitacion(ctx, emp, Habitacion{Numero: n, Piso: "1", TipoID: mat.ID, Activo: true}))
	}
	must(s.GuardarHabitacion(ctx, emp, Habitacion{Numero: "201", Piso: "2", TipoID: suite.ID, Activo: true}))
	habs, _ := s.Habitaciones(ctx, emp, true)
	h101, h102, h201 := habs[0], habs[1], habs[2]

	// weekend season: Friday and Saturday nights at 180, two nights minimum
	must(s.GuardarTarifa(ctx, emp, Tarifa{TipoID: mat.ID, Nombre: "Fin de semana", Desde: dia("2026-01-01"), Hasta: dia("2026-12-31"), Dias: "56",
		Precio: 18000, EstanciaMinima: 2, Activo: true}))
	// Thursday 3 → Sunday 6 Dec 2026: 150 + 180 + 180
	c, err := s.Cotizar(ctx, emp, mat.ID, dia("2026-12-03"), dia("2026-12-06"))
	must(err)
	if c.Total != 51000 || c.Promedio != 17000 || c.Noches[1].Tarifa != "Fin de semana" {
		t.Errorf("quote %+v", c)
	}
	// one Friday night alone misses the minimum stay
	if c, _ = s.Cotizar(ctx, emp, mat.ID, dia("2026-12-04"), dia("2026-12-05")); c.Total != 15000 {
		t.Errorf("one night %v", c.Total.Display())
	}

	r1, err := s.GuardarReserva(ctx, emp, 0, Reserva{ClienteNombre: "ANA PEREZ", ClienteDoc: "12345678", Llegada: dia("2026-12-03"), Salida: dia("2026-12-06"),
		Lineas: []LineaReserva{{TipoID: mat.ID, HabitacionID: h101.ID, Adultos: 2}}}, false)
	must(err)
	r, _ := s.Reserva(ctx, emp, r1)
	if r.Codigo() != "R-000001" || r.Estado != Tentativa || r.Lineas[0].Precio != 17000 || r.Total() != 51000 || r.Noches() != 3 {
		t.Fatalf("booking %+v", r)
	}
	if _, err := s.GuardarReserva(ctx, emp, 0, Reserva{ClienteNombre: "LUIS", Llegada: dia("2026-12-05"), Salida: dia("2026-12-07"),
		Lineas: []LineaReserva{{HabitacionID: h101.ID}}}, false); err == nil || !strings.Contains(err.Error(), "R-000001") {
		t.Errorf("the same room twice: %v", err)
	}
	if _, err := s.GuardarReserva(ctx, emp, 0, Reserva{ClienteNombre: "LUIS", Llegada: dia("2026-12-05"), Salida: dia("2026-12-07"),
		Lineas: []LineaReserva{{TipoID: mat.ID, HabitacionID: h201.ID}}}, false); err == nil {
		t.Error("a room of another type")
	}
	if _, err := s.GuardarReserva(ctx, emp, 0, Reserva{ClienteNombre: "LUIS", Llegada: dia("2026-12-05"), Salida: dia("2026-12-07"),
		Lineas: []LineaReserva{{TipoID: mat.ID, Adultos: 3}}}, false); err == nil {
		t.Error("more guests than the type takes")
	}
	// the second double room, not assigned: then the type is full
	r2, err := s.GuardarReserva(ctx, emp, 0, Reserva{ClienteNombre: "LUIS", Llegada: dia("2026-12-05"), Salida: dia("2026-12-07"),
		Lineas: []LineaReserva{{TipoID: mat.ID, Precio: 16000}}}, false)
	must(err)
	if _, err := s.GuardarReserva(ctx, emp, 0, Reserva{ClienteNombre: "EVA", Llegada: dia("2026-12-04"), Salida: dia("2026-12-06"),
		Lineas: []LineaReserva{{TipoID: mat.ID}}}, false); err == nil || !strings.Contains(err.Error(), "05/12/2026") {
		t.Errorf("overbooked: %v", err)
	}
	if _, err := s.GuardarReserva(ctx, emp, 0, Reserva{ClienteNombre: "EVA", Llegada: dia("2026-12-04"), Salida: dia("2026-12-06"),
		Lineas: []LineaReserva{{TipoID: mat.ID}}}, true); err != nil {
		t.Errorf("overbooking allowed: %v", err)
	}
	// a blocked room cannot be booked, nor blocked while booked
	if err := s.GuardarHabitacion(ctx, emp, Habitacion{ID: h101.ID, Numero: "101", TipoID: mat.ID, Activo: true,
		BloqueoDesde: ptr(dia("2026-12-04")), BloqueoHasta: ptr(dia("2026-12-04")), BloqueoMotivo: "Pintura"}); err == nil {
		t.Error("blocked a booked room")
	}
	must(s.GuardarHabitacion(ctx, emp, Habitacion{ID: h201.ID, Numero: "201", TipoID: suite.ID, Activo: true,
		BloqueoDesde: ptr(dia("2026-12-01")), BloqueoHasta: ptr(dia("2026-12-10")), BloqueoMotivo: "Mantenimiento"}))
	if _, err := s.GuardarReserva(ctx, emp, 0, Reserva{ClienteNombre: "EVA", Llegada: dia("2026-12-04"), Salida: dia("2026-12-06"),
		Lineas: []LineaReserva{{HabitacionID: h201.ID}}}, false); err == nil || !strings.Contains(err.Error(), "bloqueada") {
		t.Errorf("a blocked room: %v", err)
	}

	// calendar: 101 holds R-000001 from the 3rd; R-000002 waits for a room
	cal, err := s.Calendario(ctx, emp, dia("2026-12-03"), 5)
	must(err)
	var f101, f201 FilaCalendario
	for _, f := range cal.Filas {
		switch f.Habitacion.ID {
		case h101.ID:
			f101 = f
		case h201.ID:
			f201 = f
		}
	}
	if !f101.Celdas[0].Inicio || f101.Celdas[2].Codigo != "R-000001" || f101.Celdas[3].Codigo != "" || f201.Celdas[0].Bloqueo != "Mantenimiento" {
		t.Errorf("calendar rows %+v %+v", f101.Celdas, f201.Celdas)
	}
	if len(cal.SinAsignar) != 2 {
		t.Errorf("not assigned %d", len(cal.SinAsignar))
	}
	if cal.Tipos[0].Libres[0] != 1 || cal.Tipos[0].Libres[2] != -1 || cal.Tipos[1].Libres[0] != 0 {
		t.Errorf("free %+v", cal.Tipos)
	}

	// confirming, editing and cancelling
	must(s.Confirmar(ctx, emp, r1))
	if err := s.Confirmar(ctx, emp, r1); err == nil {
		t.Error("confirmed twice")
	}
	if _, err := s.GuardarReserva(ctx, emp, 0, Reserva{}, false); err == nil {
		t.Error("an empty booking")
	}
	// the booking changed in place takes its room: no new room is needed
	r, _ = s.Reserva(ctx, emp, r2)
	r.Lineas[0].HabitacionID = h102.ID
	must2 := func(_ int64, err error) { must(err) }
	must2(s.GuardarReserva(ctx, emp, 0, r, false))
	if r, _ = s.Reserva(ctx, emp, r2); r.Lineas[0].Habitacion != "102" {
		t.Errorf("assigned room %+v", r.Lineas)
	}
	if err := s.Cancelar(ctx, emp, r2, ""); err == nil {
		t.Error("cancelled without a reason")
	}
	must(s.Cancelar(ctx, emp, r2, "Cambió de planes"))
	if r, _ = s.Reserva(ctx, emp, r2); r.Editable() {
		t.Error("a cancelled booking can change")
	}

	// a tentative booking lapses after the days of the setup
	if _, err := s.pool.Exec(ctx, `UPDATE hot_reservas SET creado = now() - interval '3 days' WHERE id=$1`, r1); err != nil {
		t.Fatal(err)
	}
	r3, err := s.GuardarReserva(ctx, emp, 0, Reserva{ClienteNombre: "JUAN", Llegada: dia("2026-12-20"), Salida: dia("2026-12-21"),
		Lineas: []LineaReserva{{TipoID: suite.ID}}}, false)
	must(err)
	_, err = s.pool.Exec(ctx, `UPDATE hot_reservas SET creado = now() - interval '3 days' WHERE id=$1`, r3)
	must(err)
	list, err := s.Reservas(ctx, emp, FiltroReservas{Desde: dia("2026-12-01"), Hasta: dia("2026-12-31")})
	must(err)
	estados := map[int64]string{}
	for _, x := range list {
		estados[x.ID] = x.Estado
	}
	if estados[r1] != Confirmada || estados[r3] != Cancelada {
		t.Errorf("states %v", estados)
	}
}

func ptr(t time.Time) *time.Time { return &t }

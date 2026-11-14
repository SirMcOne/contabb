package hotel

import (
	"strings"
	"testing"

	"contabb/internal/pos"
)

// TestCargoHabitacion charges a bar sale to a room's folio: a sales order
// with no payment and no receipt, left out of the exchange at the close,
// that the check-out invoices with the nights; a till that does not charge
// to rooms, and a stay checked out, are refused. It also walks the
// housekeeping board: the day close and the check-out leave rooms dirty and
// the check-in only takes clean ones.
func TestCargoHabitacion(t *testing.T) {
	s, ps, _, ctx, emp := setupCaja(t)
	ps.UsarHabitaciones(s)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	hoy := Hoy()
	rec, err := ps.GuardarCaja(ctx, emp, pos.Caja{Codigo: "REC", Nombre: "Recepción", SerieBoleta: "B001", CtaEfectivo: "101101", Activo: true})
	must(err)
	bar, err := ps.GuardarCaja(ctx, emp, pos.Caja{Codigo: "BAR", Nombre: "Bar", SerieBoleta: "B001", CtaEfectivo: "101101", CargoHabitacion: true,
		Activo: true})
	must(err)
	must(s.GuardarConfig(ctx, emp, Config{HoraCheckin: "14:00", HoraCheckout: "12:00", ProductoAlojamiento: "ALOJ", CajaID: rec}))
	must(s.GuardarTipo(ctx, emp, Tipo{Codigo: "MAT", Descripcion: "Matrimonial", Adultos: 2, Precio: 10000, Activo: true}))
	tipos, _ := s.Tipos(ctx, emp, true)
	must(s.GuardarHabitacion(ctx, emp, Habitacion{Numero: "201", TipoID: tipos[0].ID, Activo: true}))
	habs, _ := s.Habitaciones(ctx, emp, true)
	hab := habs[0].ID

	// the check-in only takes a clean room
	must(s.CambiarLimpieza(ctx, emp, 0, CambioLimpieza{Habitacion: hab, Estado: "inspeccion", Camarera: "ROSA"}))
	entrada := Entrada{HabitacionID: hab, SalidaPrevista: hoy.AddDate(0, 0, 2),
		Huespedes: []Huesped{{TipoDoc: "1", NumeroDoc: "44556677", Nombres: "ANA", Apellidos: "RUIZ"}}}
	if _, err := s.CheckIn(ctx, emp, 0, entrada, false); err == nil || !strings.Contains(err.Error(), "por inspeccionar") {
		t.Errorf("a check-in to a room not inspected: %v", err)
	}
	if err := s.CambiarLimpieza(ctx, emp, 0, CambioLimpieza{Habitacion: hab, Estado: "brillante"}); err == nil {
		t.Error("a state that does not exist")
	}
	must(s.CambiarLimpieza(ctx, emp, 0, CambioLimpieza{Habitacion: hab, Estado: "limpia", Camarera: "ROSA", Nota: "cama extra"}))
	tablero, err := s.Limpieza(ctx, emp)
	must(err)
	if len(tablero) != 1 || tablero[0].Estado != "limpia" || tablero[0].Camarera != "ROSA" || tablero[0].Nota != "cama extra" || tablero[0].Cambio == nil {
		t.Fatalf("board %+v", tablero)
	}
	e1, err := s.CheckIn(ctx, emp, 0, entrada, false)
	must(err)
	if tablero, _ = s.Limpieza(ctx, emp); tablero[0].EstadiaID != e1 || tablero[0].Huesped != "ANA RUIZ" || tablero[0].SaleHoy {
		t.Errorf("board with the stay %+v", tablero[0])
	}

	// a till that does not charge to rooms
	venta := pos.Venta{Documento: pos.DocHabitacion, EstadiaID: e1, Folio: "B", Items: []pos.ItemVenta{{Producto: "AGUA", Cantidad: "3"}}}
	t1, err := ps.AbrirTurno(ctx, emp, 0, rec, 0)
	must(err)
	if _, err := ps.Vender(ctx, emp, 0, t1, venta); err == nil || !strings.Contains(err.Error(), "no carga consumos") {
		t.Errorf("a charge from the reception till: %v", err)
	}
	t2, err := ps.AbrirTurno(ctx, emp, 0, bar, 0)
	must(err)
	if hs, _ := ps.EstadiasEnCasa(ctx, emp, pos.Caja{CargoHabitacion: true}); len(hs) != 1 || hs[0].Habitacion != "201" || hs[0].Huesped != "ANA RUIZ" {
		t.Errorf("rooms in house %+v", hs)
	}
	if _, err := ps.Vender(ctx, emp, 0, t2, pos.Venta{Documento: pos.DocHabitacion, Items: venta.Items}); err == nil {
		t.Error("a charge with no room")
	}
	res, err := ps.Vender(ctx, emp, 0, t2, venta)
	must(err)
	if res.OrdenID == 0 || res.CpeID != 0 || res.Total != 354 || res.Vuelto != 0 || !strings.Contains(res.Aviso, "habitación 201") {
		t.Fatalf("charge %+v", res)
	}
	e, _ := s.Estadia(ctx, emp, e1)
	if len(e.Cargos) != 1 || e.Cargos[0].Concepto != "consumo" || e.Cargos[0].Folio != "B" || e.Cargos[0].Importe != 354 ||
		e.Cargos[0].OrdenID != res.OrdenID || e.Cargos[0].Descripcion != "Bar: AGUA x3" {
		t.Fatalf("folio %+v", e.Cargos)
	}
	o, _ := s.fac.Orden(ctx, emp, res.OrdenID)
	if o.Datos.ClienteNombre != "ANA RUIZ" || o.Datos.ClienteDoc != "44556677" {
		t.Errorf("order customer %s %s", o.Datos.ClienteDoc, o.Datos.ClienteNombre)
	}
	if v, ok := s.ValeDeOrden(ctx, emp, res.OrdenID); !ok || v.Habitacion != "201" || v.Folio != "B" || v.Huesped != "ANA RUIZ" {
		t.Errorf("slip %+v %v", v, ok)
	}

	// the shift shows it as a room charge; the close neither collects nor
	// exchanges it
	r, err := ps.Turno(ctx, emp, t2)
	must(err)
	if r.PorMedio[pos.MedioHabitacion] != 354 || len(r.Ventas) != 1 || r.Ventas[0].Estado != "cargo a habitación" || r.EfectivoEsperado() != 0 {
		t.Errorf("shift %+v %+v", r.PorMedio, r.Ventas)
	}
	var ha bool
	for _, d := range r.PorDocumento {
		ha = ha || d.Clave == "HA" && d.Total == 354
	}
	if !ha {
		t.Errorf("by document %+v", r.PorDocumento)
	}
	_, err = ps.CerrarTurno(ctx, emp, 0, t2, pos.Cierre{CanjearNotas: true})
	must(err)
	if o, _ = s.fac.Orden(ctx, emp, res.OrdenID); o.CpeID != 0 {
		t.Error("the close exchanged a room charge")
	}

	// the day close leaves the occupied room dirty
	must(s.CambiarLimpieza(ctx, emp, 0, CambioLimpieza{Habitacion: hab, Estado: "limpia"}))
	_, err = s.CerrarDia(ctx, emp, 0, hoy)
	must(err)
	if habs, _ = s.Habitaciones(ctx, emp, true); habs[0].EstadoLimpieza != "sucia" {
		t.Errorf("room after the day close %s", habs[0].EstadoLimpieza)
	}

	// the check-out invoices the charge in folio B
	out, err := s.CheckOut(ctx, emp, 0, e1, Checkout{Folios: []FolioSalida{{Folio: "A", ClienteNombre: "ANA RUIZ", ClienteDoc: "44556677"},
		{Folio: "B", ClienteNombre: "ANA RUIZ", ClienteDoc: "44556677"}}})
	must(err)
	if len(out.Comprobantes) != 2 {
		t.Fatalf("check-out %+v", out)
	}
	db, _ := s.fac.Documento(ctx, emp, out.Comprobantes[1].CpeID)
	if db.Datos.Totales.Total != "3.54" {
		t.Errorf("folio B voucher %s", db.Datos.Totales.Total)
	}
	t3, err := ps.AbrirTurno(ctx, emp, 0, bar, 0)
	must(err)
	if _, err := ps.Vender(ctx, emp, 0, t3, venta); err == nil || !strings.Contains(err.Error(), "check-out") {
		t.Errorf("a charge to a stay checked out: %v", err)
	}
	var ordenes int
	s.pool.QueryRow(ctx, `SELECT count(*) FROM ordenes_venta WHERE empresa_id=$1 AND NOT anulada AND NOT EXISTS
		(SELECT 1 FROM ordenes_venta_canjes k WHERE k.orden_id = ordenes_venta.id)`, emp).Scan(&ordenes)
	if ordenes != 0 {
		t.Errorf("%d orders left behind", ordenes)
	}
}

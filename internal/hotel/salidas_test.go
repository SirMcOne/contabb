package hotel

import (
	"strings"
	"testing"

	"contabb/internal/crm"
	"contabb/internal/localization/pe/cpe"
	"contabb/internal/money"
	"contabb/internal/pos"
)

// TestCheckOut takes deposits for a booking and a walk-in at the reception
// till, posts them as advances at the close, checks both rooms out (the
// nights the day close missed charged, folio A on the company's credit
// line with the deposit applied, folio B to the guest in cash) and applies
// the advances when the next shift closes.
func TestCheckOut(t *testing.T) {
	s, ps, cr, ctx, emp := setupCaja(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	hoy := Hoy()
	var anticipos string
	s.pool.QueryRow(ctx, `SELECT min(codigo) FROM cuentas WHERE empresa_id=$1 AND imputable AND codigo LIKE '122%'`, emp).Scan(&anticipos)
	must(ps.GuardarConfig(ctx, emp, pos.Config{CtaAnticipos: anticipos}))
	caja, err := ps.GuardarCaja(ctx, emp, pos.Caja{Codigo: "REC", Nombre: "Recepción", SerieBoleta: "B001", SerieFactura: "F001", CtaEfectivo: "101101",
		Activo: true})
	must(err)
	if err := s.GuardarConfig(ctx, emp, Config{HoraCheckin: "14:00", HoraCheckout: "12:00", ProductoAlojamiento: "ALOJ", CajaID: 999}); err == nil {
		t.Error("a till that does not exist")
	}
	must(s.GuardarConfig(ctx, emp, Config{HoraCheckin: "14:00", HoraCheckout: "12:00", ProductoAlojamiento: "ALOJ", CajaID: caja}))
	must(s.GuardarTipo(ctx, emp, Tipo{Codigo: "MAT", Descripcion: "Matrimonial", Adultos: 2, Precio: 15000, Activo: true}))
	tipos, _ := s.Tipos(ctx, emp, true)
	for _, n := range []string{"101", "102"} {
		must(s.GuardarHabitacion(ctx, emp, Habitacion{Numero: n, TipoID: tipos[0].ID, Activo: true}))
	}
	habs, _ := s.Habitaciones(ctx, emp, true)
	r1, err := s.GuardarReserva(ctx, emp, 0, Reserva{ClienteNombre: "EMPRESA SAC", ClienteDoc: "20100070970", Llegada: hoy, Salida: hoy.AddDate(0, 0, 2),
		Lineas: []LineaReserva{{TipoID: tipos[0].ID, HabitacionID: habs[0].ID, Precio: 17700}}}, false)
	must(err)

	// deposits need an open shift at the reception till
	efectivo := func(c money.Amount) []pos.Pago { return []pos.Pago{{Medio: "efectivo", Importe: c}} }
	if _, err := s.CobrarAdelanto(ctx, emp, 0, r1, 0, 10000, nil); err == nil || !strings.Contains(err.Error(), "abra un turno") {
		t.Errorf("a deposit with no shift: %v", err)
	}
	t1, err := ps.AbrirTurno(ctx, emp, 0, caja, 0)
	must(err)
	if _, err := s.CobrarAdelanto(ctx, emp, 0, r1, 0, 10000, []pos.Pago{{Medio: pos.MedioCredito, Importe: 10000}}); err == nil {
		t.Error("a deposit on credit")
	}
	_, err = s.CobrarAdelanto(ctx, emp, 0, r1, 0, 10000, nil)
	must(err)
	if a, _ := s.AdelantosReserva(ctx, emp, r1); len(a) != 1 || a[0].Importe != 10000 || a[0].Documento != "R-000001" || a[0].Medios != "Efectivo" {
		t.Fatalf("deposits %+v", a)
	}

	huesped := Huesped{TipoDoc: "7", NumeroDoc: "X1234567", Nombres: "JOHN", Apellidos: "SMITH", Nacionalidad: "ESTADOUNIDENSE",
		PaisResidencia: "ESTADOS UNIDOS"}
	e1, err := s.CheckIn(ctx, emp, 0, Entrada{ReservaID: r1, Linea: 1, Huespedes: []Huesped{huesped}}, false)
	must(err)
	e2, err := s.CheckIn(ctx, emp, 0, Entrada{HabitacionID: habs[1].ID, SalidaPrevista: hoy.AddDate(0, 0, 1),
		Huespedes: []Huesped{{TipoDoc: "1", NumeroDoc: "87654321", Nombres: "LUIS", Apellidos: "PAZ"}}}, false)
	must(err)
	_, err = s.CobrarAdelanto(ctx, emp, 0, 0, e2, 5000, efectivo(5000))
	must(err)

	// the close posts both deposits as advances: they have no voucher yet
	_, err = ps.CerrarTurno(ctx, emp, 0, t1, pos.Cierre{Contado: 15000})
	must(err)
	var sinAnticipo int
	s.pool.QueryRow(ctx, `SELECT count(*) FROM pos_pagos p JOIN pos_ventas v ON v.id = p.venta_id WHERE v.turno_id=$1 AND p.anticipo_id IS NULL`, t1).
		Scan(&sinAnticipo)
	if sinAnticipo != 0 {
		t.Errorf("%d deposits not posted as advances", sinAnticipo)
	}

	// two nights the day close never charged, and a minibar charge for the guest
	_, err = s.pool.Exec(ctx, `UPDATE hot_estadias SET llegada = llegada - 2 WHERE id=$1`, e1)
	must(err)
	_, err = s.pool.Exec(ctx, `UPDATE hot_estadias SET llegada = llegada - 1 WHERE id=$1`, e2)
	must(err)
	_, err = s.AgregarCargo(ctx, emp, 0, e1, NuevoCargo{Producto: "AGUA", Cantidad: "2", Concepto: "consumo", Folio: "B"})
	must(err)
	e, _ := s.Estadia(ctx, emp, e1)
	if n := e.NochesPorCargar(hoy); len(n) != 2 {
		t.Fatalf("nights to charge %v", n)
	}

	if _, err := s.CheckOut(ctx, emp, 0, e1, Checkout{}); err == nil || !strings.Contains(err.Error(), "abra un turno") {
		t.Errorf("a check-out with no shift: %v", err)
	}
	t2, err := ps.AbrirTurno(ctx, emp, 0, caja, 0)
	must(err)
	folioA := FolioSalida{Folio: "A", ClienteDoc: "20100070970", ClienteNombre: "EMPRESA SAC", ClienteDireccion: "AV. LIMA 1", Adelantos: true,
		Pagos: []pos.Pago{{Medio: pos.MedioCredito, Importe: 25400}}}
	folioB := FolioSalida{Folio: "B", ClienteDoc: "X1234567", ClienteNombre: "JOHN SMITH", Pagos: efectivo(500)}
	if _, err := s.CheckOut(ctx, emp, 0, e1, Checkout{Folios: []FolioSalida{folioA}}); err == nil || !strings.Contains(err.Error(), "folio B") {
		t.Errorf("a folio left out: %v", err)
	}
	if _, err := s.CheckOut(ctx, emp, 0, e1, Checkout{Folios: []FolioSalida{folioA, folioB}}); err == nil || !strings.Contains(err.Error(), "permiso") {
		t.Errorf("credit without the permission: %v", err)
	}
	must(cr.GuardarCliente(ctx, emp, crm.Cliente{Doc: "20100070970", Nombre: "EMPRESA SAC", Limite: 100000, Dias: 15}))
	out, err := s.CheckOut(ctx, emp, 0, e1, Checkout{Folios: []FolioSalida{folioA, folioB}, PuedeCredito: true})
	must(err)
	if !out.Cerrada || len(out.Comprobantes) != 2 || out.Comprobantes[1].Vuelto != 264 {
		t.Fatalf("check-out %+v", out)
	}
	da, err := s.fac.Documento(ctx, emp, out.Comprobantes[0].CpeID)
	must(err)
	a := da.Datos
	if a.Tipo != cpe.Factura || a.Serie != "F001" || a.Totales.Total != "354.00" || a.MedioPago != "CREDITO" || len(a.Cuotas) != 1 ||
		a.Cuotas[0].Importe != "254.00" || a.ClienteDireccion != "AV. LIMA 1" || len(a.Items) != 2 {
		t.Errorf("folio A voucher %s %s %s %s %+v %d", a.Tipo, a.Serie, a.Totales.Total, a.MedioPago, a.Cuotas, len(a.Items))
	}
	db, err := s.fac.Documento(ctx, emp, out.Comprobantes[1].CpeID)
	must(err)
	b := db.Datos
	if b.Tipo != cpe.Boleta || b.ClienteTipoDoc != "7" || b.Totales.Total != "2.36" {
		t.Errorf("folio B voucher %s %s %s", b.Tipo, b.ClienteTipoDoc, b.Totales.Total)
	}
	e, _ = s.Estadia(ctx, emp, e1)
	if e.Estado != "cerrada" || e.Checkout == nil || len(e.PorFacturar()) != 0 || !e.Cargos[0].Facturado() {
		t.Errorf("stay after check-out %+v", e)
	}
	if r, _ := s.Reserva(ctx, emp, r1); r.Estado != Salida {
		t.Errorf("booking %s", r.Estado)
	}
	habs, _ = s.Habitaciones(ctx, emp, true)
	if habs[0].EstadoLimpieza != "sucia" {
		t.Errorf("room %s", habs[0].EstadoLimpieza)
	}
	if ad, _ := s.AdelantosReserva(ctx, emp, r1); ad[0].CpeID != out.Comprobantes[0].CpeID {
		t.Errorf("deposit not applied %+v", ad)
	}
	if _, err := s.CheckOut(ctx, emp, 0, e1, Checkout{}); err == nil {
		t.Error("a stay checked out twice")
	}
	if err := s.AnularCargo(ctx, emp, 0, e.Cargos[0].ID, "error", true); err == nil || !strings.Contains(err.Error(), "facturado") {
		t.Errorf("voiding an invoiced charge: %v", err)
	}

	// the walk-in: one night as a boleta to the guest, the deposit applied
	out, err = s.CheckOut(ctx, emp, 0, e2, Checkout{Folios: []FolioSalida{{Folio: "A", ClienteDoc: "87654321", ClienteNombre: "LUIS PAZ",
		Adelantos: true, Pagos: efectivo(10000)}}})
	must(err)
	if dw, _ := s.fac.Documento(ctx, emp, out.Comprobantes[0].CpeID); dw.Datos.Tipo != cpe.Boleta || dw.Datos.Totales.Total != "150.00" || out.Comprobantes[0].Total != 10000 {
		t.Errorf("walk-in voucher %s %s %v", dw.Datos.Tipo, dw.Datos.Totales.Total, out.Comprobantes[0].Total)
	}

	// the close sends the signed vouchers, posts the cash and applies the
	// advances of the earlier shift to them
	_, err = ps.CerrarTurno(ctx, emp, 0, t2, pos.Cierre{Contado: 10236})
	must(err)
	var porAplicar int
	s.pool.QueryRow(ctx, `SELECT count(*) FROM pos_pagos p JOIN pos_ventas v ON v.id = p.venta_id WHERE v.turno_id=$1 AND p.aplicacion_id IS NULL`, t1).
		Scan(&porAplicar)
	if porAplicar != 0 {
		t.Errorf("%d advances not applied", porAplicar)
	}
	var sinCobranza int
	s.pool.QueryRow(ctx, `SELECT count(*) FROM pos_pagos p JOIN pos_ventas v ON v.id = p.venta_id WHERE v.turno_id=$1 AND p.medio = 'efectivo'
		AND p.cobranza_id IS NULL`, t2).Scan(&sinCobranza)
	if sinCobranza != 0 {
		t.Errorf("%d cash payments not posted", sinCobranza)
	}
}

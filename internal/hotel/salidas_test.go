package hotel

import (
	"strings"
	"testing"

	"contabb/internal/crm"
	"contabb/internal/facturacion"
	"contabb/internal/localization/pe/cpe"
	"contabb/internal/money"
	"contabb/internal/pos"
)

// TestCheckOut takes deposits for a booking and a walk-in at the reception
// till, each with its voucher of the advance service, collected at the
// close like any sale; checks both rooms out (the nights the day close
// missed charged, folio A on the company's credit line deducting its
// deposit, folio B to the guest in cash) and, for the walk-in, deducts the
// new deposit and takes an old one without a voucher off what is paid.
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
	must(s.fac.GuardarProducto(ctx, emp, facturacion.Producto{Codigo: "ANT", Descripcion: "ANTICIPO DE HOSPEDAJE", Unidad: "ZZ", ValorUnitario: "0",
		Moneda: "PEN", TipoIGV: 1, Activo: true, Tipo: "S", CuentaVentas: "701111"}))
	caja, err := ps.GuardarCaja(ctx, emp, pos.Caja{Codigo: "REC", Nombre: "Recepción", SerieBoleta: "B001", SerieFactura: "F001", CtaEfectivo: "101101",
		Activo: true})
	must(err)
	if err := s.GuardarConfig(ctx, emp, Config{HoraCheckin: "14:00", HoraCheckout: "12:00", ProductoAlojamiento: "ALOJ", CajaID: 999}); err == nil {
		t.Error("a till that does not exist")
	}
	must(s.GuardarConfig(ctx, emp, Config{HoraCheckin: "14:00", HoraCheckout: "12:00", ProductoAlojamiento: "ALOJ", CajaID: caja}))
	config := Config{HoraCheckin: "14:00", HoraCheckout: "12:00", ProductoAlojamiento: "ALOJ", CajaID: caja, ProductoAnticipo: "ANT"}
	if err := s.GuardarConfig(ctx, emp, config); err == nil || !strings.Contains(err.Error(), "cuenta de anticipos") {
		t.Errorf("advance product without the invoicing advances account: %v", err)
	}
	_, err = s.pool.Exec(ctx, `UPDATE facturacion_config SET cta_anticipos=$2 WHERE empresa_id=$1`, emp, anticipos)
	must(err)
	if err := s.GuardarConfig(ctx, emp, config); err == nil || !strings.Contains(err.Error(), "debe ser la de anticipos") {
		t.Errorf("advance product posted to sales: %v", err)
	}
	must(s.fac.GuardarProducto(ctx, emp, facturacion.Producto{Codigo: "ANT", Descripcion: "ANTICIPO DE HOSPEDAJE", Unidad: "ZZ", ValorUnitario: "0",
		Moneda: "PEN", TipoIGV: 1, Activo: true, Tipo: "S", CuentaVentas: anticipos}))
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
	if _, err := s.CobrarAdelanto(ctx, emp, 0, r1, 0, "", 11800, nil); err == nil || !strings.Contains(err.Error(), "producto de anticipo") {
		t.Errorf("a deposit without the advance product: %v", err)
	}
	must(s.GuardarConfig(ctx, emp, config))
	if _, err := s.CobrarAdelanto(ctx, emp, 0, r1, 0, "", 10000, nil); err == nil || !strings.Contains(err.Error(), "abra un turno") {
		t.Errorf("a deposit with no shift: %v", err)
	}
	t1, err := ps.AbrirTurno(ctx, emp, 0, caja, 0)
	must(err)
	// a factura needs the company's address: its customer record has it
	_, err = s.pool.Exec(ctx, `INSERT INTO anexos (empresa_id, tipo, codigo, descripcion, direccion) VALUES ($1, '1', '20100070970', 'EMPRESA SAC', 'AV. LIMA 1')`, emp)
	must(err)
	if _, err := s.CobrarAdelanto(ctx, emp, 0, r1, 0, "", 11800, []pos.Pago{{Medio: pos.MedioCredito, Importe: 11800}}); err == nil {
		t.Error("a deposit on credit")
	}
	// with the IGV rounded to the cent, no voucher adds up to 100.00
	if _, err := s.CobrarAdelanto(ctx, emp, 0, r1, 0, "", 10000, nil); err == nil || !strings.Contains(err.Error(), "99.99 o 100.01") {
		t.Errorf("an amount no voucher reaches: %v", err)
	}
	dep, err := s.CobrarAdelanto(ctx, emp, 0, r1, 0, "", 11800, nil)
	must(err)
	if a, _ := s.AdelantosReserva(ctx, emp, r1); len(a) != 1 || a[0].Importe != 11800 || a[0].Documento != "R-000001" || a[0].Medios != "Efectivo" ||
		!strings.HasPrefix(a[0].Comprobante, "F001-") {
		t.Fatalf("deposits %+v", a)
	}
	dd, err := s.fac.Documento(ctx, emp, dep.CpeID)
	must(err)
	if v := dd.Datos; v.Tipo != cpe.Factura || v.ClienteDoc != "20100070970" || v.Totales.Gravada != "100.00" || v.Totales.Total != "118.00" ||
		v.Items[0].Descripcion != "ANTICIPO DE HOSPEDAJE R-000001" {
		t.Errorf("deposit voucher %s %s %+v %q", v.Tipo, v.ClienteDoc, v.Totales, v.Items[0].Descripcion)
	}

	huesped := Huesped{TipoDoc: "7", NumeroDoc: "X1234567", Nombres: "JOHN", Apellidos: "SMITH", Nacionalidad: "ESTADOUNIDENSE",
		PaisResidencia: "ESTADOS UNIDOS"}
	e1, err := s.CheckIn(ctx, emp, 0, Entrada{ReservaID: r1, Linea: 1, Huespedes: []Huesped{huesped}}, false)
	must(err)
	e2, err := s.CheckIn(ctx, emp, 0, Entrada{HabitacionID: habs[1].ID, SalidaPrevista: hoy.AddDate(0, 0, 1),
		Huespedes: []Huesped{{TipoDoc: "1", NumeroDoc: "87654321", Nombres: "LUIS", Apellidos: "PAZ"}}}, false)
	must(err)
	_, err = s.CobrarAdelanto(ctx, emp, 0, 0, e2, "", 5900, efectivo(5900))
	must(err)
	// a deposit taken before deposits had a voucher
	viejo, err := ps.CobrarAdelanto(ctx, emp, 0, t1, pos.Adelanto{Documento: "E-000002", ClienteDoc: "87654321", ClienteNombre: "LUIS PAZ",
		Importe: 2000, Pagos: efectivo(2000)})
	must(err)
	_, err = s.pool.Exec(ctx, `INSERT INTO hot_adelantos (empresa_id, estadia_id, venta_id, importe, fecha) VALUES ($1,$2,$3,2000,$4)`,
		emp, e2, viejo.VentaID, hoy)
	must(err)

	// the close collects the deposits with a voucher like any sale; the old
	// one is posted as an advance
	_, err = ps.CerrarTurno(ctx, emp, 0, t1, pos.Cierre{Contado: 19700})
	must(err)
	var cobrados, anticipo int
	s.pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE p.cobranza_id IS NOT NULL), count(*) FILTER (WHERE p.anticipo_id IS NOT NULL)
		FROM pos_pagos p JOIN pos_ventas v ON v.id = p.venta_id WHERE v.turno_id=$1`, t1).Scan(&cobrados, &anticipo)
	if cobrados != 2 || anticipo != 1 {
		t.Errorf("deposits collected %d, posted as advances %d", cobrados, anticipo)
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
		Pagos: []pos.Pago{{Medio: pos.MedioCredito, Importe: 23600}}}
	folioB := FolioSalida{Folio: "B", ClienteDoc: "X1234567", ClienteNombre: "JOHN SMITH", Pagos: efectivo(500)}
	// the company's factura of the deposit is not deducted on the guest's boleta
	conB := folioB
	conB.Adelantos = true
	sinA := folioA
	sinA.Adelantos = false
	if _, err := s.CheckOut(ctx, emp, 0, e1, Checkout{Folios: []FolioSalida{sinA, conB}, PuedeCredito: true}); err == nil ||
		!strings.Contains(err.Error(), "solo se deduce en una factura") {
		t.Errorf("deposit on the other folio: %v", err)
	}
	if e, _ := s.Estadia(ctx, emp, e1); len(e.PorFacturar()) != 2 {
		t.Fatal("a refused check-out issued a voucher")
	}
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
	if a.Tipo != cpe.Factura || a.Serie != "F001" || a.Totales.Total != "236.00" || a.Totales.Anticipo != "100.00" || a.MedioPago != "CREDITO" ||
		len(a.Cuotas) != 1 || a.Cuotas[0].Importe != "236.00" || a.ClienteDireccion != "AV. LIMA 1" || len(a.Items) != 3 ||
		!a.Items[2].AnticipoRegularizacion || a.Items[2].AnticipoSerie != "F001" || a.Items[2].AnticipoNumero != dd.Datos.Numero {
		t.Errorf("folio A voucher %s %s %+v %s %+v %d", a.Tipo, a.Serie, a.Totales, a.MedioPago, a.Cuotas, len(a.Items))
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

	// the walk-in: one night (150.00) as a boleta to the guest, less the
	// deposit with its boleta (59.00); the old one comes off what is paid
	out, err = s.CheckOut(ctx, emp, 0, e2, Checkout{Folios: []FolioSalida{{Folio: "A", ClienteDoc: "87654321", ClienteNombre: "LUIS PAZ",
		Adelantos: true, Pagos: efectivo(10000)}}})
	must(err)
	if dw, _ := s.fac.Documento(ctx, emp, out.Comprobantes[0].CpeID); dw.Datos.Tipo != cpe.Boleta || dw.Datos.Totales.Total != "91.00" ||
		out.Comprobantes[0].Total != 7100 || out.Comprobantes[0].Vuelto != 2900 {
		t.Errorf("walk-in voucher %s %s %v %v", dw.Datos.Tipo, dw.Datos.Totales.Total, out.Comprobantes[0].Total, out.Comprobantes[0].Vuelto)
	}

	// the close sends the signed vouchers, posts the cash and applies the
	// old advance to its voucher
	_, err = ps.CerrarTurno(ctx, emp, 0, t2, pos.Cierre{Contado: 7336})
	must(err)
	var porAplicar int
	s.pool.QueryRow(ctx, `SELECT count(*) FROM pos_pagos p JOIN pos_ventas v ON v.id = p.venta_id WHERE v.turno_id=$1 AND p.anticipo_id IS NOT NULL
		AND p.aplicacion_id IS NULL`, t1).Scan(&porAplicar)
	if porAplicar != 0 {
		t.Errorf("%d advances not applied", porAplicar)
	}
	// each deposit with a voucher is credited to 122 and deducted from it
	var saldos []string
	rows, err := s.pool.Query(ctx, `SELECT l.num_doc || ' ' || l.anexo_codigo || ' ' || sum(CASE WHEN l.dh = 'H' THEN l.importe_mn ELSE -l.importe_mn END)
		FROM comprobante_lineas l JOIN comprobantes k ON k.id = l.comprobante_id
		WHERE l.empresa_id=$1 AND l.cuenta=$2 AND k.estado = 'V' AND (l.num_doc LIKE 'F001-%' OR l.num_doc LIKE 'B001-%')
		GROUP BY l.num_doc, l.anexo_codigo ORDER BY 1`, emp, anticipos)
	must(err)
	for rows.Next() {
		var x string
		rows.Scan(&x)
		saldos = append(saldos, x)
	}
	rows.Close()
	if len(saldos) != 2 || !strings.HasSuffix(saldos[0], " 0.00") || !strings.HasSuffix(saldos[1], " 0.00") ||
		!strings.Contains(strings.Join(saldos, ";"), "20100070970") {
		t.Errorf("advances account by document %v", saldos)
	}
	var sinCobranza int
	s.pool.QueryRow(ctx, `SELECT count(*) FROM pos_pagos p JOIN pos_ventas v ON v.id = p.venta_id WHERE v.turno_id=$1 AND p.medio = 'efectivo'
		AND p.cobranza_id IS NULL`, t2).Scan(&sinCobranza)
	if sinCobranza != 0 {
		t.Errorf("%d cash payments not posted", sinCobranza)
	}
}

package hotel

import (
	"context"
	"strings"
	"testing"

	"contabb/internal/crm"
	"contabb/internal/facturacion"
	"contabb/internal/localization/pe/cpe"
	"contabb/internal/pos"
)

// setupDolares is a hotel whose reception till takes soles and dollars,
// with the advance and penalty services, credit note series, a plan in
// dollars at US$ 100 a night and the commercial rate at 3.60 and 3.85
// (SUNAT's of the tests at 3.70 and 3.72).
func setupDolares(t *testing.T) (*Service, *pos.Service, *crm.Service, context.Context, int, int, int, int) {
	t.Helper()
	s, ps, cr, ctx, emp := setupCaja(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	var anticipos string
	s.pool.QueryRow(ctx, `SELECT min(codigo) FROM cuentas WHERE empresa_id=$1 AND imputable AND codigo LIKE '122%'`, emp).Scan(&anticipos)
	_, err := s.pool.Exec(ctx, `UPDATE facturacion_config SET cta_anticipos=$2 WHERE empresa_id=$1`, emp, anticipos)
	must(err)
	must(ps.GuardarConfig(ctx, emp, pos.Config{CtaAnticipos: anticipos}))
	must(s.fac.GuardarProducto(ctx, emp, facturacion.Producto{Codigo: "ANT", Descripcion: "ANTICIPO DE HOSPEDAJE", Unidad: "ZZ", ValorUnitario: "0",
		Moneda: "PEN", TipoIGV: 1, Activo: true, Tipo: "S", CuentaVentas: anticipos}))
	must(s.fac.GuardarProducto(ctx, emp, facturacion.Producto{Codigo: "PEN", Descripcion: "PENALIDAD POR CANCELACION", Unidad: "ZZ", ValorUnitario: "0",
		Moneda: "PEN", TipoIGV: 1, Activo: true, Tipo: "S", CuentaVentas: "701111"}))
	must(s.fac.GuardarSerie(ctx, emp, facturacion.Serie{Serie: "BC01", Tipo: cpe.NotaCredito, Activo: true}))
	caja, err := ps.GuardarCaja(ctx, emp, pos.Caja{Codigo: "REC", Nombre: "Recepción", SerieBoleta: "B001", SerieFactura: "F001", CtaEfectivo: "101101",
		CtaEfectivoME: "101102", Activo: true})
	must(err)
	must(s.GuardarConfig(ctx, emp, Config{HoraCheckin: "14:00", HoraCheckout: "12:00", ProductoAlojamiento: "ALOJ", CajaID: caja, ProductoAnticipo: "ANT",
		ProductoPenalidad: "PEN"}))
	must(s.fac.GuardarTipoCambioComercial(ctx, emp, TipoCambio{Fecha: Hoy(), Compra: 3_600_000, Venta: 3_850_000}))
	must(s.GuardarTipo(ctx, emp, Tipo{Codigo: "MAT", Descripcion: "Matrimonial", Adultos: 2, Precio: 15000, Activo: true}))
	tipos, _ := s.Tipos(ctx, emp, true)
	for _, n := range []string{"101", "102"} {
		must(s.GuardarHabitacion(ctx, emp, Habitacion{Numero: n, TipoID: tipos[0].ID, Activo: true}))
	}
	must(s.GuardarPlan(ctx, emp, Plan{Codigo: "USD", Nombre: "En dólares", Moneda: "USD", Activo: true,
		Politica: Politica{PenalidadTipo: "noches", Penalidad: 100}}))
	planes, _ := s.Planes(ctx, emp, true)
	must(s.GuardarTarifa(ctx, emp, Tarifa{TipoID: tipos[0].ID, PlanID: planes[0].ID, Nombre: "Todo el año", Desde: Hoy().AddDate(0, 0, -30),
		Hasta: Hoy().AddDate(0, 0, 60), Dias: "1234567", Precio: 10000, EstanciaMinima: 1, Activo: true}))
	return s, ps, cr, ctx, emp, caja, tipos[0].ID, planes[0].ID
}

// lineasAsiento lists an entry's lines (account, side, soles, dollars).
func lineasAsiento(t *testing.T, s *Service, ctx context.Context, vid int64) string {
	t.Helper()
	rows, err := s.pool.Query(ctx, `SELECT cuenta || ' ' || dh || ' ' || importe_mn::text || ' ' || importe_us::text FROM comprobante_lineas
		WHERE comprobante_id=$1 AND NOT automatica ORDER BY secuencia`, vid)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var x string
		rows.Scan(&x)
		got = append(got, x)
	}
	return strings.Join(got, ", ")
}

// TestCheckOutDolares checks out a booking in dollars with a voucher in
// dollars: its night at its price in dollars, a consumption in soles at the
// commercial buying rate, the deposit in dollars deducted and the one in
// soles released with a credit note, its soles paying the voucher at the
// selling rate; and a walk-in in soles whose deposit in dollars is
// released and worth more than the voucher, the rest given back as change
// in soles. The drawer adds up and the refunds post against the notes.
func TestCheckOutDolares(t *testing.T) {
	s, ps, cr, ctx, emp, caja, tipo, plan := setupDolares(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	hoy := Hoy()
	habs, _ := s.Habitaciones(ctx, emp, true)
	r1, err := s.GuardarReserva(ctx, emp, 0, Reserva{ClienteNombre: "JOHN SMITH", ClienteDoc: "12345678", Moneda: "USD", Llegada: hoy,
		Salida: hoy.AddDate(0, 0, 1), Lineas: []LineaReserva{{TipoID: tipo, HabitacionID: habs[0].ID, Adultos: 2, PlanID: plan}}}, false)
	must(err)
	turno, err := ps.AbrirTurnoMonedas(ctx, emp, 0, caja, 0, 0)
	must(err)
	// a deposit in the booking's currency, and one in soles
	if _, err := s.CobrarAdelanto(ctx, emp, 0, r1, 0, "EUR", 1000, nil); err == nil {
		t.Error("a deposit in euros")
	}
	usd, err := s.CobrarAdelanto(ctx, emp, 0, r1, 0, "", 5900, []pos.Pago{{Medio: "efectivo_usd", Importe: 5900}})
	must(err)
	_, err = s.CobrarAdelanto(ctx, emp, 0, r1, 0, "PEN", 11800, []pos.Pago{{Medio: "efectivo", Importe: 11800}})
	must(err)
	if d, _ := s.fac.Documento(ctx, emp, usd.CpeID); d.Datos.Moneda != "USD" || d.Datos.TipoCambio != "3.720" || d.Datos.Totales.Total != "59.00" {
		t.Errorf("deposit in dollars %s %s %+v", d.Datos.Moneda, d.Datos.TipoCambio, d.Datos.Totales)
	}
	lista, _ := s.AdelantosReserva(ctx, emp, r1)
	if por, _ := PorAplicar(lista); por.Texto() != "S/ 118.00 y US$ 59.00" {
		t.Errorf("deposits to apply %s", por.Texto())
	}
	// the policy asks no deposit; both count, the soles at the selling rate
	must(s.Confirmar(ctx, emp, r1))

	e1, err := s.CheckIn(ctx, emp, 0, Entrada{ReservaID: r1, Linea: 1, Huespedes: []Huesped{{TipoDoc: "1", NumeroDoc: "12345678", Nombres: "JOHN",
		Apellidos: "SMITH"}}}, false)
	must(err)
	_, err = s.pool.Exec(ctx, `UPDATE hot_estadias SET llegada = llegada - 1 WHERE id=$1`, e1)
	must(err)
	_, err = s.AgregarCargo(ctx, emp, 0, e1, NuevoCargo{Producto: "AGUA", Cantidad: "1", Precio: 1180, Concepto: "consumo"})
	must(err)
	out, err := s.CheckOut(ctx, emp, 0, e1, Checkout{Folios: []FolioSalida{{Folio: "A", ClienteDoc: "12345678", ClienteNombre: "JOHN SMITH",
		Adelantos: true}}})
	must(err)
	if len(out.Comprobantes) != 1 || !out.Cerrada {
		t.Fatalf("check-out %+v", out)
	}
	r := out.Comprobantes[0]
	d, err := s.fac.Documento(ctx, emp, r.CpeID)
	must(err)
	// the water at 10.00 / 3.60, the night (charged at the check-out, after it) at US$ 100.00, its own price, not the soles it was
	// charged in (US$ 100.01 with the IGV rounded on the line), the deposit in dollars deducted
	v := d.Datos
	if v.Moneda != "USD" || v.TipoCambio != "3.720" || len(v.Items) != 3 || v.Items[0].ValorUnitario != "2.7777777778" ||
		v.Items[1].ValorUnitario != "84.7457627119" || !v.Items[2].AnticipoRegularizacion || v.Totales.Total != "44.29" {
		t.Errorf("voucher %s %s %+v %+v", v.Moneda, v.TipoCambio, v.Items, v.Totales)
	}
	// the S/ 118.00 released pay US$ 30.65 at 3.85; the rest, US$ 13.64, in dollars
	if r.Moneda != "USD" || r.Total != 4429 || r.Vuelto != 0 {
		t.Errorf("charged %+v", r)
	}
	lista, _ = s.AdelantosReserva(ctx, emp, r1)
	var nota int64
	for _, a := range lista {
		if a.CpeID == 0 {
			t.Errorf("deposit not settled %+v", a)
		}
		if a.Moneda == "PEN" {
			nota = a.CpeID
		}
	}
	n, err := s.fac.Documento(ctx, emp, nota)
	must(err)
	if v := n.Datos; v.Tipo != cpe.NotaCredito || v.TipoNotaCredito != 6 || v.Moneda != "PEN" || v.Totales.Total != "118.00" || v.RefSerie != "B001" {
		t.Errorf("credit note %s %d %s %+v %s", v.Tipo, v.TipoNotaCredito, v.Moneda, v.Totales, v.RefSerie)
	}
	res, _ := ps.Turno(ctx, emp, turno)
	if len(res.Movimientos) != 1 || res.Movimientos[0].CpeID != nota || res.Movimientos[0].Importe != 11800 || res.Movimientos[0].Moneda != "PEN" {
		t.Errorf("refund %+v", res.Movimientos)
	}

	// a walk-in in soles with a deposit in dollars worth more than its night
	e2, err := s.CheckIn(ctx, emp, 0, Entrada{HabitacionID: habs[1].ID, SalidaPrevista: hoy.AddDate(0, 0, 1),
		Huespedes: []Huesped{{TipoDoc: "1", NumeroDoc: "87654321", Nombres: "LUIS", Apellidos: "PAZ"}}}, false)
	must(err)
	_, err = s.CobrarAdelanto(ctx, emp, 0, 0, e2, "USD", 5900, []pos.Pago{{Medio: "efectivo_usd", Importe: 5900}})
	must(err)
	_, err = s.pool.Exec(ctx, `UPDATE hot_estadias SET llegada = llegada - 1 WHERE id=$1`, e2)
	must(err)
	// US$ 59.00 at 3.60 are S/ 212.40 for S/ 150.00: S/ 62.40 of change in soles
	out, err = s.CheckOut(ctx, emp, 0, e2, Checkout{Folios: []FolioSalida{{Folio: "A", ClienteDoc: "87654321", ClienteNombre: "LUIS PAZ", Adelantos: true,
		Pagos: []pos.Pago{{Medio: "efectivo_usd", VueltoMoneda: "PEN"}}}}})
	must(err)
	if r := out.Comprobantes[0]; r.Moneda != "PEN" || r.Total != 15000 || r.Vuelto != 6240 || r.VueltoMoneda != "PEN" {
		t.Errorf("walk-in %+v", r)
	}

	// the drawer: S/ 118.00 in and out for the note, S/ 118.00 paying, the change out; the dollars of both deposits (the second
	// one's out for its note and in again paying) and the payment
	res, _ = ps.Turno(ctx, emp, turno)
	if res.EfectivoEsperado() != 11800-6240 || res.EfectivoEsperadoUSD() != 5900+5900+1364 {
		t.Errorf("expected cash S/ %s, US$ %s", res.EfectivoEsperado().Display(), res.EfectivoEsperadoUSD().Display())
	}
	_, err = ps.CerrarTurno(ctx, emp, 0, turno, pos.Cierre{Contado: res.EfectivoEsperado(), ContadoUSD: res.EfectivoEsperadoUSD()})
	must(err)
	var refunds []int64
	rows, _ := s.pool.Query(ctx, `SELECT comprobante_id FROM pos_movimientos WHERE turno_id=$1 AND cpe_id IS NOT NULL ORDER BY id`, turno)
	for rows.Next() {
		var id *int64
		rows.Scan(&id)
		if id == nil {
			t.Fatal("a refund not posted")
		}
		refunds = append(refunds, *id)
	}
	rows.Close()
	if len(refunds) != 2 {
		t.Fatalf("refunds %v", refunds)
	}
	// the note in soles against the cash in soles; the note in dollars at its deposit's 3.72 against the dollars at 3.70
	for i, want := range []string{"121201 D 118.00 31.89, 101101 H 118.00 31.89", "121201 D 219.48 59.00, 101102 H 218.30 59.00, 776101 H 1.18 0.00"} {
		if got := lineasAsiento(t, s, ctx, refunds[i]); got != want {
			t.Errorf("refund %d:\n%s\nwant\n%s", i, got, want)
		}
	}
	if docs, _ := cr.CuentasPorCobrar(ctx, emp, crm.FiltroCxC{Hasta: hoy}); len(docs) != 0 {
		t.Errorf("receivables left %+v", docs)
	}
}

// TestLiquidarDolares settles the deposits in dollars of a cancelled
// booking in dollars: the penalty in dollars, the rest given back with a
// credit note in dollars at its deposit's rate and dollars out of the
// drawer, posted against the note with the exchange difference. A penalty
// is not kept from deposits in two currencies.
func TestLiquidarDolares(t *testing.T) {
	s, ps, _, ctx, emp, caja, tipo, plan := setupDolares(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	hoy := Hoy()
	r1, err := s.GuardarReserva(ctx, emp, 0, Reserva{ClienteNombre: "JOHN SMITH", ClienteDoc: "12345678", Moneda: "USD", Llegada: hoy.AddDate(0, 0, 5),
		Salida: hoy.AddDate(0, 0, 6), Lineas: []LineaReserva{{TipoID: tipo, Adultos: 2, PlanID: plan}}}, false)
	must(err)
	turno, err := ps.AbrirTurnoMonedas(ctx, emp, 0, caja, 0, 0)
	must(err)
	_, err = s.CobrarAdelanto(ctx, emp, 0, r1, 0, "", 11800, []pos.Pago{{Medio: "efectivo_usd", Importe: 11800}})
	must(err)
	pen, err := s.CobrarAdelanto(ctx, emp, 0, r1, 0, "PEN", 1180, []pos.Pago{{Medio: "efectivo", Importe: 1180}})
	must(err)
	must(s.Cancelar(ctx, emp, r1, "cambio de planes"))
	if _, err := s.LiquidarAdelantos(ctx, emp, 0, r1, 5900, "efectivo"); err == nil || !strings.Contains(err.Error(), "una sola moneda") {
		t.Errorf("a penalty from deposits in two currencies: %v", err)
	}
	// the deposit in soles goes back in full first
	_, err = s.pool.Exec(ctx, `UPDATE pos_ventas SET aplica_cpe_id = cpe_id WHERE id=$1`, pen.VentaID)
	must(err)
	// keep US$ 59.00 of the US$ 118.00
	l, err := s.LiquidarAdelantos(ctx, emp, 0, r1, 5900, "efectivo")
	must(err)
	if l.Moneda != "USD" || l.Retenido != 5900 || l.Devuelto.Texto() != "US$ 59.00" || !strings.Contains(l.Aviso, "Entregue US$ 59.00") {
		t.Fatalf("settlement %+v", l)
	}
	p, err := s.fac.Documento(ctx, emp, l.Penalidad)
	must(err)
	if v := p.Datos; v.Moneda != "USD" || v.TipoCambio != "3.720" || v.Totales.Total != "0.00" {
		t.Errorf("penalty voucher %s %s %+v", v.Moneda, v.TipoCambio, v.Totales)
	}
	n, err := s.fac.Documento(ctx, emp, l.Notas[0])
	must(err)
	if v := n.Datos; v.Moneda != "USD" || v.TipoCambio != "3.720" || v.Totales.Total != "59.00" {
		t.Errorf("credit note %s %s %+v", v.Moneda, v.TipoCambio, v.Totales)
	}
	res, _ := ps.Turno(ctx, emp, turno)
	if res.RetirosUSD != 5900 || res.EfectivoEsperadoUSD() != 5900 {
		t.Errorf("dollars given back %s, expected %s", res.RetirosUSD.Display(), res.EfectivoEsperadoUSD().Display())
	}
	_, err = ps.CerrarTurno(ctx, emp, 0, turno, pos.Cierre{Contado: res.EfectivoEsperado(), ContadoUSD: res.EfectivoEsperadoUSD()})
	must(err)
	var vid int64
	must(s.pool.QueryRow(ctx, `SELECT comprobante_id FROM pos_movimientos WHERE turno_id=$1 AND cpe_id=$2`, turno, l.Notas[0]).Scan(&vid))
	if got, want := lineasAsiento(t, s, ctx, vid), "121201 D 219.48 59.00, 101102 H 218.30 59.00, 776101 H 1.18 0.00"; got != want {
		t.Errorf("refund:\n%s\nwant\n%s", got, want)
	}
}

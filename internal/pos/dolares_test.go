package pos

import (
	"strings"
	"testing"

	"contabb/internal/crm"
	"contabb/internal/facturacion"
	"contabb/internal/localization/pe/cpe"
	"contabb/internal/money"
)

// TestCobroDolares splits payments of a voucher in dollars: soles at the
// selling rate, the change in dollars out of the dollars and the change in
// soles out of the till, the dollars left over at the buying rate.
func TestCobroDolares(t *testing.T) {
	tc := &facturacion.TipoCambio{Compra: 3_600_000, Venta: 3_850_000}
	p := func(medio string, v money.Amount) Pago { return Pago{Medio: medio, Importe: v} }
	// US$ 10 for US$ 6.37: the change in dollars, worth S/ 13.07 at 3.60
	c, err := CobroEn("USD", 637, []Pago{p("efectivo_usd", 1000)}, tc, "")
	if err != nil || c.VueltoMoneda != "USD" || c.Vuelto != 363 || c.VueltoSoles != 1307 || len(c.Pagos) != 1 || c.Pagos[0].Importe != 637 ||
		c.Pagos[0].ImporteMoneda != 637 || c.RecibidoUSD != 1000 {
		t.Errorf("change in dollars %+v %v", c, err)
	}
	// the same, the change in soles out of the till: the dollars stay
	c, err = CobroEn("USD", 637, []Pago{p("efectivo_usd", 1000)}, tc, "PEN")
	if err != nil || c.VueltoMoneda != "PEN" || c.Vuelto != 1307 || len(c.Pagos) != 1 || c.Pagos[0].Importe != 637 || c.Pagos[0].ImporteMoneda != 1000 ||
		c.Pagos[0].Vuelto != 1307 || c.Pagos[0].VueltoMoneda != "PEN" {
		t.Errorf("change in soles %+v %v", c, err)
	}
	// S/ 30: US$ 6.37 cost S/ 24.52 at 3.85
	c, err = CobroEn("USD", 637, []Pago{p("efectivo", 3000)}, tc, "")
	if err != nil || c.VueltoMoneda != "PEN" || c.Vuelto != 548 || len(c.Pagos) != 1 || c.Pagos[0].Medio != "efectivo" || c.Pagos[0].Importe != 637 ||
		c.Pagos[0].ImporteMoneda != 2452 || c.Pagos[0].TC != 3_850_000 || c.Recibido != 3000 {
		t.Errorf("soles %+v %v", c, err)
	}
	// S/ 20 and US$ 5: the dollars first, US$ 1.37 more in soles (S/ 5.27)
	c, err = CobroEn("USD", 637, []Pago{p("efectivo", 2000), p("efectivo_usd", 500)}, tc, "")
	if err != nil || c.Vuelto != 1473 || len(c.Pagos) != 2 || c.Pagos[0].Importe != 500 || c.Pagos[1].Importe != 137 || c.Pagos[1].ImporteMoneda != 527 {
		t.Errorf("mixed %+v %v", c, err)
	}
	// the same, the change in dollars: the soles first (US$ 5.19), US$ 1.18 of the dollars
	c, err = CobroEn("USD", 637, []Pago{p("efectivo", 2000), p("efectivo_usd", 500)}, tc, "USD")
	if err != nil || c.VueltoMoneda != "USD" || c.Vuelto != 382 || len(c.Pagos) != 2 || c.Pagos[0].Importe != 519 || c.Pagos[0].ImporteMoneda != 2000 ||
		c.Pagos[1].Importe != 118 || c.Pagos[1].ImporteMoneda != 118 {
		t.Errorf("mixed, change in dollars %+v %v", c, err)
	}
	// a card in soles pays exactly; exact dollars leave no change
	c, err = CobroEn("USD", 637, []Pago{p("tarjeta", 2452)}, tc, "")
	if err != nil || len(c.Pagos) != 1 || c.Pagos[0].Importe != 637 || c.Pagos[0].Moneda != "PEN" || c.Pagos[0].ImporteMoneda != 2452 {
		t.Errorf("card in soles %+v %v", c, err)
	}
	if c, err = CobroEn("USD", 637, []Pago{p("efectivo_usd", 637)}, tc, "PEN"); err != nil || c.Vuelto != 0 || len(c.Pagos) != 1 {
		t.Errorf("exact %+v %v", c, err)
	}
	for _, x := range []struct {
		pagos []Pago
		tc    *facturacion.TipoCambio
		vm    string
		dice  string
	}{
		{[]Pago{p("efectivo_usd", 500)}, tc, "", "faltan US$ 1.37"},
		{[]Pago{p("efectivo", 1000)}, tc, "", "faltan S/ 14.52"},
		{[]Pago{p("efectivo", 3000)}, tc, "USD", "vuelto en dólares"},
		{[]Pago{p("credito", 637)}, tc, "", "al contado"},
		{[]Pago{p("efectivo_usd", 1000)}, nil, "", "tipo de cambio"},
		{[]Pago{p("tarjeta_usd", 1000)}, tc, "", "superan el total"},
	} {
		if _, err := CobroEn("USD", 637, x.pagos, x.tc, x.vm); err == nil || !strings.Contains(err.Error(), x.dice) {
			t.Errorf("%+v: %v", x.pagos, err)
		}
	}
}

// TestVentaEnDolares sells vouchers in dollars at a till that also sells in
// soles: prices at the commercial buying rate, the voucher at SUNAT's rate,
// the drawer counted by the money's currency and the receipts posted in
// dollars with the exchange difference. A deposit in dollars applies only to
// a voucher in dollars and posts as an advance in dollars.
func TestVentaEnDolares(t *testing.T) {
	s, cr, ctx, emp := setup(t)
	caja, err := s.GuardarCaja(ctx, emp, Caja{Codigo: "REC", Nombre: "Recepción", SerieBoleta: "B001", CtaEfectivo: "101101", CtaEfectivoME: "101102",
		Activo: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.GuardarConfig(ctx, emp, Config{CtaTarjeta: "104101", AnexoTarjeta: "1931234567", CtaAnticipos: "122101", NotasVenta: true}); err != nil {
		t.Fatal(err)
	}
	// the commercial rate at 3.60 and 3.85; SUNAT's of the tests at 3.70 and 3.72
	if err := s.fac.GuardarTipoCambioComercial(ctx, emp, facturacion.TipoCambio{Fecha: hoy(), Compra: 3_600_000, Venta: 3_850_000}); err != nil {
		t.Fatal(err)
	}
	turno, err := s.AbrirTurnoMonedas(ctx, emp, 0, caja, 10000, 5000)
	if err != nil {
		t.Fatal(err)
	}
	cafe := func(n string) []ItemVenta { return []ItemVenta{{Producto: "CAFE", Cantidad: n}} }
	// S/ 11.80 a coffee: US$ 3.28 at 3.60 (10 / 3.60 before IGV)
	r1, err := s.Vender(ctx, emp, 0, turno, Venta{Tipo: cpe.Boleta, Items: cafe("2"), Moneda: "USD", Pagos: []Pago{{Medio: "efectivo_usd", Importe: 1000}}})
	if err != nil || r1.Moneda != "USD" || r1.Total != 656 || r1.VueltoMoneda != "USD" || r1.Vuelto != 344 {
		t.Fatalf("sale in dollars %+v %v", r1, err)
	}
	d, err := s.fac.Documento(ctx, emp, r1.CpeID)
	if err != nil || d.Datos.Moneda != "USD" || d.Datos.TipoCambio != "3.720" || d.Datos.Items[0].ValorUnitario != "2.7777777778" {
		t.Errorf("voucher %s %s %+v %v", d.Datos.Moneda, d.Datos.TipoCambio, d.Datos.Items, err)
	}
	// US$ 20 for US$ 3.28, the change in soles out of the till: US$ 16.72 at 3.60
	r2, err := s.Vender(ctx, emp, 0, turno, Venta{Tipo: cpe.Boleta, Items: cafe("1"), Moneda: "USD", Pagos: []Pago{{Medio: "efectivo_usd", Importe: 2000}},
		VueltoMoneda: "PEN"})
	if err != nil || r2.VueltoMoneda != "PEN" || r2.Vuelto != 6019 {
		t.Fatalf("change in soles %+v %v", r2, err)
	}
	// a card in soles: US$ 3.28 at 3.85
	if _, err := s.Vender(ctx, emp, 0, turno, Venta{Tipo: cpe.Boleta, Items: cafe("1"), Moneda: "USD", Pagos: []Pago{{Medio: "tarjeta", Importe: 1263}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Vender(ctx, emp, 0, turno, Venta{Tipo: cpe.Boleta, Items: cafe("1"), Pagos: []Pago{{Medio: "efectivo", Importe: 1180}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Vender(ctx, emp, 0, turno, Venta{Tipo: cpe.Boleta, Items: cafe("1"), Moneda: "USD", Documento: DocNota}); err == nil ||
		!strings.Contains(err.Error(), "en soles") {
		t.Errorf("a sales order in dollars: %v", err)
	}
	// a deposit in dollars applies only to a voucher in dollars
	ad, err := s.CobrarAdelanto(ctx, emp, 0, turno, Adelanto{Documento: "R-000009", ClienteDoc: "12345678", ClienteNombre: "JOHN SMITH", Importe: 5000,
		Moneda: "USD", Pagos: []Pago{{Medio: "efectivo_usd", Importe: 5000}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ValidarAdelantos(ctx, emp, cpe.Boleta, "12345678", "PEN", false, []int64{ad.VentaID}); err == nil || !strings.Contains(err.Error(), "en dólares") {
		t.Errorf("a deposit in dollars for a voucher in soles: %v", err)
	}
	if err := s.ValidarAdelantos(ctx, emp, cpe.Boleta, "12345678", "USD", false, []int64{ad.VentaID}); err != nil {
		t.Error(err)
	}
	res, err := s.Turno(ctx, emp, turno)
	if err != nil {
		t.Fatal(err)
	}
	// soles: 100.00 + 11.80 − 60.19 given back for dollars; dollars: 50.00 + 6.56 + 20.00 + 50.00
	if res.Total != 1180 || res.TotalUSD != 5000+656+328+328 || res.PorMedio["tarjeta"] != 1263 || res.PorMedio["efectivo"] != 1180 ||
		res.EfectivoEsperado() != 5161 || res.EfectivoEsperadoUSD() != 12656 {
		t.Fatalf("totals S/ %s US$ %s, expected S/ %s US$ %s %+v %+v", res.Total.Display(), res.TotalUSD.Display(), res.EfectivoEsperado().Display(),
			res.EfectivoEsperadoUSD().Display(), res.PorMedio, res.PorMedioMoneda)
	}
	aviso, err := s.CerrarTurno(ctx, emp, 0, turno, Cierre{Contado: 5161, ContadoUSD: 12656})
	if err != nil || !strings.Contains(aviso, "4 recibos") {
		t.Fatalf("closing %q %v", aviso, err)
	}
	if docs, _ := cr.CuentasPorCobrar(ctx, emp, crm.FiltroCxC{Hasta: hoy()}); len(docs) != 0 {
		t.Errorf("receivables left %+v", docs)
	}
	lineas := func(where string, args ...any) string {
		t.Helper()
		var vid int64
		if err := s.pool.QueryRow(ctx, `SELECT comprobante_id FROM `+where, args...).Scan(&vid); err != nil {
			t.Fatal(where, err)
		}
		rows, _ := s.pool.Query(ctx, `SELECT cuenta || ' ' || dh || ' ' || importe_mn::text || ' ' || importe_us::text FROM comprobante_lineas
			WHERE comprobante_id=$1 AND NOT automatica ORDER BY secuencia`, vid)
		defer rows.Close()
		var got []string
		for rows.Next() {
			var x string
			rows.Scan(&x)
			got = append(got, x)
		}
		return strings.Join(got, ", ")
	}
	for _, x := range []struct{ donde, want string }{
		// US$ 26.56 kept at 3.70; the soles given back; the boletas at their own 3.72; the gain
		{"cobranzas WHERE empresa_id=$1 AND moneda='US' AND moneda_caja='US'",
			"101102 D 98.27 26.56, 101101 H 60.19 16.72, 121201 H 24.40 6.56, 121201 H 12.20 3.28, 776101 H 1.48 0.00"},
		// S/ 12.63 by card for US$ 3.28
		{"cobranzas WHERE empresa_id=$1 AND moneda='US' AND moneda_caja='MN'", "104101 D 12.63 3.28, 121201 H 12.20 3.28, 776101 H 0.43 0.00"},
		// the advance: US$ 50 at 3.70
		{"(SELECT p.anticipo_id AS comprobante_id FROM pos_pagos p JOIN pos_ventas v ON v.id = p.venta_id WHERE v.empresa_id=$1 AND v.anticipo_doc = 'R-000009') x",
			"101102 D 185.00 50.00, 122101 H 185.00 50.00"},
	} {
		if got := lineas(x.donde, emp); got != x.want {
			t.Errorf("%s:\n%s\nwant\n%s", x.donde, got, x.want)
		}
	}
	turno2, err := s.AbrirTurnoMonedas(ctx, emp, 0, caja, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	// the next shift, a voucher in dollars applies it: US$ 65.56, US$ 15.56 paid now
	c, _ := s.Caja(ctx, emp, caja)
	comp, err := s.Preparar(ctx, emp, c, Venta{Tipo: cpe.Boleta, ClienteDoc: "12345678", ClienteNombre: "JOHN SMITH", Items: cafe("20"), Moneda: "USD"})
	if err != nil {
		t.Fatal(err)
	}
	cid, err := s.fac.Guardar(ctx, emp, 0, 0, comp)
	if err != nil {
		t.Fatal(err)
	}
	if r, err := s.Facturar(ctx, emp, 0, turno2, Cobranza{CpeID: cid, Adelantos: []int64{ad.VentaID}, Pagos: []Pago{{Medio: "efectivo_usd", Importe: 1556}}}); err != nil ||
		r.Total != 1556 || r.Moneda != "USD" {
		t.Fatalf("voucher applying the deposit %+v %v", r, err)
	}
	if aviso, err := s.CerrarTurno(ctx, emp, 0, turno2, Cierre{ContadoUSD: 1556}); err != nil || !strings.Contains(aviso, "2 recibos") {
		t.Fatalf("closing the next shift %q %v", aviso, err)
	}
	// the advance against the voucher, each at its own soles: the advance at SUNAT's buying rate of its receipt (3.70), the
	// voucher at the selling rate of its day (3.72)
	if got := lineas("(SELECT p.aplicacion_id AS comprobante_id FROM pos_pagos p WHERE p.venta_id=$1) x", ad.VentaID); got !=
		"122101 D 185.00 50.00, 121201 H 186.00 50.00, 676101 D 1.00 0.00" {
		t.Errorf("advance applied: %s", got)
	}
	if docs, _ := cr.CuentasPorCobrar(ctx, emp, crm.FiltroCxC{Hasta: hoy()}); len(docs) != 0 {
		t.Errorf("receivables left %+v", docs)
	}
}

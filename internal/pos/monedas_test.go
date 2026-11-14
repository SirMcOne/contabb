package pos

import (
	"strings"
	"testing"

	"contabb/internal/crm"
	"contabb/internal/facturacion"
	"contabb/internal/localization/pe/cpe"
	"contabb/internal/money"
)

// TestCobroMonedas splits payments in soles and dollars: the change in
// dollars when only dollars were handed, the soles given back out of the
// dollars, cards in dollars and the cases refused.
func TestCobroMonedas(t *testing.T) {
	tc := &facturacion.TipoCambio{Compra: 3_600_000, Venta: 3_850_000}
	usd := func(medio string, v money.Amount) Pago { return Pago{Medio: medio, Importe: v} }
	// US$ 10 for S/ 23.60: S/ 36.00, the change in dollars
	c, err := CobroMonedas(2360, []Pago{usd("efectivo_usd", 1000)}, tc, "")
	if err != nil || c.VueltoMoneda != "USD" || c.Vuelto != 344 || c.VueltoSoles != 1240 || len(c.Pagos) != 1 ||
		c.Pagos[0].Importe != 2360 || c.Pagos[0].ImporteMoneda != 656 || c.RecibidoUSD != 1000 {
		t.Errorf("change in dollars %+v %v", c, err)
	}
	// the same, the change in soles: out of the dollar payment
	c, err = CobroMonedas(2360, []Pago{usd("efectivo_usd", 1000)}, tc, "PEN")
	if err != nil || c.VueltoMoneda != "PEN" || c.Vuelto != 1240 || c.Pagos[0].ImporteMoneda != 1000 || c.Pagos[0].Vuelto != 1240 ||
		c.Pagos[0].Importe != 2360 {
		t.Errorf("change in soles %+v %v", c, err)
	}
	// S/ 10 and US$ 10 for S/ 23.60: the change in soles takes the S/ 10 and S/ 12.40 more out of the dollars
	c, err = CobroMonedas(2360, []Pago{usd("efectivo", 1000), usd("efectivo_usd", 1000)}, tc, "")
	if err != nil || c.Vuelto != 2240 || len(c.Pagos) != 1 || c.Pagos[0].Medio != "efectivo_usd" || c.Pagos[0].Vuelto != 1240 || c.Recibido != 1000 {
		t.Errorf("mixed %+v %v", c, err)
	}
	// a card in dollars, the rest in soles exactly
	c, err = CobroMonedas(1180, []Pago{usd("tarjeta_usd", 200)}, tc, "")
	if err != nil || len(c.Pagos) != 2 || c.Pagos[0].Medio != "efectivo" || c.Pagos[0].Importe != 460 || c.Pagos[1].Importe != 720 ||
		c.Pagos[1].ImporteMoneda != 200 || c.Pagos[1].Moneda != "USD" {
		t.Errorf("card in dollars %+v %v", c, err)
	}
	for _, x := range []struct {
		pagos []Pago
		tc    *facturacion.TipoCambio
		vm    string
		dice  string
	}{
		{[]Pago{usd("efectivo_usd", 500)}, tc, "", "faltan"},
		{[]Pago{usd("efectivo", 3000), usd("efectivo_usd", 100)}, tc, "USD", "vuelto en dólares"},
		{[]Pago{usd("efectivo_usd", 1000)}, nil, "", "tipo de cambio"},
		{[]Pago{usd("tarjeta_usd", 1000)}, tc, "", "superan el total"},
	} {
		if _, err := CobroMonedas(2360, x.pagos, x.tc, x.vm); err == nil || !strings.Contains(err.Error(), x.dice) {
			t.Errorf("%+v: %v", x.pagos, err)
		}
	}
}

// TestCajaDosMonedas sells with dollars at the commercial rate, counts soles
// and dollars apart and posts the dollar receipts at SUNAT's rate with the
// exchange difference.
func TestCajaDosMonedas(t *testing.T) {
	s, cr, ctx, emp := setup(t)
	caja, err := s.GuardarCaja(ctx, emp, Caja{Codigo: "REC", Nombre: "Recepción", SerieBoleta: "B001", CtaEfectivo: "101101", CtaEfectivoME: "101102",
		Activo: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.GuardarConfig(ctx, emp, Config{CtaTarjetaME: "104101", AnexoTarjetaME: "1931234567"}); err != nil {
		t.Fatal(err)
	}
	// the commercial rate buys dollars at 3.60; SUNAT's of the tests at 3.70
	if err := s.fac.GuardarTipoCambioComercial(ctx, emp, facturacion.TipoCambio{Fecha: hoy(), Compra: 3_600_000, Venta: 3_850_000}); err != nil {
		t.Fatal(err)
	}
	turno, err := s.AbrirTurnoMonedas(ctx, emp, 0, caja, 10000, 5000)
	if err != nil {
		t.Fatal(err)
	}
	cafe := func(n string) []ItemVenta { return []ItemVenta{{Producto: "CAFE", Cantidad: n}} }
	r1, err := s.Vender(ctx, emp, 0, turno, Venta{Tipo: cpe.Boleta, Items: cafe("2"), Pagos: []Pago{{Medio: "efectivo_usd", Importe: 1000}}})
	if err != nil || r1.VueltoMoneda != "USD" || r1.Vuelto != 344 {
		t.Fatalf("sale in dollars %+v %v", r1, err)
	}
	if _, err := s.Vender(ctx, emp, 0, turno, Venta{Tipo: cpe.Boleta, Items: cafe("1"), Pagos: []Pago{{Medio: "efectivo_usd", Importe: 500}},
		VueltoMoneda: "PEN"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Vender(ctx, emp, 0, turno, Venta{Tipo: cpe.Boleta, Items: cafe("1"), Pagos: []Pago{{Medio: "tarjeta_usd", Importe: 200}}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Mover(ctx, emp, 0, turno, Movimiento{Tipo: "retiro", Importe: 100, Motivo: "A la caja fuerte", Moneda: "USD"}); err != nil {
		t.Fatal(err)
	}
	res, err := s.Turno(ctx, emp, turno)
	if err != nil {
		t.Fatal(err)
	}
	// soles: 100.00 + 4.60 − 6.20 given back; dollars: 50.00 + 6.56 + 5.00 − 1.00
	if res.EfectivoEsperado() != 9840 || res.EfectivoEsperadoUSD() != 6056 || res.PorMedioMoneda["tarjeta_usd"] != 200 || !res.ConDolares() {
		t.Fatalf("expected %s and US$ %s %+v", res.EfectivoEsperado().Display(), res.EfectivoEsperadoUSD().Display(), res.PorMedioMoneda)
	}
	aviso, err := s.CerrarTurno(ctx, emp, 0, turno, Cierre{Contado: 9840, ContadoUSD: 6050})
	if err != nil || !strings.Contains(aviso, "3 recibos") || !strings.Contains(aviso, "faltante de caja en dólares (US$ 0.06)") {
		t.Fatalf("closing %q %v", aviso, err)
	}
	if res, _ = s.Turno(ctx, emp, turno); res.DiferenciaUSD() != -6 || res.Diferencia() != 0 {
		t.Errorf("differences %s %s", res.Diferencia().Display(), res.DiferenciaUSD().Display())
	}
	if docs, _ := cr.CuentasPorCobrar(ctx, emp, crm.FiltroCxC{Hasta: hoy()}); len(docs) != 0 {
		t.Errorf("receivables left %+v", docs)
	}
	// the dollar cash: US$ 11.56 at 3.70 (42.77), the soles given back (6.20), the two boletas (35.40) and the gain (1.17)
	var vid int64
	if err := s.pool.QueryRow(ctx, `SELECT comprobante_id FROM cobranzas WHERE empresa_id=$1 AND moneda_caja='US' AND importe_caja=11.56`, emp).Scan(&vid); err != nil {
		t.Fatal(err)
	}
	rows, _ := s.pool.Query(ctx, `SELECT cuenta || ' ' || dh || ' ' || importe::text || ' ' || importe_us::text FROM comprobante_lineas
		WHERE comprobante_id=$1 AND NOT automatica ORDER BY secuencia`, vid)
	var got []string
	for rows.Next() {
		var x string
		rows.Scan(&x)
		got = append(got, x)
	}
	rows.Close()
	want := "101102 D 42.77 11.56, 101101 H 6.20 1.68, 121201 H 23.60 6.37, 121201 H 11.80 3.19, 776101 H 1.17 0.32"
	if strings.Join(got, ", ") != want {
		t.Errorf("dollar cash receipt:\n%s\nwant\n%s", strings.Join(got, ", "), want)
	}
}

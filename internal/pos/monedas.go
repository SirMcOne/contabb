package pos

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"contabb/internal/contab"
	"contabb/internal/facturacion"
	"contabb/internal/money"
)

// ---- cobro en soles y dólares ----

// Cobrado is how a sale was paid: the payments applied (in the sale's
// currency), the cash handed in each currency and the change, in the
// currency the cashier hands it (with its value in soles, to show).
type Cobrado struct {
	Pagos                 []Pago
	Recibido, RecibidoUSD money.Amount
	Vuelto                money.Amount
	VueltoMoneda          string
	VueltoSoles           money.Amount
}

// tcPara is the commercial rate of today when some payment is in dollars,
// or always for a sale in dollars; nil when it needs none.
func (s *Service) tcPara(ctx context.Context, empresa int, moneda string, pagos []Pago) (*facturacion.TipoCambio, error) {
	if moneda == "USD" {
		tc, err := s.fac.TipoCambioComercial(ctx, empresa, hoy())
		if err != nil {
			return nil, err
		}
		return &tc, nil
	}
	for _, p := range pagos {
		if p.Importe != 0 && MonedaMedio[p.Medio] == "USD" {
			tc, err := s.fac.TipoCambioComercial(ctx, empresa, hoy())
			if err != nil {
				return nil, err
			}
			return &tc, nil
		}
	}
	return nil, nil
}

// CobroMonedas splits what the customer paid for a total in soles, in soles
// and dollars: the dollars are worth the commercial buying rate. Cards,
// wallets and transfers pay exactly (never more than the total); the cash
// pays the rest and the excess is the change, handed in vueltoMoneda: in
// dollars only out of dollars, when the soles did not pay more than the
// cash owed. "" hands it in dollars when only dollars were handed, else in
// soles; the dollar cash payment's VueltoMoneda says it too. Soles given
// back beyond the soles handed come out of the dollar payment (its Vuelto).
func CobroMonedas(total money.Amount, pagos []Pago, tc *facturacion.TipoCambio, vueltoMoneda string) (Cobrado, error) {
	var c Cobrado
	for _, p := range pagos {
		if vueltoMoneda == "" && p.Medio == "efectivo_usd" {
			vueltoMoneda = p.VueltoMoneda
		}
	}
	var otros money.Amount
	var rp, ru money.Amount // cash handed in soles and in dollars
	var enSoles, enDolares bool
	vistos := map[string]bool{}
	var errs contab.ValidationError
	for _, p := range pagos {
		if p.Importe == 0 {
			continue
		}
		switch {
		case NombreMedio[p.Medio] == "":
			errs = append(errs, "medio de pago no válido")
			continue
		case p.Importe < 0:
			errs = append(errs, "los pagos no pueden ser negativos")
			continue
		case vistos[p.Medio]:
			errs = append(errs, NombreMedio[p.Medio]+" se repite")
			continue
		case MonedaMedio[p.Medio] == "USD" && tc == nil:
			errs = append(errs, "no hay tipo de cambio comercial para cobrar en dólares")
			continue
		}
		vistos[p.Medio] = true
		usd := MonedaMedio[p.Medio] == "USD"
		switch p.Medio {
		case "efectivo":
			rp, enSoles = p.Importe, true
			continue
		case "efectivo_usd":
			ru, enDolares = p.Importe, true
			continue
		}
		a := Pago{Medio: p.Medio, Importe: p.Importe, Referencia: strings.TrimSpace(p.Referencia), Moneda: "PEN", ImporteMoneda: p.Importe}
		if usd {
			a.Importe, a.Moneda, a.TC = tc.ValorDolares(p.Importe), "USD", tc.Compra
		}
		otros += a.Importe
		c.Pagos = append(c.Pagos, a)
	}
	if otros > total {
		errs = append(errs, fmt.Sprintf("los pagos con tarjeta, billetera o transferencia (%s) superan el total (%s)", otros.Display(), total.Display()))
	}
	efectivo := total - otros
	if len(pagos) == 0 || !enSoles && !enDolares && otros < total {
		// nothing typed in cash: the rest is paid in soles, exactly
		rp, enSoles = max(efectivo, 0), true
	}
	var vu money.Amount // the dollars handed, in soles
	if ru > 0 {
		vu = tc.ValorDolares(ru)
	}
	if efectivo > 0 && rp+vu < efectivo {
		entrego := rp.Display()
		if ru > 0 {
			entrego = fmt.Sprintf("%s y US$ %s (%s)", rp.Display(), ru.Display(), vu.Display())
		}
		errs = append(errs, fmt.Sprintf("faltan %s: el cliente entregó %s en efectivo", (efectivo-rp-vu).Display(), entrego))
	}
	if len(errs) > 0 {
		return Cobrado{}, errs
	}
	if efectivo <= 0 {
		return c, nil
	}
	exceso := rp + vu - efectivo
	vm := vueltoMoneda
	if vm == "" {
		vm = "PEN"
		if rp == 0 && ru > 0 {
			vm = "USD"
		}
	}
	var aplPEN, aplUSD, netoUSD, cruzado money.Amount
	switch {
	case exceso == 0:
		aplPEN, aplUSD, netoUSD = rp, vu, ru
		vm = "PEN"
	case vm == "USD":
		if ru == 0 || rp > efectivo {
			return Cobrado{}, contab.ValidationError{"el vuelto en dólares sale de lo pagado en dólares: dé el vuelto en soles"}
		}
		vueltoUSD := exceso.Div(tc.Compra)
		aplPEN, aplUSD = rp, efectivo-rp
		if aplUSD <= 0 { // the soles paid it all: every dollar goes back
			vueltoUSD = ru
		}
		netoUSD = ru - vueltoUSD
		c.Vuelto, c.VueltoSoles = vueltoUSD, exceso
	default:
		vm = "PEN"
		if exceso <= rp {
			aplPEN, aplUSD, netoUSD = rp-exceso, vu, ru
		} else {
			// more soles back than were handed: the rest comes out of the dollars
			cruzado = exceso - rp
			aplUSD, netoUSD = vu-cruzado, ru
		}
		c.Vuelto, c.VueltoSoles = exceso, exceso
	}
	c.VueltoMoneda = vm
	var efect []Pago
	if aplPEN > 0 {
		efect = append(efect, Pago{Medio: "efectivo", Importe: aplPEN, Moneda: "PEN", ImporteMoneda: aplPEN})
	}
	if ru > 0 && (aplUSD > 0 || cruzado > 0) {
		efect = append(efect, Pago{Medio: "efectivo_usd", Importe: aplUSD, Moneda: "USD", ImporteMoneda: netoUSD, TC: tc.Compra, Vuelto: cruzado,
			VueltoMoneda: "PEN"})
	}
	c.Pagos = append(efect, c.Pagos...)
	c.Recibido, c.RecibidoUSD = rp, ru
	return c, nil
}

// CobroEn splits what the customer paid for a total in the sale's currency:
// in soles, as CobroMonedas says; in dollars, as cobroDolares.
func CobroEn(moneda string, total money.Amount, pagos []Pago, tc *facturacion.TipoCambio, vueltoMoneda string) (Cobrado, error) {
	if moneda == "USD" {
		return cobroDolares(total, pagos, tc, vueltoMoneda)
	}
	return CobroMonedas(total, pagos, tc, vueltoMoneda)
}

// cobroDolares splits what the customer paid for a total in dollars, paid
// in cash (no credit, no room charge). The soles buy the dollars at the
// commercial selling rate. Cards, wallets and transfers pay exactly; the
// cash pays the rest and the excess is the change, handed in vueltoMoneda:
// in dollars only out of the dollars handed, when the soles did not pay more
// than the cash owed (the soles pay first); in soles always: the dollars pay
// first, the soles left go back and the dollars left over are given back in
// soles at the commercial buying rate, out of the till's soles (the dollar
// payment's Vuelto). "" hands it in dollars when only dollars were handed,
// else in soles.
func cobroDolares(total money.Amount, pagos []Pago, tc *facturacion.TipoCambio, vueltoMoneda string) (Cobrado, error) {
	if tc == nil {
		return Cobrado{}, contab.ValidationError{"no hay tipo de cambio comercial para cobrar en dólares"}
	}
	var c Cobrado
	for _, p := range pagos {
		if vueltoMoneda == "" && p.Medio == "efectivo_usd" {
			vueltoMoneda = p.VueltoMoneda
		}
	}
	var otros money.Amount
	var rp, ru money.Amount // cash handed in soles and in dollars
	var enSoles, enDolares bool
	vistos := map[string]bool{}
	var errs contab.ValidationError
	for _, p := range pagos {
		if p.Importe == 0 {
			continue
		}
		switch {
		case NombreMedio[p.Medio] == "":
			errs = append(errs, "medio de pago no válido")
			continue
		case p.Importe < 0:
			errs = append(errs, "los pagos no pueden ser negativos")
			continue
		case vistos[p.Medio]:
			errs = append(errs, NombreMedio[p.Medio]+" se repite")
			continue
		case p.Medio == MedioCredito || p.Medio == MedioHabitacion:
			errs = append(errs, "un comprobante en dólares se cobra al contado")
			continue
		}
		vistos[p.Medio] = true
		switch p.Medio {
		case "efectivo":
			rp, enSoles = p.Importe, true
			continue
		case "efectivo_usd":
			ru, enDolares = p.Importe, true
			continue
		}
		a := Pago{Medio: p.Medio, Importe: p.Importe, Referencia: strings.TrimSpace(p.Referencia), Moneda: "USD", ImporteMoneda: p.Importe}
		if MonedaMedio[p.Medio] == "PEN" {
			a.Importe, a.Moneda, a.TC = p.Importe.Div(tc.Venta), "PEN", tc.Venta
		}
		otros += a.Importe
		c.Pagos = append(c.Pagos, a)
	}
	if otros > total {
		errs = append(errs, fmt.Sprintf("los pagos con tarjeta, billetera o transferencia (US$ %s) superan el total (US$ %s)", otros.Display(), total.Display()))
	}
	efectivo := total - otros
	if len(pagos) == 0 || !enSoles && !enDolares && otros < total {
		// nothing typed in cash: the rest is paid in dollars, exactly
		ru, enDolares = max(efectivo, 0), true
	}
	// what the dollars handed leave to pay, in dollars and in soles
	var faltaUSD, faltaPEN money.Amount
	if efectivo > ru {
		faltaUSD = efectivo - ru
		faltaPEN = faltaUSD.Mul(tc.Venta)
	}
	if efectivo > 0 && rp < faltaPEN {
		if rp == 0 {
			errs = append(errs, fmt.Sprintf("faltan US$ %s: el cliente entregó US$ %s en efectivo", faltaUSD.Display(), ru.Display()))
		} else {
			errs = append(errs, fmt.Sprintf("faltan S/ %s (a la venta de %s): el cliente entregó US$ %s y S/ %s en efectivo",
				(faltaPEN-rp).Display(), tc.Venta.Display(), ru.Display(), rp.Display()))
		}
	}
	if len(errs) > 0 {
		return Cobrado{}, errs
	}
	if efectivo <= 0 {
		return c, nil
	}
	exacto := efectivo > ru && rp == faltaPEN || efectivo == ru && rp == 0
	vm := vueltoMoneda
	if vm == "" {
		vm = "PEN"
		if rp == 0 && ru > 0 {
			vm = "USD"
		}
	}
	var efect []Pago
	switch {
	case exacto:
		if rp > 0 {
			efect = append(efect, Pago{Medio: "efectivo", Importe: faltaUSD, Moneda: "PEN", ImporteMoneda: rp, TC: tc.Venta})
		}
		if ru > 0 {
			efect = append(efect, Pago{Medio: "efectivo_usd", Importe: ru, Moneda: "USD", ImporteMoneda: ru})
		}
		vm = "PEN"
	case vm == "USD":
		if ru == 0 || rp > efectivo.Mul(tc.Venta) {
			return Cobrado{}, contab.ValidationError{"el vuelto en dólares sale de lo pagado en dólares: dé el vuelto en soles"}
		}
		// the soles pay first; the dollars, the rest
		apl := min(rp.Div(tc.Venta), efectivo)
		if rp > 0 {
			efect = append(efect, Pago{Medio: "efectivo", Importe: apl, Moneda: "PEN", ImporteMoneda: rp, TC: tc.Venta})
		}
		if efectivo > apl {
			efect = append(efect, Pago{Medio: "efectivo_usd", Importe: efectivo - apl, Moneda: "USD", ImporteMoneda: efectivo - apl})
		}
		c.Vuelto = ru - (efectivo - apl)
		c.VueltoSoles = c.Vuelto.Mul(tc.Compra)
	default:
		vm = "PEN"
		if ru >= efectivo {
			// the dollars pay it all: the soles handed go back, and the dollars
			// left over too, in soles out of the till
			cruzado := (ru - efectivo).Mul(tc.Compra)
			efect = append(efect, Pago{Medio: "efectivo_usd", Importe: efectivo, Moneda: "USD", ImporteMoneda: ru, TC: tc.Compra, Vuelto: cruzado,
				VueltoMoneda: "PEN"})
			c.Vuelto = cruzado + rp
		} else {
			if ru > 0 {
				efect = append(efect, Pago{Medio: "efectivo_usd", Importe: ru, Moneda: "USD", ImporteMoneda: ru})
			}
			efect = append(efect, Pago{Medio: "efectivo", Importe: faltaUSD, Moneda: "PEN", ImporteMoneda: faltaPEN, TC: tc.Venta})
			c.Vuelto = rp - faltaPEN
		}
		c.VueltoSoles = c.Vuelto
	}
	c.VueltoMoneda = vm
	c.Pagos = append(efect, c.Pagos...)
	c.Recibido, c.RecibidoUSD = rp, ru
	return c, nil
}

// insertarPagos stores the payments applied to a till sale.
func insertarPagos(ctx context.Context, tx pgx.Tx, venta int64, pagos []Pago) error {
	for _, p := range pagos {
		moneda, vm := p.Moneda, p.VueltoMoneda
		if moneda == "" {
			moneda = "PEN"
		}
		if vm == "" {
			vm = "PEN"
		}
		im := p.ImporteMoneda
		if im == 0 && moneda == "PEN" {
			im = p.Importe // credit and room charges
		}
		var tc *money.Rate
		if p.TC != 0 {
			tc = &p.TC
		}
		if _, err := tx.Exec(ctx, `INSERT INTO pos_pagos (venta_id, medio, importe, referencia, moneda, importe_moneda, tc, vuelto, vuelto_moneda)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`, venta, p.Medio, p.Importe, p.Referencia, moneda, im, tc, p.Vuelto, vm); err != nil {
			return err
		}
	}
	return nil
}

package hotel

import (
	"context"
	"fmt"
	"strings"

	"contabb/internal/contab"
	"contabb/internal/localization/pe/cpe"
	"contabb/internal/money"
	"contabb/internal/pos"
)

// ---- penalidad y devolución de adelantos ----

// Liquidacion is what settling the deposits of a cancelled booking issued:
// the voucher of the penalty kept (which deducts it from the deposits, so it
// adds up to zero) and the credit notes of what is given back.
type Liquidacion struct {
	Penalidad int64 // its voucher, when part is kept
	Notas     []int64
	Retenido  money.Amount
	Devuelto  money.Amount
	Aviso     string
}

// LiquidarAdelantos settles the deposits not applied of a cancelled or
// no-show booking: it keeps up to retener as a penalty, invoiced with the
// penalty service and paid with the deposits (deducted as advances), and
// gives the rest back with a credit note of each deposit's voucher. Cash
// given back comes out of the reception till's open shift. Deposits taken
// before they had a voucher are settled by hand.
func (s *Service) LiquidarAdelantos(ctx context.Context, empresa, usuario int, reserva int64, retener money.Amount, medio string) (Liquidacion, error) {
	var out Liquidacion
	r, err := s.Reserva(ctx, empresa, reserva)
	if err != nil {
		return out, err
	}
	if r.Estado != Cancelada && r.Estado != NoShow {
		return out, contab.ValidationError{"solo se liquidan los adelantos de una reserva cancelada o que no se presentó"}
	}
	cfg, err := s.Config(ctx, empresa)
	if err != nil {
		return out, err
	}
	lista, err := s.AdelantosReserva(ctx, empresa, reserva)
	if err != nil {
		return out, err
	}
	type adelanto struct {
		a Adelanto
		d cpe.Comprobante
	}
	var adelantos []adelanto
	var total money.Amount
	for _, a := range lista {
		if a.CpeID != 0 {
			continue
		}
		if a.Comprobante == "" {
			return out, contab.ValidationError{"el adelanto del " + a.Fecha.Format("02/01/2006") + " no tiene comprobante (es de antes): devuélvalo a mano"}
		}
		var cid int64
		if err := s.pool.QueryRow(ctx, `SELECT cpe_id FROM pos_ventas WHERE id=$1`, a.VentaID).Scan(&cid); err != nil {
			return out, err
		}
		d, err := s.fac.Documento(ctx, empresa, cid)
		if err != nil {
			return out, err
		}
		if d.Datos.Numero == 0 || d.Estado == "borrador" || d.Estado == "anulado" || d.Estado == "rechazado" {
			return out, contab.ValidationError{"el comprobante del adelanto " + a.Comprobante + " no está emitido: emítalo antes de liquidarlo"}
		}
		adelantos = append(adelantos, adelanto{a, d.Datos})
		total += a.Importe
	}
	if len(adelantos) == 0 {
		return out, contab.ValidationError{"la reserva no tiene adelantos por liquidar"}
	}
	if retener < 0 || retener > total {
		return out, contab.ValidationError{fmt.Sprintf("la penalidad debe estar entre 0 y los adelantos (%s)", total.Display())}
	}
	if retener > 0 {
		if m := s.productoPenalidad(ctx, empresa, cfg.ProductoPenalidad); m != "" {
			return out, contab.ValidationError{m}
		}
	}
	turno := int64(0)
	if retener < total && medio == "efectivo" {
		if turno, err = s.turnoRecepcion(ctx, empresa); err != nil {
			return out, err
		}
	}
	caja, err := s.pos.Caja(ctx, empresa, cfg.CajaID)
	if err != nil {
		return out, err
	}

	// what each deposit keeps, in its value before IGV: all of it while
	// the penalty lasts, then a share
	resta := retener
	valores := make([]money.Amount, len(adelantos))
	for i, x := range adelantos {
		gravada, _ := money.ParseAmount(x.d.Totales.Gravada)
		switch {
		case resta >= x.a.Importe:
			valores[i], resta = gravada, resta-x.a.Importe
		case resta > 0:
			valores[i] = money.Amount((int64(resta)*int64(gravada) + int64(x.a.Importe)/2) / int64(x.a.Importe))
			resta = 0
		}
	}
	var avisos []string
	if retener > 0 {
		cid, aviso, err := s.facturarPenalidad(ctx, empresa, usuario, r, caja, cfg, adelantos[0].d, func(add func(cpe.Comprobante, money.Amount)) {
			for i, x := range adelantos {
				if valores[i] > 0 {
					add(x.d, valores[i])
				}
			}
		})
		if err != nil {
			return out, err
		}
		out.Penalidad, out.Retenido = cid, retener
		avisos = append(avisos, aviso)
	}
	for i, x := range adelantos {
		gravada, _ := money.ParseAmount(x.d.Totales.Gravada)
		aplicado := out.Penalidad
		if devolver := gravada - valores[i]; devolver > 0 {
			nid, importe, aviso, err := s.notaDevolucion(ctx, empresa, usuario, r, x.d, devolver, valores[i] == 0)
			if err != nil {
				return out, fmt.Errorf("adelanto %s: %w", x.a.Comprobante, err)
			}
			out.Notas, out.Devuelto = append(out.Notas, nid), out.Devuelto+importe
			if aplicado == 0 {
				aplicado = nid
			}
			avisos = append(avisos, aviso)
		}
		if _, err := s.pool.Exec(ctx, `UPDATE pos_ventas SET aplica_cpe_id=$2 WHERE id=$1`, x.a.VentaID, aplicado); err != nil {
			return out, err
		}
	}
	if out.Devuelto > 0 {
		if turno != 0 {
			if err := s.pos.Mover(ctx, empresa, usuario, turno, pos.Movimiento{Tipo: "retiro", Importe: out.Devuelto,
				Motivo: "Devolución de adelantos " + r.Codigo() + " a " + r.ClienteNombre}); err != nil {
				return out, err
			}
			avisos = append(avisos, fmt.Sprintf("Entregue S/ %s de la caja de la recepción.", out.Devuelto.Display()))
		} else {
			avisos = append(avisos, fmt.Sprintf("Devuelva S/ %s por %s y regístrelo en Tesorería.", out.Devuelto.Display(),
				strings.ToLower(primero(pos.NombreMedio[medio], "transferencia"))))
		}
	}
	out.Aviso = strings.TrimSpace(strings.Join(avisos, " "))
	return out, nil
}

// facturarPenalidad issues the voucher of a penalty paid with deposits: the
// penalty service for the value kept and, for each deposit, the line that
// deducts it, so it adds up to zero.
func (s *Service) facturarPenalidad(ctx context.Context, empresa, usuario int, r Reserva, caja pos.Caja, cfg Config, base cpe.Comprobante,
	lineas func(add func(cpe.Comprobante, money.Amount))) (int64, string, error) {
	p, err := s.fac.Producto(ctx, empresa, cfg.ProductoPenalidad)
	if err != nil {
		return 0, "", err
	}
	v := cpe.Comprobante{Tipo: base.Tipo, FechaEmision: Hoy().Format("2006-01-02"), Moneda: "PEN", Operacion: 1, ClienteTipoDoc: base.ClienteTipoDoc,
		ClienteDoc: base.ClienteDoc, ClienteNombre: base.ClienteNombre, ClienteDireccion: base.ClienteDireccion, ClienteEmail: base.ClienteEmail,
		MedioPago: "CONTADO", Observaciones: "PENALIDAD POR CANCELACIÓN DE LA RESERVA " + r.Codigo()}
	v.Serie = caja.SerieBoleta
	if v.Tipo == cpe.Factura {
		v.Serie = caja.SerieFactura
	}
	var retenido money.Amount
	lineas(func(d cpe.Comprobante, valor money.Amount) {
		retenido += valor
		v.Items = append(v.Items, cpe.Item{Unidad: "ZZ", Descripcion: fmt.Sprintf("ANTICIPO %s-%d", d.Serie, d.Numero), Cantidad: "1",
			ValorUnitario: valor.String(), TipoIGV: cpe.IGVGravado, AnticipoRegularizacion: true, AnticipoSerie: d.Serie, AnticipoNumero: d.Numero})
	})
	v.Items = append([]cpe.Item{{Producto: p.Codigo, Unidad: p.Unidad, CodigoSunat: p.CodigoSunat, Descripcion: p.Descripcion + " " + r.Codigo(),
		Cantidad: "1", ValorUnitario: retenido.String(), TipoIGV: cpe.IGVGravado, CuentaVentas: p.CuentaVentas}}, v.Items...)
	if base.PorcentajeIGV != "" {
		v.PorcentajeIGV = base.PorcentajeIGV // the deposits' rate, so it adds up to zero
	}
	if err := cpe.Calcular(&v); err != nil {
		return 0, "", err
	}
	cid, err := s.fac.Guardar(ctx, empresa, usuario, 0, v)
	if err != nil {
		return 0, "", err
	}
	aviso, err := s.fac.Emitir(ctx, empresa, usuario, cid)
	return cid, aviso, err
}

// notaDevolucion issues the credit note that gives back part (or all) of
// a deposit: the advance service for the value given back, so its entry
// takes it out of the advances account.
func (s *Service) notaDevolucion(ctx context.Context, empresa, usuario int, r Reserva, d cpe.Comprobante, valor money.Amount, total bool) (int64, money.Amount, string, error) {
	var serie string
	s.pool.QueryRow(ctx, `SELECT serie FROM series WHERE empresa_id=$1 AND tipo=$2 AND activo AND left(serie, 1) = left($3, 1) ORDER BY serie LIMIT 1`,
		empresa, cpe.NotaCredito, d.Serie).Scan(&serie)
	if serie == "" {
		return 0, 0, "", contab.ValidationError{"habilite una serie de nota de crédito que empiece con " + d.Serie[:1] + " (Facturación → Configuración)"}
	}
	it := d.Items[0]
	it.ValorUnitario, it.Cantidad, it.Descuento = valor.String(), "1", ""
	n := cpe.Comprobante{Tipo: cpe.NotaCredito, Serie: serie, FechaEmision: Hoy().Format("2006-01-02"), Moneda: d.Moneda, Operacion: 1,
		PorcentajeIGV: d.PorcentajeIGV, ClienteTipoDoc: d.ClienteTipoDoc, ClienteDoc: d.ClienteDoc, ClienteNombre: d.ClienteNombre,
		ClienteDireccion: d.ClienteDireccion, ClienteEmail: d.ClienteEmail, RefTipo: d.Tipo, RefSerie: d.Serie, RefNumero: d.Numero,
		TipoNotaCredito: 9, Observaciones: "DEVOLUCIÓN DEL ADELANTO DE LA RESERVA " + r.Codigo(), Items: []cpe.Item{it}}
	if total {
		n.TipoNotaCredito = 6 // devolución total
	}
	if err := cpe.Calcular(&n); err != nil {
		return 0, 0, "", err
	}
	nid, err := s.fac.Guardar(ctx, empresa, usuario, 0, n)
	if err != nil {
		return 0, 0, "", err
	}
	aviso, err := s.fac.Emitir(ctx, empresa, usuario, nid)
	if err != nil {
		return nid, 0, "", err
	}
	importe, _ := money.ParseAmount(n.Totales.Total)
	return nid, importe, aviso, nil
}

// productoPenalidad checks the service a penalty is invoiced with: active,
// taxed with IGV and posted to an income account.
func (s *Service) productoPenalidad(ctx context.Context, empresa int, codigo string) string {
	if codigo == "" {
		return "indique el producto de penalidad en la configuración del hotel"
	}
	var tipo string
	var tipoIGV int
	var activo bool
	if err := s.pool.QueryRow(ctx, `SELECT tipo, tipo_igv, activo FROM productos WHERE empresa_id=$1 AND codigo=$2`, empresa, codigo).
		Scan(&tipo, &tipoIGV, &activo); err != nil {
		return "el producto de penalidad " + codigo + " no existe"
	}
	if tipo != "S" || !activo || tipoIGV != 1 {
		return "el producto de penalidad debe ser un servicio activo gravado con el IGV: " + codigo + " no lo es"
	}
	return ""
}

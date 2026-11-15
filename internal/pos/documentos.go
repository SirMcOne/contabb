package pos

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"contabb/internal/contab"
	"contabb/internal/crm"
	"contabb/internal/localization/pe/cpe"
	"contabb/internal/money"
)

// ---- crédito ----

// plazoCredito is the term of a credit sale when the customer's line has
// no days.
const plazoCredito = 30

// verificarCredito checks what a sale leaves owed: the cashier must be
// allowed to, and the customer must have a credit line in the CRM that is
// not blocked and covers it. It returns the days of the line.
func (s *Service) verificarCredito(ctx context.Context, empresa int, comp cpe.Comprobante, monto money.Amount, puede bool) (int, string, error) {
	if !puede {
		return 0, "", contab.ValidationError{"no tiene permiso para vender al crédito ni dejar notas de venta por pagar"}
	}
	if comp.ClienteDoc == "-" || comp.ClienteDoc == "" {
		return 0, "", contab.ValidationError{"para vender al crédito indique el DNI o RUC del cliente"}
	}
	cl, ok, err := s.crm.Cliente(ctx, empresa, comp.ClienteDoc)
	if err != nil {
		return 0, "", err
	}
	if !ok || cl.Limite <= 0 {
		return 0, "", contab.ValidationError{"el cliente " + comp.ClienteDoc + " no tiene línea de crédito: regístrela en Ventas y CRM → Clientes y crédito"}
	}
	if cl.Bloqueado {
		return 0, "", contab.ValidationError{"el cliente " + cl.Nombre + " tiene el crédito bloqueado"}
	}
	aviso, err := s.crm.VerificarCredito(ctx, empresa, comp.ClienteDoc, monto, 0)
	if err != nil {
		return 0, "", err
	}
	dias := cl.Dias
	if dias <= 0 {
		dias = plazoCredito
	}
	return dias, aviso, nil
}

// ---- notas de venta ----

// CanjearNotas issues the boleta or factura of the sales orders of a shift
// paid in full and not exchanged yet, one voucher per order, with the
// till's series. An order that cannot be exchanged is reported and left.
func (s *Service) CanjearNotas(ctx context.Context, empresa, usuario int, turno int64) (string, error) {
	var caja int
	s.pool.QueryRow(ctx, `SELECT caja_id FROM pos_turnos WHERE id=$1 AND empresa_id=$2`, turno, empresa).Scan(&caja)
	c, err := s.Caja(ctx, empresa, caja)
	if err != nil {
		return "", err
	}
	rows, err := s.pool.Query(ctx, `SELECT o.id FROM pos_ventas v JOIN ordenes_venta o ON o.id = v.orden_id
		WHERE v.turno_id=$1 AND NOT o.anulada AND NOT EXISTS (SELECT 1 FROM ordenes_venta_canjes k WHERE k.orden_id = o.id)
			AND NOT EXISTS (SELECT 1 FROM pos_pagos p WHERE p.venta_id = v.id AND p.medio IN (`+sinCobranza+`))
			AND EXISTS (SELECT 1 FROM pos_pagos p WHERE p.venta_id = v.id)
		ORDER BY o.id`, turno)
	if err != nil {
		return "", err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		rows.Scan(&id)
		ids = append(ids, id)
	}
	rows.Close()
	emitidos := 0
	var fallas []string
	for _, id := range ids {
		o, _ := s.fac.Orden(ctx, empresa, id)
		cid, err := s.fac.Canjear(ctx, empresa, usuario, []int64{id}, hoy().Format("2006-01-02"))
		if err == nil {
			err = s.emitirCanje(ctx, empresa, usuario, c, cid)
		}
		var ve contab.ValidationError
		switch {
		case errors.As(err, &ve):
			fallas = append(fallas, o.Codigo()+": "+ve.Error())
		case err != nil:
			fallas = append(fallas, o.Codigo()+": "+err.Error())
		default:
			emitidos++
		}
	}
	aviso := ""
	switch {
	case emitidos == 1:
		aviso = "Se emitió el comprobante de 1 nota de venta."
	case emitidos > 1:
		aviso = fmt.Sprintf("Se emitieron los comprobantes de %d notas de venta.", emitidos)
	}
	if len(fallas) > 0 {
		aviso = strings.TrimSpace(aviso + " No se canjearon: " + strings.Join(fallas, "; ") + ".")
	}
	return aviso, nil
}

// emitirCanje gives the draft of an exchange the till's series and the
// ticket format, and sends it (or only signs it, as the till says).
func (s *Service) emitirCanje(ctx context.Context, empresa, usuario int, c Caja, cid int64) error {
	d, err := s.fac.Documento(ctx, empresa, cid)
	if err != nil {
		return err
	}
	v := d.Datos
	switch {
	case v.Tipo == cpe.Boleta && c.SerieBoleta != "":
		v.Serie = c.SerieBoleta
	case v.Tipo == cpe.Factura && c.SerieFactura != "":
		v.Serie = c.SerieFactura
	}
	v.FormatoPDF = "TICKET"
	if _, err := s.fac.Guardar(ctx, empresa, usuario, cid, v); err != nil {
		return err
	}
	_, firmado, err := s.fac.EmitirOFirmar(ctx, empresa, usuario, cid, c.Envio == EnvioDirecto)
	if firmado {
		return nil // signed: EnviarFirmados or «Pendientes de envío» sends it
	}
	return err
}

// ---- envío de los comprobantes firmados ----

// cpesDelTurno are the vouchers of a shift t: its sales' and those that
// exchanged its sales orders.
const cpesDelTurno = `SELECT v.cpe_id FROM pos_ventas v WHERE v.turno_id = t.id AND v.cpe_id IS NOT NULL
	UNION SELECT k.cpe_id FROM pos_ventas v JOIN ordenes_venta_canjes k ON k.orden_id = v.orden_id WHERE v.turno_id = t.id`

// EnviarFirmados sends to SUNAT the vouchers of a shift signed and not sent
// yet, by number. One that fails stays signed, for «Pendientes de envío».
func (s *Service) EnviarFirmados(ctx context.Context, empresa, usuario int, turno int64) (string, error) {
	rows, err := s.pool.Query(ctx, `SELECT c.id FROM cpe c, pos_turnos t WHERE t.id=$1 AND t.empresa_id=$2 AND c.estado = 'firmado'
		AND c.id IN (`+cpesDelTurno+`) ORDER BY c.serie, c.numero`, turno, empresa)
	if err != nil {
		return "", err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		rows.Scan(&id)
		ids = append(ids, id)
	}
	rows.Close()
	enviados := 0
	var ultimo string
	for _, id := range ids {
		if _, err := s.fac.Enviar(ctx, empresa, usuario, id); err != nil {
			ultimo = err.Error()
			continue
		}
		enviados++
	}
	aviso := ""
	switch {
	case enviados == 1:
		aviso = "Se envió a SUNAT 1 comprobante firmado."
	case enviados > 1:
		aviso = fmt.Sprintf("Se enviaron a SUNAT %d comprobantes firmados.", enviados)
	}
	if falta := len(ids) - enviados; falta > 0 {
		aviso = strings.TrimSpace(aviso + fmt.Sprintf(" %d no se pudieron enviar (%s): quedan firmados en Facturación → Pendientes de envío.",
			falta, ultimo))
	}
	return aviso, nil
}

// ---- cobros, anticipos y su aplicación ----

// pagoPendiente is a payment of a sale not posted yet, with the receivable
// line of its voucher (for a sales order, of the accepted voucher that
// exchanged it) or, for an order not exchanged or a deposit not applied,
// the order or deposit itself (ordenCodigo).
type pagoPendiente struct {
	venta                          int64
	medio                          string
	importe                        money.Amount
	fecha                          time.Time
	cuenta, anexo, tipoDoc, numDoc string
	orden                          int64
	ordenCodigo, cliente, nombre   string
	// the money's currency, what came in in it and the soles given back out of it
	moneda                string
	importeMoneda, vuelto money.Amount
	ventaMoneda           string // the sale's, of importe: PEN or USD
}

// cpeDeVenta is the voucher of a till sale: its own, the accepted one that
// exchanged its sales order or, for a deposit, the accepted one it applies to.
const cpeDeVenta = `LEFT JOIN LATERAL (SELECT x.id, x.fecha_emision, x.comprobante_id FROM cpe x
		WHERE x.id = v.cpe_id OR v.cpe_id IS NULL AND x.estado IN ('aceptado', 'baja_pendiente')
			AND (x.id = v.aplica_cpe_id OR x.id IN (SELECT k.cpe_id FROM ordenes_venta_canjes k WHERE k.orden_id = v.orden_id))
		ORDER BY x.id DESC LIMIT 1) c ON true
	LEFT JOIN LATERAL (SELECT x.cuenta, x.anexo_codigo, x.tipo_doc, x.num_doc FROM comprobante_lineas x JOIN comprobantes k ON k.id = x.comprobante_id
		WHERE x.comprobante_id = c.comprobante_id AND k.estado = 'V' ORDER BY x.secuencia LIMIT 1) l ON true`

// Contabilizar posts the payments of a closed shift not posted yet: one
// receipt per means of payment and day against the receivable of each
// voucher; the payments of sales orders not exchanged yet, as advances
// (122). It then applies the advances whose order now has its voucher.
// Sales whose voucher is not accepted yet wait.
func (s *Service) Contabilizar(ctx context.Context, empresa, usuario int, turno int64) (recibos, pendientes int, err error) {
	var cerrado *time.Time
	var cajaCta, cajaAnexo, cajaCodigo string
	if err := s.pool.QueryRow(ctx, `SELECT t.cerrado, c.cta_efectivo, c.anexo_efectivo, c.codigo FROM pos_turnos t JOIN pos_cajas c ON c.id = t.caja_id
		WHERE t.id=$1 AND t.empresa_id=$2`, turno, empresa).Scan(&cerrado, &cajaCta, &cajaAnexo, &cajaCodigo); err != nil {
		return 0, 0, contab.ValidationError{"el turno no existe"}
	}
	if cerrado == nil {
		return 0, 0, contab.ValidationError{"cierre el turno antes de registrar sus cobros"}
	}
	cfg, err := s.Config(ctx, empresa)
	if err != nil {
		return 0, 0, err
	}
	caja := Caja{CtaEfectivo: cajaCta, AnexoEfectivo: cajaAnexo}
	s.pool.QueryRow(ctx, `SELECT c.cta_efectivo_me, c.anexo_efectivo_me FROM pos_turnos t JOIN pos_cajas c ON c.id = t.caja_id WHERE t.id=$1`, turno).
		Scan(&caja.CtaEfectivoME, &caja.AnexoEfectivoME)
	rows, err := s.pool.Query(ctx, `SELECT v.id, p.medio, p.importe, COALESCE(c.fecha_emision, o.fecha, (v.creado AT TIME ZONE 'America/Lima')::date),
			COALESCE(l.cuenta, ''), COALESCE(l.anexo_codigo, ''), COALESCE(l.tipo_doc, ''), COALESCE(l.num_doc, ''), COALESCE(v.orden_id, 0),
			-- a deposit with its own voucher is collected against it, as a sale
			COALESCE('OV-' || lpad(o.numero::text, 6, '0'), CASE WHEN v.cpe_id IS NULL THEN NULLIF(v.anticipo_doc, '') END, ''),
			COALESCE(o.cliente_doc, v.cliente_doc), COALESCE(o.cliente_nombre, v.cliente_nombre),
			p.moneda, p.importe_moneda, p.vuelto, v.moneda
		FROM pos_ventas v JOIN pos_pagos p ON p.venta_id = v.id LEFT JOIN ordenes_venta o ON o.id = v.orden_id
		`+cpeDeVenta+`
		WHERE v.turno_id=$1 AND `+pagoPorRegistrar+` ORDER BY v.id`, turno)
	if err != nil {
		return 0, 0, err
	}
	var pend []pagoPendiente
	for rows.Next() {
		var p pagoPendiente
		if err := rows.Scan(&p.venta, &p.medio, &p.importe, &p.fecha, &p.cuenta, &p.anexo, &p.tipoDoc, &p.numDoc, &p.orden, &p.ordenCodigo,
			&p.cliente, &p.nombre, &p.moneda, &p.importeMoneda, &p.vuelto, &p.ventaMoneda); err != nil {
			rows.Close()
			return 0, 0, err
		}
		pend = append(pend, p)
	}
	rows.Close()
	// a receipt (or an advance) per means of payment, day and currency of the sales
	type clave struct {
		medio    string
		fecha    time.Time
		anticipo bool
		moneda   string
	}
	grupos := map[clave][]pagoPendiente{}
	var orden []clave
	sinAsiento := map[int64]bool{}
	for _, p := range pend {
		if p.cuenta == "" && p.ordenCodigo == "" {
			sinAsiento[p.venta] = true
			continue
		}
		k := clave{p.medio, p.fecha, p.cuenta == "", p.ventaMoneda}
		if _, ok := grupos[k]; !ok {
			orden = append(orden, k)
		}
		grupos[k] = append(grupos[k], p)
	}
	for _, k := range orden {
		var cuenta, anexo string
		if m, ok := medio(k.medio); ok && m.Cuenta != nil {
			cuenta, anexo = m.Cuenta(caja, cfg)
		}
		if cuenta == "" {
			return recibos, len(sinAsiento), contab.ValidationError{"indique la cuenta de " + strings.ToLower(NombreMedio[k.medio]) +
				" en la configuración del punto de venta"}
		}
		if anexo == "" {
			// the anexo last used with the account
			s.pool.QueryRow(ctx, `SELECT anexo_codigo FROM comprobante_lineas WHERE empresa_id=$1 AND cuenta=$2 AND anexo_codigo <> ''
				ORDER BY comprobante_id DESC LIMIT 1`, empresa, cuenta).Scan(&anexo)
		}
		ref := fmt.Sprintf("Caja %s · turno %d · %s", cajaCodigo, turno, strings.ToLower(NombreMedio[k.medio]))
		var id int64
		columna := "cobranza_id"
		if k.anticipo {
			id, err = s.anticipo(ctx, empresa, usuario, cfg, caja, k.fecha, cuenta, anexo, ref, grupos[k])
			columna = "anticipo_id"
		} else {
			c := crm.Cobranza{Fecha: k.fecha, Moneda: monedaContable[k.moneda], CuentaCaja: cuenta, AnexoCaja: anexo, Referencia: ref}
			if MonedaMedio[k.medio] != k.moneda || k.moneda == "USD" {
				// money in the other currency (dollars at SUNAT's rate, soles for
				// what they paid) or dollars that paid change in soles out of the
				// till's cash: the rest is exchange difference
				c.MonedaCaja, c.CuentaVuelto, c.AnexoVuelto = monedaContable[MonedaMedio[k.medio]], caja.CtaEfectivo, caja.AnexoEfectivo
				for _, p := range grupos[k] {
					c.ImporteCaja += p.importeMoneda
					c.Vuelto += p.vuelto
				}
			}
			// one line per document: two orders may share their voucher
			porDoc := map[string]int{}
			for _, p := range grupos[k] {
				d := p.cuenta + "|" + p.anexo + "|" + p.tipoDoc + "|" + p.numDoc
				if i, ok := porDoc[d]; ok {
					c.Lineas[i].Importe += p.importe
					continue
				}
				porDoc[d] = len(c.Lineas)
				c.Lineas = append(c.Lineas, crm.CobroLinea{Cuenta: p.cuenta, Anexo: p.anexo, TipoDoc: p.tipoDoc, NumDoc: p.numDoc, Importe: p.importe})
			}
			id, _, err = s.crm.Cobrar(ctx, empresa, usuario, c)
		}
		if err != nil {
			return recibos, len(sinAsiento), err
		}
		recibos++
		for _, p := range grupos[k] {
			if _, err := s.pool.Exec(ctx, `UPDATE pos_pagos SET `+columna+`=$3 WHERE venta_id=$1 AND medio=$2`, p.venta, p.medio, id); err != nil {
				return recibos, len(sinAsiento), err
			}
		}
	}
	n, err := s.aplicarAnticipos(ctx, empresa, usuario, turno, cfg)
	if err != nil {
		return recibos + n, len(sinAsiento), err
	}
	d, sinNota, err := s.devoluciones(ctx, empresa, usuario, turno, caja, cajaCodigo)
	return recibos + n + d, len(sinAsiento) + sinNota, err
}

// devoluciones posts the withdrawals that gave back credit notes: the
// note's receivable (debit, so its credit balance is settled) against the
// till's cash in the note's currency. In dollars the note leaves at its own
// soles and the cash at SUNAT's rate of the day: the rest is exchange
// difference. A note whose entry is not posted yet waits.
func (s *Service) devoluciones(ctx context.Context, empresa, usuario int, turno int64, caja Caja, cajaCodigo string) (int, int, error) {
	rows, err := s.pool.Query(ctx, `SELECT m.id, m.importe, m.moneda, (m.creado AT TIME ZONE 'America/Lima')::date, m.motivo,
			COALESCE(l.cuenta, ''), COALESCE(l.anexo_codigo, ''), COALESCE(l.tipo_doc, ''), COALESCE(l.num_doc, '')
		FROM pos_movimientos m JOIN cpe c ON c.id = m.cpe_id
		LEFT JOIN LATERAL (SELECT x.cuenta, x.anexo_codigo, x.tipo_doc, x.num_doc FROM comprobante_lineas x JOIN comprobantes k ON k.id = x.comprobante_id
			WHERE x.comprobante_id = c.comprobante_id AND k.estado = 'V' ORDER BY x.secuencia LIMIT 1) l ON true
		WHERE m.turno_id=$1 AND m.comprobante_id IS NULL ORDER BY m.id`, turno)
	if err != nil {
		return 0, 0, err
	}
	type devolucion struct {
		id                                  int64
		importe                             money.Amount
		moneda                              string
		fecha                               time.Time
		motivo, cuenta, anexo, tipo, numDoc string
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (devolucion, error) {
		var d devolucion
		err := r.Scan(&d.id, &d.importe, &d.moneda, &d.fecha, &d.motivo, &d.cuenta, &d.anexo, &d.tipo, &d.numDoc)
		return d, err
	})
	if err != nil || len(list) == 0 {
		return 0, 0, err
	}
	ccfg, err := s.crm.Config(ctx, empresa)
	if err != nil {
		return 0, 0, err
	}
	var hechas, pendientes int
	for _, d := range list {
		if d.cuenta == "" {
			pendientes++
			continue
		}
		efectivo, anexo := caja.CtaEfectivo, caja.AnexoEfectivo
		if d.moneda == "USD" {
			efectivo, anexo = caja.CtaEfectivoME, caja.AnexoEfectivoME
		}
		if efectivo == "" {
			return hechas, pendientes, contab.ValidationError{"indique la cuenta de efectivo en " + nombreMoneda[d.moneda] + " de la caja " + cajaCodigo}
		}
		glosa := recortar("DEVOLUCION "+d.numDoc+" CAJA "+cajaCodigo, 40)
		in := contab.VoucherInput{Subdiario: ccfg.SubdiarioCobros, Fecha: d.fecha, Moneda: monedaContable[d.moneda], Conversion: contab.ConvCompra,
			Glosa: glosa, Lines: []contab.LineInput{
				{Cuenta: d.cuenta, AnexoCodigo: d.anexo, DH: "D", Importe: d.importe, TipoDoc: d.tipo, NumDoc: d.numDoc, FechaVen: d.fecha,
					Glosa: recortar(d.motivo, 60)},
				{Cuenta: efectivo, AnexoCodigo: anexo, DH: "H", Importe: d.importe, Glosa: glosa}}}
		if err := s.contab.CuadrarCambio(ctx, empresa, &in); err != nil {
			return hechas, pendientes, err
		}
		id, err := s.contab.Save(ctx, empresa, usuario, in)
		if err != nil {
			return hechas, pendientes, err
		}
		if _, err := s.pool.Exec(ctx, `UPDATE pos_movimientos SET comprobante_id=$2 WHERE id=$1`, d.id, id); err != nil {
			return hechas, pendientes, err
		}
		hechas++
	}
	return hechas, pendientes, nil
}

// monedaContable is the currency of the entries for a sale's.
var monedaContable = map[string]string{"PEN": "MN", "USD": "US"}

// anexoCliente is the customer of a sales order as an annex of an account
// that asks for one, registered if new; "" when the account takes none.
func (s *Service) anexoCliente(ctx context.Context, empresa int, cuenta, doc, nombre string) (string, error) {
	var tipo string
	s.pool.QueryRow(ctx, `SELECT tipo_anexo FROM cuentas WHERE empresa_id=$1 AND codigo=$2`, empresa, cuenta).Scan(&tipo)
	if tipo == "" {
		return "", nil
	}
	ruc := doc
	if doc == "" || doc == "-" {
		doc, ruc, nombre = "VARIOS", "", "CLIENTES VARIOS"
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO anexos (empresa_id, tipo, codigo, descripcion, ruc) VALUES ($1,$2,$3,$4,$5)
		ON CONFLICT (empresa_id, tipo, codigo) DO NOTHING`, empresa, tipo, doc, strings.ToUpper(nombre), ruc)
	return doc, err
}

// tipoDocOrden and tipoDocAdelanto are the document types the advances of
// sales orders and of deposits carry in the accounts controlled by document.
const (
	tipoDocOrden    = "OV"
	tipoDocAdelanto = "AN"
)

// tipoDocAnticipo is the document type of an advance: a sales order's or a
// deposit's.
func tipoDocAnticipo(orden int64) string {
	if orden == 0 {
		return tipoDocAdelanto
	}
	return tipoDocOrden
}

func (s *Service) asegurarTipoDocOrden(ctx context.Context, empresa int) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO tablas_generales (empresa_id, tabla, clave, descripcion, codigo_fiscal)
		VALUES ($1, $2, $3, 'ORDEN DE VENTA', '00'), ($1, $2, $4, 'ADELANTO', '00')
		ON CONFLICT DO NOTHING`, empresa, contab.TablaTiposDocumento, tipoDocOrden, tipoDocAdelanto)
	return err
}

// anticipo posts the payments of sales orders not exchanged yet and of
// deposits not applied: the cash or bank account against the customers'
// advances, by order or deposit, in the currency of the sales (all of
// the group's). Money in the other currency, or dollars that paid change in
// soles, leave an exchange difference.
func (s *Service) anticipo(ctx context.Context, empresa, usuario int, cfg Config, caja Caja, fecha time.Time, cuenta, anexo, ref string,
	pagos []pagoPendiente) (int64, error) {
	if cfg.CtaAnticipos == "" {
		return 0, contab.ValidationError{"indique la cuenta de anticipos de clientes (122) en la configuración del punto de venta: hay notas de venta pagadas sin canjear"}
	}
	ccfg, err := s.crm.Config(ctx, empresa)
	if err != nil {
		return 0, err
	}
	if err := s.asegurarTipoDocOrden(ctx, empresa); err != nil {
		return 0, err
	}
	var total money.Amount
	var lines []contab.LineInput
	for _, p := range pagos {
		cli, err := s.anexoCliente(ctx, empresa, cfg.CtaAnticipos, p.cliente, p.nombre)
		if err != nil {
			return 0, err
		}
		total += p.importe
		lines = append(lines, contab.LineInput{Cuenta: cfg.CtaAnticipos, AnexoCodigo: cli, DH: "H", Importe: p.importe, TipoDoc: tipoDocAnticipo(p.orden),
			NumDoc: p.ordenCodigo, FechaDoc: fecha, FechaVen: fecha, Glosa: recortar("ANTICIPO "+p.ordenCodigo+" "+p.nombre, 60)})
	}
	glosa := recortar("ANTICIPOS "+ref, 40)
	dinero := contab.LineInput{Cuenta: cuenta, AnexoCodigo: anexo, DH: "D", Importe: total, Glosa: glosa}
	var dolares, soles, vuelto money.Amount
	for _, p := range pagos {
		if p.moneda == "USD" {
			dolares += p.importeMoneda
			vuelto += p.vuelto
		} else {
			soles += p.importeMoneda
		}
	}
	if pagos[0].ventaMoneda == "USD" {
		// advances in dollars: the dollars kept (those beyond the advances
		// paid change in soles), or the soles that paid them
		if dolares > 0 {
			dinero.Importe = dolares
			if vuelto > 0 {
				lines = append(lines, contab.LineInput{Cuenta: caja.CtaEfectivo, AnexoCodigo: caja.AnexoEfectivo, DH: "H", Importe: dolares - total,
					MN: vuelto, Glosa: glosa})
			}
		} else {
			dinero.MN = soles
		}
		in := contab.VoucherInput{Subdiario: ccfg.SubdiarioCobros, Fecha: fecha, Moneda: "US", Conversion: contab.ConvCompra, Glosa: glosa,
			Lines: append([]contab.LineInput{dinero}, lines...)}
		if err := s.contab.CuadrarCambio(ctx, empresa, &in); err != nil {
			return 0, err
		}
		return s.contab.Save(ctx, empresa, usuario, in)
	}
	if dolares > 0 {
		// dollars at SUNAT's rate; the soles given back out of the till's cash; the rest is exchange difference
		if dinero, err = s.contab.LineaME(ctx, fecha, dinero, dolares); err != nil {
			return 0, err
		}
		if vuelto > 0 {
			lines = append(lines, contab.LineInput{Cuenta: caja.CtaEfectivo, AnexoCodigo: caja.AnexoEfectivo, DH: "H", Importe: vuelto, Glosa: glosa})
		}
	}
	in := contab.VoucherInput{Subdiario: ccfg.SubdiarioCobros, Fecha: fecha, Moneda: "MN", Conversion: contab.ConvVenta, Glosa: glosa,
		Lines: append([]contab.LineInput{dinero}, lines...)}
	if dolares > 0 {
		if err := s.contab.CuadrarSoles(ctx, empresa, &in); err != nil {
			return 0, err
		}
	}
	return s.contab.Save(ctx, empresa, usuario, in)
}

// aplicarAnticipos applies the advances whose voucher is now accepted:
// those of the shift's sales orders and deposits, and the deposits of other
// shifts applied to the shift's vouchers. The advance goes against the
// voucher's receivable, one entry per voucher.
func (s *Service) aplicarAnticipos(ctx context.Context, empresa, usuario int, turno int64, cfg Config) (int, error) {
	rows, err := s.pool.Query(ctx, `SELECT v.id, p.medio, p.importe, c.id, c.fecha_emision, l.cuenta, l.anexo_codigo, l.tipo_doc, l.num_doc,
			COALESCE(v.orden_id, 0), COALESCE('OV-' || lpad(o.numero::text, 6, '0'), v.anticipo_doc), COALESCE(o.cliente_doc, v.cliente_doc),
			COALESCE(o.cliente_nombre, v.cliente_nombre), v.moneda
		FROM pos_ventas v JOIN pos_pagos p ON p.venta_id = v.id LEFT JOIN ordenes_venta o ON o.id = v.orden_id
		`+cpeDeVenta+`
		WHERE (v.turno_id=$1 OR v.aplica_cpe_id IN (SELECT x.cpe_id FROM pos_ventas x WHERE x.turno_id=$1 AND x.cpe_id IS NOT NULL))
			AND v.empresa_id=$2 AND p.anticipo_id IS NOT NULL AND p.aplicacion_id IS NULL AND l.cuenta IS NOT NULL ORDER BY c.id, v.id`, turno, empresa)
	if err != nil {
		return 0, err
	}
	type aplicar struct {
		pagoPendiente
		cpe int64
	}
	var list []aplicar
	for rows.Next() {
		var a aplicar
		if err := rows.Scan(&a.venta, &a.medio, &a.importe, &a.cpe, &a.fecha, &a.cuenta, &a.anexo, &a.tipoDoc, &a.numDoc, &a.orden,
			&a.ordenCodigo, &a.cliente, &a.nombre, &a.ventaMoneda); err != nil {
			rows.Close()
			return 0, err
		}
		list = append(list, a)
	}
	rows.Close()
	if len(list) == 0 {
		return 0, nil
	}
	if cfg.CtaAnticipos == "" {
		return 0, contab.ValidationError{"indique la cuenta de anticipos de clientes (122) en la configuración del punto de venta"}
	}
	ccfg, err := s.crm.Config(ctx, empresa)
	if err != nil {
		return 0, err
	}
	hechos := 0
	for i := 0; i < len(list); {
		j := i
		var total money.Amount
		var lines []contab.LineInput
		for ; j < len(list) && list[j].cpe == list[i].cpe; j++ {
			a := list[j]
			cli, err := s.anexoCliente(ctx, empresa, cfg.CtaAnticipos, a.cliente, a.nombre)
			if err != nil {
				return hechos, err
			}
			total += a.importe
			lines = append(lines, contab.LineInput{Cuenta: cfg.CtaAnticipos, AnexoCodigo: cli, DH: "D", Importe: a.importe, TipoDoc: tipoDocAnticipo(a.orden),
				NumDoc: a.ordenCodigo, FechaDoc: a.fecha, FechaVen: a.fecha, Glosa: recortar("APLICA ANTICIPO "+a.ordenCodigo, 60)})
		}
		a := list[i]
		glosa := recortar("APLICA ANTICIPO "+a.tipoDoc+" "+a.numDoc, 40)
		lines = append(lines, contab.LineInput{Cuenta: a.cuenta, AnexoCodigo: a.anexo, DH: "H", Importe: total, TipoDoc: a.tipoDoc, NumDoc: a.numDoc,
			FechaDoc: a.fecha, FechaVen: a.fecha, Glosa: glosa})
		in := contab.VoucherInput{Subdiario: ccfg.SubdiarioCobros, Fecha: a.fecha, Moneda: monedaContable[a.ventaMoneda],
			Conversion: contab.ConvVenta, Glosa: glosa, Lines: lines}
		// in dollars, the advance and the receivable leave at their own soles
		err := s.contab.CuadrarCambio(ctx, empresa, &in)
		var id int64
		if err == nil {
			id, err = s.contab.Save(ctx, empresa, usuario, in)
		}
		if err != nil {
			return hechos, err
		}
		for _, x := range list[i:j] {
			if _, err := s.pool.Exec(ctx, `UPDATE pos_pagos SET aplicacion_id=$3 WHERE venta_id=$1 AND medio=$2`, x.venta, x.medio, id); err != nil {
				return hechos, err
			}
		}
		hechos++
		i = j
	}
	return hechos, nil
}

func recortar(s string, n int) string {
	r := []rune(strings.ToUpper(strings.TrimSpace(s)))
	if len(r) > n {
		r = r[:n]
	}
	return string(r)
}

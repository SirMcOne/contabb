package pos

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"contabb/internal/contab"
	"contabb/internal/facturacion"
	"contabb/internal/localization/pe/cpe"
	"contabb/internal/money"
)

// ---- cobros de otros módulos ----
//
// Other modules (the hotel's front desk) charge at a till: deposits taken
// before their voucher exists, and vouchers they issue themselves. Both are
// sales of the shift: they count in its cash and post at its close.

// TurnoAbierto is the open shift of a till; 0 when it has none.
func (s *Service) TurnoAbierto(ctx context.Context, empresa, caja int) (int64, error) {
	var id int64
	err := s.pool.QueryRow(ctx, `SELECT id FROM pos_turnos WHERE empresa_id=$1 AND caja_id=$2 AND cerrado IS NULL ORDER BY abierto DESC LIMIT 1`,
		empresa, caja).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	return id, err
}

// Adelanto is money received before its voucher exists: what it is for
// (a booking's code), who paid it, how much and by what means.
type Adelanto struct {
	Documento                 string
	ClienteDoc, ClienteNombre string
	Importe                   money.Amount
	Pagos                     []Pago
	Producto                  string // the service its voucher is issued with; empty: no voucher
	VueltoMoneda              string
	Moneda                    string // of the deposit and its voucher: PEN (also "") or USD
}

// CobrarAdelanto records a deposit at an open shift. With a product it is
// a voucher of that service (an advance, whose sales account is 122), sent
// as the till says and later deducted from the voucher it is applied to.
// Without one, the close posts it as the customer's advance (122) and, once
// applied to a voucher (Facturar), against its receivable.
func (s *Service) CobrarAdelanto(ctx context.Context, empresa, usuario int, turno int64, a Adelanto) (Resultado, error) {
	if err := s.abierto(ctx, empresa, turno); err != nil {
		return Resultado{}, err
	}
	if a.Producto != "" {
		return s.adelantoConComprobante(ctx, empresa, usuario, turno, a)
	}
	id, err := s.adelantoSinComprobante(ctx, empresa, turno, a)
	return Resultado{VentaID: id, Total: a.Importe}, err
}

func (s *Service) adelantoSinComprobante(ctx context.Context, empresa int, turno int64, a Adelanto) (int64, error) {
	var errs contab.ValidationError
	switch a.Moneda {
	case "":
		a.Moneda = "PEN"
	case "PEN", "USD":
	default:
		errs = append(errs, "el adelanto es en soles o en dólares")
	}
	if a.Importe <= 0 {
		errs = append(errs, "el adelanto debe ser mayor que cero")
	}
	if strings.TrimSpace(a.Documento) == "" || strings.TrimSpace(a.ClienteNombre) == "" {
		errs = append(errs, "el adelanto necesita su documento y su cliente")
	}
	for _, p := range a.Pagos {
		if p.Medio == MedioCredito && p.Importe != 0 {
			errs = append(errs, "un adelanto no se deja al crédito")
		}
	}
	if len(errs) > 0 {
		return 0, errs
	}
	tc, err := s.tcPara(ctx, empresa, a.Moneda, a.Pagos)
	if err != nil {
		return 0, err
	}
	cob, err := CobroEn(a.Moneda, a.Importe, a.Pagos, tc, a.VueltoMoneda)
	if err != nil {
		return 0, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	var id int64
	if err := tx.QueryRow(ctx, `INSERT INTO pos_ventas (empresa_id, turno_id, total, recibido, anticipo_doc, cliente_doc, cliente_nombre, recibido_usd,
			moneda)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9) RETURNING id`, empresa, turno, a.Importe, cob.Recibido, strings.TrimSpace(a.Documento),
		strings.TrimSpace(a.ClienteDoc), strings.ToUpper(strings.TrimSpace(a.ClienteNombre)), cob.RecibidoUSD, a.Moneda).Scan(&id); err != nil {
		return 0, err
	}
	if err := insertarPagos(ctx, tx, id, cob.Pagos); err != nil {
		return 0, err
	}
	return id, tx.Commit(ctx)
}

// adelantoConComprobante issues the voucher of a deposit: a boleta, or a
// factura for a RUC, of the advance service for the amount received.
func (s *Service) adelantoConComprobante(ctx context.Context, empresa, usuario int, turno int64, a Adelanto) (Resultado, error) {
	doc := strings.TrimSpace(a.Documento)
	if a.Importe <= 0 {
		return Resultado{}, contab.ValidationError{"el adelanto debe ser mayor que cero"}
	}
	if doc == "" {
		return Resultado{}, contab.ValidationError{"el adelanto necesita su documento"}
	}
	for _, p := range a.Pagos {
		if p.Medio == MedioCredito && p.Importe != 0 {
			return Resultado{}, contab.ValidationError{"un adelanto no se deja al crédito"}
		}
	}
	var caja int
	s.pool.QueryRow(ctx, `SELECT caja_id FROM pos_turnos WHERE id=$1`, turno).Scan(&caja)
	c, err := s.Caja(ctx, empresa, caja)
	if err != nil {
		return Resultado{}, err
	}
	tipo := cpe.Boleta
	if len(strings.TrimSpace(a.ClienteDoc)) == 11 {
		tipo = cpe.Factura
	}
	comp, err := s.Preparar(ctx, empresa, c, Venta{Tipo: tipo, ClienteDoc: a.ClienteDoc, ClienteNombre: a.ClienteNombre,
		Items: []ItemVenta{{Producto: a.Producto, Cantidad: "1"}}, Moneda: a.Moneda})
	if err != nil {
		return Resultado{}, err
	}
	it := &comp.Items[0]
	if it.TipoIGV != cpe.IGVGravado {
		return Resultado{}, contab.ValidationError{"el producto de anticipo " + a.Producto + " debe ser gravado con el IGV"}
	}
	it.Descripcion = strings.TrimSpace(it.Descripcion + " " + doc)
	valor, menor, mayor := valorParaTotal(comp, a.Importe)
	if valor == "" {
		return Resultado{}, contab.ValidationError{fmt.Sprintf("con el IGV de %s %% ningún comprobante suma exactamente %s: cobre %s o %s",
			comp.PorcentajeIGV, a.Importe.Display(), menor.Display(), mayor.Display())}
	}
	it.ValorUnitario = valor
	if err := cpe.Calcular(&comp); err != nil {
		return Resultado{}, err
	}
	cid, err := s.fac.Guardar(ctx, empresa, usuario, 0, comp)
	if err != nil {
		return Resultado{}, err
	}
	r, err := s.Facturar(ctx, empresa, usuario, turno, Cobranza{CpeID: cid, Pagos: a.Pagos, Anticipo: doc, VueltoMoneda: a.VueltoMoneda})
	if err != nil {
		s.fac.Eliminar(ctx, empresa, cid)
	}
	return r, err
}

// valorParaTotal is the value before IGV, in cents, that makes a voucher of
// one taxed line add up to a total. Some totals cannot be reached (the IGV
// is rounded to the cent): then it gives the nearest ones below and above.
func valorParaTotal(comp cpe.Comprobante, total money.Amount) (string, money.Amount, money.Amount) {
	tasa, err := money.ParseRate(comp.PorcentajeIGV)
	if err != nil || tasa <= 0 {
		tasa = 18_000_000
	}
	base := total.Div(1_000_000 + tasa/100) // total / (1 + rate)
	var menor, mayor money.Amount
	for v := base - 3; v <= base+3; v++ {
		if v <= 0 {
			continue
		}
		prueba := comp
		prueba.Items = []cpe.Item{comp.Items[0]}
		prueba.Items[0].ValorUnitario = v.String()
		if cpe.Calcular(&prueba) != nil {
			continue
		}
		t, _ := money.ParseAmount(prueba.Totales.Total)
		switch {
		case t == total:
			return v.String(), 0, 0
		case t < total:
			menor = t
		case mayor == 0:
			mayor = t
		}
	}
	return "", menor, mayor
}

// Cobranza is a voucher draft issued by another module, to charge at a
// till: what the customer pays now, the deposits (adelanto sales) it
// applies and whether the cashier may leave it on credit.
type Cobranza struct {
	CpeID        int64
	Pagos        []Pago
	Adelantos    []int64
	PuedeCredito bool
	Anticipo     string // the voucher is a deposit's: what it is for (R-000001)
	VueltoMoneda string
	// deposits in another currency released with their credit notes (a
	// check-out): their money, as cash in its currency, pays the voucher
	// with the customer's payments. Liberar issues the notes and their
	// refunds once the payment adds up, before the voucher is saved.
	Liberado []Pago
	Liberar  func(ctx context.Context) error
}

// Facturar charges a voucher draft at an open shift: it takes the till's
// series, the deposits applied are deducted from what is paid now, what is
// left on credit becomes its instalment, and it is sent (or only signed)
// as the till says.
func (s *Service) Facturar(ctx context.Context, empresa, usuario int, turno int64, k Cobranza) (Resultado, error) {
	if err := s.abierto(ctx, empresa, turno); err != nil {
		return Resultado{}, err
	}
	var caja int
	s.pool.QueryRow(ctx, `SELECT caja_id FROM pos_turnos WHERE id=$1`, turno).Scan(&caja)
	c, err := s.Caja(ctx, empresa, caja)
	if err != nil {
		return Resultado{}, err
	}
	d, err := s.fac.Documento(ctx, empresa, k.CpeID)
	if err != nil {
		return Resultado{}, err
	}
	v := d.Datos
	switch {
	case v.Tipo == cpe.Boleta && c.SerieBoleta != "":
		v.Serie = c.SerieBoleta
	case v.Tipo == cpe.Factura && c.SerieFactura != "":
		v.Serie = c.SerieFactura
	}
	// deposits with a voucher are deducted on this one; those without, from
	// what is paid now
	var adelantos money.Amount
	if len(k.Adelantos) > 0 {
		deducidos, sinComprobante, err := s.deducirAdelantos(ctx, empresa, &v, k.Adelantos)
		if err != nil {
			return Resultado{}, err
		}
		adelantos = sinComprobante
		if deducidos > 0 {
			if err := cpe.Calcular(&v); err != nil {
				return Resultado{}, err
			}
			if strings.HasPrefix(v.Totales.Gravada, "-") {
				return Resultado{}, contab.ValidationError{"los adelantos superan el valor gravado del comprobante"}
			}
		}
	}
	total, _ := money.ParseAmount(v.Totales.Total)
	if adelantos > total {
		return Resultado{}, contab.ValidationError{fmt.Sprintf("los adelantos (%s) superan el comprobante (%s)", adelantos.Display(), total.Display())}
	}
	resto := total - adelantos
	if v.Moneda == "" {
		v.Moneda = "PEN"
	}
	tc, err := s.tcPara(ctx, empresa, v.Moneda, append(k.Liberado, k.Pagos...))
	if err != nil {
		return Resultado{}, err
	}
	typed := k.Pagos
	if len(k.Liberado) > 0 {
		typed = conLiberado(v.Moneda, resto, k.Pagos, k.Liberado, tc, k.VueltoMoneda)
	}
	cob, err := CobroEn(v.Moneda, resto, typed, tc, k.VueltoMoneda)
	if err != nil {
		return Resultado{}, err
	}
	if k.Liberar != nil {
		if err := k.Liberar(ctx); err != nil {
			return Resultado{}, err
		}
	}
	pagos := cob.Pagos
	v.MedioPago = "CONTADO"
	var credito money.Amount
	for _, p := range pagos {
		switch m, _ := medio(p.Medio); {
		case m.Efectivo:
		case p.Medio == MedioCredito:
			credito = p.Importe
		default:
			v.MedioPago = strings.ToUpper(NombreMedio[p.Medio])
		}
	}
	v.Cuotas = nil
	avisos := ""
	if credito > 0 {
		dias, aviso, err := s.verificarCredito(ctx, empresa, v, credito, k.PuedeCredito)
		if err != nil {
			return Resultado{}, err
		}
		avisos = aviso
		v.MedioPago = "CREDITO"
		v.Cuotas = []cpe.Cuota{{Fecha: hoy().AddDate(0, 0, dias).Format("2006-01-02"), Importe: credito.String()}}
	}
	if err := cpe.Validar(&v); err != nil {
		return Resultado{}, err
	}
	if _, err := s.fac.Guardar(ctx, empresa, usuario, k.CpeID, v); err != nil {
		return Resultado{}, err
	}
	r := Resultado{CpeID: k.CpeID, Total: resto, Vuelto: cob.Vuelto, VueltoMoneda: cob.VueltoMoneda, VueltoSoles: cob.VueltoSoles, Moneda: v.Moneda}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return r, err
	}
	defer tx.Rollback(ctx)
	if err := tx.QueryRow(ctx, `INSERT INTO pos_ventas (empresa_id, turno_id, cpe_id, total, recibido, anticipo_doc, cliente_doc, cliente_nombre, recibido_usd,
			moneda)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) RETURNING id`,
		empresa, turno, k.CpeID, resto, cob.Recibido, k.Anticipo, map[bool]string{true: v.ClienteDoc}[k.Anticipo != ""],
		map[bool]string{true: v.ClienteNombre}[k.Anticipo != ""], cob.RecibidoUSD, v.Moneda).Scan(&r.VentaID); err != nil {
		return r, err
	}
	if err := insertarPagos(ctx, tx, r.VentaID, pagos); err != nil {
		return r, err
	}
	if len(k.Adelantos) > 0 {
		if _, err := tx.Exec(ctx, `UPDATE pos_ventas SET aplica_cpe_id=$3 WHERE empresa_id=$1 AND id = ANY($2)`, empresa, k.Adelantos, k.CpeID); err != nil {
			return r, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return r, err
	}
	s.emitir(ctx, empresa, usuario, c, &r, avisos)
	return r, nil
}

// conLiberado adds the money released from deposits (cash in their
// currency) to what the customer typed, means by means. With nothing typed,
// the cash of the voucher's currency pays exactly what that money does not.
func conLiberado(moneda string, total money.Amount, pagos, liberado []Pago, tc *facturacion.TipoCambio, vueltoMoneda string) []Pago {
	var out []Pago
	escrito := false
	sumar := func(p Pago) {
		for i := range out {
			if out[i].Medio == p.Medio {
				out[i].Importe += p.Importe
				return
			}
		}
		out = append(out, p)
	}
	for _, p := range pagos {
		if p.Importe != 0 {
			escrito = true
		}
		sumar(p)
	}
	for _, p := range liberado {
		sumar(p)
	}
	if escrito {
		return out
	}
	propio, otro := "efectivo", "efectivo_usd"
	if moneda == "USD" {
		propio, otro = otro, propio
	}
	var tiene, ajeno money.Amount // the money released in the voucher's currency and in the other
	for _, p := range liberado {
		if p.Medio == propio {
			tiene += p.Importe
		} else if p.Medio == otro {
			ajeno += p.Importe
		}
	}
	// what the other currency is worth in the voucher's: the dollars, the
	// buying rate; the soles, the selling rate (a cent short may remain,
	// rounding: the loop adds it)
	var vale money.Amount
	if ajeno > 0 && tc != nil {
		if moneda == "USD" {
			vale = ajeno.Div(tc.Venta)
		} else {
			vale = tc.ValorDolares(ajeno)
		}
	}
	falta := total - tiene - vale
	if falta <= 0 {
		return out
	}
	for i := 0; i < 3; i++ {
		prueba := append([]Pago(nil), out...)
		agregado := false
		for j := range prueba {
			if prueba[j].Medio == propio {
				prueba[j].Importe += falta
				agregado = true
			}
		}
		if !agregado {
			prueba = append(prueba, Pago{Medio: propio, Importe: falta})
		}
		if _, err := CobroEn(moneda, total, prueba, tc, vueltoMoneda); err == nil {
			return prueba
		}
		falta++
	}
	return out
}

// nombreMoneda names the currencies in messages.
var nombreMoneda = map[string]string{"PEN": "soles", "USD": "dólares"}

// ValidarAdelantos checks, before invoicing, that a voucher of a type,
// customer and currency (an export, or not) can apply some deposits.
func (s *Service) ValidarAdelantos(ctx context.Context, empresa int, tipo, clienteDoc, moneda string, exportacion bool, ventas []int64) error {
	v := cpe.Comprobante{Tipo: tipo, ClienteDoc: clienteDoc, Moneda: moneda}
	if exportacion {
		v.Operacion = cpe.OperacionHospedaje
	}
	_, _, err := s.deducirAdelantos(ctx, empresa, &v, ventas)
	return err
}

// deducirAdelantos checks the deposits a voucher applies and adds, for each
// one issued with its own voucher, the line that deducts it (its value
// before IGV, citing its series and number). Every deposit must be in the
// voucher's currency (SUNAT does not check it); one with a voucher, issued,
// of the same type and customer. It returns how many it deducted and the
// sum of the deposits without a voucher.
func (s *Service) deducirAdelantos(ctx context.Context, empresa int, v *cpe.Comprobante, ventas []int64) (int, money.Amount, error) {
	rows, err := s.pool.Query(ctx, `SELECT v.id, v.total, v.anticipo_doc, COALESCE(c.tipo, ''), COALESCE(c.serie, ''), COALESCE(c.numero, 0),
			COALESCE(c.cliente_doc, ''), COALESCE(c.estado, ''), COALESCE(c.datos->'totales'->>'gravada', ''), v.cpe_id IS NOT NULL, v.moneda
		FROM pos_ventas v LEFT JOIN cpe c ON c.id = v.cpe_id
		WHERE v.empresa_id=$1 AND v.id = ANY($2) AND v.anticipo_doc <> '' AND v.aplica_cpe_id IS NULL ORDER BY v.id`, empresa, ventas)
	if err != nil {
		return 0, 0, err
	}
	type adelanto struct {
		id                       int64
		total                    money.Amount
		doc, tipo, serie         string
		numero                   int
		cliente, estado, gravada string
		conComprobante           bool
		moneda                   string
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (adelanto, error) {
		var a adelanto
		err := r.Scan(&a.id, &a.total, &a.doc, &a.tipo, &a.serie, &a.numero, &a.cliente, &a.estado, &a.gravada, &a.conComprobante, &a.moneda)
		return a, err
	})
	if err != nil {
		return 0, 0, err
	}
	if len(list) != len(ventas) {
		return 0, 0, contab.ValidationError{"alguno de los adelantos no existe o ya está aplicado"}
	}
	moneda := v.Moneda
	if moneda == "" {
		moneda = "PEN"
	}
	var n int
	var sin money.Amount
	for _, a := range list {
		if a.moneda != moneda {
			return 0, 0, contab.ValidationError{fmt.Sprintf("el adelanto %s es en %s y el comprobante en %s: se aplica a un comprobante en su "+
				"moneda; si el cliente paga en otra, anule el adelanto con su nota de crédito o devuélvalo", a.doc, nombreMoneda[a.moneda],
				nombreMoneda[moneda])}
		}
		if !a.conComprobante {
			sin += a.total
			continue
		}
		numero := fmt.Sprintf("%s-%d", a.serie, a.numero)
		switch {
		case a.numero == 0 || a.estado == "borrador" || a.estado == "anulado" || a.estado == "rechazado" || a.estado == "baja_pendiente":
			return 0, 0, contab.ValidationError{"el comprobante del adelanto " + a.doc + " no está emitido: emítalo antes de aplicarlo"}
		case cpe.EsExportacion(v.Operacion):
			return 0, 0, contab.ValidationError{"el adelanto " + a.doc + " (" + numero + ") salió con IGV y no se deduce en una exportación: " +
				"aplíquelo en el otro folio o devuélvalo"}
		case a.tipo != v.Tipo:
			return 0, 0, contab.ValidationError{fmt.Sprintf("el adelanto %s salió en %s %s: solo se deduce en una %s",
				a.doc, strings.ToLower(cpe.NombreTipo[a.tipo]), numero, strings.ToLower(cpe.NombreTipo[a.tipo]))}
		case a.cliente != v.ClienteDoc:
			return 0, 0, contab.ValidationError{fmt.Sprintf("el adelanto %s (%s) es de otro cliente (%s): se deduce en el comprobante de ese cliente",
				a.doc, numero, a.cliente)}
		}
		v.Items = append(v.Items, cpe.Item{Unidad: "ZZ", Descripcion: "ANTICIPO " + numero + " " + a.doc, Cantidad: "1", ValorUnitario: a.gravada,
			TipoIGV: cpe.IGVGravado, AnticipoRegularizacion: true, AnticipoSerie: a.serie, AnticipoNumero: a.numero})
		n++
	}
	return n, sin, nil
}

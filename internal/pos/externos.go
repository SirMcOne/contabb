package pos

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"contabb/internal/contab"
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
}

// CobrarAdelanto records a deposit at an open shift. At the close it is
// posted as the customer's advance (122); once applied to a voucher
// (Facturar), against its receivable.
func (s *Service) CobrarAdelanto(ctx context.Context, empresa, usuario int, turno int64, a Adelanto) (int64, error) {
	if err := s.abierto(ctx, empresa, turno); err != nil {
		return 0, err
	}
	var errs contab.ValidationError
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
	pagos, recibido, _, err := Cobro(a.Importe, a.Pagos)
	if err != nil {
		return 0, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	var id int64
	if err := tx.QueryRow(ctx, `INSERT INTO pos_ventas (empresa_id, turno_id, total, recibido, anticipo_doc, cliente_doc, cliente_nombre)
		VALUES ($1,$2,$3,$4,$5,$6,$7) RETURNING id`, empresa, turno, a.Importe, recibido, strings.TrimSpace(a.Documento),
		strings.TrimSpace(a.ClienteDoc), strings.ToUpper(strings.TrimSpace(a.ClienteNombre))).Scan(&id); err != nil {
		return 0, err
	}
	for _, p := range pagos {
		if _, err := tx.Exec(ctx, `INSERT INTO pos_pagos (venta_id, medio, importe, referencia) VALUES ($1,$2,$3,$4)`,
			id, p.Medio, p.Importe, p.Referencia); err != nil {
			return 0, err
		}
	}
	return id, tx.Commit(ctx)
}

// Cobranza is a voucher draft issued by another module, to charge at a
// till: what the customer pays now, the deposits (adelanto sales) it
// applies and whether the cashier may leave it on credit.
type Cobranza struct {
	CpeID        int64
	Pagos        []Pago
	Adelantos    []int64
	PuedeCredito bool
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
	total, _ := money.ParseAmount(v.Totales.Total)
	var adelantos money.Amount
	if len(k.Adelantos) > 0 {
		var n int
		if err := s.pool.QueryRow(ctx, `SELECT count(*)::int, COALESCE(sum(total), 0) FROM pos_ventas
			WHERE empresa_id=$1 AND id = ANY($2) AND anticipo_doc <> '' AND aplica_cpe_id IS NULL`, empresa, k.Adelantos).Scan(&n, &adelantos); err != nil {
			return Resultado{}, err
		}
		if n != len(k.Adelantos) {
			return Resultado{}, contab.ValidationError{"alguno de los adelantos no existe o ya está aplicado"}
		}
	}
	if adelantos > total {
		return Resultado{}, contab.ValidationError{fmt.Sprintf("los adelantos (%s) superan el comprobante (%s)", adelantos.Display(), total.Display())}
	}
	resto := total - adelantos
	pagos, recibido, vuelto, err := Cobro(resto, k.Pagos)
	if err != nil {
		return Resultado{}, err
	}
	v.MedioPago = "CONTADO"
	var credito money.Amount
	for _, p := range pagos {
		switch p.Medio {
		case "efectivo":
		case MedioCredito:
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
	r := Resultado{CpeID: k.CpeID, Total: resto, Vuelto: vuelto}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return r, err
	}
	defer tx.Rollback(ctx)
	if err := tx.QueryRow(ctx, `INSERT INTO pos_ventas (empresa_id, turno_id, cpe_id, total, recibido) VALUES ($1,$2,$3,$4,$5) RETURNING id`,
		empresa, turno, k.CpeID, resto, recibido).Scan(&r.VentaID); err != nil {
		return r, err
	}
	for _, p := range pagos {
		if _, err := tx.Exec(ctx, `INSERT INTO pos_pagos (venta_id, medio, importe, referencia) VALUES ($1,$2,$3,$4)`,
			r.VentaID, p.Medio, p.Importe, p.Referencia); err != nil {
			return r, err
		}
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

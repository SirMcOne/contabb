package activos

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"contabb/internal/contab"
	"contabb/internal/money"
)

// Retiro is a partial retirement: a percentage of what the asset still
// holds (cost, residual value and accumulated depreciation in both books)
// leaves the register, and the rest keeps depreciating.
type Retiro struct {
	ID            int64
	ActivoID      int64
	Fecha         time.Time
	Tipo          string     // Venta or Castigo
	Porcentaje    money.Rate // of the balance at the date, six decimals
	Parte         Parcial
	Glosa         string
	ComprobanteID int64
	Comprobante   string
	VentaID       int64 // part of a unit sale
	AreaID        int64 // part of an area movement of a unit
}

// CostoNeto is the carrying amount retired.
func (r Retiro) CostoNeto() money.Precise { return r.Parte.Costo - r.Parte.DepNIIF }

// cien is 100 % as a Rate.
const cien = money.Rate(100 * 1_000_000)

func porcion(p money.Precise, pct money.Rate) money.Precise { return p.MulDiv(int64(pct), int64(cien)) }

// proporcion is parte as a percentage of total, rounded half up, computed
// without overflow (areas and alícuotas carry six decimals).
func proporcion(parte, total money.Rate) money.Rate {
	if total <= 0 {
		return 0
	}
	n := new(big.Int).Mul(big.NewInt(int64(parte)), big.NewInt(int64(cien)))
	n.Add(n, big.NewInt(int64(total)/2))
	return money.Rate(n.Quo(n, big.NewInt(int64(total))).Int64())
}

// partes is the share of an asset's balance that pct retires.
func partes(a Activo, pct money.Rate) Parcial {
	return Parcial{Costo: porcion(a.CostoVigente(), pct), Residual: porcion(a.ResidualVigente(), pct),
		DepNIIF: porcion(a.AcumNIIF, pct), DepTrib: porcion(a.AcumTrib, pct)}
}

// posteo is what a voucher moves when parte leaves total: the change of the
// balance in cents, so the ledger keeps equal to the register to the cent.
func posteo(total, parte money.Precise) money.Amount { return total.Cents() - (total - parte).Cents() }

// operacion gathers the lines of one voucher that retires assets, wholly
// or in part, and what to record once the voucher exists.
type operacion struct {
	lines   []contab.LineInput
	bajas   []bajaPendiente
	retiros []Retiro
}

type bajaPendiente struct {
	id int64
	b  Baja
}

// salida adds the lines that take cost and accumulated depreciation out of
// the books against contra (the net cost account, or where a transfer goes).
func (op *operacion) salida(a Activo, costo, dep money.Amount, contra, glosa string) {
	lines := []contab.LineInput{{Cuenta: a.CtaDepreciacion, DH: "D", Importe: dep, Glosa: glosa}}
	for _, p := range a.Repartir(costo - dep) {
		lines = append(lines, contab.LineInput{Cuenta: contra, CentroCosto: p.Centro, DH: "D", Importe: p.Importe, Glosa: glosa})
	}
	lines = append(lines, contab.LineInput{Cuenta: a.CtaActivo, DH: "H", Importe: costo, Glosa: glosa})
	for _, l := range lines {
		if l.Importe > 0 {
			op.lines = append(op.lines, l)
		}
	}
}

// baja retires the whole balance of the asset.
func (op *operacion) baja(a Activo, b Baja, contra string) {
	b.Costo, b.DepNIIF, b.DepTrib = a.CostoVigente(), a.AcumNIIF, a.AcumTrib
	op.salida(a, b.Costo.Cents(), b.DepNIIF.Cents(), contra, a.Codigo)
	op.bajas = append(op.bajas, bajaPendiente{a.ID, b})
}

// parcial retires pct of the asset's balance.
func (op *operacion) parcial(a Activo, r Retiro, contra string) Retiro {
	r.ActivoID, r.Parte = a.ID, partes(a, r.Porcentaje)
	op.salida(a, posteo(a.CostoVigente(), r.Parte.Costo), posteo(a.AcumNIIF, r.Parte.DepNIIF), contra, a.Codigo)
	op.retiros = append(op.retiros, r)
	return r
}

// asentar posts the operation's voucher and records its disposals and
// retirements with it, inside tx. With no amount to post (fully
// depreciated land at zero cost cannot happen, but a zero share can), the
// rows are recorded without a voucher.
func (s *Service) asentar(ctx context.Context, tx pgx.Tx, empresa, usuario int, subdiario string, fecha time.Time, glosa string,
	op operacion, ventaID, areaID int64) (int64, error) {
	if r := []rune(glosa); len(r) > 60 {
		glosa = string(r[:60])
	}
	var vid int64
	if len(op.lines) > 0 {
		var err error
		vid, err = s.contab.Save(ctx, empresa, usuario, contab.VoucherInput{Subdiario: subdiario, Fecha: fecha, Moneda: "MN",
			Conversion: contab.ConvVenta, Glosa: glosa, Lines: op.lines})
		if err != nil {
			return 0, err
		}
	}
	fallo := func(err error) (int64, error) {
		if vid != 0 {
			s.contab.Annul(ctx, empresa, vid)
		}
		return 0, err
	}
	for _, p := range op.bajas {
		b := p.b
		if b.Glosa == "" {
			b.Glosa = glosa
		}
		if _, err := tx.Exec(ctx, `INSERT INTO activos_bajas (activo_id, empresa_id, fecha, tipo, precio_venta, costo, dep_niif, dep_trib,
				glosa, comprobante_id, usuario_id, venta_id, reclasificacion_id) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`,
			p.id, empresa, fecha, b.Tipo, b.PrecioVenta, b.Costo, b.DepNIIF, b.DepTrib, recortar(b.Glosa, 60), nullID(vid),
			nullUsuario(usuario), nullID(ventaID), nullID(b.ReclasID)); err != nil {
			return fallo(err)
		}
	}
	for _, r := range op.retiros {
		if r.Glosa == "" {
			r.Glosa = glosa
		}
		if _, err := tx.Exec(ctx, `INSERT INTO activos_retiros (empresa_id, activo_id, fecha, tipo, porcentaje, costo, residual,
				dep_niif, dep_trib, glosa, comprobante_id, venta_id, area_id, usuario_id)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`, empresa, r.ActivoID, fecha, r.Tipo, r.Porcentaje, r.Parte.Costo,
			r.Parte.Residual, r.Parte.DepNIIF, r.Parte.DepTrib, recortar(r.Glosa, 60), nullID(vid), nullID(ventaID), nullID(areaID),
			nullUsuario(usuario)); err != nil {
			return fallo(err)
		}
	}
	return vid, nil
}

func recortar(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// RetirarParcial retires a percentage of an asset at a date by sale or
// write-off, with its own voucher (debit 39 and the net cost account,
// credit the asset account).
func (s *Service) RetirarParcial(ctx context.Context, empresa, usuario int, id int64, r Retiro) (Retiro, error) {
	a, err := s.Activo(ctx, empresa, id)
	if err != nil {
		return r, err
	}
	cfg, err := s.Config(ctx, empresa)
	if err != nil {
		return r, err
	}
	cuenta, errs := validarRetiro(a, &r, cfg)
	if len(errs) > 0 {
		return r, errs
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return r, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(7101, $1)`, empresa); err != nil {
		return r, err
	}
	if err := fechaDeRetiro(ctx, tx, empresa, a, r.Fecha, "el retiro"); err != nil {
		return r, err
	}
	r.Glosa = strings.ToUpper(strings.TrimSpace(r.Glosa))
	if r.Glosa == "" {
		r.Glosa = fmt.Sprintf("RETIRO %s%% %s %s", r.Porcentaje.Display(), a.Codigo, strings.ToUpper(a.Descripcion))
	}
	var op operacion
	r = op.parcial(a, r, cuenta)
	vid, err := s.asentar(ctx, tx, empresa, usuario, cfg.Subdiario, r.Fecha, r.Glosa, op, 0, 0)
	if err != nil {
		return r, err
	}
	r.ComprobanteID = vid
	return r, tx.Commit(ctx)
}

// validarRetiro checks a partial retirement and returns its contra account.
func validarRetiro(a Activo, r *Retiro, cfg Config) (string, contab.ValidationError) {
	var errs contab.ValidationError
	if a.Baja != nil {
		errs = append(errs, "el activo ya fue dado de baja")
	}
	if r.Tipo != Venta && r.Tipo != Castigo {
		errs = append(errs, "indique si el retiro es por venta o por castigo")
	}
	if r.Porcentaje <= 0 || r.Porcentaje >= cien {
		errs = append(errs, "el porcentaje a retirar debe ser mayor que 0 y menor que 100 (para el 100 % registre la baja)")
	}
	if r.Fecha.IsZero() {
		errs = append(errs, "indique la fecha del retiro")
	} else if r.Fecha.Before(a.FechaAdquisicion) {
		errs = append(errs, "el retiro no puede ser anterior a la adquisición")
	}
	cuenta := cfg.contraBaja(a, r.Tipo)
	if cfg.Subdiario == "" || cuenta == "" {
		errs = append(errs, "configure el subdiario y las cuentas de bajas de activos fijos")
	}
	return cuenta, errs
}

// retirosDelMes sums each asset's partial retirements dated in anio/mes.
func (s *Service) retirosDelMes(ctx context.Context, empresa, anio, mes int) (map[int64]Parcial, error) {
	rows, err := s.pool.Query(ctx, `SELECT activo_id, sum(costo), sum(residual), sum(dep_niif), sum(dep_trib)
		FROM activos_retiros WHERE empresa_id=$1 AND fecha BETWEEN $2 AND $3 GROUP BY activo_id`,
		empresa, time.Date(anio, time.Month(mes), 1, 0, 0, 0, 0, time.UTC), finDeMes(anio, mes))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]Parcial{}
	for rows.Next() {
		var id int64
		var p Parcial
		if err := rows.Scan(&id, &p.Costo, &p.Residual, &p.DepNIIF, &p.DepTrib); err != nil {
			return nil, err
		}
		out[id] = p
	}
	return out, rows.Err()
}

// Retiros lists an asset's partial retirements, oldest first.
func (s *Service) Retiros(ctx context.Context, empresa int, id int64) ([]Retiro, error) {
	rows, err := s.pool.Query(ctx, `SELECT r.id, r.activo_id, r.fecha, r.tipo, r.porcentaje, r.costo, r.residual, r.dep_niif, r.dep_trib,
			r.glosa, COALESCE(r.comprobante_id, 0), COALESCE(k.subdiario || '-' || k.numero, ''), COALESCE(r.venta_id, 0),
			COALESCE(r.area_id, 0)
		FROM activos_retiros r LEFT JOIN comprobantes k ON k.id = r.comprobante_id
		WHERE r.empresa_id=$1 AND r.activo_id=$2 ORDER BY r.fecha, r.id`, empresa, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Retiro, error) {
		var r Retiro
		err := row.Scan(&r.ID, &r.ActivoID, &r.Fecha, &r.Tipo, &r.Porcentaje, &r.Parte.Costo, &r.Parte.Residual, &r.Parte.DepNIIF,
			&r.Parte.DepTrib, &r.Glosa, &r.ComprobanteID, &r.Comprobante, &r.VentaID, &r.AreaID)
		return r, err
	})
}

// AnularRetiro undoes an asset's last partial retirement and annuls its
// voucher, while no month from its own has been computed. Retirements made
// by a unit sale or an area movement are undone with them.
func (s *Service) AnularRetiro(ctx context.Context, empresa int, id int64) error {
	var r Retiro
	var baja bool
	err := s.pool.QueryRow(ctx, `SELECT r.activo_id, r.fecha, COALESCE(r.comprobante_id, 0), COALESCE(r.venta_id, 0), COALESCE(r.area_id, 0),
			EXISTS (SELECT 1 FROM activos_bajas b WHERE b.activo_id = r.activo_id)
		FROM activos_retiros r WHERE r.id=$1 AND r.empresa_id=$2`, id, empresa).Scan(&r.ActivoID, &r.Fecha, &r.ComprobanteID, &r.VentaID,
		&r.AreaID, &baja)
	if errors.Is(err, pgx.ErrNoRows) {
		return contab.ValidationError{"el retiro no existe"}
	}
	if err != nil {
		return err
	}
	switch {
	case r.VentaID != 0:
		return contab.ValidationError{"el retiro es parte de la venta de una unidad; anule la venta"}
	case r.AreaID != 0:
		return contab.ValidationError{"el retiro es parte de un movimiento de área de la unidad; anule ese movimiento"}
	case baja:
		return contab.ValidationError{"el activo tiene una baja posterior; anúlela primero"}
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(7101, $1)`, empresa); err != nil {
		return err
	}
	if err := sinCalculoDesde(ctx, tx, empresa, r.Fecha, "anular el retiro"); err != nil {
		return err
	}
	var posterior bool
	tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM activos_retiros WHERE activo_id=$1 AND (fecha, id) > ($2, $3))`,
		r.ActivoID, r.Fecha, id).Scan(&posterior)
	if posterior {
		return contab.ValidationError{"solo se puede anular el último retiro del activo"}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM activos_retiros WHERE id=$1 AND empresa_id=$2`, id, empresa); err != nil {
		return err
	}
	if err := s.anularComprobante(ctx, empresa, r.ComprobanteID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// sinCalculoDesde refuses to undo an operation dated in a month already
// computed (its depreciation rests on it).
func sinCalculoDesde(ctx context.Context, tx pgx.Tx, empresa int, fecha time.Time, que string) error {
	var posterior bool
	tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM activos_calculos WHERE empresa_id=$1 AND (anio, mes) >= ($2, $3))`,
		empresa, fecha.Year(), int(fecha.Month())).Scan(&posterior)
	if posterior {
		return contab.ValidationError{fmt.Sprintf("ya se calculó la depreciación de %s o posterior; elimine esos cálculos antes de %s",
			periodo(fecha.Year(), int(fecha.Month())), que)}
	}
	return nil
}

// anularComprobante annuls a voucher that is still valid.
func (s *Service) anularComprobante(ctx context.Context, empresa int, id int64) error {
	if id == 0 {
		return nil
	}
	var estado string
	s.pool.QueryRow(ctx, `SELECT estado FROM comprobantes WHERE id=$1`, id).Scan(&estado)
	if estado != "V" {
		return nil
	}
	return s.contab.Annul(ctx, empresa, id)
}

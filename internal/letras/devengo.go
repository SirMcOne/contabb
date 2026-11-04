package letras

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"contabb/internal/contab"
	"contabb/internal/money"
)

func finDeMes(anio, mes int) time.Time {
	return time.Date(anio, time.Month(mes)+1, 0, 0, 0, 0, 0, time.UTC)
}

// PorDevengar lists the bills whose interest is recognised by the run of
// anio/mes: those due up to the end of the month (earlier ones not yet
// recognised included) with interest pending. Renewed bills recognised
// theirs when renewed.
func (s *Service) PorDevengar(ctx context.Context, empresa, anio, mes int) ([]Letra, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+letraCols+` WHERE l.empresa_id=$1 AND l.vencimiento <= $2 AND l.interes > 0
			AND l.devengo_comprobante_id IS NULL
		ORDER BY l.tipo, l.vencimiento, l.numero`, empresa, finDeMes(anio, mes))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Letra, error) { return scanLetra(r) })
}

// Devengo is a month's interest recognition.
type Devengo struct {
	Anio, Mes     int
	ComprobanteID int64
	Comprobante   string
	Letras        int
	Pagar, Cobrar money.Amount // interest recognised in 67 and in 77
	Creado        time.Time
}

func (s *Service) Devengos(ctx context.Context, empresa, anio int) ([]Devengo, error) {
	rows, err := s.pool.Query(ctx, `SELECT d.anio, d.mes, COALESCE(d.comprobante_id, 0), COALESCE(k.subdiario || '-' || k.numero, ''),
			count(l.id), COALESCE(sum(l.interes) FILTER (WHERE l.tipo = 'pagar'), 0), COALESCE(sum(l.interes) FILTER (WHERE l.tipo = 'cobrar'), 0),
			d.creado
		FROM letras_devengos d LEFT JOIN comprobantes k ON k.id = d.comprobante_id
		LEFT JOIN letras l ON l.empresa_id = d.empresa_id AND l.devengo_anio = d.anio AND l.devengo_mes = d.mes
		WHERE d.empresa_id=$1 AND d.anio=$2 GROUP BY d.anio, d.mes, d.comprobante_id, k.subdiario, k.numero, d.creado ORDER BY d.mes`, empresa, anio)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Devengo, error) {
		var d Devengo
		err := r.Scan(&d.Anio, &d.Mes, &d.ComprobanteID, &d.Comprobante, &d.Letras, &d.Pagar, &d.Cobrar, &d.Creado)
		return d, err
	})
}

// Devengar recognises the interest of the bills listed by PorDevengar in
// one voucher dated at the month's end: payables debit 67 against the
// deferred interest (37), receivables debit the deferred interest (49)
// against 77. A month is run once; undo it with EliminarDevengo.
func (s *Service) Devengar(ctx context.Context, empresa, usuario, anio, mes int) (Devengo, error) {
	d := Devengo{Anio: anio, Mes: mes}
	if mes < 1 || mes > 12 {
		return d, contab.ValidationError{"elija un mes"}
	}
	cfg, err := s.Config(ctx, empresa)
	if err != nil {
		return d, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return d, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(7102, $1)`, empresa); err != nil {
		return d, err
	}
	var hecho, posterior bool
	tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM letras_devengos WHERE empresa_id=$1 AND anio=$2 AND mes=$3),
		EXISTS (SELECT 1 FROM letras_devengos WHERE empresa_id=$1 AND (anio, mes) > ($2, $3))`, empresa, anio, mes).Scan(&hecho, &posterior)
	if hecho {
		return d, contab.ValidationError{fmt.Sprintf("los intereses de %02d/%d ya se devengaron", mes, anio)}
	}
	if posterior {
		return d, contab.ValidationError{"ya se devengó un mes posterior"}
	}
	letras, err := s.PorDevengar(ctx, empresa, anio, mes)
	if err != nil {
		return d, err
	}
	var lines []contab.LineInput
	for _, l := range letras {
		g := "DEVENGO INTERESES LETRA " + l.Numero
		if l.Tipo == Pagar {
			if cfg.CtaGastoInteres == "" || cfg.CtaIntDifPagar == "" {
				return d, contab.ValidationError{"configure las cuentas de gasto por intereses (67) e intereses diferidos (37)"}
			}
			lines = append(lines, caja(cfg.CtaGastoInteres, "", "D", l.Interes, g), cfg.linea(cfg.CtaIntDifPagar, "H", l.Interes, l, g))
			d.Pagar += l.Interes
		} else {
			if cfg.CtaIngresoInteres == "" || cfg.CtaIntDifCobrar == "" {
				return d, contab.ValidationError{"configure las cuentas de intereses diferidos (49) e ingreso por intereses (77)"}
			}
			lines = append(lines, cfg.linea(cfg.CtaIntDifCobrar, "D", l.Interes, l, g), caja(cfg.CtaIngresoInteres, "", "H", l.Interes, g))
			d.Cobrar += l.Interes
		}
	}
	d.Letras = len(letras)
	if _, err := tx.Exec(ctx, `INSERT INTO letras_devengos (empresa_id, anio, mes, usuario_id) VALUES ($1,$2,$3,$4)`,
		empresa, anio, mes, nullUsuario(usuario)); err != nil {
		return d, err
	}
	if len(lines) > 0 {
		if cfg.Subdiario == "" {
			return d, contab.ValidationError{"configure el subdiario de las letras"}
		}
		d.ComprobanteID, err = s.contab.Save(ctx, empresa, usuario, contab.VoucherInput{Subdiario: cfg.Subdiario, Fecha: finDeMes(anio, mes),
			Moneda: "MN", Conversion: contab.ConvVenta, Glosa: fmt.Sprintf("DEVENGO INTERESES DE LETRAS %02d/%d", mes, anio), Lines: lines})
		if err != nil {
			return d, err
		}
	}
	ids := make([]int64, len(letras))
	for i, l := range letras {
		ids[i] = l.ID
	}
	_, err = tx.Exec(ctx, `UPDATE letras_devengos SET comprobante_id=$4 WHERE empresa_id=$1 AND anio=$2 AND mes=$3`,
		empresa, anio, mes, nullID(d.ComprobanteID))
	if err == nil {
		_, err = tx.Exec(ctx, `UPDATE letras SET devengo_anio=$2, devengo_mes=$3, devengo_comprobante_id=$4 WHERE id = ANY($1)`,
			ids, anio, mes, nullID(d.ComprobanteID))
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		if d.ComprobanteID != 0 {
			s.contab.Annul(context.WithoutCancel(ctx), empresa, d.ComprobanteID)
		}
		return d, err
	}
	return d, nil
}

// EliminarDevengo undoes the last month's interest recognition.
func (s *Service) EliminarDevengo(ctx context.Context, empresa, anio, mes int) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(7102, $1)`, empresa); err != nil {
		return err
	}
	var vid int64
	var posterior bool
	err = tx.QueryRow(ctx, `SELECT COALESCE(comprobante_id, 0), EXISTS (SELECT 1 FROM letras_devengos WHERE empresa_id=$1 AND (anio, mes) > ($2, $3))
		FROM letras_devengos WHERE empresa_id=$1 AND anio=$2 AND mes=$3`, empresa, anio, mes).Scan(&vid, &posterior)
	if err == pgx.ErrNoRows {
		return contab.ValidationError{"ese mes no tiene devengo"}
	}
	if err != nil {
		return err
	}
	if posterior {
		return contab.ValidationError{"solo se puede eliminar el último mes devengado"}
	}
	if _, err := tx.Exec(ctx, `UPDATE letras SET devengo_anio=NULL, devengo_mes=NULL, devengo_comprobante_id=NULL
		WHERE empresa_id=$1 AND devengo_anio=$2 AND devengo_mes=$3`, empresa, anio, mes); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM letras_devengos WHERE empresa_id=$1 AND anio=$2 AND mes=$3`, empresa, anio, mes); err != nil {
		return err
	}
	if vid != 0 {
		var estado string
		s.pool.QueryRow(ctx, `SELECT estado FROM comprobantes WHERE id=$1`, vid).Scan(&estado)
		if estado == "V" {
			if err := s.contab.Annul(ctx, empresa, vid); err != nil {
				return err
			}
		}
	}
	return tx.Commit(ctx)
}

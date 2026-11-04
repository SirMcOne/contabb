package activos

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"contabb/internal/contab"
	"contabb/internal/money"
)

// Baja is the retirement of a whole asset by sale or write-off.
type Baja struct {
	Fecha         time.Time
	Tipo          string // Venta or Castigo
	PrecioVenta   money.Amount
	Costo         money.Precise
	DepNIIF       money.Precise // accumulated depreciation removed
	DepTrib       money.Precise
	Glosa         string
	ComprobanteID int64
	VentaID       int64 // part of the sale of a real-estate unit
	ReclasID      int64 // a transfer: part of the reclassification of a unit
}

// CostoNeto is the carrying amount charged to 655 (or the write-off
// account): cost less accumulated depreciation.
func (b Baja) CostoNeto() money.Precise { return b.Costo - b.DepNIIF }

// CostoNetoTributario is the computable cost for income tax.
func (b Baja) CostoNetoTributario() money.Precise { return b.Costo - b.DepTrib }

// Resultado is the gain (positive) or loss of a sale: the price, which the
// sales invoice credits to 756, less the net cost.
func (b Baja) Resultado() money.Precise {
	if b.Tipo != Venta {
		return -b.CostoNeto()
	}
	return money.PreciseFrom(b.PrecioVenta) - b.CostoNeto()
}

// DarDeBaja retires the asset at fecha: it stops depreciating that month,
// and the voucher removes its cost (credit 33/34/31) and accumulated
// depreciation (debit 39) against the net cost account. The sale itself is
// invoiced apart (12x against 756 and IGV).
func (s *Service) DarDeBaja(ctx context.Context, empresa, usuario int, id int64, b Baja) (Baja, error) {
	a, err := s.Activo(ctx, empresa, id)
	if err != nil {
		return b, err
	}
	var errs contab.ValidationError
	if a.Baja != nil {
		return b, contab.ValidationError{"el activo ya fue dado de baja"}
	}
	if b.Tipo != Venta && b.Tipo != Castigo {
		errs = append(errs, "indique si la baja es por venta o por castigo")
	}
	if b.Fecha.IsZero() {
		errs = append(errs, "indique la fecha de la baja")
	} else if b.Fecha.Before(a.FechaAdquisicion) {
		errs = append(errs, "la baja no puede ser anterior a la adquisición")
	}
	if b.Tipo == Castigo {
		b.PrecioVenta = 0
	}
	if b.PrecioVenta < 0 {
		errs = append(errs, "el precio de venta no puede ser negativo")
	}
	cfg, err := s.Config(ctx, empresa)
	if err != nil {
		return b, err
	}
	cuenta := cfg.CtaBajaVenta
	if b.Tipo == Castigo {
		cuenta = cfg.CtaBajaCastigo
	}
	if cfg.Subdiario == "" || cuenta == "" {
		errs = append(errs, "configure el subdiario y las cuentas de bajas de activos fijos")
	}
	if len(errs) > 0 {
		return b, errs
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return b, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(7101, $1)`, empresa); err != nil {
		return b, err
	}
	if err := fechaDeRetiro(ctx, tx, empresa, a, b.Fecha, "la baja"); err != nil {
		return b, err
	}
	b.Costo, b.DepNIIF, b.DepTrib = a.CostoVigente(), a.AcumNIIF, a.AcumTrib
	b.Glosa = strings.TrimSpace(b.Glosa)
	if b.Glosa == "" {
		b.Glosa = strings.ToUpper(map[string]string{Venta: "VENTA ", Castigo: "BAJA "}[b.Tipo] + a.Codigo + " " + a.Descripcion)
	}
	if r := []rune(b.Glosa); len(r) > 60 {
		b.Glosa = string(r[:60])
	}

	costo, dep := b.Costo.Cents(), b.DepNIIF.Cents()
	lines := []contab.LineInput{{Cuenta: a.CtaDepreciacion, DH: "D", Importe: dep, Glosa: a.Codigo},
		{Cuenta: cuenta, CentroCosto: a.CentroCosto, DH: "D", Importe: costo - dep, Glosa: a.Codigo},
		{Cuenta: a.CtaActivo, DH: "H", Importe: costo, Glosa: a.Codigo}}
	var vlines []contab.LineInput
	for _, l := range lines {
		if l.Importe > 0 {
			vlines = append(vlines, l)
		}
	}
	vid, err := s.contab.Save(ctx, empresa, usuario, contab.VoucherInput{Subdiario: cfg.Subdiario, Fecha: b.Fecha, Moneda: "MN",
		Conversion: contab.ConvVenta, Glosa: b.Glosa, Lines: vlines})
	if err != nil {
		return b, err
	}
	b.ComprobanteID = vid
	if _, err := tx.Exec(ctx, `INSERT INTO activos_bajas (activo_id, empresa_id, fecha, tipo, precio_venta, costo, dep_niif, dep_trib,
			glosa, comprobante_id, usuario_id) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
		id, empresa, b.Fecha, b.Tipo, b.PrecioVenta, b.Costo, b.DepNIIF, b.DepTrib, b.Glosa, vid, nullUsuario(usuario)); err != nil {
		s.contab.Annul(ctx, empresa, vid)
		return b, err
	}
	return b, tx.Commit(ctx)
}

// fechaDeRetiro checks that an asset can leave the register, wholly or in
// part, at fecha: no month from fecha's on computed with it, no later
// partial retirement, and its accumulated depreciation up to date (the
// month before computed, when the asset was in use and months are
// computed). que names the operation in the messages.
func fechaDeRetiro(ctx context.Context, tx pgx.Tx, empresa int, a Activo, fecha time.Time, que string) error {
	anio, mes := fecha.Year(), int(fecha.Month())
	var calculado, posterior bool
	tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM activos_depreciacion WHERE activo_id=$1 AND (anio, mes) >= ($2, $3)),
			EXISTS (SELECT 1 FROM activos_retiros WHERE activo_id=$1 AND fecha > $4)`, a.ID, anio, mes, fecha).Scan(&calculado, &posterior)
	if calculado {
		return contab.ValidationError{fmt.Sprintf("la depreciación de %s o posterior ya incluye el activo %s; "+
			"elimine esos cálculos antes de registrar %s", periodo(anio, mes), a.Codigo, que)}
	}
	if posterior {
		return contab.ValidationError{fmt.Sprintf("el activo %s tiene un retiro parcial posterior a %s", a.Codigo, fecha.Format("02/01/2006"))}
	}
	pa, pm := anio, mes-1
	if pm == 0 {
		pa, pm = anio-1, 12
	}
	if Depreciable(Activo{FechaInicioUso: a.FechaInicioUso}, pa, pm) {
		var primero, previo bool
		tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM activos_calculos WHERE empresa_id=$1 AND (anio, mes) <= ($2, $3)),
				EXISTS (SELECT 1 FROM activos_calculos WHERE empresa_id=$1 AND anio=$2 AND mes=$3)`,
			empresa, pa, pm).Scan(&primero, &previo)
		if primero && !previo {
			return contab.ValidationError{fmt.Sprintf("calcule la depreciación de %s antes de registrar %s", periodo(pa, pm), que)}
		}
	}
	return nil
}

// AnularBaja restores a disposed asset and annuls the disposal voucher,
// as long as no later month has been computed without it. A disposal that
// belongs to a unit sale or a reclassification is annulled with them.
func (s *Service) AnularBaja(ctx context.Context, empresa int, id int64) error {
	a, err := s.Activo(ctx, empresa, id)
	if err != nil {
		return err
	}
	if a.Baja == nil {
		return contab.ValidationError{"el activo no tiene baja"}
	}
	if a.Baja.VentaID != 0 {
		return contab.ValidationError{"la baja es parte de la venta de la unidad " + a.Unidad + "; anule la venta"}
	}
	if a.Baja.ReclasID != 0 || a.Baja.Tipo == Transferencia {
		return contab.ValidationError{"la baja es una reclasificación; anúlela desde la unidad"}
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(7101, $1)`, empresa); err != nil {
		return err
	}
	var posterior bool
	tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM activos_calculos WHERE empresa_id=$1 AND (anio, mes) >= ($2, $3))`,
		empresa, a.Baja.Fecha.Year(), int(a.Baja.Fecha.Month())).Scan(&posterior)
	if posterior {
		return contab.ValidationError{fmt.Sprintf("ya se calculó la depreciación de %s o posterior sin este activo; "+
			"elimine esos cálculos antes de anular la baja", periodo(a.Baja.Fecha.Year(), int(a.Baja.Fecha.Month())))}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM activos_bajas WHERE activo_id=$1 AND empresa_id=$2`, id, empresa); err != nil {
		return err
	}
	if a.Baja.ComprobanteID != 0 {
		var estado string
		s.pool.QueryRow(ctx, `SELECT estado FROM comprobantes WHERE id=$1`, a.Baja.ComprobanteID).Scan(&estado)
		if estado == "V" {
			if err := s.contab.Annul(ctx, empresa, a.Baja.ComprobanteID); err != nil {
				return err
			}
		}
	}
	return tx.Commit(ctx)
}

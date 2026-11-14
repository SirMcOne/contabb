package facturacion

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"contabb/internal/contab"
	"contabb/internal/money"
)

// ---- tipo de cambio comercial ----

// TipoCambio is a company's commercial dollar rate of a day (soles per
// dollar): fixed by hand for the day, or SUNAT's with the company's
// margins. The hotel and every till convert with it for the customer; the
// accounts, the sales register and the IGV keep SUNAT's rate.
type TipoCambio struct {
	Fecha         time.Time
	Compra, Venta money.Rate
	Fijado        bool // fixed by hand for the day
}

// ASoles converts dollars to soles at the selling rate: what the customer
// pays in soles for a price in dollars.
func (t TipoCambio) ASoles(usd money.Amount) money.Amount { return usd.Mul(t.Venta) }

// ADolares converts soles to dollars at the buying rate: what the customer
// pays in dollars for a price in soles.
func (t TipoCambio) ADolares(pen money.Amount) money.Amount { return pen.Div(t.Compra) }

// ValorDolares is what dollars handed by the customer are worth in soles:
// the company buys them.
func (t TipoCambio) ValorDolares(usd money.Amount) money.Amount { return usd.Mul(t.Compra) }

// ConMargen moves a rate by a margin in hundredths of a percent (up when
// positive), to three decimals.
func ConMargen(r money.Rate, margen money.Amount) money.Rate {
	v := int64(r) * (10000 + int64(margen)) / 10000
	return money.Rate((v + 500) / 1000 * 1000)
}

// MargenesTC are the company's margins over SUNAT's rate (buying, selling),
// in hundredths of a percent.
func (s *Service) MargenesTC(ctx context.Context, empresa int) (compra, venta money.Amount, err error) {
	err = s.pool.QueryRow(ctx, `SELECT tc_margen_compra, tc_margen_venta FROM empresas WHERE id=$1`, empresa).Scan(&compra, &venta)
	return compra, venta, err
}

func (s *Service) GuardarMargenesTC(ctx context.Context, empresa int, compra, venta money.Amount) error {
	if compra < 0 || venta < 0 || compra > 5000 || venta > 5000 {
		return contab.ValidationError{"los márgenes del tipo de cambio van de 0 % a 50 %"}
	}
	_, err := s.pool.Exec(ctx, `UPDATE empresas SET tc_margen_compra=$2, tc_margen_venta=$3 WHERE id=$1`, empresa, compra, venta)
	return err
}

// TipoCambioComercial is the company's commercial rate of a day.
func (s *Service) TipoCambioComercial(ctx context.Context, empresa int, dia time.Time) (TipoCambio, error) {
	t := TipoCambio{Fecha: dia, Fijado: true}
	err := s.pool.QueryRow(ctx, `SELECT compra, venta FROM tipos_cambio_comercial WHERE empresa_id=$1 AND fecha=$2`, empresa, dia).
		Scan(&t.Compra, &t.Venta)
	if err == nil {
		return t, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return t, err
	}
	mc, mv, err := s.MargenesTC(ctx, empresa)
	if err != nil {
		return t, err
	}
	compra, venta, err := s.TipoCambioSUNAT(ctx, dia)
	if err != nil {
		return t, contab.ValidationError{"no hay tipo de cambio comercial para el " + dia.Format("02/01/2006") + ": fíjelo (" + err.Error() + ")"}
	}
	t.Fijado, t.Compra, t.Venta = false, ConMargen(compra, -mc), ConMargen(venta, mv)
	return t, nil
}

// TiposCambioComerciales lists the rates fixed by hand, the latest first.
func (s *Service) TiposCambioComerciales(ctx context.Context, empresa int) ([]TipoCambio, error) {
	rows, err := s.pool.Query(ctx, `SELECT fecha, compra, venta, true FROM tipos_cambio_comercial WHERE empresa_id=$1 ORDER BY fecha DESC LIMIT 60`,
		empresa)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[TipoCambio])
}

// GuardarTipoCambioComercial fixes the commercial rate of a day.
func (s *Service) GuardarTipoCambioComercial(ctx context.Context, empresa int, t TipoCambio) error {
	switch {
	case t.Fecha.IsZero():
		return contab.ValidationError{"indique la fecha del tipo de cambio"}
	case t.Compra <= 0 || t.Venta <= 0 || t.Compra > t.Venta:
		return contab.ValidationError{"indique la compra y la venta, la compra no mayor que la venta"}
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO tipos_cambio_comercial (empresa_id, fecha, compra, venta) VALUES ($1,$2,$3,$4)
		ON CONFLICT (empresa_id, fecha) DO UPDATE SET compra=EXCLUDED.compra, venta=EXCLUDED.venta`, empresa, t.Fecha, t.Compra, t.Venta)
	return err
}

func (s *Service) EliminarTipoCambioComercial(ctx context.Context, empresa int, dia time.Time) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM tipos_cambio_comercial WHERE empresa_id=$1 AND fecha=$2`, empresa, dia)
	return err
}

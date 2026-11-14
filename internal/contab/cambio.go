package contab

import (
	"context"
	"strings"
	"time"

	"contabb/internal/money"
)

// ---- diferencia de cambio realizada ----

// CuentasDifCambio are a company's accounts of the realized exchange
// difference (gain, loss): its own or, when it sets none, its
// localization's. Both must exist and take postings.
func (s *Service) CuentasDifCambio(ctx context.Context, empresa int) (ganancia, perdida string, err error) {
	if err := s.pool.QueryRow(ctx, `SELECT cta_dif_cambio_ganancia, cta_dif_cambio_perdida FROM empresas WHERE id=$1`, empresa).
		Scan(&ganancia, &perdida); err != nil {
		return "", "", err
	}
	if ganancia == "" || perdida == "" {
		pais, err := s.Pais(ctx, empresa)
		if err != nil {
			return "", "", err
		}
		reglas := pais.Registro()
		if ganancia == "" {
			ganancia = reglas.DifCambioGanancia
		}
		if perdida == "" {
			perdida = reglas.DifCambioPerdida
		}
	}
	for _, c := range []string{ganancia, perdida} {
		var ok bool
		s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM cuentas WHERE empresa_id=$1 AND codigo=$2 AND imputable AND activo)`, empresa, c).Scan(&ok)
		if c == "" || !ok {
			return "", "", ValidationError{"la cuenta de diferencia de cambio " + c + " no existe o no admite movimiento: indíquela en Empresa"}
		}
	}
	return ganancia, perdida, nil
}

// GuardarCuentasDifCambio sets a company's exchange difference accounts
// (empty: its localization's).
func (s *Service) GuardarCuentasDifCambio(ctx context.Context, empresa int, ganancia, perdida string) error {
	ganancia, perdida = strings.TrimSpace(ganancia), strings.TrimSpace(perdida)
	for _, c := range []string{ganancia, perdida} {
		if c == "" {
			continue
		}
		var ok bool
		s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM cuentas WHERE empresa_id=$1 AND codigo=$2 AND imputable AND activo)`, empresa, c).Scan(&ok)
		if !ok {
			return ValidationError{"la cuenta " + c + " no existe o no admite movimiento"}
		}
	}
	_, err := s.pool.Exec(ctx, `UPDATE empresas SET cta_dif_cambio_ganancia=$2, cta_dif_cambio_perdida=$3 WHERE id=$1`, empresa, ganancia, perdida)
	return err
}

// saldoDocumento is what a document still owes in an account, in dollars
// and in soles at the rates it was posted with (positive on the debit
// side), and the currency of the voucher that originated it.
func (s *Service) saldoDocumento(ctx context.Context, empresa int, l LineInput) (us, mn money.Amount, moneda string, err error) {
	err = s.pool.QueryRow(ctx, `SELECT COALESCE(sum(CASE l.dh WHEN 'D' THEN l.importe_us ELSE -l.importe_us END), 0)::text,
			COALESCE(sum(CASE l.dh WHEN 'D' THEN l.importe_mn ELSE -l.importe_mn END), 0)::text,
			COALESCE((SELECT c.moneda FROM comprobante_lineas x JOIN comprobantes c ON c.id = x.comprobante_id
				WHERE x.empresa_id=$1 AND x.cuenta=$2 AND x.anexo_codigo=$3 AND x.tipo_doc=$4 AND x.num_doc=$5 AND c.estado = 'V'
				ORDER BY c.fecha, c.id, x.secuencia LIMIT 1), '')
		FROM comprobante_lineas l JOIN comprobantes c ON c.id = l.comprobante_id
		WHERE l.empresa_id=$1 AND l.cuenta=$2 AND l.anexo_codigo=$3 AND l.tipo_doc=$4 AND l.num_doc=$5 AND c.estado = 'V'`,
		empresa, strings.TrimSpace(l.Cuenta), strings.TrimSpace(l.AnexoCodigo), strings.ToUpper(strings.TrimSpace(l.TipoDoc)),
		strings.TrimSpace(l.NumDoc)).Scan(&us, &mn, &moneda)
	return us, mn, moneda, err
}

// CuadrarCambio settles the realized exchange difference of a voucher in
// dollars that settles documents in dollars (a receipt, a payment): each
// line that cancels part of a document's balance keeps the document's own
// soles (its historic rate; all that is left when it cancels the whole
// balance), the other lines convert at the voucher's rate, and what the
// soles leave unbalanced goes to the exchange difference accounts: a gain
// (credit) or a loss (debit), with no dollars. A voucher in soles, or one
// that settles no document in dollars, is left as it is.
func (s *Service) CuadrarCambio(ctx context.Context, empresa int, in *VoucherInput) error {
	if in.Moneda != "US" {
		return nil
	}
	r := in.TipoCambio
	if in.Conversion == "" || in.Conversion == ConvVenta || in.Conversion == ConvCompra {
		conv := in.Conversion
		if conv == "" {
			conv = ConvVenta
		}
		var err error
		if r, _, err = s.RateFor(ctx, in.Fecha, conv); err != nil {
			return ValidationError{err.Error()}
		}
	}
	var debe, haber money.Amount
	historico := false
	for i := range in.Lines {
		l := &in.Lines[i]
		mn := l.Importe.Mul(r)
		switch {
		case l.MN != 0:
			mn = l.MN
		case l.TipoDoc != "" && l.NumDoc != "" && l.Importe > 0:
			us, mnDoc, moneda, err := s.saldoDocumento(ctx, empresa, *l)
			if err != nil {
				return err
			}
			// only a line against the balance of a document posted in dollars
			cancela := l.DH == "H" && us > 0 && mnDoc > 0 || l.DH == "D" && us < 0 && mnDoc < 0
			if moneda != "US" || !cancela {
				break
			}
			us, mnDoc = abs(us), abs(mnDoc)
			if l.Importe >= us {
				mn = mnDoc
			} else {
				mn = money.Amount((int64(l.Importe)*int64(mnDoc) + int64(us)/2) / int64(us))
			}
			l.MN, historico = mn, true
		}
		if l.DH == "D" {
			debe += mn
		} else {
			haber += mn
		}
	}
	if !historico || debe == haber {
		return nil
	}
	ganancia, perdida, err := s.CuentasDifCambio(ctx, empresa)
	if err != nil {
		return err
	}
	dif := LineInput{Glosa: "DIFERENCIA DE CAMBIO"}
	if debe > haber {
		dif.Cuenta, dif.DH, dif.MN = ganancia, "H", debe-haber
	} else {
		dif.Cuenta, dif.DH, dif.MN = perdida, "D", haber-debe
	}
	in.Lines = append(in.Lines, dif)
	return nil
}

func abs(a money.Amount) money.Amount {
	if a < 0 {
		return -a
	}
	return a
}

// LineaME is the line of money in dollars in a voucher in soles: its soles
// at SUNAT's buying rate of the day and its dollars fixed.
func (s *Service) LineaME(ctx context.Context, fecha time.Time, l LineInput, dolares money.Amount) (LineInput, error) {
	r, _, err := s.RateFor(ctx, fecha, ConvCompra)
	if err != nil {
		return l, ValidationError{err.Error()}
	}
	l.Importe, l.US = dolares.Mul(r), dolares
	return l, nil
}

// CuadrarSoles balances a voucher in soles whose money came in another
// currency (cash in dollars at the commercial rate for a voucher in soles):
// what the debit and credit leave apart goes to the exchange difference
// accounts, a gain (credit) or a loss (debit).
func (s *Service) CuadrarSoles(ctx context.Context, empresa int, in *VoucherInput) error {
	if in.Moneda != "MN" {
		return nil
	}
	var debe, haber money.Amount
	for _, l := range in.Lines {
		if l.DH == "D" {
			debe += l.Importe
		} else {
			haber += l.Importe
		}
	}
	if debe == haber {
		return nil
	}
	ganancia, perdida, err := s.CuentasDifCambio(ctx, empresa)
	if err != nil {
		return err
	}
	dif := LineInput{Glosa: "DIFERENCIA DE CAMBIO"}
	if debe > haber {
		dif.Cuenta, dif.DH, dif.Importe = ganancia, "H", debe-haber
	} else {
		dif.Cuenta, dif.DH, dif.Importe = perdida, "D", haber-debe
	}
	in.Lines = append(in.Lines, dif)
	return nil
}

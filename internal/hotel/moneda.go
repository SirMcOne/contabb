package hotel

import (
	"context"
	"time"

	"contabb/internal/facturacion"
)

// ---- monedas y tipo de cambio ----

// Monedas a plan or a booking can be in.
var Monedas = []string{"PEN", "USD"}

var SimboloMoneda = map[string]string{"PEN": "S/", "USD": "US$"}

// TipoCambio is the company's commercial rate, the one the hotel converts
// with for the guest.
type TipoCambio = facturacion.TipoCambio

// TipoCambioHotel is the commercial rate of a day.
func (s *Service) TipoCambioHotel(ctx context.Context, empresa int, dia time.Time) (TipoCambio, error) {
	return s.fac.TipoCambioComercial(ctx, empresa, dia)
}

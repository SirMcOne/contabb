package letras

import (
	"math"
	"time"

	"contabb/internal/money"
)

// Methods of a schedule.
const (
	Constante = "constante" // equal principal in every bill, interest on the balance
	CuotaFija = "cuota"     // equal bills (French), interest on the balance
)

// Cuota is one bill of a schedule.
type Cuota struct {
	Numero      string
	Vencimiento time.Time
	Dias        int // since the previous due date (or the exchange)
	Principal   money.Amount
	Interes     money.Amount
	Importe     money.Amount
}

// Vencimientos are the due dates of n bills: every dias days from the
// first, or monthly on the first's day (clamped to the end of shorter
// months) when dias is 0.
func Vencimientos(primero time.Time, n, dias int) []time.Time {
	out := make([]time.Time, n)
	for k := range n {
		if dias > 0 {
			out[k] = primero.AddDate(0, 0, k*dias)
			continue
		}
		y, m := primero.Year(), primero.Month()+time.Month(k)
		ultimo := time.Date(y, m+1, 0, 0, 0, 0, 0, time.UTC).Day()
		d := min(primero.Day(), ultimo)
		out[k] = time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	}
	return out
}

// FactorInteres is the interest of a balance over dias at an effective
// annual rate tea (percent, six decimals), on a 360-day year:
// (1 + TEA)^(dias/360) - 1.
func FactorInteres(tea money.Rate, dias int) float64 {
	if tea <= 0 || dias <= 0 {
		return 0
	}
	return math.Pow(1+float64(tea)/1e8, float64(dias)/360) - 1
}

// InteresSobre is the interest of importe over dias at tea, in cents.
func InteresSobre(importe money.Amount, tea money.Rate, dias int) money.Amount {
	return money.Amount(math.Round(float64(importe) * FactorInteres(tea, dias)))
}

// Cronograma splits principal into n bills due on vencimientos (from the
// exchange date fecha), with interest at tea on the outstanding balance.
func Cronograma(fecha time.Time, principal money.Amount, tea money.Rate, metodo string, vencimientos []time.Time) []Cuota {
	n := len(vencimientos)
	if n == 0 {
		return nil
	}
	out := make([]Cuota, n)
	factores := make([]float64, n)
	anterior := fecha
	for k, v := range vencimientos {
		out[k].Vencimiento = v
		out[k].Dias = int(v.Sub(anterior).Hours() / 24)
		factores[k] = FactorInteres(tea, out[k].Dias)
		anterior = v
	}
	// cuota fija: the installment that discounted at the period factors
	// adds up to the principal
	var cuota float64
	if metodo == CuotaFija {
		descuento, suma := 1.0, 0.0
		for _, f := range factores {
			descuento /= 1 + f
			suma += descuento
		}
		cuota = float64(principal) / suma
	}
	saldo := principal
	for k := range out {
		c := &out[k]
		c.Interes = money.Amount(math.Round(float64(saldo) * factores[k]))
		switch {
		case k == n-1:
			c.Principal = saldo
		case metodo == CuotaFija:
			c.Principal = min(max(money.Amount(math.Round(cuota))-c.Interes, 0), saldo)
		default:
			c.Principal = principal / money.Amount(n)
		}
		c.Importe = c.Principal + c.Interes
		saldo -= c.Principal
	}
	return out
}

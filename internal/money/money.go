// Package money represents amounts as exact integer cents and exchange
// rates as integer millionths, so accounting totals never drift.
package money

import (
	"database/sql/driver"
	"fmt"
	"strconv"
	"strings"
)

// Amount is a monetary value in cents.
type Amount int64

// Rate is an exchange rate in millionths (3.512500 -> 3512500).
type Rate int64

const rateScale = 1_000_000

// ParseAmount accepts "1234.5", "1,234.50" or "-12".
func ParseAmount(s string) (Amount, error) {
	v, err := parseFixed(s, 2)
	return Amount(v), err
}

// ParseRate accepts up to six decimals.
func ParseRate(s string) (Rate, error) {
	v, err := parseFixed(s, 6)
	return Rate(v), err
}

func parseFixed(s string, decimals int) (int64, error) {
	s = strings.TrimSpace(strings.ReplaceAll(s, ",", ""))
	if s == "" {
		return 0, nil
	}
	neg := false
	switch s[0] {
	case '-':
		neg, s = true, s[1:]
	case '+':
		s = s[1:]
	}
	whole, frac, _ := strings.Cut(s, ".")
	if whole == "" {
		whole = "0"
	}
	if len(frac) > decimals {
		return 0, fmt.Errorf("%q tiene más de %d decimales", s, decimals)
	}
	frac += strings.Repeat("0", decimals-len(frac))
	w, err := strconv.ParseInt(whole, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("número inválido %q", s)
	}
	f, err := strconv.ParseInt(frac, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("número inválido %q", s)
	}
	scale := int64(1)
	for range decimals {
		scale *= 10
	}
	v := w*scale + f
	if neg {
		v = -v
	}
	return v, nil
}

func formatFixed(v int64, decimals int, thousands bool) string {
	neg := v < 0
	if neg {
		v = -v
	}
	scale := int64(1)
	for range decimals {
		scale *= 10
	}
	whole := strconv.FormatInt(v/scale, 10)
	if thousands {
		var b strings.Builder
		for i, c := range whole {
			if i > 0 && (len(whole)-i)%3 == 0 {
				b.WriteByte(',')
			}
			b.WriteRune(c)
		}
		whole = b.String()
	}
	out := whole
	if decimals > 0 {
		out += "." + fmt.Sprintf("%0*d", decimals, v%scale)
	}
	if neg {
		out = "-" + out
	}
	return out
}

// String renders plain "1234.50", suitable for SQL and inputs.
func (a Amount) String() string { return formatFixed(int64(a), 2, false) }

// Display renders "1,234.50" for reports.
func (a Amount) Display() string { return formatFixed(int64(a), 2, true) }

func (r Rate) String() string { return formatFixed(int64(r), 6, false) }

// Display trims trailing zeros but keeps at least three decimals.
func (r Rate) Display() string {
	s := r.String()
	for strings.HasSuffix(s, "0") && len(s)-strings.Index(s, ".") > 4 {
		s = s[:len(s)-1]
	}
	return s
}

// roundDiv divides with half-away-from-zero rounding.
func roundDiv(n, d int64) int64 {
	if d < 0 {
		n, d = -n, -d
	}
	if n >= 0 {
		return (n + d/2) / d
	}
	return -((-n + d/2) / d)
}

// Mul converts a foreign amount to local currency: a * r.
func (a Amount) Mul(r Rate) Amount { return Amount(roundDiv(int64(a)*int64(r), rateScale)) }

// Div converts a local amount to foreign currency: a / r.
func (a Amount) Div(r Rate) Amount {
	if r == 0 {
		return 0
	}
	return Amount(roundDiv(int64(a)*rateScale, int64(r)))
}

// Scan reads NUMERIC columns, which pgx delivers as text when the target
// implements sql.Scanner.
func (a *Amount) Scan(src any) error {
	v, err := scanFixed(src, 2)
	*a = Amount(v)
	return err
}

func (a Amount) Value() (driver.Value, error) { return a.String(), nil }

func (r *Rate) Scan(src any) error {
	v, err := scanFixed(src, 6)
	*r = Rate(v)
	return err
}

func (r Rate) Value() (driver.Value, error) { return r.String(), nil }

func scanFixed(src any, decimals int) (int64, error) {
	switch v := src.(type) {
	case nil:
		return 0, nil
	case string:
		return parseFixed(v, decimals)
	case []byte:
		return parseFixed(string(v), decimals)
	case int64:
		return parseFixed(strconv.FormatInt(v, 10), decimals)
	case float64:
		return parseFixed(strconv.FormatFloat(v, 'f', decimals, 64), decimals)
	}
	return 0, fmt.Errorf("money: tipo no soportado %T", src)
}

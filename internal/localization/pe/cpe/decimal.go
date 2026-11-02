package cpe

import (
	"fmt"
	"math/big"
	"strings"
)

// Amounts travel as decimal strings ("1305.05", "0.1234567890"); the
// arithmetic uses exact rationals and rounds half away from zero.

func parse(s string) (*big.Rat, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return new(big.Rat), nil
	}
	r, ok := new(big.Rat).SetString(s)
	if !ok || strings.ContainsAny(s, "/eE") {
		return nil, fmt.Errorf("número inválido %q", s)
	}
	return r, nil
}

func mustParse(s string) *big.Rat {
	r, err := parse(s)
	if err != nil {
		panic(err)
	}
	return r
}

func add(a, b *big.Rat) *big.Rat { return new(big.Rat).Add(a, b) }
func sub(a, b *big.Rat) *big.Rat { return new(big.Rat).Sub(a, b) }
func mul(a, b *big.Rat) *big.Rat { return new(big.Rat).Mul(a, b) }
func quo(a, b *big.Rat) *big.Rat { return new(big.Rat).Quo(a, b) }

// round rounds to dec decimals, half away from zero.
func round(r *big.Rat, dec int) *big.Rat {
	scale := new(big.Rat).SetInt(new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(dec)), nil))
	x := mul(r, scale)
	num, den := new(big.Int).Set(x.Num()), x.Denom()
	neg := num.Sign() < 0
	num.Abs(num)
	q, m := new(big.Int).QuoRem(num, den, new(big.Int))
	if new(big.Int).Mul(m, big.NewInt(2)).Cmp(den) >= 0 {
		q.Add(q, big.NewInt(1))
	}
	if neg {
		q.Neg(q)
	}
	return quo(new(big.Rat).SetInt(q), scale)
}

// format writes r rounded to dec decimals.
func format(r *big.Rat, dec int) string { return round(r, dec).FloatString(dec) }

// pct returns p/100.
func pct(p string) *big.Rat { return quo(mustParse(p), big.NewRat(100, 1)) }

package money

import "testing"

func TestParseAndFormat(t *testing.T) {
	cases := map[string]string{
		"1234.5":    "1234.50",
		"1,234.56":  "1234.56",
		"-0.05":     "-0.05",
		"":          "0.00",
		".7":        "0.70",
		"100":       "100.00",
		"+3.10":     "3.10",
		"999999.99": "999999.99",
	}
	for in, want := range cases {
		a, err := ParseAmount(in)
		if err != nil {
			t.Fatalf("%q: %v", in, err)
		}
		if a.String() != want {
			t.Errorf("%q => %s, want %s", in, a, want)
		}
	}
	if _, err := ParseAmount("1.234"); err == nil {
		t.Error("expected error for three decimals")
	}
	if got := Amount(123456789).Display(); got != "1,234,567.89" {
		t.Errorf("Display = %s", got)
	}
	if got := Amount(-100).Display(); got != "-1.00" {
		t.Errorf("Display negative = %s", got)
	}
}

func TestConversion(t *testing.T) {
	r, _ := ParseRate("3.512")
	usd, _ := ParseAmount("100.00")
	if got := usd.Mul(r); got.String() != "351.20" {
		t.Errorf("Mul = %s", got)
	}
	pen, _ := ParseAmount("351.25")
	if got := pen.Div(r); got.String() != "100.01" {
		t.Errorf("Div = %s", got)
	}
	// half away from zero
	r2, _ := ParseRate("0.5")
	if got := Amount(1).Mul(r2); got != 1 {
		t.Errorf("rounding = %d", got)
	}
	if got := Amount(-1).Mul(r2); got != -1 {
		t.Errorf("negative rounding = %d", got)
	}
	if got := r.Display(); got != "3.512" {
		t.Errorf("Rate.Display = %s", got)
	}
}

func TestScan(t *testing.T) {
	var a Amount
	if err := a.Scan("12.30"); err != nil || a != 1230 {
		t.Fatalf("scan string: %v %d", err, a)
	}
	var r Rate
	if err := r.Scan([]byte("3.260000")); err != nil || r != 3260000 {
		t.Fatalf("scan bytes: %v %d", err, r)
	}
}

func TestPrecise(t *testing.T) {
	p, err := ParsePrecise("1,234.56785")
	if err == nil {
		t.Errorf("cinco decimales aceptados: %v", p)
	}
	p, _ = ParsePrecise("1234.5678")
	if p.String() != "1234.5678" || p.Cents().String() != "1234.57" || p.Display() != "1,234.57" {
		t.Errorf("Precise = %s %s %s", p, p.Cents(), p.Display())
	}
	if n := Precise(-12345).Cents(); n != -123 {
		t.Errorf("Cents negativo = %d", n)
	}
	if PreciseFrom(Amount(150)) != 15000 {
		t.Error("PreciseFrom")
	}
	// 10,000.0000 * 20% / 12 = 166.6667
	if got := Precise(100_000_000).MulDiv(2000, 120_000); got != 1_666_667 {
		t.Errorf("MulDiv = %s", got)
	}
	if got := Precise(9_000_000_000_000_000).MulDiv(1000, 1000); got != 9_000_000_000_000_000 {
		t.Errorf("MulDiv sin desborde = %s", got)
	}
}

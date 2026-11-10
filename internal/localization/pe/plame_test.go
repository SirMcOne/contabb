package pe

import (
	"strings"
	"testing"

	"contabb/internal/money"
)

func TestPlame(t *testing.T) {
	a := func(s string) money.Amount { x, _ := money.ParseAmount(s); return x }
	files := PlameArchivos("20101710913", 2026, 11, []PlameTrabajador{{TipoDoc: "01", NumeroDoc: "45678912", HorasOrdinarias: 184,
		HorasExtra: a("3.5"), Suspensiones: map[string]int{"23": 5, "07": 2},
		Conceptos: []PlameConcepto{{"0121", a("1150"), a("1150")}, {"0607", a("185.27"), a("185.27")}, {"0804", a("128.26"), a("128.26")},
			{"0605", 0, a("10")}}}})
	if got := string(files["0601202611"+"20101710913.jor"]); got != "01|45678912|184|0|3|30|\r\n" {
		t.Errorf(".jor: %q", got)
	}
	if got := string(files["060120261120101710913.snl"]); got != "01|45678912|07|2|\r\n01|45678912|23|5|\r\n" {
		t.Errorf(".snl: %q", got)
	}
	if got := string(files["060120261120101710913.rem"]); got != "01|45678912|0121|1150.00|1150.00|\r\n01|45678912|0605|0.00|10.00|\r\n" {
		t.Errorf(".rem (ONP and EsSalud left to the PDT): %q", got)
	}

	txt, fuera := AFPnet([]AFPnetFila{{CUSPP: "584930rntre1", TipoDoc: "01", NumeroDoc: "45678912", ApPaterno: "Ñahui", ApMaterno: "Torres",
		Nombres: "Rosa Elena", Vigente: true, Inicia: true, Remuneracion: a("2923"), AFP: "24"},
		{TipoDoc: "26", NumeroDoc: "X1"}})
	linea := strings.TrimSuffix(string(txt), "\r\n")
	if len(linea) != 141 || !strings.HasPrefix(linea, "00001584930RNTRE10") || linea[98:102] != "SSN " || linea[102:111] != "000292300" ||
		linea[138:141] != "NRI" || linea[38] != 0xD1 {
		t.Errorf("AFPnet line (%d): %q", len(linea), linea)
	}
	if len(fuera) != 1 || fuera[0] != "X1" {
		t.Errorf("left out: %v", fuera)
	}
}

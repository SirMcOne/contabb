package see

import (
	"fmt"
	"strings"
)

var unidades = []string{"", "UNO", "DOS", "TRES", "CUATRO", "CINCO", "SEIS", "SIETE", "OCHO", "NUEVE", "DIEZ", "ONCE", "DOCE",
	"TRECE", "CATORCE", "QUINCE", "DIECISEIS", "DIECISIETE", "DIECIOCHO", "DIECINUEVE", "VEINTE", "VEINTIUNO", "VEINTIDOS",
	"VEINTITRES", "VEINTICUATRO", "VEINTICINCO", "VEINTISEIS", "VEINTISIETE", "VEINTIOCHO", "VEINTINUEVE"}
var decenas = []string{"", "", "", "TREINTA", "CUARENTA", "CINCUENTA", "SESENTA", "SETENTA", "OCHENTA", "NOVENTA"}
var centenas = []string{"", "CIENTO", "DOSCIENTOS", "TRESCIENTOS", "CUATROCIENTOS", "QUINIENTOS", "SEISCIENTOS", "SETECIENTOS",
	"OCHOCIENTOS", "NOVECIENTOS"}

func menorMil(n int64) string {
	if n == 100 {
		return "CIEN"
	}
	var p []string
	if c := n / 100; c > 0 {
		p = append(p, centenas[c])
	}
	r := n % 100
	switch {
	case r == 0:
	case r < 30:
		p = append(p, unidades[r])
	default:
		d := decenas[r/10]
		if u := r % 10; u > 0 {
			d += " Y " + unidades[u]
		}
		p = append(p, d)
	}
	return strings.Join(p, " ")
}

func entero(n int64) string {
	if n == 0 {
		return "CERO"
	}
	var p []string
	if m := n / 1_000_000; m > 0 {
		if m == 1 {
			p = append(p, "UN MILLON")
		} else {
			p = append(p, strings.Replace(entero(m), "UNO", "UN", -1)+" MILLONES")
		}
		n %= 1_000_000
	}
	if k := n / 1000; k > 0 {
		if k == 1 {
			p = append(p, "MIL")
		} else {
			s := menorMil(k)
			if strings.HasSuffix(s, "UNO") { // veintiún mil, treinta y un mil
				s = strings.TrimSuffix(s, "UNO") + "UN"
			}
			p = append(p, s+" MIL")
		}
		n %= 1000
	}
	if n > 0 {
		p = append(p, menorMil(n))
	}
	return strings.Join(strings.Fields(strings.Join(p, " ")), " ")
}

var nombreMoneda = map[string]string{"PEN": "SOLES", "USD": "DOLARES AMERICANOS", "EUR": "EUROS", "GBP": "LIBRAS ESTERLINAS"}

// Letras writes an amount the way vouchers show it:
// "MIL DOSCIENTOS SESENTA CON 00/100 SOLES".
func Letras(monto, moneda string) string {
	var e, c int64
	fmt.Sscanf(monto, "%d.%d", &e, &c)
	return fmt.Sprintf("%s CON %02d/100 %s", entero(e), c, nombreMoneda[moneda])
}

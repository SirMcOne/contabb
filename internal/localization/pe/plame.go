package pe

import (
	"fmt"
	"sort"
	"strings"

	"contabb/internal/money"
)

// PLAME (PDT 601) import files, Anexo 3 of the electronic payroll:
// 0601AAAAMMRUC.jor (hours worked), .snl (days not worked by kind of
// suspension, table 21) and .rem (pay, deductions and contributions by
// concept of table 22). Fields separated and ended by "|".

// PlameConcepto is a concept of a worker's month: accrued and paid.
type PlameConcepto struct {
	Codigo            string
	Devengado, Pagado money.Amount
}

// PlameTrabajador is what the PLAME needs of a worker's month.
type PlameTrabajador struct {
	TipoDoc, NumeroDoc string
	HorasOrdinarias    int
	HorasExtra         money.Amount // hours with 2 decimals
	Suspensiones       map[string]int
	Conceptos          []PlameConcepto
}

// Concepts the PDT calculates itself and must not be imported.
var plameExcluidos = map[string]bool{"0603": true, "0604": true, "0607": true, "0610": true, "0612": true, "0616": true, "0802": true,
	"0804": true, "0806": true, "0808": true}

// PlameArchivos builds the PLAME files of an employer's month; files
// without lines are left out.
func PlameArchivos(ruc string, anio, mes int, ts []PlameTrabajador) map[string][]byte {
	var jor, snl, rem strings.Builder
	for _, t := range ts {
		minExtra := int(t.HorasExtra) * 60 / 100
		jor.WriteString(linea(t.TipoDoc, t.NumeroDoc, fmt.Sprint(t.HorasOrdinarias), "0", fmt.Sprint(minExtra/60), fmt.Sprint(minExtra%60)))
		var tipos []string
		for k, n := range t.Suspensiones {
			if n > 0 {
				tipos = append(tipos, k)
			}
		}
		sort.Strings(tipos)
		for _, k := range tipos {
			snl.WriteString(linea(t.TipoDoc, t.NumeroDoc, k, fmt.Sprint(t.Suspensiones[k])))
		}
		for _, c := range t.Conceptos {
			if plameExcluidos[c.Codigo] || strings.HasSuffix(c.Codigo, "00") {
				continue
			}
			rem.WriteString(linea(t.TipoDoc, t.NumeroDoc, c.Codigo, c.Devengado.String(), c.Pagado.String()))
		}
	}
	base := fmt.Sprintf("0601%04d%02d%s", anio, mes, ruc)
	out := map[string][]byte{}
	for ext, b := range map[string]*strings.Builder{".jor": &jor, ".snl": &snl, ".rem": &rem} {
		if b.Len() > 0 {
			out[base+ext] = ansi(b.String())
		}
	}
	return out
}

// AFPnetFila is a worker's line of the AFPnet contribution file.
type AFPnetFila struct {
	CUSPP, TipoDoc, NumeroDoc     string
	ApPaterno, ApMaterno, Nombres string
	Vigente, Inicia, Cesa         bool
	Excepcion                     string // blank, or L, U, J, I, P, O
	Remuneracion                  money.Amount
	AFP                           string // table 11 code
}

var afpnetFondos = map[string]string{"21": "IN", "22": "HO", "23": "PR", "24": "RI", "25": "HA"}
var afpnetDocs = map[string]string{"01": "0", "04": "1", "07": "4", "23": "6", "22": "7", "24": "8", "09": "9"}

// AFPnet builds the fixed-width text file AFPnet takes to declare the
// month's contributions (one line of 141 characters per worker, amounts
// without a decimal point). Workers whose document AFPnet cannot hold in
// one character are left out and named in the second result.
func AFPnet(filas []AFPnetFila) ([]byte, []string) {
	var b strings.Builder
	var fuera []string
	sn := map[bool]string{true: "S", false: "N"}
	campo := func(s string, n int) string {
		r := []rune(strings.ToUpper(strings.TrimSpace(s)))
		if len(r) > n {
			r = r[:n]
		}
		return string(r) + strings.Repeat(" ", n-len(r))
	}
	importe := func(a money.Amount) string { return fmt.Sprintf("%09d", max(int64(a), 0)) }
	seq := 0
	for _, f := range filas {
		doc, ok := afpnetDocs[f.TipoDoc]
		if !ok {
			fuera = append(fuera, f.NumeroDoc)
			continue
		}
		seq++
		exc := f.Excepcion
		if exc == "" {
			exc = " "
		}
		b.WriteString(fmt.Sprintf("%05d", seq) + campo(f.CUSPP, 12) + doc + campo(f.NumeroDoc, 20) + campo(f.ApPaterno, 20) +
			campo(f.ApMaterno, 20) + campo(f.Nombres, 20) + sn[f.Vigente] + sn[f.Inicia] + sn[f.Cesa] + exc[:1] +
			importe(f.Remuneracion) + importe(0) + importe(0) + importe(0) + "N" + campo(afpnetFondos[f.AFP], 2) + "\r\n")
	}
	return ansi(b.String()), fuera
}

package pe

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"contabb/internal/money"
)

// Libro codes of the inventory books.
const (
	LibroKardexFisico     = "120100" // 12.1, physical units
	LibroKardexValorizado = "130100" // 13.1, permanent valued inventory
)

// MetodoPLE are the valuation methods of SUNAT table 14.
var MetodoPLE = map[string]string{"promedio": "1", "peps": "2"}

// unidadesPLE map UN/ECE unit codes to SUNAT table 6.
var unidadesPLE = map[string]string{
	"KGM": "01", "LBR": "02", "TNE": "04", "GRM": "06", "NIU": "07", "C62": "07", "LTR": "08", "GLL": "09",
	"BLL": "10", "CA": "11", "BX": "12", "MIL": "13", "MTQ": "14", "MTR": "15",
}

// UnidadPLE is the table 6 code of a unit of measure; 99 for the others.
func UnidadPLE(u string) string {
	if c, ok := unidadesPLE[strings.ToUpper(u)]; ok {
		return c
	}
	return "99"
}

// LineaKardex is one line of the inventory books: a movement, or the
// opening balance of a good in the month.
type LineaKardex struct {
	CUO, Correlativo    string
	Establecimiento     string
	TipoExistencia      string // table 5
	Codigo, CodigoSunat string // the company's code, and the UNSPSC one if any
	Fecha               time.Time
	DocTipo, Serie      string // table 10
	Numero              string
	Operacion           string // table 12
	Descripcion, Unidad string // Unidad: UN/ECE code
	Metodo              string // promedio or peps
	EntradaCantidad     float64
	EntradaUnitario     float64
	EntradaTotal        money.Amount
	SalidaCantidad      float64
	SalidaUnitario      float64
	SalidaTotal         money.Amount
	SaldoCantidad       float64
	SaldoUnitario       float64
	SaldoTotal          money.Amount
}

func dec(f float64) string { return strconv.FormatFloat(f, 'f', 2, 64) }

func campos(l LineaKardex, anio, mes int) []string {
	catalogo, codigo := "", ""
	if l.CodigoSunat != "" {
		catalogo, codigo = "1", l.CodigoSunat // UNSPSC
	}
	serie, numero := clean(l.Serie), clean(l.Numero)
	if serie == "" {
		serie = "0"
	}
	if numero == "" {
		numero = "0"
	}
	tipo := l.TipoExistencia
	if tipo == "" {
		tipo = "01"
	}
	return []string{fmt.Sprintf("%04d%02d00", anio, mes), clean(l.CUO), clean(l.Correlativo), l.Establecimiento, "9", tipo,
		clean(l.Codigo), catalogo, codigo, fecha(l.Fecha), l.DocTipo, serie, numero, l.Operacion, clean(l.Descripcion)}
}

// Kardex121 writes the physical-units inventory book (12.1) of a month.
func Kardex121(anio, mes int, lineas []LineaKardex) string {
	var b strings.Builder
	for _, l := range lineas {
		f := campos(l, anio, mes)
		f = append(f, UnidadPLE(l.Unidad), dec(l.EntradaCantidad), dec(l.SalidaCantidad), "1")
		b.WriteString(join(f))
	}
	return b.String()
}

// Kardex131 writes the valued permanent inventory book (13.1) of a month.
func Kardex131(anio, mes int, lineas []LineaKardex) string {
	var b strings.Builder
	for _, l := range lineas {
		f := campos(l, anio, mes)
		f = append(f, UnidadPLE(l.Unidad), MetodoPLE[l.Metodo],
			dec(l.EntradaCantidad), dec(l.EntradaUnitario), importe(l.EntradaTotal),
			dec(l.SalidaCantidad), dec(l.SalidaUnitario), importe(l.SalidaTotal),
			dec(l.SaldoCantidad), dec(l.SaldoUnitario), importe(l.SaldoTotal), "1")
		b.WriteString(join(f))
	}
	return b.String()
}

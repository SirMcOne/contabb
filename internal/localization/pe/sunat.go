// Package pe is the Peruvian localization: SUNAT rules shared by the
// registers and their electronic books (RUC, code tables, PLE and SIRE
// layouts), the PCGE worksheet and the starting tables of a company.
package pe

import "strings"

// ValidRUC checks SUNAT's modulo-11 check digit.
func ValidRUC(s string) bool {
	if len(s) != 11 || strings.Trim(s, "0123456789") != "" {
		return false
	}
	weights := []int{5, 4, 3, 2, 7, 6, 5, 4, 3, 2}
	sum := 0
	for i, w := range weights {
		sum += int(s[i]-'0') * w
	}
	d := 11 - sum%11
	switch d {
	case 10:
		d = 0
	case 11:
		d = 1
	}
	return int(s[10]-'0') == d
}

// DocIdentidadTipo infers SUNAT table 2 from the number: 6 RUC, 1 DNI,
// 0 anything else (tax documents of non-residents, unidentified clients).
func DocIdentidadTipo(doc string) string {
	switch {
	case ValidRUC(doc):
		return "6"
	case len(doc) == 8 && strings.Trim(doc, "0123456789") == "":
		return "1"
	}
	return "0"
}

// TipoComprobante returns the SUNAT table 10 code stored for a document
// type, or "00" (otros) when it has none.
func TipoComprobante(codigoFiscal string) string {
	if EsCodigoComprobante(codigoFiscal) {
		return codigoFiscal
	}
	return "00"
}

// EsCodigoComprobante reports whether s looks like a table 10 code.
func EsCodigoComprobante(s string) bool {
	return len(s) == 2 && strings.Trim(s, "0123456789") == ""
}

// EsNotaCredito reports whether the SUNAT document type reduces the
// register (credit notes are reported with negative amounts).
func EsNotaCredito(tipoSunat string) bool {
	return tipoSunat == "07" || tipoSunat == "87" || tipoSunat == "97"
}

// Moneda converts contabb's currency codes to ISO 4217 (SUNAT table 4).
func Moneda(m string) string {
	if m == "US" {
		return "USD"
	}
	return "PEN"
}

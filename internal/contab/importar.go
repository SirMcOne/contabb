package contab

import (
	"bytes"
	"encoding/csv"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// Importing records from a spreadsheet (CSV or .xlsx): the first row names
// the columns (case, accents and spaces do not matter) and every row is
// checked before anything is saved, so a file with errors changes nothing.

// ErrorFila names what is wrong in a row of an imported file.
type ErrorFila struct {
	Fila      int // as the spreadsheet numbers it (the header is row 1)
	Documento string
	Errores   []string
}

// Columna normalises a header: lower case, no accents, words joined by _.
func Columna(s string) string {
	var b strings.Builder
	for _, r := range norm.NFD.String(strings.ToLower(strings.TrimSpace(s))) {
		switch {
		case unicode.Is(unicode.Mn, r):
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
		default:
			if b.Len() > 0 && !strings.HasSuffix(b.String(), "_") {
				b.WriteByte('_')
			}
		}
	}
	return strings.TrimSuffix(b.String(), "_")
}

// TablaImportada turns rows into one map per non-empty data row, keyed by
// normalised column (renamed by alias), with the header found among the
// first rows by the clave column. It also returns the spreadsheet number
// of each row, and false when no header has that column.
func TablaImportada(filas [][]string, clave string, alias map[string]string) ([]map[string]string, []int, bool) {
	nombre := func(c string) string {
		n := Columna(c)
		if a, ok := alias[n]; ok {
			return a
		}
		return n
	}
	cab := -1
	for i := 0; i < len(filas) && i < 10 && cab < 0; i++ {
		for _, c := range filas[i] {
			if nombre(c) == clave {
				cab = i
			}
		}
	}
	if cab < 0 {
		return nil, nil, false
	}
	var nombres []string
	for _, c := range filas[cab] {
		nombres = append(nombres, nombre(c))
	}
	var out []map[string]string
	var numeros []int
	for i := cab + 1; i < len(filas); i++ {
		m := map[string]string{}
		vacia := true
		for j, v := range filas[i] {
			if j < len(nombres) && nombres[j] != "" {
				v = strings.TrimSpace(v)
				m[nombres[j]] = v
				vacia = vacia && v == ""
			}
		}
		if !vacia {
			out = append(out, m)
			numeros = append(numeros, i+1)
		}
	}
	return out, numeros, true
}

// NumeroImportado normalises a number written "2800", "2,800.50",
// "2800,50" or "2.800,50" to "2800.50"; it does not check the result.
func NumeroImportado(v string) string {
	v = strings.ReplaceAll(strings.TrimSpace(v), " ", "")
	coma, punto := strings.LastIndex(v, ","), strings.LastIndex(v, ".")
	switch {
	case coma >= 0 && punto >= 0 && coma > punto:
		v = strings.ReplaceAll(strings.ReplaceAll(v, ".", ""), ",", ".")
	case coma >= 0 && punto >= 0:
		v = strings.ReplaceAll(v, ",", "")
	case coma >= 0 && len(v)-coma-1 <= 2:
		v = strings.Replace(v, ",", ".", 1)
	case coma >= 0:
		v = strings.ReplaceAll(v, ",", "")
	}
	return v
}

// SiNo reads a yes/no cell; an empty one is def.
func SiNo(v string, def bool) bool {
	switch strings.ToUpper(Columna(v)) {
	case "":
		return def
	case "S", "SI", "1", "X", "TRUE", "VERDADERO", "Y", "YES":
		return true
	}
	return false
}

// HojaCSV writes rows as a CSV that Excel opens in Spanish: semicolons and
// a byte order mark for the accents.
func HojaCSV(filas [][]string) []byte {
	var b bytes.Buffer
	b.WriteString(string(rune(0xFEFF)))
	w := csv.NewWriter(&b)
	w.Comma = ';'
	w.WriteAll(filas)
	return b.Bytes()
}

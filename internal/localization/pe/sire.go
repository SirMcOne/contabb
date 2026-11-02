package pe

import (
	"archive/zip"
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"

	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/unicode/norm"

	"contabb/internal/money"
)

// SireDoc is one document of a SUNAT SIRE proposal (RVIE or RCE).
type SireDoc struct {
	Linea        int
	Tipo         string // table 10
	Serie        string
	Numero       string
	DocIdentidad string
	RazonSocial  string
	Base, IGV    money.Amount
	Total        money.Amount
}

// Key identifies a document across SUNAT and contabb.
func Key(tipo, serie, numero, doc string) string {
	n := strings.TrimLeft(strings.TrimSpace(numero), "0")
	if n == "" {
		n = "0"
	}
	return strings.Join([]string{strings.TrimSpace(tipo), strings.ToUpper(strings.TrimSpace(serie)), n, strings.TrimSpace(doc)}, "|")
}

func (d SireDoc) Key(conDocumento bool) string {
	doc := ""
	if conDocumento {
		doc = d.DocIdentidad
	}
	return Key(d.Tipo, d.Serie, d.Numero, doc)
}

// normalize lower-cases a header and strips accents and punctuation so
// columns can be matched by meaning across SUNAT's format revisions.
func normalize(s string) string {
	s = norm.NFD.String(strings.ToLower(s))
	var b strings.Builder
	space := false
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			space = false
		case r < 0x300 || r > 0x36f: // not a combining accent
			if !space && b.Len() > 0 {
				b.WriteByte(' ')
				space = true
			}
		}
	}
	return strings.TrimSpace(b.String())
}

type column struct {
	name    string
	include []string
	exclude []string
	last    bool // take the last matching header instead of the first
}

// Columns located by keywords; the first header that matches wins.
var sireColumns = []column{
	{"tipo", []string{"tipo cp"}, []string{"modificado", "mod"}, false},
	{"serie", []string{"serie"}, []string{"modificado", "mod"}, false},
	{"numero", []string{"nro cp"}, []string{"modificado", "mod", "final"}, false},
	{"doc", []string{"nro doc identidad"}, nil, false},
	// the RVIE starts with the taxpayer's own name; the counterpart comes later
	{"razon", []string{"razon social"}, nil, true},
	{"base", []string{"bi grava"}, []string{"dscto", "ivap", "dng", "dgng"}, false},
	{"igv", []string{"igv"}, []string{"dscto", "dng", "dgng"}, false},
	{"total", []string{"total cp"}, nil, false},
}

// ParsePropuesta reads the proposal downloaded from SUNAT, either the .txt
// or the .zip that contains it. Fields are separated by "|" and the first
// line names the columns.
func ParsePropuesta(data []byte) ([]SireDoc, error) {
	if bytes.HasPrefix(data, []byte("PK")) {
		zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			return nil, fmt.Errorf("zip inválido: %w", err)
		}
		var found []byte
		for _, f := range zr.File {
			if strings.HasSuffix(strings.ToLower(f.Name), ".txt") {
				rc, err := f.Open()
				if err != nil {
					return nil, err
				}
				found, err = io.ReadAll(io.LimitReader(rc, 64<<20))
				rc.Close()
				if err != nil {
					return nil, err
				}
				break
			}
		}
		if found == nil {
			return nil, errors.New("el zip no contiene un archivo .txt")
		}
		data = found
	}
	if !isUTF8(data) {
		if dec, err := charmap.Windows1252.NewDecoder().Bytes(data); err == nil {
			data = dec
		}
	}
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	if !sc.Scan() {
		return nil, errors.New("el archivo está vacío")
	}
	header := strings.Split(strings.TrimPrefix(sc.Text(), "\ufeff"), "|")
	idx := map[string]int{}
	for _, c := range sireColumns {
		for i, h := range header {
			n := normalize(h)
			if !containsAll(n, c.include) || containsAny(n, c.exclude) {
				continue
			}
			if _, used := idx[c.name]; !used || c.last {
				idx[c.name] = i
			}
		}
	}
	for _, need := range []string{"tipo", "serie", "numero", "total"} {
		if _, ok := idx[need]; !ok {
			return nil, fmt.Errorf("no se reconoce la columna %q en la cabecera; ¿es la propuesta del SIRE?", need)
		}
	}
	var out []SireDoc
	line := 1
	for sc.Scan() {
		line++
		text := strings.TrimRight(sc.Text(), "\r")
		if strings.TrimSpace(text) == "" {
			continue
		}
		f := strings.Split(text, "|")
		get := func(name string) string {
			if i, ok := idx[name]; ok && i < len(f) {
				return strings.TrimSpace(f[i])
			}
			return ""
		}
		amt := func(name string) (money.Amount, error) {
			v := get(name)
			if v == "" {
				return 0, nil
			}
			return money.ParseAmount(v)
		}
		d := SireDoc{Linea: line, Tipo: get("tipo"), Serie: get("serie"), Numero: get("numero"), DocIdentidad: get("doc"),
			RazonSocial: get("razon")}
		var err error
		if d.Total, err = amt("total"); err != nil {
			return nil, fmt.Errorf("línea %d: total inválido", line)
		}
		d.Base, _ = amt("base")
		d.IGV, _ = amt("igv")
		out = append(out, d)
	}
	return out, sc.Err()
}

func isUTF8(b []byte) bool { return strings.ToValidUTF8(string(b), "�") == string(b) }

func containsAll(s string, words []string) bool {
	for _, w := range words {
		if !strings.Contains(s, w) {
			return false
		}
	}
	return true
}

func containsAny(s string, words []string) bool {
	for _, w := range words {
		if strings.Contains(" "+s+" ", " "+w+" ") || (len(w) > 3 && strings.Contains(s, w)) {
			return true
		}
	}
	return false
}

// Diferencia is one discrepancy between the proposal and the register.
type Diferencia struct {
	Tipo         string // "solo_sunat", "solo_contabb", "importe"
	Key          string
	Documento    string
	RazonSocial  string
	TotalSunat   money.Amount
	TotalContabb money.Amount
	IGVSunat     money.Amount
	IGVContabb   money.Amount
}

type Comparacion struct {
	Coinciden    int
	Diferencias  []Diferencia
	TotalSunat   money.Amount
	TotalContabb money.Amount
}

// Comparar matches documents by type, series, number and (for purchases)
// the supplier's document. Totals within one cent are considered equal.
func Comparar(propuesta []SireDoc, registro []Documento, conDocumento bool) Comparacion {
	var c Comparacion
	mine := map[string]Documento{}
	for _, d := range registro {
		doc := ""
		if conDocumento {
			doc = d.DocIdentidad
		}
		k := Key(d.TipoComprobante, d.Serie, d.Numero, doc)
		if prev, ok := mine[k]; ok { // the same document split across vouchers
			prev.Total += d.Total
			prev.IGV += d.IGV
			mine[k] = prev
		} else {
			mine[k] = d
		}
		c.TotalContabb += signed(d, d.Total)
	}
	seen := map[string]bool{}
	for _, s := range propuesta {
		k := s.Key(conDocumento)
		seen[k] = true
		c.TotalSunat += s.Total
		d, ok := mine[k]
		label := s.Tipo + " " + s.Serie + "-" + s.Numero
		if !ok {
			c.Diferencias = append(c.Diferencias, Diferencia{Tipo: "solo_sunat", Key: k, Documento: label, RazonSocial: s.RazonSocial,
				TotalSunat: s.Total, IGVSunat: s.IGV})
			continue
		}
		tot, igv := signed(d, d.Total), signed(d, d.IGV)
		if abs(tot-s.Total) > 1 || abs(igv-s.IGV) > 1 {
			c.Diferencias = append(c.Diferencias, Diferencia{Tipo: "importe", Key: k, Documento: label, RazonSocial: s.RazonSocial,
				TotalSunat: s.Total, TotalContabb: tot, IGVSunat: s.IGV, IGVContabb: igv})
			continue
		}
		c.Coinciden++
	}
	for k, d := range mine {
		if !seen[k] {
			c.Diferencias = append(c.Diferencias, Diferencia{Tipo: "solo_contabb", Key: k,
				Documento: d.TipoComprobante + " " + d.Serie + "-" + d.Numero, RazonSocial: d.RazonSocial,
				TotalContabb: signed(d, d.Total), IGVContabb: signed(d, d.IGV)})
		}
	}
	return c
}

func abs(a money.Amount) money.Amount {
	if a < 0 {
		return -a
	}
	return a
}

package contab

import (
	"archive/zip"
	"bytes"
	"encoding/csv"
	"encoding/xml"
	"fmt"
	"io"
	"path"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"
)

// hojaXLSX is one worksheet read as text rows.
type hojaXLSX struct {
	Nombre string
	Filas  [][]string
}

// leerXLSX reads the cell text of every worksheet of an Excel workbook.
// It covers what charts of accounts need: shared and inline strings,
// numbers and cached formula results; styles and dates are not decoded.
func leerXLSX(data []byte) ([]hojaXLSX, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, ValidationError{"el archivo no es un libro de Excel (.xlsx)"}
	}
	files := map[string]*zip.File{}
	for _, f := range zr.File {
		files[f.Name] = f
	}
	leer := func(name string, v any) error {
		f := files[name]
		if f == nil {
			return fmt.Errorf("falta %s", name)
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		defer rc.Close()
		return xml.NewDecoder(io.LimitReader(rc, 64<<20)).Decode(v)
	}

	var libro struct {
		Hojas []struct {
			Nombre string `xml:"name,attr"`
			RID    string `xml:"http://schemas.openxmlformats.org/officeDocument/2006/relationships id,attr"`
		} `xml:"sheets>sheet"`
	}
	if err := leer("xl/workbook.xml", &libro); err != nil {
		return nil, ValidationError{"el libro de Excel está dañado: " + err.Error()}
	}
	var rels struct {
		Rel []struct {
			ID     string `xml:"Id,attr"`
			Target string `xml:"Target,attr"`
		} `xml:"Relationship"`
	}
	if err := leer("xl/_rels/workbook.xml.rels", &rels); err != nil {
		return nil, ValidationError{"el libro de Excel está dañado: " + err.Error()}
	}
	destino := map[string]string{}
	for _, r := range rels.Rel {
		t := strings.TrimPrefix(r.Target, "/")
		if !strings.HasPrefix(t, "xl/") {
			t = path.Join("xl", t)
		}
		destino[r.ID] = t
	}
	var compartidos []string
	if files["xl/sharedStrings.xml"] != nil {
		var sst struct {
			SI []struct {
				T string `xml:"t"`
				R []struct {
					T string `xml:"t"`
				} `xml:"r"`
			} `xml:"si"`
		}
		if err := leer("xl/sharedStrings.xml", &sst); err != nil {
			return nil, ValidationError{"el libro de Excel está dañado: " + err.Error()}
		}
		for _, si := range sst.SI {
			t := si.T
			for _, r := range si.R { // rich text: the runs make up the string
				t += r.T
			}
			compartidos = append(compartidos, t)
		}
	}

	var out []hojaXLSX
	for _, h := range libro.Hojas {
		var hoja struct {
			Filas []struct {
				Celdas []struct {
					Ref    string `xml:"r,attr"`
					Tipo   string `xml:"t,attr"`
					V      string `xml:"v"`
					Inline string `xml:"is>t"`
				} `xml:"c"`
			} `xml:"sheetData>row"`
		}
		if err := leer(destino[h.RID], &hoja); err != nil {
			return nil, ValidationError{"el libro de Excel está dañado: " + err.Error()}
		}
		hx := hojaXLSX{Nombre: h.Nombre}
		for _, f := range hoja.Filas {
			var fila []string
			for i, c := range f.Celdas {
				col := columnaXLSX(c.Ref)
				if col < 0 {
					col = i
				}
				for len(fila) <= col {
					fila = append(fila, "")
				}
				v := c.V
				switch c.Tipo {
				case "s":
					if n, err := strconv.Atoi(v); err == nil && n >= 0 && n < len(compartidos) {
						v = compartidos[n]
					}
				case "inlineStr":
					v = c.Inline
				}
				fila[col] = v
			}
			hx.Filas = append(hx.Filas, fila)
		}
		out = append(out, hx)
	}
	return out, nil
}

// columnaXLSX turns the letters of a cell reference ("C12") into a
// zero-based column number.
func columnaXLSX(ref string) int {
	n := 0
	for _, r := range ref {
		if r < 'A' || r > 'Z' {
			break
		}
		n = n*26 + int(r-'A'+1)
	}
	return n - 1
}

// LeerFilas reads a table someone uploads: the first non-empty sheet of an
// Excel workbook (.xlsx), or a CSV separated by commas, semicolons (what
// spreadsheets save in Spanish locales) or tabs, in UTF-8 or the
// Windows-1252 that Excel writes.
func LeerFilas(nombre string, r io.Reader) ([][]string, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	switch n := strings.ToLower(nombre); {
	case strings.HasSuffix(n, ".xlsx"):
		hojas, err := leerXLSX(data)
		if err != nil {
			return nil, err
		}
		for _, h := range hojas {
			if len(h.Filas) > 0 {
				return h.Filas, nil
			}
		}
		return nil, ValidationError{"el libro de Excel está vacío"}
	case strings.HasSuffix(n, ".xls"):
		return nil, ValidationError{"el formato .xls antiguo no se lee; guarde el archivo como .xlsx o CSV"}
	}
	if !utf8.Valid(data) {
		if data, err = charmap.Windows1252.NewDecoder().Bytes(data); err != nil {
			return nil, ValidationError{"no se reconoce la codificación del archivo; guárdelo como CSV UTF-8"}
		}
	}
	text := strings.TrimPrefix(string(data), "\ufeff")
	cr := csv.NewReader(strings.NewReader(text))
	first, _, _ := strings.Cut(text, "\n")
	switch n := max(strings.Count(first, ";"), strings.Count(first, ","), strings.Count(first, "\t")); {
	case n == strings.Count(first, ";"):
		cr.Comma = ';'
	case n == strings.Count(first, "\t"):
		cr.Comma = '\t'
	}
	cr.FieldsPerRecord = -1
	cr.LazyQuotes = true
	filas, err := cr.ReadAll()
	if err != nil {
		return nil, ValidationError{"el CSV no se puede leer: " + err.Error()}
	}
	return filas, nil
}

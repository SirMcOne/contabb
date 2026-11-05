package ayuda

import (
	"math"
	"sort"
	"strings"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// The search is lexical (BM25) over Spanish text: accents and case are
// ignored, common words dropped, and words reduced to a short root so that
// "factura", "facturas" and "facturación" meet.
const (
	prefijo    = 6
	bm25K1     = 1.2
	bm25B      = 0.75
	pesoTitulo = 3 // a heading's words count this many times
)

var vacias = map[string]bool{}

func init() {
	for _, w := range strings.Fields(`a al algo algun alguna algunas alguno algunos ante antes como con contra cual cuales cuando de del desde
		donde dos el ella ellas ellos en entre era es esa esas ese eso esos esta estas este esto estos fue ha hay la las le les lo los mas me mi
		mis muy no nos o otra otras otro otros para pero poco por porque que quien se sea segun ser si sin sobre solo son su sus tambien tiene
		todo todos tu tus un una uno unos usted y ya yo cada puede pueden debe deben hacer hago como puedo donde esta estan cual qué cómo`) {
		vacias[plegar(w)] = true
	}
}

var sinAcentos = transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)

// plegar lowercases and strips accents (ñ becomes n).
func plegar(s string) string {
	t, _, err := transform.String(sinAcentos, strings.ToLower(s))
	if err != nil {
		return strings.ToLower(s)
	}
	return t
}

// terminos splits text into search terms.
func terminos(s string) []string {
	var out []string
	for _, w := range strings.FieldsFunc(plegar(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		if len([]rune(w)) < 2 || vacias[w] {
			continue
		}
		w = raiz(w)
		if r := []rune(w); len(r) > prefijo {
			w = string(r[:prefijo])
		}
		out = append(out, w)
	}
	return out
}

// terminaciones are common Spanish endings, longest first.
var terminaciones = []string{"amientos", "imientos", "amiento", "imiento", "aciones", "iciones", "acion", "icion", "ando", "iendo",
	"ados", "adas", "idos", "idas", "ado", "ada", "ido", "ida", "ar", "er", "ir", "as", "es", "os", "o", "a", "e", "s"}

// raiz strips one common ending ("anulo", "anular" and "anulación" give
// "anul"), keeping at least four letters.
func raiz(w string) string {
	for _, t := range terminaciones {
		if strings.HasSuffix(w, t) && len([]rune(w))-len([]rune(t)) >= 4 {
			return strings.TrimSuffix(w, t)
		}
	}
	return w
}

type indice struct {
	docs  []*Seccion
	frec  []map[string]int // term frequency per section
	largo []int
	medio float64
	df    map[string]int // sections containing each term
}

func indexar(secciones []*Seccion) *indice {
	ix := &indice{docs: secciones, df: map[string]int{}}
	total := 0
	for _, s := range secciones {
		f := map[string]int{}
		n := 0
		for _, t := range terminos(s.Texto) {
			f[t]++
			n++
		}
		for _, t := range terminos(s.Ruta()) {
			f[t] += pesoTitulo
			n += pesoTitulo
		}
		for t := range f {
			ix.df[t]++
		}
		ix.frec = append(ix.frec, f)
		ix.largo = append(ix.largo, n)
		total += n
	}
	if len(secciones) > 0 {
		ix.medio = float64(total) / float64(len(secciones))
	}
	return ix
}

// Resultado is a section found for a query, with its score.
type Resultado struct {
	*Seccion
	Puntaje float64
}

// Buscar returns up to n sections ranked by BM25 for the query.
func (b *Biblioteca) Buscar(consulta string, n int) []Resultado {
	ix := b.indice
	q := terminos(consulta)
	if len(q) == 0 || len(ix.docs) == 0 {
		return nil
	}
	vistos := map[string]bool{}
	var res []Resultado
	N := float64(len(ix.docs))
	for i, s := range ix.docs {
		var p float64
		clear(vistos)
		for _, t := range q {
			if vistos[t] {
				continue
			}
			vistos[t] = true
			tf := float64(ix.frec[i][t])
			if tf == 0 {
				continue
			}
			df := float64(ix.df[t])
			idf := math.Log(1 + (N-df+0.5)/(df+0.5))
			p += idf * tf * (bm25K1 + 1) / (tf + bm25K1*(1-bm25B+bm25B*float64(ix.largo[i])/ix.medio))
		}
		if p > 0 {
			res = append(res, Resultado{s, p})
		}
	}
	sort.SliceStable(res, func(i, j int) bool { return res[i].Puntaje > res[j].Puntaje })
	if len(res) > n {
		res = res[:n]
	}
	return res
}

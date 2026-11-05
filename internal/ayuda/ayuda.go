// Package ayuda holds contabb's user manuals (Markdown embedded in the
// binary), renders them to HTML, splits them into sections and answers
// questions about them: a retrieval-augmented assistant that finds the
// sections closest to a question and has the model answer only from them.
package ayuda

import (
	"bytes"
	"embed"
	"fmt"
	"html/template"
	"io/fs"
	"sort"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
)

//go:embed manuales/*.md
var manualesFS embed.FS

// Manual is one user manual.
type Manual struct {
	Slug      string // from the file name, without its order prefix
	Orden     int
	Titulo    string
	Resumen   string // first paragraph
	HTML      template.HTML
	Secciones []Seccion // its level-2 and level-3 headings, in order
}

// Seccion is a part of a manual under one heading: the unit the assistant
// retrieves and cites.
type Seccion struct {
	Manual *Manual
	ID     string // anchor of the heading in the rendered manual
	Titulo string
	Nivel  int    // 2 or 3
	Padre  string // the level-2 heading of a level-3 section
	Texto  string // its Markdown, heading included
}

// Ruta is the section's breadcrumb: manual › heading › subheading.
func (s Seccion) Ruta() string {
	partes := []string{s.Manual.Titulo}
	if s.Padre != "" {
		partes = append(partes, s.Padre)
	}
	return strings.Join(append(partes, s.Titulo), " › ")
}

// Enlace is the section's address inside contabb.
func (s Seccion) Enlace() string { return "/ayuda/" + s.Manual.Slug + "#" + s.ID }

// Biblioteca is the set of manuals with their search index.
type Biblioteca struct {
	Manuales  []*Manual
	porSlug   map[string]*Manual
	secciones []*Seccion
	indice    *indice
}

var md = goldmark.New(
	goldmark.WithExtensions(extension.GFM),
	goldmark.WithParserOptions(parser.WithAutoHeadingID()),
)

// Cargar reads the embedded manuals.
func Cargar() (*Biblioteca, error) {
	return cargar(manualesFS, "manuales")
}

func cargar(fsys fs.FS, dir string) (*Biblioteca, error) {
	nombres, err := fs.Glob(fsys, dir+"/*.md")
	if err != nil {
		return nil, err
	}
	sort.Strings(nombres)
	b := &Biblioteca{porSlug: map[string]*Manual{}}
	for _, n := range nombres {
		src, err := fs.ReadFile(fsys, n)
		if err != nil {
			return nil, err
		}
		base := strings.TrimSuffix(n[strings.LastIndex(n, "/")+1:], ".md")
		m := &Manual{Slug: base}
		if pre, slug, ok := strings.Cut(base, "-"); ok {
			if _, err := fmt.Sscanf(pre, "%d", &m.Orden); err == nil {
				m.Slug = slug
			}
		}
		if err := m.leer(src); err != nil {
			return nil, fmt.Errorf("%s: %w", n, err)
		}
		b.Manuales = append(b.Manuales, m)
		b.porSlug[m.Slug] = m
		for i := range m.Secciones {
			b.secciones = append(b.secciones, &m.Secciones[i])
		}
	}
	b.indice = indexar(b.secciones)
	return b, nil
}

// Manual returns a manual by its slug.
func (b *Biblioteca) Manual(slug string) (*Manual, bool) {
	m, ok := b.porSlug[slug]
	return m, ok
}

// leer renders a manual and splits it into sections by its headings.
func (m *Manual) leer(src []byte) error {
	doc := md.Parser().Parse(text.NewReader(src))
	var html bytes.Buffer
	if err := md.Renderer().Render(&html, src, doc); err != nil {
		return err
	}
	m.HTML = template.HTML(html.String()) // goldmark escapes raw HTML (unsafe rendering is off)

	type corte struct {
		inicio int // offset of the heading line
		id     string
		titulo string
		nivel  int
	}
	var cortes []corte
	for n := doc.FirstChild(); n != nil; n = n.NextSibling() {
		switch v := n.(type) {
		case *ast.Heading:
			titulo := string(v.Text(src)) //nolint:staticcheck // plain heading text
			if v.Level == 1 && m.Titulo == "" {
				m.Titulo = titulo
				continue
			}
			if v.Level != 2 && v.Level != 3 {
				continue
			}
			id, _ := v.AttributeString("id")
			ids, _ := id.([]byte)
			inicio := v.Lines().At(0).Start
			// back to the start of the line, before the #s
			for inicio > 0 && src[inicio-1] != '\n' {
				inicio--
			}
			cortes = append(cortes, corte{inicio, string(ids), titulo, v.Level})
		case *ast.Paragraph:
			if m.Resumen == "" && len(cortes) == 0 {
				m.Resumen = strings.TrimSpace(string(v.Text(src))) //nolint:staticcheck
			}
		}
	}
	if m.Titulo == "" {
		return fmt.Errorf("el manual no tiene título (# …)")
	}
	padre := ""
	for i, c := range cortes {
		fin := len(src)
		if i+1 < len(cortes) {
			fin = cortes[i+1].inicio
		}
		if c.nivel == 2 {
			padre = c.titulo
		}
		s := Seccion{Manual: m, ID: c.id, Titulo: c.titulo, Nivel: c.nivel, Texto: strings.TrimSpace(string(src[c.inicio:fin]))}
		if c.nivel == 3 {
			s.Padre = padre
		}
		m.Secciones = append(m.Secciones, s)
	}
	return nil
}

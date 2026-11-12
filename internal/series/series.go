// Package series follows the serial numbers of the stocked goods kept by
// unit. The serials travel in the documents that move the good: purchase
// receptions and movements by hand bring them in, facturas, boletas and
// sales guías take them out, and credit notes for returns bring them back.
// A serial's state is its latest movement; nothing is stored apart.
package series

import (
	"context"
	"fmt"
	"math/big"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Querier runs queries on the pool or inside a transaction.
type Querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// Origins of a movement.
const (
	Recepcion  = "R" // reception of a purchase order
	Movimiento = "M" // entry or exit by hand
	CPE        = "C" // factura, boleta or credit note
	Guia       = "G" // sales guía de remisión
)

// Ref names a document, to leave its movements out of a check.
type Ref struct {
	Origen string
	ID     int64
}

func (r Ref) clave() string { return fmt.Sprintf("%s%d", r.Origen, r.ID) }

// Parse reads serials separated by commas, semicolons or line breaks,
// uppercased, without repeats.
func Parse(s string) []string {
	var out []string
	visto := map[string]bool{}
	for _, f := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' || r == '\n' || r == '\r' || r == '\t' }) {
		f = strings.ToUpper(strings.TrimSpace(f))
		if f != "" && !visto[f] {
			visto[f] = true
			out = append(out, f)
		}
	}
	return out
}

// marca separates the serials appended to an item's description.
const marca = " | S/N: "

// Descripcion appends the serials to an item's description, replacing the
// ones appended before, so they print on the voucher or guía.
func Descripcion(desc string, series []string) string {
	if i := strings.Index(desc, marca); i >= 0 {
		desc = desc[:i]
	}
	if len(series) == 0 {
		return desc
	}
	return desc + marca + strings.Join(series, ", ")
}

// Evento is a movement of a serial.
type Evento struct {
	Fecha     time.Time
	Tipo      string // E in, S out
	Origen    string
	OrigenID  int64
	Producto  string
	Serie     string
	Documento string
	Tercero   string // supplier, customer or the movement's description
}

// eventos lists every movement of the serials of a company ($1). Drafts
// count, so two documents cannot take the same serial; voided or rejected
// documents and those sent to SUNAT's test environment do not.
const eventos = `WITH ev AS (
		SELECT r.fecha, 'E' AS tipo, 'R' AS origen, r.id AS origen_id, ol.producto, s.serie,
			'RC-' || lpad(r.numero::text, 6, '0') AS documento, o.proveedor_nombre AS tercero
		FROM recepciones r JOIN recepciones_lineas rl ON rl.recepcion_id = r.id
			JOIN ordenes_compra o ON o.id = r.orden_id
			JOIN ordenes_compra_lineas ol ON ol.orden_id = r.orden_id AND ol.linea = rl.linea
			CROSS JOIN LATERAL unnest(rl.series) s(serie)
		WHERE r.empresa_id = $1 AND NOT r.anulada
		UNION ALL
		SELECT m.fecha, m.tipo, 'M', m.id, l.producto, s.serie,
			CASE m.tipo WHEN 'E' THEN 'NI-' ELSE 'NS-' END || lpad(m.numero::text, 6, '0'), m.glosa
		FROM inventario_movimientos m JOIN inventario_movimientos_lineas l ON l.movimiento_id = m.id
			CROSS JOIN LATERAL unnest(l.series) s(serie)
		WHERE m.empresa_id = $1 AND NOT m.anulado AND m.tipo IN ('E', 'S')
		UNION ALL
		SELECT c.fecha_emision, CASE WHEN c.tipo = '07' THEN 'E' ELSE 'S' END, 'C', c.id, upper(it.x->>'producto'), s.serie,
			c.serie || '-' || COALESCE(c.numero::text, 'borrador'), c.cliente_nombre
		FROM cpe c CROSS JOIN LATERAL jsonb_array_elements(c.datos->'items') it(x)
			CROSS JOIN LATERAL jsonb_array_elements_text(COALESCE(it.x->'series', '[]'::jsonb)) s(serie)
		WHERE c.empresa_id = $1 AND c.estado NOT IN ('anulado', 'rechazado') AND c.ambiente <> 'beta'
			AND (c.tipo IN ('01', '03') OR c.tipo = '07' AND COALESCE((c.datos->>'tipo_nota_credito')::int, 0) IN (1, 6, 7))
		UNION ALL
		SELECT g.fecha_traslado, 'S', 'G', g.id, upper(it.x->>'codigo'), s.serie,
			g.serie || '-' || COALESCE(g.numero::text, 'borrador'), g.destinatario_nombre
		FROM guias g CROSS JOIN LATERAL jsonb_array_elements(g.datos->'items') it(x)
			CROSS JOIN LATERAL jsonb_array_elements_text(COALESCE(it.x->'series', '[]'::jsonb)) s(serie)
		WHERE g.empresa_id = $1 AND g.estado NOT IN ('anulado', 'rechazado') AND g.ambiente <> 'beta'
			AND g.datos->>'motivo' IN ('01', '03', '14')
	)`

// orden puts the movements of a day as entries first.
const orden = `fecha, tipo = 'S', origen_id`

func scanEventos(rows pgx.Rows) ([]Evento, error) {
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Evento])
}

// Historial lists the movements of the serials of a product (all when
// empty) whose number contains texto, oldest first.
func Historial(ctx context.Context, q Querier, empresa int, producto, texto string) ([]Evento, error) {
	rows, err := q.Query(ctx, eventos+` SELECT fecha, tipo, origen, origen_id, producto, serie, documento, tercero FROM ev
		WHERE ($2 = '' OR producto = $2) AND ($3 = '' OR serie LIKE '%' || $3 || '%')
		ORDER BY producto, serie, `+orden+` LIMIT 5000`, empresa, strings.ToUpper(strings.TrimSpace(producto)),
		strings.ToUpper(strings.TrimSpace(texto)))
	if err != nil {
		return nil, err
	}
	return scanEventos(rows)
}

// Serie is a serial with its entry and its latest movement.
type Serie struct {
	Producto, Serie string
	EnStock         bool
	Entrada, Ultimo Evento
}

// Resumir groups a history (as Historial returns it) by serial.
func Resumir(evs []Evento) []Serie {
	var out []Serie
	for _, e := range evs {
		n := len(out)
		if n == 0 || out[n-1].Producto != e.Producto || out[n-1].Serie != e.Serie {
			out = append(out, Serie{Producto: e.Producto, Serie: e.Serie})
			n++
		}
		s := &out[n-1]
		if e.Tipo == "E" && s.Entrada.Documento == "" {
			s.Entrada = e
		}
		s.Ultimo, s.EnStock = e, e.Tipo == "E"
	}
	return out
}

// Disponibles lists the serials of a product in stock.
func Disponibles(ctx context.Context, q Querier, empresa int, producto string) ([]string, error) {
	evs, err := Historial(ctx, q, empresa, producto, "")
	if err != nil {
		return nil, err
	}
	var out []string
	for _, s := range Resumir(evs) {
		if s.EnStock {
			out = append(out, s.Serie)
		}
	}
	sort.Strings(out)
	return out, nil
}

// Linea is a line of a document that moves goods.
type Linea struct {
	N        int // its number, for the messages
	Producto string
	Cantidad string
	Series   []string
}

// Validar checks the serials of a document's lines: only goods kept by
// serial carry them, one per unit, each once; an entry brings serials not
// in stock and an exit takes serials in stock. The movements of the
// documents in excluir (the document itself, and those of the same sale)
// do not count. With obligatorio, the goods kept by serial must list them.
func Validar(ctx context.Context, q Querier, empresa int, lineas []Linea, entrada, obligatorio bool, excluir []Ref) []string {
	var productos []string
	for _, l := range lineas {
		if l.Producto != "" {
			productos = append(productos, strings.ToUpper(l.Producto))
		}
	}
	porSerie := map[string]bool{}
	if len(productos) > 0 {
		rows, err := q.Query(ctx, `SELECT codigo FROM productos WHERE empresa_id=$1 AND codigo = ANY($2) AND inventariable AND series`, empresa, productos)
		if err != nil {
			return []string{err.Error()}
		}
		codigos, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return []string{err.Error()}
		}
		for _, c := range codigos {
			porSerie[c] = true
		}
	}
	var errs []string
	var claves []string
	usadas := map[string]int{}
	for _, l := range lineas {
		p := strings.ToUpper(l.Producto)
		if !porSerie[p] {
			if len(l.Series) > 0 {
				errs = append(errs, fmt.Sprintf("ítem %d: %s no se controla por número de serie", l.N, l.Producto))
			}
			continue
		}
		if len(l.Series) == 0 {
			if obligatorio {
				errs = append(errs, fmt.Sprintf("ítem %d: indique los números de serie de %s", l.N, p))
			}
			continue
		}
		c, ok := new(big.Rat).SetString(strings.TrimSpace(l.Cantidad))
		if !ok || !c.IsInt() || c.Num().Int64() != int64(len(l.Series)) {
			errs = append(errs, fmt.Sprintf("ítem %d: la cantidad (%s) debe ser igual al número de series (%d)", l.N, l.Cantidad, len(l.Series)))
		}
		for _, s := range l.Series {
			k := p + "|" + s
			if n, ok := usadas[k]; ok {
				errs = append(errs, fmt.Sprintf("ítem %d: la serie %s ya está en el ítem %d", l.N, s, n))
				continue
			}
			usadas[k] = l.N
			claves = append(claves, k)
		}
	}
	if len(claves) == 0 {
		return errs
	}
	var fuera []string
	for _, r := range excluir {
		fuera = append(fuera, r.clave())
	}
	rows, err := q.Query(ctx, eventos+` SELECT DISTINCT ON (producto, serie) fecha, tipo, origen, origen_id, producto, serie, documento, tercero
		FROM ev WHERE producto || '|' || serie = ANY($2) AND NOT (origen || origen_id::text = ANY($3))
		ORDER BY producto, serie, fecha DESC, tipo = 'S' DESC, origen_id DESC`, empresa, claves, fuera)
	if err != nil {
		return append(errs, err.Error())
	}
	ultimos, err := scanEventos(rows)
	if err != nil {
		return append(errs, err.Error())
	}
	ultimo := map[string]Evento{}
	for _, e := range ultimos {
		ultimo[e.Producto+"|"+e.Serie] = e
	}
	for _, k := range claves {
		p, s, _ := strings.Cut(k, "|")
		e, hay := ultimo[k]
		switch {
		case entrada && hay && e.Tipo == "E":
			errs = append(errs, fmt.Sprintf("la serie %s de %s ya está en stock (%s)", s, p, e.Documento))
		case !entrada && !hay:
			errs = append(errs, fmt.Sprintf("la serie %s de %s no tiene entrada en el inventario", s, p))
		case !entrada && e.Tipo == "S":
			errs = append(errs, fmt.Sprintf("la serie %s de %s ya salió con %s", s, p, e.Documento))
		}
	}
	return errs
}

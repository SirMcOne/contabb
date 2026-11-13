package inventario

import (
	"context"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"contabb/internal/money"
)

// Origins of a movement.
const (
	OrigenMovimiento = "M" // registered by hand (or by a physical count)
	OrigenRecepcion  = "R" // reception of a purchase order
	OrigenVenta      = "V" // invoice or receipt sold with no sales guide
	OrigenNota       = "N" // credit note returning goods
	OrigenGuia       = "G" // sales dispatch guide
	OrigenOrden      = "O" // sales order issued at a point-of-sale till
)

// Mov is a movement of one good, with its cost once the kardex is computed.
type Mov struct {
	Fecha                        time.Time
	Tipo                         string // E entry, S exit
	Operacion                    string // SUNAT table 12
	Origen                       string
	OrigenID                     int64
	Linea                        int
	Almacen, Destino             string // Destino: the receiving warehouse of a transfer
	Producto, Lote               string
	Vencimiento                  time.Time
	Cantidad                     float64
	Costo                        *float64 // unit cost in soles of an entry; nil: at the running cost
	DocTipo, DocSerie, DocNumero string   // SUNAT table 10
	Glosa                        string
	Transferencia                bool // one half of a transfer between warehouses: it does not change the cost

	// computed
	CostoUnitario float64
	Total         money.Amount
	SaldoCantidad float64
	SaldoUnitario float64
	SaldoTotal    money.Amount
	Negativo      bool // the exit left the stock below zero
}

// Documento shows the movement's document.
func (m Mov) Documento() string {
	return strings.Trim(m.DocSerie+"-"+m.DocNumero, "-")
}

const eps = 1e-9

// movimientos reads every movement of the stocked goods up to a date, in
// the order the kardex takes them: by date, entries before exits.
func (s *Service) movimientos(ctx context.Context, empresa int, hasta time.Time, producto string) ([]Mov, error) {
	rows, err := s.pool.Query(ctx, `WITH cfg AS (
			SELECT COALESCE((SELECT desde FROM inventario_config WHERE empresa_id=$1), '0001-01-01'::date) AS desde,
				COALESCE((SELECT almacen FROM inventario_config WHERE empresa_id=$1), '') AS almacen
		), inv AS (
			SELECT codigo FROM productos WHERE empresa_id=$1 AND inventariable AND ($3 = '' OR codigo = $3)
		)
		SELECT m.fecha, m.tipo, m.operacion, 'M', m.id, l.linea, m.almacen, m.almacen_destino, l.producto, l.lote, l.vencimiento,
			l.cantidad::float8, l.costo_unitario::float8, m.doc_tipo, m.doc_serie, m.doc_numero, m.glosa
		FROM inventario_movimientos m JOIN inventario_movimientos_lineas l ON l.movimiento_id = m.id JOIN inv ON inv.codigo = l.producto
		WHERE m.empresa_id=$1 AND NOT m.anulado AND m.fecha <= $2
		UNION ALL
		SELECT r.fecha, 'E', '02', 'R', r.id, rl.linea, COALESCE(NULLIF(r.almacen, ''), cfg.almacen), '', ol.producto, rl.lote, rl.vencimiento,
			rl.cantidad::float8,
			(ol.valor_unitario * CASE WHEN o.moneda = 'USD' THEN COALESCE((SELECT t.venta FROM tipos_cambio t WHERE t.moneda = 'US'
				AND t.fecha <= r.fecha ORDER BY t.fecha DESC LIMIT 1), 1) ELSE 1 END)::float8,
			CASE WHEN r.guia <> '' THEN '09' ELSE '00' END,
			CASE WHEN r.guia <> '' THEN split_part(r.guia, '-', 1) ELSE 'OC' END,
			CASE WHEN r.guia <> '' THEN split_part(r.guia, '-', 2) ELSE lpad(o.numero::text, 6, '0') END, o.proveedor_nombre
		FROM recepciones r CROSS JOIN cfg JOIN recepciones_lineas rl ON rl.recepcion_id = r.id
			JOIN ordenes_compra o ON o.id = r.orden_id JOIN ordenes_compra_lineas ol ON ol.orden_id = o.id AND ol.linea = rl.linea
			JOIN inv ON inv.codigo = ol.producto
		WHERE r.empresa_id=$1 AND NOT r.anulada AND NOT o.anulada AND r.fecha >= cfg.desde AND r.fecha <= $2
		UNION ALL
		SELECT c.fecha_emision, CASE WHEN c.tipo = '07' THEN 'E' ELSE 'S' END, CASE WHEN c.tipo = '07' THEN '24' ELSE '01' END,
			CASE WHEN c.tipo = '07' THEN 'N' ELSE 'V' END, c.id, it.n::int, COALESCE(NULLIF(it.x->>'almacen', ''), cfg.almacen), '', inv.codigo, '', NULL::date,
			(it.x->>'cantidad')::float8, NULL::float8, c.tipo, c.serie, c.numero::text, c.cliente_nombre
		FROM cpe c CROSS JOIN cfg CROSS JOIN LATERAL jsonb_array_elements(c.datos->'items') WITH ORDINALITY it(x, n)
			JOIN inv ON inv.codigo = upper(it.x->>'producto')
		WHERE c.empresa_id=$1 AND c.estado IN ('aceptado', 'baja_pendiente') AND c.ambiente <> 'beta'
			AND c.fecha_emision >= cfg.desde AND c.fecha_emision <= $2
			AND (c.tipo IN ('01', '03') AND NOT EXISTS (SELECT 1 FROM guias g WHERE g.cpe_id = c.id AND g.estado = 'aceptado'
					AND g.datos->>'motivo' IN ('01', '03', '14'))
				-- a voucher of a sales order delivered with guías: the guías move the stock
				AND NOT EXISTS (SELECT 1 FROM ordenes_venta_canjes k JOIN guias g ON g.orden_id = k.orden_id
					WHERE k.cpe_id = c.id AND g.estado = 'aceptado' AND g.datos->>'motivo' IN ('01', '03', '14'))
				-- a voucher of a sales order issued at a till: the order moved the stock
				AND NOT EXISTS (SELECT 1 FROM ordenes_venta_canjes k JOIN pos_ventas pv ON pv.orden_id = k.orden_id WHERE k.cpe_id = c.id)
				OR c.tipo = '07' AND COALESCE((c.datos->>'tipo_nota_credito')::int, 0) IN (1, 6, 7))
		UNION ALL
		SELECT g.fecha_traslado, 'S', '01', 'G', g.id, it.n::int, cfg.almacen, '', inv.codigo, '', NULL::date,
			(it.x->>'cantidad')::float8, NULL::float8, '09', g.serie, g.numero::text, g.destinatario_nombre
		FROM guias g CROSS JOIN cfg CROSS JOIN LATERAL jsonb_array_elements(g.datos->'items') WITH ORDINALITY it(x, n)
			JOIN inv ON inv.codigo = upper(it.x->>'codigo')
		WHERE g.empresa_id=$1 AND g.estado = 'aceptado' AND g.ambiente <> 'beta' AND g.datos->>'motivo' IN ('01', '03', '14')
			AND g.fecha_traslado >= cfg.desde AND g.fecha_traslado <= $2
			AND NOT EXISTS (SELECT 1 FROM pos_ventas pv WHERE pv.orden_id = g.orden_id)
		UNION ALL
		-- a sales order issued at a till: the goods leave when it is issued
		SELECT o.fecha, 'S', '01', 'O', o.id, it.n::int, COALESCE(NULLIF(it.x->>'almacen', ''), cfg.almacen), '', inv.codigo, '', NULL::date,
			(it.x->>'cantidad')::float8, NULL::float8, '00', 'OV', lpad(o.numero::text, 6, '0'), o.cliente_nombre
		FROM pos_ventas pv JOIN ordenes_venta o ON o.id = pv.orden_id CROSS JOIN cfg
			CROSS JOIN LATERAL jsonb_array_elements(o.datos->'items') WITH ORDINALITY it(x, n) JOIN inv ON inv.codigo = upper(it.x->>'producto')
		WHERE o.empresa_id=$1 AND NOT o.anulada AND o.fecha >= cfg.desde AND o.fecha <= $2
		ORDER BY 1, 2, 4, 5, 6`, empresa, hasta, producto)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Mov, error) {
		var m Mov
		var venc *time.Time
		err := r.Scan(&m.Fecha, &m.Tipo, &m.Operacion, &m.Origen, &m.OrigenID, &m.Linea, &m.Almacen, &m.Destino, &m.Producto, &m.Lote,
			&venc, &m.Cantidad, &m.Costo, &m.DocTipo, &m.DocSerie, &m.DocNumero, &m.Glosa)
		if venc != nil {
			m.Vencimiento = *venc
		}
		return m, err
	})
	if err != nil {
		return nil, err
	}
	// a transfer leaves one warehouse and enters the other
	var out []Mov
	for _, m := range list {
		if m.Tipo != "T" {
			out = append(out, m)
			continue
		}
		sal, ent := m, m
		sal.Tipo, sal.Transferencia = "S", true
		ent.Tipo, ent.Almacen, ent.Transferencia = "E", m.Destino, true
		out = append(out, sal, ent)
	}
	return out, nil
}

// Existencia is the stock of a good in a warehouse, by lot.
type Existencia struct {
	Producto, Almacen, Lote string
	Vencimiento             time.Time
	Cantidad                float64
}

// Saldo is the stock and value of a good across warehouses.
type Saldo struct {
	Producto string
	Cantidad float64
	Total    money.Amount
	Unitario float64
	Negativo bool // its stock went below zero at some point
}

// Calculo is the kardex computed up to a date.
type Calculo struct {
	Metodo       string
	Movs         []Mov
	Saldos       map[string]*Saldo
	Existencias  []Existencia
	Advertencias []string
}

type capa struct{ cant, costo float64 }

type estadoProducto struct {
	cant   float64
	valor  int64 // cents
	capas  []capa
	ultimo float64 // the last unit cost, for exits with no stock
}

func (e *estadoProducto) promedio() float64 {
	if e.cant > eps && e.valor > 0 {
		return float64(e.valor) / 100 / e.cant
	}
	return e.ultimo
}

func centavos(f float64) int64 { return int64(math.Round(f * 100)) }

// Calcular replays the movements up to a date (of one good, or all with
// producto "") and costs each one: entries at their own cost (or the
// running one), exits at the weighted average or by FIFO layers.
func (s *Service) Calcular(ctx context.Context, empresa int, hasta time.Time, producto string) (*Calculo, error) {
	cfg, err := s.Config(ctx, empresa)
	if err != nil {
		return nil, err
	}
	movs, err := s.movimientos(ctx, empresa, hasta, producto)
	if err != nil {
		return nil, err
	}
	return calcular(cfg.Metodo, movs), nil
}

func calcular(metodo string, movs []Mov) *Calculo {
	c := &Calculo{Metodo: metodo, Movs: movs, Saldos: map[string]*Saldo{}}
	estados := map[string]*estadoProducto{}
	type claveExistencia struct{ producto, almacen, lote string }
	exist := map[claveExistencia]*Existencia{}
	var orden []claveExistencia
	for i := range c.Movs {
		m := &c.Movs[i]
		e := estados[m.Producto]
		if e == nil {
			e = &estadoProducto{}
			estados[m.Producto] = e
		}
		switch {
		case m.Transferencia:
			// the good keeps its cost; only the warehouse changes
			m.CostoUnitario = e.promedio()
			m.Total = money.Amount(centavos(m.Cantidad * m.CostoUnitario))
		case m.Tipo == "E":
			unit := e.promedio()
			if m.Costo != nil {
				unit = *m.Costo
			}
			total := centavos(m.Cantidad * unit)
			m.CostoUnitario, m.Total = unit, money.Amount(total)
			e.cant += m.Cantidad
			e.valor += total
			e.capas = append(e.capas, capa{m.Cantidad, unit})
			e.ultimo = unit
		default:
			var total int64
			if metodo == PEPS {
				resto := m.Cantidad
				for resto > eps && len(e.capas) > 0 {
					k := &e.capas[0]
					q := math.Min(resto, k.cant)
					total += centavos(q * k.costo)
					k.cant -= q
					resto -= q
					if k.cant <= eps {
						e.capas = e.capas[1:]
					}
				}
				total += centavos(resto * e.ultimo)
			} else {
				total = centavos(m.Cantidad * e.promedio())
				consumir(&e.capas, m.Cantidad)
			}
			// leaving the stock at zero takes all its value, rounding included
			if math.Abs(m.Cantidad-e.cant) <= eps && e.valor > 0 {
				total = e.valor
			}
			m.Total = money.Amount(total)
			if m.Cantidad > eps {
				m.CostoUnitario = float64(total) / 100 / m.Cantidad
			}
			e.cant -= m.Cantidad
			e.valor -= total
			if e.cant < -eps {
				m.Negativo = true
			}
			if math.Abs(e.cant) <= eps {
				e.cant, e.valor, e.capas = 0, 0, nil
			}
		}
		m.SaldoCantidad, m.SaldoTotal, m.SaldoUnitario = e.cant, money.Amount(e.valor), e.promedio()
		if metodo == PEPS && e.cant > eps {
			m.SaldoUnitario = float64(e.valor) / 100 / e.cant
		}

		// stock by warehouse and lot
		if m.Tipo == "E" {
			k := claveExistencia{m.Producto, m.Almacen, m.Lote}
			x := exist[k]
			if x == nil {
				x = &Existencia{Producto: m.Producto, Almacen: m.Almacen, Lote: m.Lote, Vencimiento: m.Vencimiento}
				exist[k] = x
				orden = append(orden, k)
			}
			x.Cantidad += m.Cantidad
			continue
		}
		if m.Lote != "" {
			k := claveExistencia{m.Producto, m.Almacen, m.Lote}
			x := exist[k]
			if x == nil {
				x = &Existencia{Producto: m.Producto, Almacen: m.Almacen, Lote: m.Lote}
				exist[k] = x
				orden = append(orden, k)
			}
			x.Cantidad -= m.Cantidad
			continue
		}
		// an exit with no lot takes the lots that expire first
		var lotes []*Existencia
		for _, k := range orden {
			if k.producto == m.Producto && k.almacen == m.Almacen && exist[k].Cantidad > eps {
				lotes = append(lotes, exist[k])
			}
		}
		sort.SliceStable(lotes, func(a, b int) bool {
			va, vb := lotes[a].Vencimiento, lotes[b].Vencimiento
			if va.IsZero() != vb.IsZero() {
				return !va.IsZero()
			}
			return va.Before(vb)
		})
		resto := m.Cantidad
		for _, x := range lotes {
			q := math.Min(resto, x.Cantidad)
			x.Cantidad -= q
			resto -= q
			if resto <= eps {
				break
			}
		}
		if resto > eps {
			k := claveExistencia{m.Producto, m.Almacen, ""}
			x := exist[k]
			if x == nil {
				x = &Existencia{Producto: m.Producto, Almacen: m.Almacen}
				exist[k] = x
				orden = append(orden, k)
			}
			x.Cantidad -= resto
		}
	}
	for p, e := range estados {
		sd := &Saldo{Producto: p, Cantidad: e.cant, Total: money.Amount(e.valor), Unitario: e.promedio()}
		c.Saldos[p] = sd
	}
	for _, m := range c.Movs {
		if m.Negativo {
			c.Saldos[m.Producto].Negativo = true
		}
	}
	for _, k := range orden {
		if x := exist[k]; math.Abs(x.Cantidad) > eps {
			c.Existencias = append(c.Existencias, *x)
		}
	}
	return c
}

// consumir takes a quantity off the FIFO layers, keeping them in step with
// the stock when costing at the average.
func consumir(capas *[]capa, q float64) {
	for q > eps && len(*capas) > 0 {
		k := &(*capas)[0]
		t := math.Min(q, k.cant)
		k.cant -= t
		q -= t
		if k.cant <= eps {
			*capas = (*capas)[1:]
		}
	}
}

package crm

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"contabb/internal/money"
)

// Venta is a voucher counted for a salesperson's commission: an accepted
// factura or boleta, or a credit note against one (negative).
type Venta struct {
	ID       int64
	Tipo     string
	Numero   string
	Fecha    time.Time
	Cliente  string
	Moneda   string
	Valor    money.Amount // the sales value without IGV, in its currency
	Soles    money.Amount // the sales value in soles at the date's selling rate
	Vendedor string
}

// Comision is a salesperson's sales and commission of a month.
type Comision struct {
	Vendedor     Vendedor
	Ventas       []Venta
	Total        money.Amount // sales value in soles
	Comision     money.Amount
	Cumplimiento int // % of the target reached; 0 without a target
}

// Comisiones computes the commissions of a month: each salesperson's sales
// value (the vouchers carry it, from the sales order or the customer's
// salesperson; credit notes, from the voucher they modify) times its
// commission rate. The sales of no salesperson come last, with an empty
// code.
func (s *Service) Comisiones(ctx context.Context, empresa, anio, mes int) ([]Comision, error) {
	desde := time.Date(anio, time.Month(mes), 1, 0, 0, 0, 0, time.UTC)
	hasta := desde.AddDate(0, 1, -1)
	rows, err := s.pool.Query(ctx, `SELECT c.id, c.tipo, c.serie || '-' || c.numero, c.fecha_emision, c.cliente_nombre, c.moneda,
			v.valor, round(v.valor * CASE WHEN c.moneda = 'PEN' THEN 1 ELSE COALESCE((SELECT t.venta FROM tipos_cambio t WHERE t.moneda = 'US'
				AND t.fecha <= c.fecha_emision ORDER BY t.fecha DESC LIMIT 1), 1) END, 2),
			COALESCE(NULLIF(c.vendedor, ''), NULLIF(r.vendedor, ''), k.vendedor, '')
		FROM cpe c
		CROSS JOIN LATERAL (SELECT (CASE WHEN c.tipo = '07' THEN -1 ELSE 1 END) * (
			COALESCE(NULLIF(c.datos->'totales'->>'gravada', ''), '0')::numeric + COALESCE(NULLIF(c.datos->'totales'->>'exonerada', ''), '0')::numeric +
			COALESCE(NULLIF(c.datos->'totales'->>'inafecta', ''), '0')::numeric) AS valor) v
		LEFT JOIN cpe r ON c.tipo = '07' AND r.empresa_id = c.empresa_id AND r.tipo = c.datos->>'ref_tipo' AND r.serie = c.datos->>'ref_serie'
			AND r.numero = NULLIF(c.datos->>'ref_numero', '')::integer
		LEFT JOIN clientes_credito k ON k.empresa_id = c.empresa_id AND k.cliente_doc = c.cliente_doc
		WHERE c.empresa_id=$1 AND c.tipo IN ('01', '03', '07') AND c.estado = 'aceptado' AND c.ambiente <> 'beta'
			AND c.fecha_emision BETWEEN $2 AND $3
		ORDER BY c.fecha_emision, c.tipo, c.serie, c.numero`, empresa, desde, hasta)
	if err != nil {
		return nil, err
	}
	ventas, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Venta])
	if err != nil {
		return nil, err
	}
	vendedores, err := s.Vendedores(ctx, empresa, false)
	if err != nil {
		return nil, err
	}
	var out []Comision
	idx := map[string]int{}
	for _, v := range vendedores {
		idx[v.Codigo] = len(out)
		out = append(out, Comision{Vendedor: v})
	}
	sin := -1
	for _, v := range ventas {
		i, ok := idx[v.Vendedor]
		if !ok {
			if sin < 0 {
				sin = len(out)
				out = append(out, Comision{Vendedor: Vendedor{Nombre: "Sin vendedor"}})
			}
			i = sin
		}
		out[i].Ventas = append(out[i].Ventas, v)
		out[i].Total += v.Soles
	}
	var res []Comision
	for _, c := range out {
		if len(c.Ventas) == 0 && !c.Vendedor.Activo {
			continue
		}
		c.Comision = money.Amount((int64(c.Total)*int64(c.Vendedor.Comision) + 5000) / 10000)
		if c.Vendedor.Meta > 0 {
			c.Cumplimiento = int(int64(c.Total) * 100 / int64(c.Vendedor.Meta))
		}
		res = append(res, c)
	}
	return res, nil
}

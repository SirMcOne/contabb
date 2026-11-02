package contab

import (
	"context"
	"sort"
	"time"

	L "contabb/internal/localization"
	"contabb/internal/money"
)

// amountCol picks the column for the report currency.
func amountCol(moneda string) string {
	if moneda == "US" {
		return "l.importe_us"
	}
	return "l.importe_mn"
}

type DiarioLine struct {
	Cuenta, CuentaDesc, Anexo, Glosa, Doc string
	Debe, Haber                           money.Amount
}

type DiarioEntry struct {
	ID                       int64
	Subdiario, Numero, Glosa string
	Fecha                    time.Time
	Lines                    []DiarioLine
	Debe, Haber              money.Amount
}

type Diario struct {
	Entries     []DiarioEntry
	Debe, Haber money.Amount
}

func (s *Service) Diario(ctx context.Context, empresa, anio, mesDesde, mesHasta int, moneda string) (*Diario, error) {
	col := amountCol(moneda)
	rows, err := s.pool.Query(ctx, `SELECT c.id, c.subdiario, c.numero, c.fecha, c.glosa, l.cuenta, COALESCE(k.descripcion,''),
			l.anexo_codigo, l.glosa, CASE WHEN l.num_doc <> '' THEN l.tipo_doc || ' ' || l.num_doc ELSE '' END, l.dh, `+col+`::text
		FROM comprobantes c
		JOIN comprobante_lineas l ON l.comprobante_id = c.id
		LEFT JOIN cuentas k ON k.empresa_id = l.empresa_id AND k.codigo = l.cuenta
		WHERE c.empresa_id=$1 AND c.anio=$2 AND c.mes BETWEEN $3 AND $4 AND c.estado='V'
		ORDER BY c.mes, c.subdiario, c.numero, l.secuencia`, empresa, anio, mesDesde, mesHasta)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	d := &Diario{}
	for rows.Next() {
		var id int64
		var e DiarioEntry
		var l DiarioLine
		var dh string
		var imp money.Amount
		if err := rows.Scan(&id, &e.Subdiario, &e.Numero, &e.Fecha, &e.Glosa, &l.Cuenta, &l.CuentaDesc, &l.Anexo, &l.Glosa, &l.Doc,
			&dh, &imp); err != nil {
			return nil, err
		}
		if n := len(d.Entries); n == 0 || d.Entries[n-1].ID != id {
			e.ID = id
			d.Entries = append(d.Entries, e)
		}
		cur := &d.Entries[len(d.Entries)-1]
		if dh == "D" {
			l.Debe = imp
			cur.Debe += imp
			d.Debe += imp
		} else {
			l.Haber = imp
			cur.Haber += imp
			d.Haber += imp
		}
		cur.Lines = append(cur.Lines, l)
	}
	return d, rows.Err()
}

type MayorMov struct {
	Fecha                    time.Time
	Subdiario, Numero, Glosa string
	Anexo, Doc               string
	Debe, Haber, Saldo       money.Amount
}

type MayorCuenta struct {
	Cuenta, Descripcion string
	SaldoAnterior       money.Amount
	Movs                []MayorMov
	Debe, Haber, Saldo  money.Amount
}

// Mayor returns, per account, the balance brought forward from earlier
// months of the year plus each movement with a running balance (debit
// positive).
func (s *Service) Mayor(ctx context.Context, empresa, anio, mesDesde, mesHasta int, desde, hasta, moneda string) ([]MayorCuenta, error) {
	if hasta == "" {
		hasta = "99999999"
	}
	col := amountCol(moneda)
	accounts := map[string]*MayorCuenta{}
	get := func(code, desc string) *MayorCuenta {
		if a, ok := accounts[code]; ok {
			return a
		}
		a := &MayorCuenta{Cuenta: code, Descripcion: desc}
		accounts[code] = a
		return a
	}

	prev, err := s.pool.Query(ctx, `SELECT l.cuenta, COALESCE(k.descripcion,''),
			SUM(CASE WHEN l.dh='D' THEN `+col+` ELSE -`+col+` END)::text
		FROM comprobantes c JOIN comprobante_lineas l ON l.comprobante_id=c.id
		LEFT JOIN cuentas k ON k.empresa_id=l.empresa_id AND k.codigo=l.cuenta
		WHERE c.empresa_id=$1 AND c.anio=$2 AND c.mes < $3 AND c.estado='V' AND l.cuenta BETWEEN $4 AND $5
		GROUP BY l.cuenta, k.descripcion`, empresa, anio, mesDesde, desde, hasta)
	if err != nil {
		return nil, err
	}
	for prev.Next() {
		var code, desc string
		var saldo money.Amount
		if err := prev.Scan(&code, &desc, &saldo); err != nil {
			prev.Close()
			return nil, err
		}
		a := get(code, desc)
		a.SaldoAnterior, a.Saldo = saldo, saldo
	}
	prev.Close()
	if err := prev.Err(); err != nil {
		return nil, err
	}

	rows, err := s.pool.Query(ctx, `SELECT l.cuenta, COALESCE(k.descripcion,''), c.fecha, c.subdiario, c.numero, l.glosa,
			l.anexo_codigo, CASE WHEN l.num_doc <> '' THEN l.tipo_doc || ' ' || l.num_doc ELSE '' END, l.dh, `+col+`::text
		FROM comprobantes c JOIN comprobante_lineas l ON l.comprobante_id=c.id
		LEFT JOIN cuentas k ON k.empresa_id=l.empresa_id AND k.codigo=l.cuenta
		WHERE c.empresa_id=$1 AND c.anio=$2 AND c.mes BETWEEN $3 AND $4 AND c.estado='V' AND l.cuenta BETWEEN $5 AND $6
		ORDER BY l.cuenta, c.fecha, c.subdiario, c.numero, l.secuencia`, empresa, anio, mesDesde, mesHasta, desde, hasta)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var code, desc, dh string
		var m MayorMov
		var imp money.Amount
		if err := rows.Scan(&code, &desc, &m.Fecha, &m.Subdiario, &m.Numero, &m.Glosa, &m.Anexo, &m.Doc, &dh, &imp); err != nil {
			return nil, err
		}
		a := get(code, desc)
		if dh == "D" {
			m.Debe = imp
			a.Debe += imp
			a.Saldo += imp
		} else {
			m.Haber = imp
			a.Haber += imp
			a.Saldo -= imp
		}
		m.Saldo = a.Saldo
		a.Movs = append(a.Movs, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]MayorCuenta, 0, len(accounts))
	for _, a := range accounts {
		out = append(out, *a)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Cuenta < out[j].Cuenta })
	return out, nil
}

// BalanceRow is one line of the PCGE eight-column worksheet.
type BalanceRow struct {
	Cuenta, Descripcion string
	Debe, Haber         money.Amount // sumas del mayor
	Deudor, Acreedor    money.Amount // saldos
	Activo, Pasivo      money.Amount // inventario (clases 1-5)
	Perdidas, Ganancias money.Amount // resultados por naturaleza (60-69, 70-78)
	FuncPerdidas        money.Amount // resultados por función (69 y clase 9, 70-78)
	FuncGanancias       money.Amount
}

type Balance struct {
	Rows      []BalanceRow
	Total     BalanceRow
	Resultado BalanceRow // the balancing line: utilidad or pérdida del ejercicio
	// ConFuncion is set when the company posts class 9 destinations; without
	// them the function columns would only show income and mislead.
	ConFuncion bool
}

func (b *BalanceRow) add(o BalanceRow) {
	b.Debe += o.Debe
	b.Haber += o.Haber
	b.Deudor += o.Deudor
	b.Acreedor += o.Acreedor
	b.Activo += o.Activo
	b.Pasivo += o.Pasivo
	b.Perdidas += o.Perdidas
	b.Ganancias += o.Ganancias
	b.FuncPerdidas += o.FuncPerdidas
	b.FuncGanancias += o.FuncGanancias
}

// Balance groups the year's movements up to mesHasta by the first
// `digitos` characters of the account (0 = full imputable account).
func (s *Service) Balance(ctx context.Context, empresa, anio, mesHasta, digitos int, moneda string) (*Balance, error) {
	pais, err := s.Pais(ctx, empresa)
	if err != nil {
		return nil, err
	}
	col := amountCol(moneda)
	group := "l.cuenta"
	args := []any{empresa, anio, mesHasta}
	if digitos > 0 {
		group = "left(l.cuenta, $4)"
		args = append(args, digitos)
	}
	rows, err := s.pool.Query(ctx, `SELECT g.cuenta, COALESCE(k.descripcion, ''), g.debe::text, g.haber::text FROM (
			SELECT `+group+` AS cuenta,
				SUM(CASE WHEN l.dh='D' THEN `+col+` ELSE 0 END) AS debe,
				SUM(CASE WHEN l.dh='H' THEN `+col+` ELSE 0 END) AS haber
			FROM comprobantes c JOIN comprobante_lineas l ON l.comprobante_id=c.id
			WHERE c.empresa_id=$1 AND c.anio=$2 AND c.mes <= $3 AND c.estado='V'
			GROUP BY 1) g
		LEFT JOIN cuentas k ON k.empresa_id=$1 AND k.codigo=g.cuenta
		ORDER BY g.cuenta`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	b := &Balance{}
	for rows.Next() {
		var r BalanceRow
		if err := rows.Scan(&r.Cuenta, &r.Descripcion, &r.Debe, &r.Haber); err != nil {
			return nil, err
		}
		saldo := r.Debe - r.Haber
		if saldo >= 0 {
			r.Deudor = saldo
		} else {
			r.Acreedor = -saldo
		}
		classify(&r, pais.ClasificarBalance(r.Cuenta))
		if pais.EsDestino(r.Cuenta) {
			b.ConFuncion = true
		}
		b.Rows = append(b.Rows, r)
		b.Total.add(r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	b.Total.Descripcion = "TOTALES"
	// The result of the year balances inventory against results.
	res := b.Total.Ganancias - b.Total.Perdidas
	resF := b.Total.FuncGanancias - b.Total.FuncPerdidas
	if res >= 0 {
		b.Resultado = BalanceRow{Descripcion: "UTILIDAD DEL EJERCICIO", Pasivo: res, Perdidas: res}
	} else {
		b.Resultado = BalanceRow{Descripcion: "PÉRDIDA DEL EJERCICIO", Activo: -res, Ganancias: -res}
	}
	if resF >= 0 {
		b.Resultado.FuncPerdidas = resF
	} else {
		b.Resultado.FuncGanancias = -resF
	}
	return b, nil
}

// classify copies the balance into the worksheet columns the country
// assigns to the account.
func classify(r *BalanceRow, c L.Columnas) {
	if c.Inventario {
		r.Activo, r.Pasivo = r.Deudor, r.Acreedor
	}
	if c.Naturaleza {
		r.Perdidas, r.Ganancias = r.Deudor, r.Acreedor
	}
	if c.Funcion {
		r.FuncPerdidas, r.FuncGanancias = r.Deudor, r.Acreedor
	}
}

package inventario

import (
	"context"
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"

	"contabb/internal/localization/pe"
	"contabb/internal/money"
)

// Bien is a stocked good as the reports show it.
type Bien struct {
	Codigo, Descripcion, Unidad string
	Categoria, TipoExistencia   string
	CodigoSunat                 string
	Minimo                      float64
	Lotes                       bool
}

func (s *Service) bienes(ctx context.Context, empresa int) (map[string]Bien, error) {
	rows, err := s.pool.Query(ctx, `SELECT codigo, descripcion, unidad, categoria, tipo_existencia, codigo_sunat, stock_minimo::float8, lotes
		FROM productos WHERE empresa_id=$1 AND inventariable`, empresa)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Bien])
	if err != nil {
		return nil, err
	}
	m := make(map[string]Bien, len(list))
	for _, b := range list {
		m[b.Codigo] = b
	}
	return m, nil
}

// FilaStock is the stock of a good at a date.
type FilaStock struct {
	Bien
	Cantidad float64
	Unitario float64
	Total    money.Amount
	Negativo bool
	Detalle  []Existencia // by warehouse and lot
}

// BajoMinimo tells whether the stock is below the good's minimum.
func (f FilaStock) BajoMinimo() bool { return f.Minimo > 0 && f.Cantidad < f.Minimo }

// Stock lists the stock of every stocked good at a date, of one warehouse
// or all, valued at its cost.
func (s *Service) Stock(ctx context.Context, empresa int, fecha time.Time, almacen string) ([]FilaStock, error) {
	calc, err := s.Calcular(ctx, empresa, fecha, "")
	if err != nil {
		return nil, err
	}
	bienes, err := s.bienes(ctx, empresa)
	if err != nil {
		return nil, err
	}
	var out []FilaStock
	for _, b := range bienes {
		f := FilaStock{Bien: b}
		if sd := calc.Saldos[b.Codigo]; sd != nil {
			f.Unitario, f.Negativo = sd.Unitario, sd.Negativo
			if almacen == "" {
				f.Cantidad, f.Total = sd.Cantidad, sd.Total
			}
		}
		for _, x := range calc.Existencias {
			if x.Producto != b.Codigo || (almacen != "" && x.Almacen != almacen) {
				continue
			}
			f.Detalle = append(f.Detalle, x)
			if almacen != "" {
				f.Cantidad += x.Cantidad
			}
		}
		if almacen != "" {
			f.Total = money.Amount(math.Round(f.Cantidad * f.Unitario * 100))
		}
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Descripcion < out[j].Descripcion })
	return out, nil
}

// Kardex is the kardex of a good between two dates.
type Kardex struct {
	Bien
	Metodo                    string
	Desde, Hasta              time.Time
	InicialCantidad           float64
	InicialUnitario           float64
	InicialTotal              money.Amount
	Movs                      []Mov
	EntradaCantidad           float64
	SalidaCantidad            float64
	EntradaTotal, SalidaTotal money.Amount
}

// KardexDe computes the kardex of a good between two dates.
func (s *Service) KardexDe(ctx context.Context, empresa int, producto string, desde, hasta time.Time) (*Kardex, error) {
	bienes, err := s.bienes(ctx, empresa)
	if err != nil {
		return nil, err
	}
	b, ok := bienes[producto]
	if !ok {
		return nil, fmt.Errorf("el producto %s no es inventariable", producto)
	}
	calc, err := s.Calcular(ctx, empresa, hasta, producto)
	if err != nil {
		return nil, err
	}
	k := &Kardex{Bien: b, Metodo: calc.Metodo, Desde: desde, Hasta: hasta}
	for _, m := range calc.Movs {
		if m.Fecha.Before(desde) {
			k.InicialCantidad, k.InicialUnitario, k.InicialTotal = m.SaldoCantidad, m.SaldoUnitario, m.SaldoTotal
			continue
		}
		if m.Transferencia {
			continue // a transfer does not change the good's stock or cost
		}
		k.Movs = append(k.Movs, m)
		if m.Tipo == "E" {
			k.EntradaCantidad += m.Cantidad
			k.EntradaTotal += m.Total
		} else {
			k.SalidaCantidad += m.Cantidad
			k.SalidaTotal += m.Total
		}
	}
	return k, nil
}

// LineasPLE builds the lines of the inventory books of a month: for each
// good, its opening balance and its movements.
func (s *Service) LineasPLE(ctx context.Context, empresa, anio, mes int) ([]pe.LineaKardex, error) {
	desde := time.Date(anio, time.Month(mes), 1, 0, 0, 0, 0, time.UTC)
	calc, err := s.Calcular(ctx, empresa, finDeMes(anio, mes), "")
	if err != nil {
		return nil, err
	}
	bienes, err := s.bienes(ctx, empresa)
	if err != nil {
		return nil, err
	}
	est := map[string]string{}
	rows, err := s.pool.Query(ctx, `SELECT codigo, establecimiento FROM almacenes WHERE empresa_id=$1`, empresa)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var c, e string
		rows.Scan(&c, &e)
		est[c] = e
	}
	rows.Close()
	establecimiento := func(a string) string {
		if e := est[a]; e != "" {
			return e
		}
		return "0000"
	}

	type inicial struct {
		cant, unit float64
		total      money.Amount
		almacen    string
	}
	iniciales := map[string]*inicial{}
	porBien := map[string][]Mov{}
	for _, m := range calc.Movs {
		if m.Fecha.Before(desde) {
			iniciales[m.Producto] = &inicial{m.SaldoCantidad, m.SaldoUnitario, m.SaldoTotal, m.Almacen}
			continue
		}
		if m.Transferencia {
			continue
		}
		porBien[m.Producto] = append(porBien[m.Producto], m)
	}
	codigos := make([]string, 0, len(bienes))
	for c := range bienes {
		if iniciales[c] != nil || len(porBien[c]) > 0 {
			codigos = append(codigos, c)
		}
	}
	sort.Strings(codigos)
	var out []pe.LineaKardex
	n := 0
	for _, c := range codigos {
		b := bienes[c]
		base := pe.LineaKardex{TipoExistencia: b.TipoExistencia, Codigo: b.Codigo, CodigoSunat: b.CodigoSunat, Descripcion: b.Descripcion,
			Unidad: b.Unidad, Metodo: calc.Metodo}
		// the month opens with the balance it brings, if any
		if ini := iniciales[c]; ini != nil {
			n++
			l := base
			l.CUO, l.Correlativo, l.Establecimiento = fmt.Sprintf("SI%d%02d%s", anio, mes, c), fmt.Sprintf("A%09d", n), establecimiento(ini.almacen)
			l.Fecha, l.DocTipo, l.Operacion = desde, "00", "16"
			l.EntradaCantidad, l.EntradaUnitario, l.EntradaTotal = ini.cant, ini.unit, ini.total
			l.SaldoCantidad, l.SaldoUnitario, l.SaldoTotal = ini.cant, ini.unit, ini.total
			out = append(out, l)
		}
		for _, m := range porBien[c] {
			n++
			l := base
			l.CUO, l.Correlativo, l.Establecimiento = fmt.Sprintf("%s%d", m.Origen, m.OrigenID), fmt.Sprintf("M%09d", n), establecimiento(m.Almacen)
			l.Fecha, l.DocTipo, l.Serie, l.Numero, l.Operacion = m.Fecha, m.DocTipo, m.DocSerie, m.DocNumero, m.Operacion
			if m.Tipo == "E" {
				l.EntradaCantidad, l.EntradaUnitario, l.EntradaTotal = m.Cantidad, m.CostoUnitario, m.Total
			} else {
				l.SalidaCantidad, l.SalidaUnitario, l.SalidaTotal = m.Cantidad, m.CostoUnitario, m.Total
			}
			l.SaldoCantidad, l.SaldoUnitario, l.SaldoTotal = m.SaldoCantidad, m.SaldoUnitario, m.SaldoTotal
			out = append(out, l)
		}
	}
	return out, nil
}

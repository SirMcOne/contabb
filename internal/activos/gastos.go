package activos

import (
	"context"
	"sort"

	"github.com/jackc/pgx/v5"

	"contabb/internal/contab"
	"contabb/internal/etiquetas"
	"contabb/internal/money"
)

// ImporteCuenta is an expense account's amount.
type ImporteCuenta struct {
	Cuenta, Descripcion string
	Importe             money.Amount
}

// FilaGasto is a cost center of the expense statement: what was posted to
// it directly, by account, and its total with its children's.
type FilaGasto struct {
	Centro, Descripcion string
	Nivel               int
	Cuentas             []ImporteCuenta
	Propio              money.Amount
	Total               money.Amount
}

// EstadoGastos is the depreciation and amortisation expense of a range of
// months as posted: by cost center (with the hierarchy's subtotals), by
// account and by category. It reads each month's split, so it equals the
// ledger even if splits changed later.
type EstadoGastos struct {
	Anio, Desde, Hasta int
	Centros            []FilaGasto
	Cuentas            []ImporteCuenta
	Categorias         []ImporteCuenta
	Etiquetas          []ImporteCuenta // by the tag of a dimension, when grouped by one
	Total              money.Amount
}

// FiltroGastos narrows the statement to a tag (zero: all) and groups it by
// the tags of a dimension (Grupos: asset id to tag name; nil: no grouping).
type FiltroGastos struct {
	Etiqueta int
	Grupos   map[int64]string
}

func (s *Service) GastosDepreciacion(ctx context.Context, empresa, anio, desde, hasta int, f FiltroGastos) (EstadoGastos, error) {
	e := EstadoGastos{Anio: anio, Desde: desde, Hasta: hasta}
	rows, err := s.pool.Query(ctx, `SELECT g.activo_id, g.centro, g.cuenta, COALESCE(c.descripcion, ''), k.codigo || ' · ' || k.descripcion,
			sum(g.importe)
		FROM activos_depreciacion_cc g JOIN activos a ON a.id = g.activo_id JOIN activo_categorias k ON k.id = a.categoria_id
		LEFT JOIN cuentas c ON c.empresa_id = g.empresa_id AND c.codigo = g.cuenta
		WHERE g.empresa_id=$1 AND g.anio=$2 AND g.mes BETWEEN $3 AND $4 AND `+etiquetas.FiltroActivo(5)+`
		GROUP BY g.activo_id, g.centro, g.cuenta, c.descripcion, k.codigo, k.descripcion`, empresa, anio, desde, hasta, f.Etiqueta)
	if err != nil {
		return e, err
	}
	type fila struct {
		Activo                                 int64
		Centro, Cuenta, Descripcion, Categoria string
		Importe                                money.Amount
	}
	datos, err := pgx.CollectRows(rows, pgx.RowToStructByPos[fila])
	if err != nil {
		return e, err
	}
	centros, err := s.contab.CentrosCosto(ctx, empresa)
	if err != nil {
		return e, err
	}
	existentes := map[string]bool{}
	pos := map[string]int{}
	for i, c := range centros {
		existentes[c.Clave] = true
		pos[c.Clave] = i
		e.Centros = append(e.Centros, FilaGasto{Centro: c.Clave, Descripcion: c.Descripcion, Nivel: c.Nivel})
	}
	sinCentro := -1
	cuentas := map[string]*ImporteCuenta{}
	categorias := map[string]money.Amount{}
	grupos := map[string]money.Amount{}
	for _, d := range datos {
		e.Total += d.Importe
		categorias[d.Categoria] += d.Importe
		if f.Grupos != nil {
			g, ok := f.Grupos[d.Activo]
			if !ok {
				g = "Sin etiqueta"
			}
			grupos[g] += d.Importe
		}
		if cuentas[d.Cuenta] == nil {
			cuentas[d.Cuenta] = &ImporteCuenta{Cuenta: d.Cuenta, Descripcion: d.Descripcion}
		}
		cuentas[d.Cuenta].Importe += d.Importe
		i, ok := pos[d.Centro]
		if !ok { // no cost center, or one deleted since
			if sinCentro < 0 {
				sinCentro = len(e.Centros)
				e.Centros = append(e.Centros, FilaGasto{Descripcion: "Sin centro de costo", Nivel: 1})
			}
			i = sinCentro
			if d.Centro != "" {
				e.Centros[i].Descripcion = "Sin centro de costo vigente"
			}
		}
		f := &e.Centros[i]
		f.Propio += d.Importe
		f.Cuentas = agregarCuenta(f.Cuentas, d.Cuenta, d.Descripcion, d.Importe)
		// the amount adds up in the center and all its parents
		if ok {
			for _, c := range contab.Ancestros(d.Centro, existentes) {
				e.Centros[pos[c]].Total += d.Importe
			}
		} else {
			f.Total += d.Importe
		}
	}
	var visibles []FilaGasto
	for _, f := range e.Centros {
		if f.Total != 0 {
			visibles = append(visibles, f)
		}
	}
	e.Centros = visibles
	for _, c := range cuentas {
		e.Cuentas = append(e.Cuentas, *c)
	}
	sort.Slice(e.Cuentas, func(i, j int) bool { return e.Cuentas[i].Cuenta < e.Cuentas[j].Cuenta })
	for k, v := range categorias {
		e.Categorias = append(e.Categorias, ImporteCuenta{Descripcion: k, Importe: v})
	}
	sort.Slice(e.Categorias, func(i, j int) bool { return e.Categorias[i].Descripcion < e.Categorias[j].Descripcion })
	for k, v := range grupos {
		e.Etiquetas = append(e.Etiquetas, ImporteCuenta{Descripcion: k, Importe: v})
	}
	sort.Slice(e.Etiquetas, func(i, j int) bool { return e.Etiquetas[i].Descripcion < e.Etiquetas[j].Descripcion })
	return e, nil
}

func agregarCuenta(list []ImporteCuenta, cuenta, desc string, importe money.Amount) []ImporteCuenta {
	for i := range list {
		if list[i].Cuenta == cuenta {
			list[i].Importe += importe
			return list
		}
	}
	list = append(list, ImporteCuenta{Cuenta: cuenta, Descripcion: desc, Importe: importe})
	sort.Slice(list, func(i, j int) bool { return list[i].Cuenta < list[j].Cuenta })
	return list
}

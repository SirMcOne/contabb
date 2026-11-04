package activos

import (
	"context"
	"fmt"
	"strings"

	"contabb/internal/contab"
	"contabb/internal/money"
)

// Reparto is an asset's share of its expense in a cost center.
type Reparto struct {
	Centro     string
	Porcentaje money.Rate // six decimals
}

// ParteCC is an amount of a cost center.
type ParteCC struct {
	Centro  string
	Importe money.Amount
}

// Repartir splits an amount among the asset's cost centers by their
// percentages, the last one taking the rounding remainder; without a
// split it all goes to the asset's cost center.
func (a Activo) Repartir(importe money.Amount) []ParteCC {
	if len(a.Centros) == 0 {
		return []ParteCC{{a.CentroCosto, importe}}
	}
	out := make([]ParteCC, len(a.Centros))
	var asignado money.Amount
	for i, r := range a.Centros {
		out[i].Centro = r.Centro
		if i == len(a.Centros)-1 {
			out[i].Importe = importe - asignado
		} else {
			out[i].Importe = porcion(money.PreciseFrom(importe), r.Porcentaje).Cents()
		}
		asignado += out[i].Importe
	}
	return out
}

// repartos reads the cost center splits of an asset, or of every asset of
// the company when id is 0.
func (s *Service) repartos(ctx context.Context, empresa int, id int64) (map[int64][]Reparto, error) {
	rows, err := s.pool.Query(ctx, `SELECT activo_id, centro, porcentaje FROM activo_centros WHERE empresa_id=$1 AND ($2 = 0 OR activo_id = $2)
		ORDER BY activo_id, porcentaje DESC, centro`, empresa, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]Reparto{}
	for rows.Next() {
		var aid int64
		var r Reparto
		if err := rows.Scan(&aid, &r.Centro, &r.Porcentaje); err != nil {
			return nil, err
		}
		out[aid] = append(out[aid], r)
	}
	return out, rows.Err()
}

// validarReparto checks a split: existing cost centers, each once,
// adding up to 100 %. A split of a single center is just the asset's cost
// center.
func (s *Service) validarReparto(ctx context.Context, empresa int, a *Activo) contab.ValidationError {
	var limpio []Reparto
	for _, r := range a.Centros {
		r.Centro = strings.TrimSpace(r.Centro)
		if r.Centro != "" || r.Porcentaje != 0 {
			limpio = append(limpio, r)
		}
	}
	a.Centros = limpio
	if len(a.Centros) == 0 {
		return nil
	}
	var errs contab.ValidationError
	vistos := map[string]bool{}
	var suma money.Rate
	for _, r := range a.Centros {
		var existe bool
		s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM tablas_generales WHERE empresa_id=$1 AND tabla=$2 AND clave=$3)`,
			empresa, contab.TablaCentrosCosto, r.Centro).Scan(&existe)
		switch {
		case r.Centro == "":
			errs = append(errs, "indique el centro de costo de cada porcentaje del reparto")
		case !existe:
			errs = append(errs, fmt.Sprintf("el centro de costo %s no existe", r.Centro))
		case vistos[r.Centro]:
			errs = append(errs, fmt.Sprintf("el centro de costo %s se repite en el reparto", r.Centro))
		}
		if r.Porcentaje <= 0 {
			errs = append(errs, "cada porcentaje del reparto debe ser mayor que cero")
		}
		vistos[r.Centro] = true
		suma += r.Porcentaje
	}
	if suma != cien {
		errs = append(errs, fmt.Sprintf("el reparto entre centros de costo suma %s %%; debe sumar 100 %%", suma.Display()))
	}
	if len(errs) > 0 {
		return errs
	}
	if len(a.Centros) == 1 {
		a.CentroCosto, a.Centros = a.Centros[0].Centro, nil
	} else if a.CentroCosto == "" {
		a.CentroCosto = a.Centros[0].Centro
	}
	return nil
}

func (s *Service) guardarReparto(ctx context.Context, empresa int, a Activo) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `DELETE FROM activo_centros WHERE activo_id=$1 AND empresa_id=$2`, a.ID, empresa); err != nil {
		return err
	}
	for _, r := range a.Centros {
		if _, err := tx.Exec(ctx, `INSERT INTO activo_centros (empresa_id, activo_id, centro, porcentaje) VALUES ($1,$2,$3,$4)`,
			empresa, a.ID, r.Centro, r.Porcentaje); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

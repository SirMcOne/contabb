package contab

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"
)

// destinoNaturaleza are the accounts whose class 9 destination follows
// the cost center by default: expenses by nature 62 to 66 and 68 (67,
// financial, and 69 keep their account's own).
var destinoNaturaleza = regexp.MustCompile(`^(62|63|64|65|66|68)`)

// DestinoPorCentro tells whether a new account follows its lines' cost
// center for the class 9 destination.
func DestinoPorCentro(codigo string) bool { return destinoNaturaleza.MatchString(codigo) }

type destino struct{ cargo, abono string }

func loadDestinos(ctx context.Context, tx pgx.Tx, empresa int) (map[string]destino, error) {
	rows, err := tx.Query(ctx, `SELECT centro, cta_cargo, cta_abono FROM centro_costo_destinos WHERE empresa_id=$1`, empresa)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]destino{}
	for rows.Next() {
		var c string
		var d destino
		if err := rows.Scan(&c, &d.cargo, &d.abono); err != nil {
			return nil, err
		}
		out[c] = d
	}
	return out, rows.Err()
}

// destinoDe is the destination of a cost center: its own, or that of its
// nearest parent (the longest code it begins with).
func destinoDe(destinos map[string]destino, centro string) (destino, bool) {
	for c := centro; c != ""; c = c[:len(c)-1] {
		if d, ok := destinos[c]; ok {
			return d, true
		}
	}
	return destino{}, false
}

// CentroCosto is a cost center with its place in the hierarchy (from its
// code: a center's parent is the longest other code it begins with) and
// its class 9 destination.
type CentroCosto struct {
	Clave, Descripcion string
	Padre              string
	Nivel              int // 1 for the top level
	CtaCargo, CtaAbono string
	// destination inherited from a parent when it has none of its own
	Heredado       string
	HCargo, HAbono string
}

// CentrosCosto lists the company's cost centers in tree order.
func (s *Service) CentrosCosto(ctx context.Context, empresa int) ([]CentroCosto, error) {
	rows, err := s.pool.Query(ctx, `SELECT t.clave, t.descripcion, COALESCE(d.cta_cargo, ''), COALESCE(d.cta_abono, '')
		FROM tablas_generales t LEFT JOIN centro_costo_destinos d ON d.empresa_id = t.empresa_id AND d.centro = t.clave
		WHERE t.empresa_id=$1 AND t.tabla=$2`, empresa, TablaCentrosCosto)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (CentroCosto, error) {
		var c CentroCosto
		err := r.Scan(&c.Clave, &c.Descripcion, &c.CtaCargo, &c.CtaAbono)
		return c, err
	})
	if err != nil {
		return nil, err
	}
	return Jerarquia(list), nil
}

// Jerarquia orders cost centers as a tree and fills each one's parent,
// level and inherited destination.
func Jerarquia(list []CentroCosto) []CentroCosto {
	sort.Slice(list, func(i, j int) bool { return list[i].Clave < list[j].Clave })
	pos := map[string]int{}
	for i, c := range list {
		pos[c.Clave] = i
	}
	for i := range list {
		c := &list[i]
		for p := c.Clave[:max(len(c.Clave)-1, 0)]; p != ""; p = p[:len(p)-1] {
			if _, ok := pos[p]; ok {
				c.Padre = p
				break
			}
		}
	}
	var nivel func(i int) int
	nivel = func(i int) int {
		if list[i].Padre == "" {
			return 1
		}
		return nivel(pos[list[i].Padre]) + 1
	}
	for i := range list {
		c := &list[i]
		c.Nivel = nivel(i)
		if c.CtaCargo != "" {
			continue
		}
		for p := c.Padre; p != ""; p = list[pos[p]].Padre {
			if x := list[pos[p]]; x.CtaCargo != "" {
				c.Heredado, c.HCargo, c.HAbono = x.Clave, x.CtaCargo, x.CtaAbono
				break
			}
		}
	}
	return list
}

// Ancestros are a cost center and its parents, nearest first, among the
// codes given.
func Ancestros(centro string, existentes map[string]bool) []string {
	var out []string
	for c := centro; c != ""; c = c[:len(c)-1] {
		if existentes[c] {
			out = append(out, c)
		}
	}
	return out
}

// GuardarDestino sets (or, with both accounts empty, removes) the class 9
// destination of a cost center: a class 9 account against a 79 one.
func (s *Service) GuardarDestino(ctx context.Context, empresa int, centro, cargo, abono string) error {
	centro, cargo, abono = strings.TrimSpace(centro), strings.TrimSpace(cargo), strings.TrimSpace(abono)
	var existe bool
	s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM tablas_generales WHERE empresa_id=$1 AND tabla=$2 AND clave=$3)`,
		empresa, TablaCentrosCosto, centro).Scan(&existe)
	if !existe {
		return ValidationError{fmt.Sprintf("el centro de costo %s no existe", centro)}
	}
	if cargo == "" && abono == "" {
		_, err := s.pool.Exec(ctx, `DELETE FROM centro_costo_destinos WHERE empresa_id=$1 AND centro=$2`, empresa, centro)
		return err
	}
	if err := s.ValidarDestino(ctx, empresa, cargo, abono); err != nil {
		return err
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO centro_costo_destinos (empresa_id, centro, cta_cargo, cta_abono) VALUES ($1,$2,$3,$4)
		ON CONFLICT (empresa_id, centro) DO UPDATE SET cta_cargo=EXCLUDED.cta_cargo, cta_abono=EXCLUDED.cta_abono`, empresa, centro, cargo, abono)
	return err
}

// ValidarDestino checks a destination pair: a class 9 account against a
// 79 one, both taking entries. Both empty is no destination.
func (s *Service) ValidarDestino(ctx context.Context, empresa int, cargo, abono string) error {
	cargo, abono = strings.TrimSpace(cargo), strings.TrimSpace(abono)
	if cargo == "" && abono == "" {
		return nil
	}
	var errs ValidationError
	if !strings.HasPrefix(cargo, "9") {
		errs = append(errs, "la cuenta de destino debe ser de la clase 9")
	}
	if !strings.HasPrefix(abono, "79") {
		errs = append(errs, "la contrapartida del destino debe ser de la 79 (cargas imputables a cuentas de costos y gastos)")
	}
	for _, c := range []string{cargo, abono} {
		if c == "" {
			continue
		}
		var imputable, activo bool
		err := s.pool.QueryRow(ctx, `SELECT imputable, activo FROM cuentas WHERE empresa_id=$1 AND codigo=$2`, empresa, c).Scan(&imputable, &activo)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			errs = append(errs, fmt.Sprintf("la cuenta %s no existe", c))
		case err != nil:
			return err
		case !imputable || !activo:
			errs = append(errs, fmt.Sprintf("la cuenta %s no admite movimiento", c))
		}
	}
	if len(errs) > 0 {
		return errs
	}
	return nil
}

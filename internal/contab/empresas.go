package contab

import (
	"bytes"
	"context"
	"fmt"
	"strings"

	L "contabb/internal/localization"
)

// CrearEmpresa registers a company of a country (empty = the default one)
// with the starting tables and chart of accounts of its localization, and
// returns its id.
func (s *Service) CrearEmpresa(ctx context.Context, codigo, nombre, idFiscal, pais string) (int, error) {
	return s.CrearEmpresaConPlan(ctx, codigo, nombre, idFiscal, pais, "")
}

// PlanesDe lists the charts of accounts a country offers besides the
// short starting one.
func PlanesDe(pais string) []L.PlanCuentas {
	if pais == "" {
		pais = L.Defecto
	}
	loc, err := L.Obtener(pais)
	if err != nil {
		return nil
	}
	if p, ok := loc.(L.ConPlanes); ok {
		return p.Planes()
	}
	return nil
}

// CrearEmpresaConPlan is CrearEmpresa choosing the chart of accounts: the
// short starting one (plan "" or "basico") or one of PlanesDe by its key.
func (s *Service) CrearEmpresaConPlan(ctx context.Context, codigo, nombre, idFiscal, pais, plan string) (int, error) {
	codigo, nombre, idFiscal = strings.TrimSpace(codigo), strings.ToUpper(strings.TrimSpace(nombre)), strings.TrimSpace(idFiscal)
	if pais == "" {
		pais = L.Defecto
	}
	loc, err := L.Obtener(pais)
	if err != nil {
		return 0, ValidationError{err.Error()}
	}
	if codigo == "" || nombre == "" {
		return 0, ValidationError{"código y nombre son obligatorios"}
	}
	if idFiscal != "" && !loc.IDFiscalValido(idFiscal) {
		return 0, ValidationError{"el número de identificación fiscal no es válido"}
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	var id int
	if err := tx.QueryRow(ctx, `INSERT INTO empresas (codigo, nombre, ruc, pais) VALUES ($1,$2,$3,$4)
		ON CONFLICT (licencia_id, codigo) DO NOTHING RETURNING id`, codigo, nombre, idFiscal, loc.Codigo()).Scan(&id); err != nil {
		return 0, fmt.Errorf("la empresa %s ya existe o no se pudo crear: %w", codigo, err)
	}
	tablas, cuentas := loc.Semilla()
	var cuentasPlan []CuentaPlan
	if plan != "" && plan != "basico" {
		var csv []byte
		for _, p := range PlanesDe(loc.Codigo()) {
			if p.Clave == plan {
				csv = p.CSV
			}
		}
		if csv == nil {
			return 0, ValidationError{loc.Nombre() + " no tiene el plan de cuentas " + plan}
		}
		if cuentasPlan, err = LeerPlanCSV(bytes.NewReader(csv)); err != nil {
			return 0, err
		}
		cuentas = nil
	}
	for _, t := range tablas {
		if _, err := tx.Exec(ctx, `INSERT INTO tablas_generales (empresa_id, tabla, clave, descripcion, codigo_fiscal) VALUES ($1,$2,$3,$4,$5)`,
			id, t.Tabla, t.Clave, t.Descripcion, t.CodigoFiscal); err != nil {
			return 0, err
		}
	}
	for _, c := range cuentas {
		if _, err := tx.Exec(ctx, `INSERT INTO cuentas (empresa_id, codigo, descripcion, imputable, tipo_cuenta, nivel_saldo, tipo_anexo, destino_cc)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`, id, c.Codigo, c.Descripcion, c.Imputable, c.Tipo, c.Nivel, c.Anexo, DestinoPorCentro(c.Codigo)); err != nil {
			return 0, err
		}
	}
	if cuentasPlan != nil {
		if _, _, err := importarPlan(ctx, tx, id, cuentasPlan); err != nil {
			return 0, fmt.Errorf("plan de cuentas %s: %w", plan, err)
		}
	}
	return id, tx.Commit(ctx)
}

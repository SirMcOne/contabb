package contab

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/jackc/pgx/v5"
)

// CuentaPlan is an account as exported and imported (CSV or JSON). The
// file format is the same for every country.
type CuentaPlan struct {
	Codigo       string `json:"codigo"`
	Descripcion  string `json:"descripcion"`
	Imputable    bool   `json:"imputable"`
	TipoCuenta   string `json:"tipo_cuenta"`
	NivelSaldo   string `json:"nivel_saldo"`
	TipoAnexo    string `json:"tipo_anexo"`
	RequiereCC   bool   `json:"requiere_cc"`
	RequiereVenc bool   `json:"requiere_venc"`
	MonedaRef    string `json:"moneda_ref"`
	CtaCargo     string `json:"cta_cargo"`
	CtaAbono     string `json:"cta_abono"`
	Activo       bool   `json:"activo"`
}

var columnasPlan = []string{"codigo", "descripcion", "imputable", "tipo_cuenta", "nivel_saldo", "tipo_anexo",
	"requiere_cc", "requiere_venc", "moneda_ref", "cta_cargo", "cta_abono", "activo"}

// ExportarPlan returns the chart of accounts of a company.
func (s *Service) ExportarPlan(ctx context.Context, empresa int) ([]CuentaPlan, error) {
	rows, err := s.pool.Query(ctx, `SELECT codigo, descripcion, imputable, tipo_cuenta, nivel_saldo, tipo_anexo, requiere_cc,
		requiere_venc, moneda_ref, cta_cargo, cta_abono, activo FROM cuentas WHERE empresa_id=$1 ORDER BY codigo`, empresa)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CuentaPlan
	for rows.Next() {
		var c CuentaPlan
		if err := rows.Scan(&c.Codigo, &c.Descripcion, &c.Imputable, &c.TipoCuenta, &c.NivelSaldo, &c.TipoAnexo, &c.RequiereCC,
			&c.RequiereVenc, &c.MonedaRef, &c.CtaCargo, &c.CtaAbono, &c.Activo); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// EscribirPlanCSV writes the chart with a header row.
func EscribirPlanCSV(w io.Writer, plan []CuentaPlan) error {
	cw := csv.NewWriter(w)
	cw.Write(columnasPlan)
	b := func(v bool) string {
		if v {
			return "si"
		}
		return "no"
	}
	for _, c := range plan {
		cw.Write([]string{c.Codigo, c.Descripcion, b(c.Imputable), c.TipoCuenta, c.NivelSaldo, c.TipoAnexo, b(c.RequiereCC),
			b(c.RequiereVenc), c.MonedaRef, c.CtaCargo, c.CtaAbono, b(c.Activo)})
	}
	cw.Flush()
	return cw.Error()
}

// LeerPlanCSV reads accounts from a CSV whose first row names the columns.
func LeerPlanCSV(r io.Reader) ([]CuentaPlan, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	text := strings.TrimPrefix(string(data), string(rune(0xFEFF)))
	cr := csv.NewReader(strings.NewReader(text))
	if first, _, _ := strings.Cut(text, "\n"); strings.Count(first, ";") > strings.Count(first, ",") {
		cr.Comma = ';' // spreadsheets in Spanish locales save with semicolons
	}
	cr.FieldsPerRecord = -1
	recs, err := cr.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("CSV inválido: %w", err)
	}
	return leerPlanFilas(recs, 0)
}

// LeerPlanXLSX reads accounts from an Excel workbook: either contabb's own
// columns or a chart-of-accounts template with Spanish column names
// ("Cuenta", "Tipo de Cuenta"…), as other accounting systems export it.
func LeerPlanXLSX(r io.Reader) ([]CuentaPlan, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	hojas, err := leerXLSX(data)
	if err != nil {
		return nil, err
	}
	for _, h := range hojas {
		for i, fila := range h.Filas {
			if i > 10 {
				break
			}
			idx := cabeceraPlan(fila)
			_, cod := idx["codigo"]
			_, desc := idx["descripcion"]
			if cod && desc {
				return leerPlanFilas(h.Filas[i:], i)
			}
		}
	}
	return nil, ValidationError{"no se encontró una hoja con las columnas cuenta (o codigo) y descripción"}
}

// aliasPlan maps the column names of other systems' templates to
// contabb's.
var aliasPlan = map[string]string{
	"cuenta": "codigo", "tipo de cuenta": "tipo_cuenta", "nivel de saldo": "nivel_saldo", "tipo de anexo": "tipo_anexo",
	"acepta centro costo": "requiere_cc", "acepta centro de costo": "requiere_cc", "fecha de vencimiento": "requiere_venc",
	"moneda": "moneda_ref", "cuenta cargo": "cta_cargo", "cuenta abono": "cta_abono",
}

func cabeceraPlan(fila []string) map[string]int {
	idx := map[string]int{}
	for i, h := range fila {
		h = strings.ToLower(strings.Join(strings.Fields(h), " "))
		h = strings.NewReplacer("á", "a", "é", "e", "í", "i", "ó", "o", "ú", "u").Replace(h)
		if a, ok := aliasPlan[h]; ok {
			h = a
		}
		if _, dup := idx[h]; !dup {
			idx[h] = i
		}
	}
	return idx
}

// leerPlanFilas reads the rows of a table whose first row is the header;
// base is the position of that header in the file, for error messages.
// Rows without a numeric code (notes under the header of some templates)
// are skipped. Without an imputable column, the accounts with a
// type take entries or, without a type column either, those that have no
// sub-accounts in the file.
func leerPlanFilas(recs [][]string, base int) ([]CuentaPlan, error) {
	if len(recs) == 0 {
		return nil, ValidationError{"el archivo está vacío"}
	}
	idx := cabeceraPlan(recs[0])
	if _, ok := idx["codigo"]; !ok {
		return nil, ValidationError{"falta la columna codigo en la primera fila"}
	}
	if _, ok := idx["descripcion"]; !ok {
		return nil, ValidationError{"falta la columna descripcion en la primera fila"}
	}
	_, conImputable := idx["imputable"]
	_, plantilla := idx["campo"] // a template that documents each column in its first rows
	var errs ValidationError
	var out []CuentaPlan
	for n, rec := range recs[1:] {
		get := func(col string) string {
			if i, ok := idx[col]; ok && i < len(rec) {
				return strings.TrimSpace(rec[i])
			}
			return ""
		}
		fila := base + n + 2
		flag := func(col string, def bool) bool {
			v, err := parseSiNo(get(col), def)
			if err != nil {
				errs = append(errs, fmt.Sprintf("fila %d, %s: %v", fila, col, err))
			}
			return v
		}
		if strings.TrimSpace(strings.Join(rec, "")) == "" {
			continue
		}
		if plantilla && (get("codigo") == "" || strings.Trim(get("codigo"), "0123456789") != "") {
			continue
		}
		moneda := get("moneda_ref")
		if len(moneda) > 2 { // "MN Moneda Nacional"
			moneda = strings.ToUpper(moneda[:2])
		}
		out = append(out, CuentaPlan{
			Codigo: get("codigo"), Descripcion: get("descripcion"), Imputable: flag("imputable", true),
			TipoCuenta: get("tipo_cuenta"), NivelSaldo: get("nivel_saldo"), TipoAnexo: get("tipo_anexo"),
			RequiereCC: flag("requiere_cc", false), RequiereVenc: flag("requiere_venc", false), MonedaRef: moneda,
			CtaCargo: get("cta_cargo"), CtaAbono: get("cta_abono"), Activo: flag("activo", true),
		})
	}
	if len(errs) > 0 {
		return nil, errs
	}
	if !conImputable {
		_, conTipo := idx["tipo_cuenta"]
		for i := range out {
			if conTipo { // templates give the type only to the accounts that take entries
				out[i].Imputable = out[i].TipoCuenta != "" && out[i].TipoCuenta != "X"
				continue
			}
			out[i].Imputable = true
			for _, o := range out {
				if len(o.Codigo) > len(out[i].Codigo) && strings.HasPrefix(o.Codigo, out[i].Codigo) {
					out[i].Imputable = false
					break
				}
			}
		}
	}
	return out, nil
}

// LeerPlanJSON reads an array of accounts; imputable and activo default
// to true when missing.
func LeerPlanJSON(r io.Reader) ([]CuentaPlan, error) {
	var raw []map[string]json.RawMessage
	if err := json.NewDecoder(r).Decode(&raw); err != nil {
		return nil, fmt.Errorf("JSON inválido (se espera una lista de cuentas): %w", err)
	}
	out := make([]CuentaPlan, 0, len(raw))
	for i, m := range raw {
		c := CuentaPlan{Imputable: true, Activo: true}
		b, _ := json.Marshal(m)
		if err := json.Unmarshal(b, &c); err != nil {
			return nil, ValidationError{fmt.Sprintf("cuenta %d: %v", i+1, err)}
		}
		out = append(out, c)
	}
	return out, nil
}

func parseSiNo(v string, def bool) (bool, error) {
	switch strings.ToLower(v) {
	case "":
		return def, nil
	case "si", "sí", "s", "true", "1", "x", "yes", "y":
		return true, nil
	case "no", "n", "false", "0":
		return false, nil
	}
	return def, fmt.Errorf("valor %q, use si o no", v)
}

// ImportarPlan adds or updates the accounts of a company in one
// transaction: either every account is valid and stored, or none is.
// Accounts not in the file are left as they are.
func (s *Service) ImportarPlan(ctx context.Context, empresa int, plan []CuentaPlan) (nuevas, actualizadas int, err error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback(ctx)
	if nuevas, actualizadas, err = importarPlan(ctx, tx, empresa, plan); err != nil {
		return 0, 0, err
	}
	return nuevas, actualizadas, tx.Commit(ctx)
}

// importarPlan stores the accounts inside tx. Annex types the plan uses
// and the company lacks are added, named as in the country's tables.
func importarPlan(ctx context.Context, tx pgx.Tx, empresa int, plan []CuentaPlan) (nuevas, actualizadas int, err error) {
	if len(plan) == 0 {
		return 0, 0, ValidationError{"el archivo no tiene cuentas"}
	}
	existentes := map[string]bool{}
	rows, err := tx.Query(ctx, `SELECT codigo FROM cuentas WHERE empresa_id=$1`, empresa)
	if err != nil {
		return 0, 0, err
	}
	for rows.Next() {
		var c string
		rows.Scan(&c)
		existentes[c] = true
	}
	rows.Close()

	var errs ValidationError
	enArchivo := map[string]bool{}
	for i := range plan {
		c := &plan[i]
		c.Codigo = strings.TrimSpace(c.Codigo)
		c.Descripcion = strings.TrimSpace(c.Descripcion)
		c.TipoCuenta = strings.ToUpper(strings.TrimSpace(c.TipoCuenta))
		c.TipoAnexo = strings.ToUpper(strings.TrimSpace(c.TipoAnexo))
		c.MonedaRef = strings.ToUpper(strings.TrimSpace(c.MonedaRef))
		switch {
		case c.TipoCuenta == "V": // "gestión varias" are result accounts
			c.TipoCuenta = "G"
		case c.TipoCuenta == "" && !c.Imputable:
			c.TipoCuenta = "X"
		}
		if c.NivelSaldo == "" {
			c.NivelSaldo = "1"
		}
		pos := fmt.Sprintf("cuenta %s", c.Codigo)
		switch {
		case c.Codigo == "" || strings.Trim(c.Codigo, "0123456789") != "":
			errs = append(errs, fmt.Sprintf("fila %d: el código debe tener solo dígitos", i+1))
			continue
		case enArchivo[c.Codigo]:
			errs = append(errs, pos+": está repetida en el archivo")
		case c.Descripcion == "":
			errs = append(errs, pos+": falta la descripción")
		case c.NivelSaldo != "1" && c.NivelSaldo != "2" && c.NivelSaldo != "3":
			errs = append(errs, pos+": nivel_saldo debe ser 1, 2 o 3")
		}
		enArchivo[c.Codigo] = true
	}
	for _, c := range plan {
		for _, auto := range []string{c.CtaCargo, c.CtaAbono} {
			if auto != "" && !enArchivo[auto] && !existentes[auto] {
				errs = append(errs, fmt.Sprintf("cuenta %s: la cuenta automática %s no existe", c.Codigo, auto))
			}
		}
	}
	if len(errs) > 20 {
		errs = append(errs[:20], fmt.Sprintf("… y %d errores más", len(errs)-20))
	}
	if len(errs) > 0 {
		return 0, 0, errs
	}
	if err := crearTiposAnexo(ctx, tx, empresa, plan); err != nil {
		return 0, 0, err
	}
	// an account with entries keeps taking them even if the file makes it a title
	conMovimientos := map[string]bool{}
	rows, err = tx.Query(ctx, `SELECT DISTINCT cuenta FROM comprobante_lineas WHERE empresa_id=$1`, empresa)
	if err != nil {
		return 0, 0, err
	}
	for rows.Next() {
		var c string
		rows.Scan(&c)
		conMovimientos[c] = true
	}
	rows.Close()
	for i := range plan {
		if conMovimientos[plan[i].Codigo] && !plan[i].Imputable {
			plan[i].Imputable = true
		}
	}
	for _, c := range plan {
		if _, err := tx.Exec(ctx, `INSERT INTO cuentas (empresa_id, codigo, descripcion, imputable, tipo_cuenta, nivel_saldo, tipo_anexo,
				requiere_cc, requiere_venc, moneda_ref, cta_cargo, cta_abono, activo, destino_cc)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)
			ON CONFLICT (empresa_id, codigo) DO UPDATE SET descripcion=EXCLUDED.descripcion, imputable=EXCLUDED.imputable,
				tipo_cuenta=EXCLUDED.tipo_cuenta, nivel_saldo=EXCLUDED.nivel_saldo, tipo_anexo=EXCLUDED.tipo_anexo,
				requiere_cc=EXCLUDED.requiere_cc, requiere_venc=EXCLUDED.requiere_venc, moneda_ref=EXCLUDED.moneda_ref,
				cta_cargo=EXCLUDED.cta_cargo, cta_abono=EXCLUDED.cta_abono, activo=EXCLUDED.activo`,
			empresa, c.Codigo, c.Descripcion, c.Imputable, c.TipoCuenta, c.NivelSaldo, c.TipoAnexo, c.RequiereCC, c.RequiereVenc,
			c.MonedaRef, c.CtaCargo, c.CtaAbono, c.Activo, DestinoPorCentro(c.Codigo)); err != nil {
			return 0, 0, err
		}
		if existentes[c.Codigo] {
			actualizadas++
		} else {
			nuevas++
		}
	}
	return nuevas, actualizadas, nil
}

func crearTiposAnexo(ctx context.Context, tx pgx.Tx, empresa int, plan []CuentaPlan) error {
	pais, err := paisDe(ctx, tx, empresa)
	if err != nil {
		return err
	}
	nombres := map[string]string{}
	tablas, _ := pais.Semilla()
	for _, t := range tablas {
		if t.Tabla == TablaTiposAnexo {
			nombres[t.Clave] = t.Descripcion
		}
	}
	vistos := map[string]bool{}
	for _, c := range plan {
		if c.TipoAnexo == "" || vistos[c.TipoAnexo] {
			continue
		}
		vistos[c.TipoAnexo] = true
		nombre := nombres[c.TipoAnexo]
		if nombre == "" {
			nombre = "ANEXOS TIPO " + c.TipoAnexo
		}
		if _, err := tx.Exec(ctx, `INSERT INTO tablas_generales (empresa_id, tabla, clave, descripcion) VALUES ($1,$2,$3,$4)
			ON CONFLICT (empresa_id, tabla, clave) DO NOTHING`, empresa, TablaTiposAnexo, c.TipoAnexo, nombre); err != nil {
			return err
		}
	}
	return nil
}

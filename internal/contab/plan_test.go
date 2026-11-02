package contab

import (
	"archive/zip"
	"bytes"
	"fmt"
	"strings"
	"testing"
)

// xlsxPrueba builds a one-sheet workbook with inline strings.
func xlsxPrueba(t *testing.T, hoja string, filas [][]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	add := func(name, body string) {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(body))
	}
	add("xl/workbook.xml", `<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"
		xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets>
		<sheet name="Datos" sheetId="1" r:id="rId1"/><sheet name="`+hoja+`" sheetId="2" r:id="rId2"/></sheets></workbook>`)
	add("xl/_rels/workbook.xml.rels", `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
		<Relationship Id="rId1" Target="worksheets/sheet1.xml"/><Relationship Id="rId2" Target="/xl/worksheets/sheet2.xml"/></Relationships>`)
	add("xl/sharedStrings.xml", `<sst><si><t>Cuenta</t></si><si><r><t>Descrip</t></r><r><t>ción</t></r></si></sst>`)
	add("xl/worksheets/sheet1.xml", `<worksheet><sheetData><row><c r="A1" t="inlineStr"><is><t>sin plan</t></is></c></row></sheetData></worksheet>`)
	var sb strings.Builder
	sb.WriteString(`<worksheet><sheetData>`)
	for i, f := range filas {
		fmt.Fprintf(&sb, `<row r="%d">`, i+1)
		for j, v := range f {
			ref := fmt.Sprintf("%c%d", 'A'+j, i+1)
			switch {
			case v == "":
			case v == "Cuenta":
				fmt.Fprintf(&sb, `<c r="%s" t="s"><v>0</v></c>`, ref)
			case v == "Descripción":
				fmt.Fprintf(&sb, `<c r="%s" t="s"><v>1</v></c>`, ref)
			case strings.Trim(v, "0123456789") == "":
				fmt.Fprintf(&sb, `<c r="%s"><v>%s</v></c>`, ref, v)
			default:
				fmt.Fprintf(&sb, `<c r="%s" t="inlineStr"><is><t>%s</t></is></c>`, ref, v)
			}
		}
		sb.WriteString(`</row>`)
	}
	sb.WriteString(`</sheetData></worksheet>`)
	add("xl/worksheets/sheet2.xml", sb.String())
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestLeerPlanXLSXPlantilla(t *testing.T) {
	cab := []string{"Campo", "Cuenta", "Descripción", "Tipo de Cuenta", "Nivel de Saldo", "Tipo de Anexo", "Acepta Centro Costo",
		"Documento de Referencia", "Fecha de Vencimiento", "REG. CTA.", "Moneda", "Cuenta Cargo", "Cuenta Abono"}
	data := xlsxPrueba(t, "Plantilla", [][]string{
		cab,
		{"Restricciones", "SOLO NUMEROS", " ", "Especificar solo los Tipo Cta."},
		{"Tamaño/Formato", "8 Caracteres", "50 Caracteres"},
		{"Valores/Validos", "", "", "Valores..."},
		{" ", "12", "CUENTAS POR COBRAR"},
		{" ", "121201", "FACTURAS POR COBRAR M.N.", "A", "3", "C", "N", "S", "S", "M", "MN Moneda Nacional"},
		{" ", "601101", "MERCADERIAS", "V", "1", "", "S", "S", "N", "M", "", "201111", "611101"},
	})
	plan, err := LeerPlanXLSX(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if len(plan) != 3 {
		t.Fatalf("got %d accounts: %+v", len(plan), plan)
	}
	titulo, cxc, merc := plan[0], plan[1], plan[2]
	if titulo.Codigo != "12" || titulo.Imputable {
		t.Errorf("title %+v", titulo)
	}
	if cxc.Descripcion != "FACTURAS POR COBRAR M.N." || !cxc.Imputable || cxc.NivelSaldo != "3" || cxc.TipoAnexo != "C" ||
		!cxc.RequiereVenc || cxc.RequiereCC || cxc.MonedaRef != "MN" {
		t.Errorf("receivable %+v", cxc)
	}
	if merc.TipoCuenta != "V" || !merc.RequiereCC || merc.CtaCargo != "201111" || merc.CtaAbono != "611101" {
		t.Errorf("purchase %+v", merc)
	}
	if _, err := LeerPlanXLSX(strings.NewReader("no es excel")); err == nil {
		t.Error("garbage accepted")
	}
}

func TestPlanCompleto(t *testing.T) {
	s, _ := setup(t)
	ctx := testCtx
	emp, err := s.CrearEmpresaConPlan(ctx, "0010", "plan completo", "", "PE", "completo")
	if err != nil {
		t.Fatal(err)
	}
	var total, imputables int
	s.pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE imputable) FROM cuentas WHERE empresa_id=$1`, emp).Scan(&total, &imputables)
	if total != 2439 || imputables != 611 {
		t.Fatalf("%d accounts, %d take entries", total, imputables)
	}
	var tipo, anexo, nivel string
	s.pool.QueryRow(ctx, `SELECT tipo_cuenta, tipo_anexo, nivel_saldo FROM cuentas WHERE empresa_id=$1 AND codigo='121201'`, emp).Scan(&tipo, &anexo, &nivel)
	if tipo != "A" || anexo != "C" || nivel != "3" {
		t.Errorf("121201: %s %s %s", tipo, anexo, nivel)
	}
	var tipos int
	s.pool.QueryRow(ctx, `SELECT count(*) FROM tablas_generales WHERE empresa_id=$1 AND tabla=$2`, emp, TablaTiposAnexo).Scan(&tipos)
	if tipos < 10 {
		t.Errorf("%d annex types", tipos)
	}
	// a purchase of goods gets its automatic 20 / 61 lines
	s.pool.Exec(ctx, `INSERT INTO anexos (empresa_id, tipo, codigo, descripcion) VALUES ($1,'P','20100070970','PROVEEDOR')`, emp)
	id, err := s.Save(ctx, emp, 0, VoucherInput{Subdiario: "01", Fecha: d("2026-03-05"), Moneda: "MN", Glosa: "COMPRA",
		Lines: []LineInput{
			{Cuenta: "601101", DH: "D", Importe: a("100.00")},
			{Cuenta: "401111", DH: "D", Importe: a("18.00")},
			{Cuenta: "421201", DH: "H", Importe: a("118.00"), AnexoCodigo: "20100070970", TipoDoc: "FT", NumDoc: "F001-9", FechaVen: d("2026-04-05")},
		}})
	if err != nil {
		t.Fatal(err)
	}
	v, _ := s.Get(ctx, emp, id)
	if len(v.Lines) != 5 {
		t.Fatalf("lines %+v", v.Lines)
	}
	// the full plan over a company that already posted on the short one
	basica, err := s.CrearEmpresa(ctx, "0012", "basica", "", "PE")
	if err != nil {
		t.Fatal(err)
	}
	s.pool.Exec(ctx, `INSERT INTO anexos (empresa_id, tipo, codigo, descripcion) VALUES ($1,'P','20100070970','PROVEEDOR')`, basica)
	if _, err := s.Save(ctx, basica, 0, VoucherInput{Subdiario: "01", Fecha: d("2026-03-05"), Moneda: "MN", Glosa: "LUZ",
		Lines: []LineInput{{Cuenta: "6361", DH: "D", Importe: a("100.00")}, {Cuenta: "4011", DH: "D", Importe: a("18.00")},
			{Cuenta: "4212", DH: "H", Importe: a("118.00"), AnexoCodigo: "20100070970", TipoDoc: "FT", NumDoc: "F001-1"}}}); err != nil {
		t.Fatal(err)
	}
	completo, _ := LeerPlanCSV(bytes.NewReader(planCompleto(t)))
	if _, _, err := s.ImportarPlan(ctx, basica, completo); err != nil {
		t.Fatal(err)
	}
	var usada, sinUso bool
	s.pool.QueryRow(ctx, `SELECT imputable FROM cuentas WHERE empresa_id=$1 AND codigo='4011'`, basica).Scan(&usada)
	s.pool.QueryRow(ctx, `SELECT imputable FROM cuentas WHERE empresa_id=$1 AND codigo='7011'`, basica).Scan(&sinUso)
	if !usada || sinUso {
		t.Errorf("4011 with entries imputable=%v, unused 7011 imputable=%v", usada, sinUso)
	}
	if _, err := s.CrearEmpresaConPlan(ctx, "0011", "sin plan", "", "ZZ", "completo"); err == nil {
		t.Error("full plan for a country without one")
	}
}

func planCompleto(t *testing.T) []byte {
	for _, p := range PlanesDe("PE") {
		if p.Clave == "completo" {
			return p.CSV
		}
	}
	t.Fatal("Perú sin plan completo")
	return nil
}

func TestPlanIntermedio(t *testing.T) {
	s, _ := setup(t)
	ctx := testCtx
	emp, err := s.CrearEmpresaConPlan(ctx, "0013", "plan intermedio", "", "PE", "intermedio")
	if err != nil {
		t.Fatal(err)
	}
	var total, imputables, padres int
	s.pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE imputable) FROM cuentas WHERE empresa_id=$1`, emp).Scan(&total, &imputables)
	s.pool.QueryRow(ctx, `SELECT count(*) FROM cuentas p WHERE p.empresa_id=$1 AND p.imputable AND EXISTS (SELECT 1 FROM cuentas h
		WHERE h.empresa_id=p.empresa_id AND h.imputable AND h.codigo <> p.codigo AND h.codigo LIKE p.codigo || '%')`, emp).Scan(&padres)
	if total != 1765 || imputables != 1217 || padres != 0 {
		t.Fatalf("%d accounts, %d take entries, %d parents take entries too", total, imputables, padres)
	}
	s.pool.Exec(ctx, `INSERT INTO anexos (empresa_id, tipo, codigo, descripcion) VALUES ($1,'P','20100070970','PROVEEDOR')`, emp)
	if _, err := s.Save(ctx, emp, 0, VoucherInput{Subdiario: "01", Fecha: d("2026-03-05"), Moneda: "MN", Glosa: "COMPRA",
		Lines: []LineInput{{Cuenta: "6011", DH: "D", Importe: a("100.00")}, {Cuenta: "40111", DH: "D", Importe: a("18.00")},
			{Cuenta: "4212", DH: "H", Importe: a("118.00"), AnexoCodigo: "20100070970", TipoDoc: "FT", NumDoc: "F001-9"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CrearEmpresaConPlan(ctx, "0014", "x", "", "PE", "gigante"); err == nil {
		t.Error("unknown plan accepted")
	}
}

package contab

import "testing"

// TestPersonas checks migration 072: annexes, workers, guests and prospects
// of the licence's companies point to one person per document, a DNI and
// its RUC 10 are the same person, and the person's data reaches every annex.
func TestPersonas(t *testing.T) {
	s, emp := setup(t)
	ctx := testCtx
	must := func(sql string, args ...any) {
		t.Helper()
		if _, err := s.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	var emp2 int
	if err := s.pool.QueryRow(ctx, `INSERT INTO empresas (codigo, nombre) VALUES ('0002','OTRA') RETURNING id`).Scan(&emp2); err != nil {
		t.Fatal(err)
	}
	persona := func(empresa int, tipo, codigo string) (id *int) {
		t.Helper()
		if err := s.pool.QueryRow(ctx, `SELECT persona_id FROM anexos WHERE empresa_id=$1 AND tipo=$2 AND codigo=$3`, empresa, tipo, codigo).
			Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}

	// a natural person as customer by DNI, then as supplier by RUC 10 in another company
	must(`INSERT INTO anexos (empresa_id, tipo, codigo, descripcion, ruc, direccion) VALUES ($1, 'C', '44556677', 'JUAN PEREZ', '44556677', 'AV. LIMA 1')`, emp)
	must(`INSERT INTO anexos (empresa_id, tipo, codigo, descripcion, ruc, email) VALUES ($1, 'P', '10445566779', 'PEREZ JUAN', '10445566779', 'j@x.pe')`, emp2)
	a, b := persona(emp, "C", "44556677"), persona(emp2, "P", "10445566779")
	if a == nil || b == nil || *a != *b {
		t.Fatalf("DNI %v and RUC 10 %v are not the same person", a, b)
	}
	var docs int
	s.pool.QueryRow(ctx, `SELECT count(*) FROM persona_documentos WHERE persona_id=$1`, *a).Scan(&docs)
	if docs != 2 {
		t.Errorf("documents %d", docs)
	}
	// the last write gives the name and fills what was missing, in both annexes
	var nombre, direccion, email string
	s.pool.QueryRow(ctx, `SELECT descripcion, direccion, email FROM anexos WHERE empresa_id=$1 AND codigo='44556677'`, emp).Scan(&nombre, &direccion, &email)
	if nombre != "PEREZ JUAN" || direccion != "AV. LIMA 1" || email != "j@x.pe" {
		t.Errorf("first annex %q %q %q", nombre, direccion, email)
	}
	// an INSERT … ON CONFLICT on an existing annex works
	must(`INSERT INTO anexos (empresa_id, tipo, codigo, descripcion, ruc, email) VALUES ($1, 'C', '44556677', 'JUAN PEREZ', '44556677', 'otro@x.pe')
		ON CONFLICT (empresa_id, tipo, codigo) DO UPDATE SET email = EXCLUDED.email`, emp)
	// editing the person reaches every annex
	must(`UPDATE personas SET direccion = 'JR. CUSCO 2' WHERE id = $1`, *a)
	s.pool.QueryRow(ctx, `SELECT direccion FROM anexos WHERE empresa_id=$1 AND codigo='10445566779'`, emp2).Scan(&direccion)
	if direccion != "JR. CUSCO 2" {
		t.Errorf("person's address did not reach the annex: %q", direccion)
	}

	// annexes that are no one: no document, or "clientes varios"
	must(`INSERT INTO anexos (empresa_id, tipo, codigo, descripcion) VALUES ($1, 'C', '01', 'CAJA CHICA'), ($1, 'C', '00000000', 'CLIENTES VARIOS')`, emp)
	if persona(emp, "C", "01") != nil || persona(emp, "C", "00000000") != nil {
		t.Error("an annex without a document got a person")
	}

	// a worker (payroll codes 01, 06…), a guest and a prospect with the same DNI
	must(`INSERT INTO trabajadores (empresa_id, tipo_doc, numero_doc, ap_paterno, nombres, fecha_nac, sexo, fecha_ingreso, regimen_laboral,
		tipo_trabajador, tipo_contrato, remuneracion, regimen_pensionario)
		VALUES ($1, '01', '44556677', 'PEREZ', 'JUAN', '1990-01-01', '1', '2026-01-01', '01', '21', '01', 1130, '02')`, emp2)
	must(`INSERT INTO hot_huespedes (empresa_id, tipo_doc, numero_doc, nombres, apellidos) VALUES ($1, '1', '44556677', 'JUAN', 'PEREZ')`, emp)
	must(`INSERT INTO prospectos (empresa_id, contacto, doc_tipo, doc) VALUES ($1, 'JUAN', '6', '10445566779')`, emp)
	var n int
	s.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM trabajadores WHERE persona_id=$1) + (SELECT count(*) FROM hot_huespedes WHERE persona_id=$1)
		+ (SELECT count(*) FROM prospectos WHERE persona_id=$1)`, *a).Scan(&n)
	if n != 3 {
		t.Errorf("worker, guest and prospect linked: %d of 3", n)
	}
	// a passport registered without its type is found by number
	must(`INSERT INTO hot_huespedes (empresa_id, tipo_doc, numero_doc, nombres, apellidos) VALUES ($1, '7', 'AB123456', 'JOHN', 'DOE')`, emp)
	must(`INSERT INTO anexos (empresa_id, tipo, codigo, descripcion, ruc) VALUES ($1, 'C', 'AB123456', 'JOHN DOE', 'AB123456')`, emp)
	var huesped *int
	s.pool.QueryRow(ctx, `SELECT persona_id FROM hot_huespedes WHERE numero_doc='AB123456'`).Scan(&huesped)
	if p := persona(emp, "C", "AB123456"); p == nil || huesped == nil || *p != *huesped {
		t.Errorf("passport: annex %v, guest %v", p, huesped)
	}
	s.pool.QueryRow(ctx, `SELECT count(*) FROM personas`).Scan(&n)
	if n != 3 { // with the setup's supplier
		t.Errorf("%d people, want 3", n)
	}
}

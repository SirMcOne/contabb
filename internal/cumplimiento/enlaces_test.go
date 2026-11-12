package cumplimiento

import (
	"strings"
	"testing"

	"contabb/internal/compras"
)

func TestEnlacesConElERP(t *testing.T) {
	s, ctx, emp, ana, luis := setup(t)
	// two workers of the warehouse area and one of another
	for _, w := range []struct{ doc, nombre, area string }{{"40000001", "ROSA", "ALM"}, {"40000002", "JUAN", "ALM"}, {"40000003", "PEDRO", "ADM"}} {
		if _, err := s.pool.Exec(ctx, `INSERT INTO trabajadores (empresa_id, tipo_doc, numero_doc, fecha_nac, nombres, ap_paterno, sexo, fecha_ingreso,
				regimen_laboral, tipo_trabajador, tipo_contrato, remuneracion, regimen_pensionario, centro_costo)
			VALUES ($1, '01', $2, '1990-01-01', $3, 'PEREZ', '1', '2024-01-01', '01', '21', '01', 1500, '02', $4)`, emp, w.doc, w.nombre, w.area); err != nil {
			t.Fatal(err)
		}
	}
	s.pool.Exec(ctx, `INSERT INTO tablas_generales (empresa_id, tabla, clave, descripcion) VALUES ($1, 'centros_costo', 'ALM', 'ALMACEN')
		ON CONFLICT DO NOTHING`, emp)

	// a training of the warehouse lists its workers
	charla := Obligacion{Codigo: "SST-CAP", Nombre: "Capacitación en manejo de montacargas", Tipo: "legal", Norma: "Ley 29783, art. 35",
		Area: "ALM", Ejecucion: "interno", Impacto: 4, Probabilidad: 3, Frecuencia: "trimestral", Modo: "calendario", Activa: true,
		PorTrabajador: true, Evidencia: false, Aprobacion: false, ResponsableID: ana}
	cid, err := s.GuardarObligacion(ctx, emp, charla)
	if err != nil {
		t.Fatal(err)
	}
	oid, err := s.NuevaOrden(ctx, emp, ana, cid, day("2026-11-30"))
	if err != nil {
		t.Fatal(err)
	}
	as, _ := s.Asistentes(ctx, emp, oid)
	if len(as) != 2 || as[0].Area != "ALM" {
		t.Fatalf("attendees %+v", as)
	}
	var pedro int64
	s.pool.QueryRow(ctx, `SELECT id FROM trabajadores WHERE numero_doc='40000003'`).Scan(&pedro)
	marcas := map[int64]bool{as[0].TrabajadorID: true, as[1].TrabajadorID: false, pedro: true}
	if err := s.MarcarAsistencia(ctx, emp, ana, oid, marcas, map[int64]string{as[1].TrabajadorID: "descanso médico"}); err != nil {
		t.Fatal(err)
	}
	o, _ := s.Orden(ctx, emp, oid)
	if o.Asistentes != 3 || o.Asistieron != 2 || o.Estado != EnProceso {
		t.Fatalf("attendance %+v", o)
	}
	if l, _ := s.OrdenesDeVinculo(ctx, emp, Vinculo{TrabajadorID: pedro}); len(l) != 1 || l[0].ID != oid {
		t.Errorf("orders of the worker %+v", l)
	}
	if _, err := s.Enviar(ctx, emp, ana, oid); err != nil {
		t.Fatal(err)
	}
	if err := s.MarcarAsistencia(ctx, emp, ana, oid, map[int64]bool{pedro: false}, nil); err == nil {
		t.Error("attendance changed after closing")
	}
	if _, err := s.pool.Exec(ctx, `UPDATE cumplimiento_asistentes SET asistio=false WHERE orden_id=$1`, oid); err == nil {
		t.Error("the database let the attendance of a closed order change")
	}

	// a contractor's maintenance: purchase order, link, conformity
	var activo int64
	var cat int
	s.pool.QueryRow(ctx, `INSERT INTO activo_categorias (empresa_id, codigo, descripcion, naturaleza, cta_activo, cta_depreciacion, cta_gasto)
		VALUES ($1, 'EQ', 'EQUIPOS', 'tangible', '3361', '3951', '6814') RETURNING id`, emp).Scan(&cat)
	if err := s.pool.QueryRow(ctx, `INSERT INTO activos (empresa_id, categoria_id, codigo, descripcion, naturaleza, cta_activo, cta_depreciacion,
			cta_gasto, fecha_adquisicion, fecha_inicio_uso, costo)
		VALUES ($1, $2, 'MON-01', 'MONTACARGAS', 'tangible', '3361', '3951', '6814', '2024-01-01', '2024-01-01', 80000) RETURNING id`, emp, cat).
		Scan(&activo); err != nil {
		t.Fatal(err)
	}
	mant := Obligacion{Codigo: "MANT-MON", Nombre: "Mantenimiento preventivo del montacargas", Tipo: "mantenimiento", ActivoID: activo,
		Ejecucion: "tercero", ProveedorDoc: "20100070970", SLADias: 30, Costo: 85000, Contrato: "CT-2026-04",
		Impacto: 3, Probabilidad: 3, Frecuencia: "semestral", Modo: "ultima", Activa: true, Checklist: []string{"Cambio de aceite"},
		Evidencia: true, Aprobacion: true, ResponsableID: ana, AprobadorID: luis}
	if _, err := s.GuardarObligacion(ctx, emp, mant); err == nil || !strings.Contains(err.Error(), "nombre del contratista") {
		t.Fatalf("contractor without a name: %v", err)
	}
	mant.Proveedor = "TALLER DEL NORTE SAC"
	mid, err := s.GuardarObligacion(ctx, emp, mant)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := s.Obligacion(ctx, emp, mid); b.Activo != "MON-01 · MONTACARGAS" {
		t.Fatalf("asset %q", b.Activo)
	}
	m, _ := s.NuevaOrden(ctx, emp, ana, mid, day("2026-12-15"))
	ocID, err := s.GenerarOrdenCompra(ctx, emp, ana, m)
	if err != nil {
		t.Fatal(err)
	}
	oc, _ := s.cmp.Orden(ctx, emp, ocID)
	if oc.ProveedorDoc != "20100070970" || oc.Total != 100300 || len(oc.Lineas) != 1 || !strings.Contains(oc.Observaciones, "CU-000002") {
		t.Fatalf("purchase order %+v", oc)
	}
	if _, err := s.GenerarOrdenCompra(ctx, emp, ana, m); err == nil {
		t.Error("two purchase orders for one order")
	}

	// the contractor works through the link
	tok, err := s.CompartirOrden(ctx, emp, ana, m)
	if err != nil || len(tok) < 30 {
		t.Fatalf("link %q %v", tok, err)
	}
	lo, lemp, err := s.OrdenPorEnlace(ctx, tok)
	if err != nil || lo.ID != m || lemp != emp {
		t.Fatalf("by link %+v %v", lo, err)
	}
	cctx := ComoContratista(ctx)
	if err := s.MarcarPaso(cctx, emp, 0, m, 1, true); err != nil {
		t.Fatal(err)
	}
	png := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 32)...)
	if err := s.SubirEvidencia(cctx, emp, 0, m, "aceite.png", png); err != nil {
		t.Fatal(err)
	}
	if err := s.NotaContratista(ctx, emp, m, "Se usó aceite 15W-40"); err != nil {
		t.Fatal(err)
	}
	pasos, _ := s.Checklist(ctx, emp, m)
	arch, _ := s.Archivos(ctx, emp, m, 0)
	hist, _ := s.Historial(ctx, emp, m)
	if pasos[0].HechoPor != "contratista" || arch[0].SubidoPor != "contratista" || !strings.HasPrefix(hist[len(hist)-1].Accion, "contratista: nota") {
		t.Fatalf("contractor's work %+v %+v %+v", pasos, arch, hist)
	}

	// approved: the conformity is the reception of the service
	s.Enviar(ctx, emp, ana, m)
	if err := s.Aprobar(ctx, emp, luis, m, "clave-1234", ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.OrdenPorEnlace(ctx, tok); err != nil {
		t.Error("the link of a closed order no longer shows it")
	}
	if err := s.MarcarPaso(cctx, emp, 0, m, 1, false); err == nil {
		t.Error("contractor changed a closed order")
	}
	oc, _ = s.cmp.Orden(ctx, emp, ocID)
	if oc.Estado == compras.PorAprobar {
		s.cmp.Aprobar(ctx, emp, luis, ocID)
	}
	msg, err := s.RegistrarConformidad(ctx, emp, luis, m)
	if err != nil || !strings.Contains(msg, oc.Codigo()) {
		t.Fatalf("conformity %q %v (OC %s)", msg, err, oc.Estado)
	}
	oc, _ = s.cmp.Orden(ctx, emp, ocID)
	if !oc.Lineas[0].Completa || len(oc.Recepciones) != 1 || !strings.Contains(oc.Recepciones[0].Observaciones, "CU-000002") {
		t.Fatalf("reception %+v", oc)
	}
	if msg, _ := s.RegistrarConformidad(ctx, emp, luis, m); msg != "" {
		t.Error("conformity recorded twice")
	}

	// the asset and the contractor see their orders; the response time is measured
	if l, _ := s.OrdenesDeVinculo(ctx, emp, Vinculo{ActivoID: activo}); len(l) != 1 {
		t.Errorf("orders of the asset %+v", l)
	}
	p, err := s.PlazoContratista(ctx, emp, "20100070970")
	if err != nil || p.Ordenes != 1 || p.ATiempo != 1 || p.Pct() != 100 {
		t.Fatalf("response time %+v %v", p, err)
	}
	if l, _ := s.OrdenesDeVinculo(ctx, emp, Vinculo{}); len(l) != 0 {
		t.Error("an empty link listed orders")
	}
}

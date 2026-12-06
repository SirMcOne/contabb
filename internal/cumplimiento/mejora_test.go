package cumplimiento

import (
	"strings"
	"testing"
	"time"
)

func TestCronogramaYPlantillas(t *testing.T) {
	s, ctx, emp, _, _ := setup(t)
	real := hoy
	hoy = func() time.Time { return day("2026-11-13") } // the loaded schedule is for November 2026
	t.Cleanup(func() { hoy = real })
	// the web server only reads the schedule; the console loads it
	if _, err := NuevoCronograma(s.pool).Cargar(ctx, "mensuales;2026-10;0-9;2026-11-20"); err == nil {
		t.Fatal("the web server wrote SUNAT's schedule")
	}
	c := NuevoCronograma(propietario)
	if _, err := c.Cargar(ctx, "mensuales;2026-13;0;2026-11-20\nrenta;2026-10;0;2026-11-20\nmensuales;2026-10;7-3;2026-11-20"); err == nil ||
		!strings.Contains(err.Error(), "línea 1") || !strings.Contains(err.Error(), "línea 3") {
		t.Fatalf("bad lines: %v", err)
	}
	// RUC 20101710913 ends in 3
	n, err := c.Cargar(ctx, `# periodo;dígitos;vencimiento
mensuales;2026-10;0;2026-11-14
mensuales;2026-10;1;2026-11-17
mensuales;2026-10;2-3;2026-11-18
mensuales;2026-10;4-5,6;2026-11-19
mensuales;2026-10;7-9;2026-11-20
mensuales;2026-11;0-9;2026-12-16
ple;2026-10;0-9;2026-11-24`)
	if err != nil || n != 30 {
		t.Fatalf("loaded %d %v", n, err)
	}
	if r, _ := c.Resumen(ctx); len(r) != 2 {
		t.Errorf("summary %+v", r)
	}

	n, saltadas, err := s.ImportarPlantillas(ctx, emp, []string{"PDT621", "PLE", "CTS", "ITSE", "SST-CAP"})
	if err != nil || n != 5 || len(saltadas) != 0 {
		t.Fatalf("imported %d %v %v", n, saltadas, err)
	}
	if n, saltadas, _ := s.ImportarPlantillas(ctx, emp, []string{"PDT621"}); n != 0 || len(saltadas) != 1 {
		t.Error("a template imported twice")
	}
	list, _ := s.Obligaciones(ctx, emp, FiltroObligaciones{})
	por := map[string]Obligacion{}
	for _, o := range list {
		por[o.Codigo] = o
	}
	pdt := por["PDT621"]
	if pdt.Modo != "sunat" || pdt.Cronograma != "mensuales" || pdt.Plantilla != "PDT621" || pdt.Proxima.Format("2006-01-02") != "2026-11-18" {
		t.Fatalf("PDT 621 %+v", pdt)
	}
	if !por["ITSE"].Proxima.IsZero() || por["ITSE"].Modo != "vencimiento" || len(por["SST-CAP"].Checklist) != 5 || !por["SST-CAP"].PorTrabajador {
		t.Errorf("templates %+v %+v", por["ITSE"], por["SST-CAP"])
	}
	if cts := por["CTS"]; cts.Proxima.IsZero() || (cts.Proxima.Day() != 15 || (cts.Proxima.Month() != 5 && cts.Proxima.Month() != 11)) {
		t.Errorf("CTS next %v", cts.Proxima)
	}

	// the order of the period, then the next due date of the schedule
	if _, err := s.Generar(ctx, emp, day("2026-11-13")); err != nil {
		t.Fatal(err)
	}
	ords, _ := s.Ordenes(ctx, emp, FiltroOrdenes{Obligacion: pdt.ID})
	if len(ords) != 1 || ords[0].Titulo != "Declaración y pago del IGV-Renta (PDT 621) · periodo 10/2026" ||
		ords[0].Vence.Format("2006-01-02") != "2026-11-18" {
		t.Fatalf("order of the period %+v", ords)
	}
	if b, _ := s.Obligacion(ctx, emp, pdt.ID); b.Proxima.Format("2006-01-02") != "2026-12-16" {
		t.Errorf("next due %v", b.Proxima)
	}
	// with nothing more loaded, it waits unscheduled
	s.Generar(ctx, emp, day("2026-12-12"))
	if b, _ := s.Obligacion(ctx, emp, pdt.ID); !b.Proxima.IsZero() || b.Semaforo(day("2026-12-12"), 7) == SinProgramar {
		t.Errorf("after the last loaded date %v %s", b.Proxima, b.Semaforo(day("2026-12-12"), 7))
	}
}

func TestHallazgosEIndicadores(t *testing.T) {
	s, ctx, emp, ana, luis := setup(t)
	b := extintores(ana, luis)
	b.Modo, b.Proxima = "calendario", day("2026-11-10")
	id, err := s.GuardarObligacion(ctx, emp, b)
	if err != nil {
		t.Fatal(err)
	}
	s.Generar(ctx, emp, day("2026-11-12"))
	ords, _ := s.Ordenes(ctx, emp, FiltroOrdenes{Obligacion: id})
	o := ords[0]

	// a contractor's order keeps its contractor
	b.ID, b.ProveedorDoc, b.Proveedor = id, "20600000001", "OTRO SAC"
	s.GuardarObligacion(ctx, emp, b)
	if l, _ := s.OrdenesDeVinculo(ctx, emp, Vinculo{ProveedorDoc: "20600000001"}); len(l) != 0 {
		t.Error("an earlier order moved to the new contractor")
	}

	// a finding of the order
	if _, err := s.NuevoHallazgo(ctx, emp, ana, Hallazgo{OrdenID: o.ID, Tipo: "no_conformidad", Severidad: "mayor"}); err == nil {
		t.Error("finding without a description")
	}
	hid, err := s.NuevoHallazgo(ctx, emp, ana, Hallazgo{OrdenID: o.ID, Tipo: "no_conformidad", Severidad: "mayor", ResponsableID: ana,
		Descripcion: "Dos extintores con la tarjeta vencida", Fecha: day("2026-11-12"), Limite: day("2026-11-30")})
	if err != nil {
		t.Fatal(err)
	}
	h, _ := s.Hallazgo(ctx, emp, hid)
	if h.Folio() != "HA-000001" || h.Origen != "orden" || h.ObligacionID != id || h.Estado != HAbierto || h.Orden != o.Folio() {
		t.Fatalf("finding %+v", h)
	}
	if hist, _ := s.Historial(ctx, emp, o.ID); hist[len(hist)-1].Detalle != "HA-000001" {
		t.Errorf("order history %+v", hist)
	}
	if err := s.AgregarAccion(ctx, emp, hid, Accion{Tipo: "correctiva", Descripcion: "Contratar mantenimiento", Limite: day("2026-11-25")}); err == nil ||
		!strings.Contains(err.Error(), "causa raíz") {
		t.Fatalf("corrective action before the cause: %v", err)
	}
	if err := s.GuardarCausa(ctx, emp, hid, "1. ¿Por qué? No hubo recarga. 2. ¿Por qué? No estaba programada.", ana, day("2026-11-30")); err != nil {
		t.Fatal(err)
	}
	s.AgregarAccion(ctx, emp, hid, Accion{Tipo: "correccion", Descripcion: "Recargar los dos extintores", Limite: day("2026-11-15"), ResponsableID: ana})
	s.AgregarAccion(ctx, emp, hid, Accion{Tipo: "correctiva", Descripcion: "Programar la recarga anual", Limite: day("2026-11-25")})
	acc, _ := s.Acciones(ctx, emp, hid)
	if h, _ = s.Hallazgo(ctx, emp, hid); h.Estado != HTratamiento || len(acc) != 2 {
		t.Fatalf("in treatment %+v", h)
	}
	for _, a := range acc {
		if err := s.CumplirAccion(ctx, emp, ana, hid, a.ID, "hecho"); err != nil {
			t.Fatal(err)
		}
	}
	if h, _ = s.Hallazgo(ctx, emp, hid); h.Estado != HPorVerificar {
		t.Fatalf("to verify %+v", h)
	}
	if err := s.Verificar(ctx, emp, ana, hid, true, "inspección", "clave-1234"); err == nil {
		t.Error("verified by its owner")
	}
	if err := s.Verificar(ctx, emp, luis, hid, false, "un extintor sigue sin tarjeta", "clave-1234"); err != nil {
		t.Fatal(err)
	}
	if h, _ = s.Hallazgo(ctx, emp, hid); h.Estado != HTratamiento || !strings.Contains(h.Verificacion, "No eficaz") {
		t.Fatalf("not effective %+v", h)
	}
	s.AgregarAccion(ctx, emp, hid, Accion{Tipo: "correccion", Descripcion: "Colocar la tarjeta", Limite: day("2026-11-20")})
	acc, _ = s.Acciones(ctx, emp, hid)
	s.CumplirAccion(ctx, emp, ana, hid, acc[2].ID, "colocada")
	if err := s.Verificar(ctx, emp, luis, hid, true, "inspección visual de los 12 extintores", "clave-1234"); err != nil {
		t.Fatal(err)
	}
	if h, _ = s.Hallazgo(ctx, emp, hid); h.Estado != HCerrado || h.VerificadoPor != "LUIS" {
		t.Fatalf("closed %+v", h)
	}
	for _, q := range []string{`UPDATE cumplimiento_hallazgos SET descripcion='x' WHERE id=$1`, `DELETE FROM cumplimiento_acciones WHERE hallazgo_id=$1`,
		`INSERT INTO cumplimiento_acciones (hallazgo_id, tipo, descripcion, limite) VALUES ($1, 'correccion', 'x', '2026-12-01')`} {
		if _, err := s.pool.Exec(ctx, q, hid); err == nil {
			t.Errorf("the database let through: %s", q)
		}
	}

	// indicators: one overdue order with its fine, one closed finding
	s.pool.Exec(ctx, `INSERT INTO laboral_parametros (pais, clave, desde, valor) VALUES ('PE', 'uit', '2026-01-01', 5500)`)
	ind, err := s.Indicadores(ctx, emp, hoy()) // findings are verified now()
	if err != nil {
		t.Fatal(err)
	}
	if ind.Abiertas != 1 || ind.Vencidas != 1 || ind.MultaUIT != 0.5 || len(ind.Meses) != 12 || ind.HCerrados != 1 || ind.HNoEficaz != 1 {
		t.Fatalf("indicators %+v", ind)
	}
	if ind.UIT != 0 && ind.Exposicion != 275000 {
		t.Errorf("exposure %v with UIT %v", ind.Exposicion, ind.UIT)
	}
}

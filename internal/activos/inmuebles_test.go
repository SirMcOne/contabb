package activos

import (
	"strings"
	"testing"

	"contabb/internal/localization/pe"
	"contabb/internal/money"
)

func rate(s string) money.Rate { r, _ := money.ParseRate(s); return r }

// TestInmobiliario follows a gallery through the first quarter: two shops
// and a corridor depreciate, a shop is sold absorbing its share of the
// corridor, part of another unit's area is retired, units are reclassified
// to own use and from inventory, and the matrix and the PLE reflect it.
func TestInmobiliario(t *testing.T) {
	s, cs, ctx, emp := setup(t)
	for _, c := range [][2]string{{"31111", "TERRENOS INVERSION"}, {"31121", "EDIFICACIONES INVERSION"}, {"39111", "DEP. PROP. INVERSION"},
		{"68111", "DEP. PROP. INVERSION"}, {"33211", "EDIFICACIONES"}, {"39131", "DEP. EDIFICACIONES"}, {"68141", "DEP. EDIFICACIONES"},
		{"21111", "INMUEBLES PARA LA VENTA"}} {
		if _, err := s.pool.Exec(ctx, `INSERT INTO cuentas (empresa_id, codigo, descripcion, imputable) VALUES ($1,$2,$3,true)`,
			emp, c[0], c[1]); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.GuardarConfig(ctx, emp, Config{Subdiario: "04", CtaBajaVenta: "65513", CtaBajaCastigo: "6596", CtaExistencias: "21111"}); err != nil {
		t.Fatal(err)
	}
	cat := func(c Categoria) int {
		c.Activo = true
		id, err := s.GuardarCategoria(ctx, emp, c)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	teri := cat(Categoria{Codigo: "TERI", Descripcion: "TERRENOS INVERSION", Naturaleza: pe.Inversion, CtaActivo: "31111",
		CtaDepreciacion: "39111", CtaGasto: "68111", ClaseTributaria: "terrenos"})
	edii := cat(Categoria{Codigo: "EDII", Descripcion: "EDIFICACIONES INVERSION", Naturaleza: pe.Inversion, CtaActivo: "31121",
		CtaDepreciacion: "39111", CtaGasto: "68111", VidaUtilMeses: 240, TasaTributaria: 500, ClaseTributaria: "edificios"})
	edip := cat(Categoria{Codigo: "EDIP", Descripcion: "EDIFICACIONES USO PROPIO", Naturaleza: pe.Tangible, CtaActivo: "33211",
		CtaDepreciacion: "39131", CtaGasto: "68141", VidaUtilMeses: 240, TasaTributaria: 500, ClaseTributaria: "edificios"})

	gal, err := s.GuardarInmueble(ctx, emp, Inmueble{Codigo: "gal", Nombre: "GALERIA CENTRO", Activo: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []Nivel{{Orden: 1, Codigo: "1", Nombre: "PISO 1"}, {Orden: 2, Codigo: "2", Nombre: "PISO 2"}} {
		n.InmuebleID = gal
		if err := s.GuardarNivel(ctx, emp, n); err != nil {
			t.Fatal(err)
		}
	}
	niveles, _ := s.Niveles(ctx, emp, gal)
	unidad := func(nivel int, numero, seccion, clasif, area, alicuota string) int64 {
		id, err := s.GuardarUnidad(ctx, emp, Unidad{InmuebleID: gal, NivelID: niveles[nivel].ID, Numero: numero, Descripcion: "UNIDAD " + numero,
			Seccion: seccion, Clasificacion: clasif, AreaInicial: rate(area), Alicuota: rate(alicuota)})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	t101 := unidad(0, "T101", Exclusiva, Inversion, "50", "40")
	pas := unidad(0, "PAS1", Comun, Inversion, "30", "0")
	t201 := unidad(1, "T201", Exclusiva, Inversion, "75", "60")
	t202 := unidad(1, "T202", Exclusiva, Inversion, "40", "0")
	t203 := unidad(1, "T203", Exclusiva, Existencia, "20", "0")
	if _, err := s.GuardarUnidad(ctx, emp, Unidad{InmuebleID: gal, NivelID: niveles[1].ID, Numero: "T204", Descripcion: "X",
		Seccion: Exclusiva, Clasificacion: Inversion, Alicuota: rate("1")}); err == nil || !strings.Contains(err.Error(), "más de 100") {
		t.Errorf("alícuotas sobre 100 %%: %v", err)
	}

	componente := func(u int64, categoria int, codigo, comp, costo string) int64 {
		a := s.Nuevo(ctx, emp, categoria)
		a.Codigo, a.Descripcion, a.UnidadID, a.Componente, a.Costo = codigo, codigo, u, comp, p4(costo)
		a.FechaAdquisicion, a.FechaInicioUso = day("2026-01-01"), day("2026-01-01")
		id, err := s.Guardar(ctx, emp, a)
		if err != nil {
			t.Fatalf("%s: %v", codigo, err)
		}
		return id
	}
	componente(t101, teri, "T101-TER", Terreno, "20000")
	componente(t101, edii, "T101-EDI", Edificacion, "24000")
	pasEdi := componente(pas, edii, "PAS1-EDI", Edificacion, "12000")
	componente(t201, edii, "T201-EDI", Edificacion, "36000")
	t202Edi := componente(t202, edii, "T202-EDI", Edificacion, "10000")
	a := s.Nuevo(ctx, emp, edii)
	a.Codigo, a.Descripcion, a.Costo, a.FechaAdquisicion, a.FechaInicioUso = "X-1", "X", p4("10"), day("2026-01-01"), day("2026-01-01")
	a.UnidadID = t201
	if _, err := s.Guardar(ctx, emp, a); err == nil || !strings.Contains(err.Error(), "componente") {
		t.Errorf("activo de una unidad sin componente: %v", err)
	}

	for mes := 1; mes <= 2; mes++ {
		if _, err := s.Calcular(ctx, emp, 0, 2026, mes); err != nil {
			t.Fatalf("mes %d: %v", mes, err)
		}
	}

	// the sale of T101 absorbs 40 % (its alícuota over the 100 % still
	// held) of the corridor
	plan, err := s.PlanificarVenta(ctx, emp, t101, day("2026-03-15"), 6000000, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Componentes) != 2 || len(plan.Comunes) != 1 || plan.Comunes[0].Porcentaje != rate("40") ||
		plan.Comunes[0].Parte.Costo != p4("4800") || plan.Comunes[0].Parte.DepNIIF != p4("40") ||
		plan.Componentes[0].Precio != 3272727 || plan.Componentes[1].Precio != 2727273 {
		t.Fatalf("plan: %+v", plan)
	}
	if plan.CostoNeto() != p4("48560") || plan.Resultado() != p4("11440") {
		t.Errorf("costo neto %s, resultado %s", plan.CostoNeto(), plan.Resultado())
	}
	_, venta1, err := s.VenderUnidad(ctx, emp, 0, t101, day("2026-03-15"), 6000000, true, "")
	if err != nil {
		t.Fatal(err)
	}
	ventas, _ := s.Ventas(ctx, emp, t101)
	if l := lineas(t, cs, ctx, emp, ventas[0].ComprobanteID); l["D39111"] != 24000 || l["D65513"] != 4856000 ||
		l["H31111"] != 2000000 || l["H31121"] != 2880000 {
		t.Errorf("asiento de la venta: %v", l)
	}
	if u, _ := s.Unidad(ctx, emp, t101); !u.Vendida() || u.SaldoArea() != 0 {
		t.Errorf("unidad vendida: %+v", u)
	}
	if p, _ := s.Activo(ctx, emp, pasEdi); p.CostoVigente() != p4("7200") || p.AcumNIIF != p4("60") || p.Baja != nil {
		t.Errorf("pasaje tras la absorción: costo %s acumulada %s", p.CostoVigente(), p.AcumNIIF)
	}
	if _, _, err := s.VenderUnidad(ctx, emp, 0, t101, day("2026-03-16"), 0, true, ""); err == nil {
		t.Error("unidad vendida dos veces")
	}

	// a quarter of T202's area is written off with a quarter of its building
	if _, err := s.MoverArea(ctx, emp, 0, t202, Area{Fecha: day("2026-03-20"), Tipo: RetiroArea, Area: rate("40")}); err == nil {
		t.Error("retiro del área completa como movimiento de área")
	}
	if _, err := s.MoverArea(ctx, emp, 0, t202, Area{Fecha: day("2026-03-20"), Tipo: RetiroArea, Area: rate("10")}); err != nil {
		t.Fatal(err)
	}
	e, _ := s.Activo(ctx, emp, t202Edi)
	if e.CostoVigente() != p4("7500") || e.AcumNIIF != p4("62.5") || e.AcumTrib != p4("62.5") {
		t.Errorf("T202 tras retirar 10 m²: costo %s, NIIF %s, trib %s", e.CostoVigente(), e.AcumNIIF, e.AcumTrib)
	}

	// T202 moves to own use: its building goes on in 33 with what it carried
	if _, err := s.Reclasificar(ctx, emp, 0, t202, Reclasificacion{Fecha: day("2026-03-25"), Hacia: UsoPropio,
		Categorias: map[int64]int{t202Edi: edii}}); err == nil || !strings.Contains(err.Error(), "no corresponde") {
		t.Errorf("categoría de otra naturaleza aceptada: %v", err)
	}
	r202, err := s.Reclasificar(ctx, emp, 0, t202, Reclasificacion{Fecha: day("2026-03-25"), Hacia: UsoPropio,
		Categorias: map[int64]int{t202Edi: edip}})
	if err != nil {
		t.Fatal(err)
	}
	if l := lineas(t, cs, ctx, emp, r202.ComprobanteID); l["D33211"] != 750000 || l["H31121"] != 750000 || l["D39111"] != 6250 ||
		l["H39131"] != 6250 {
		t.Errorf("asiento de la reclasificación: %v", l)
	}
	nuevos, _ := s.Activos(ctx, emp, 2026, 3, Filtro{UnidadID: t202})
	if len(nuevos) != 1 || nuevos[0].Codigo != "T202-EDI-R1" || nuevos[0].Naturaleza != pe.Tangible || nuevos[0].DepInicialNIIF != p4("62.5") {
		t.Fatalf("activo reclasificado: %+v", nuevos)
	}
	// T203 leaves inventory as investment property
	if _, err := s.Reclasificar(ctx, emp, 0, t203, Reclasificacion{Fecha: day("2026-03-28"), Hacia: Inversion,
		Nuevos: []Activo{{CategoriaID: edii, Componente: Edificacion, Costo: p4("8000")}}}); err != nil {
		t.Fatal(err)
	}

	// March: the corridor on its remaining 60 %, the reclassified buildings
	// from their new accounts
	marzo, err := s.Calcular(ctx, emp, 0, 2026, 3)
	if err != nil {
		t.Fatal(err)
	}
	if l := lineas(t, cs, ctx, emp, marzo.ComprobanteID); l["D68111"] != 3000+15000+3333 || l["D68141"] != 3125 {
		t.Errorf("depreciación de marzo: %v", l)
	}

	m, err := s.MatrizInmobiliaria(ctx, emp, gal, 2026, 1, 3, "niif")
	if err != nil {
		t.Fatal(err)
	}
	if !m.Cuadra || m.Total.Costo.Final() != p4("58700") || m.Total.Dep.Final() != p4("667.0833") ||
		m.Total.Costo.Retiros != p4("51300") || m.Total.SaldoArea != rate("155") || m.Total.AreaVentas != rate("60") {
		t.Errorf("matriz: cuadra %v %v, costo %+v, dep %+v, área %s/%s", m.Cuadra, m.Descuadres, m.Total.Costo, m.Total.Dep,
			m.Total.SaldoArea.Display(), m.Total.AreaVentas.Display())
	}
	var titulos []string
	for _, f := range m.Filas {
		if f.Nivel == 0 {
			titulos = append(titulos, f.Unidad.Numero)
		} else {
			titulos = append(titulos, f.Titulo)
		}
	}
	if got := strings.Join(titulos, "|"); got != "T101|Secciones de propiedad exclusiva|PAS1|Bienes y servicios comunes|Total nivel 1|"+
		"T201|T202|T203|Secciones de propiedad exclusiva|Total nivel 2" {
		t.Errorf("filas de la matriz: %s", got)
	}

	// PLE: the transfer is an other adjustment, out of the old asset and
	// into the new one
	ple, err := s.PLE(ctx, emp, 2026)
	if err != nil {
		t.Fatal(err)
	}
	vistos := 0
	for _, fila := range strings.Split(strings.TrimSuffix(ple, "\r\n"), "\r\n") {
		f := strings.Split(fila, "|")
		switch f[4] {
		case "T202-EDI":
			vistos++
			if f[17] != "-2500.00" || f[18] != "-7500.00" || f[31] != "-62.50" {
				t.Errorf("PLE del activo transferido: %q", f)
			}
		case "T202-EDI-R1":
			vistos++
			if f[15] != "0.00" || f[18] != "7500.00" || f[31] != "62.50" {
				t.Errorf("PLE del activo reclasificado: %q", f)
			}
		}
	}

	if vistos != 2 {
		t.Errorf("el PLE debe traer el activo transferido y el reclasificado: %q", ple)
	}

	// the last shop sold takes the rest of the corridor
	p2, _, err := s.VenderUnidad(ctx, emp, 0, t201, day("2026-04-10"), 9000000, true, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(p2.Comunes) != 1 || !p2.Comunes[0].Total || p2.Comunes[0].Parte.Costo != p4("7200") || p2.Comunes[0].Parte.DepNIIF != p4("90") {
		t.Errorf("segunda venta: %+v", p2.Comunes)
	}
	if p, _ := s.Activo(ctx, emp, pasEdi); p.Baja == nil || p.Baja.VentaID == 0 {
		t.Error("el pasaje debe quedar dado de baja con la última venta")
	}
	if err := s.AnularBaja(ctx, emp, pasEdi); err == nil {
		t.Error("baja de una venta anulada por separado")
	}
	if err := s.AnularVenta(ctx, emp, venta1); err == nil {
		t.Error("se anuló una venta con absorciones posteriores")
	}
	v2, _ := s.Ventas(ctx, emp, t201)
	if err := s.AnularVenta(ctx, emp, v2[0].ID); err != nil {
		t.Fatal(err)
	}
	if p, _ := s.Activo(ctx, emp, pasEdi); p.Baja != nil || p.CostoVigente() != p4("7200") {
		t.Errorf("pasaje tras anular la venta: %+v", p.Baja)
	}

	// undoing the reclassification needs March undone first
	if err := s.AnularReclasificacion(ctx, emp, r202.ID); err == nil {
		t.Error("reclasificación anulada con marzo calculado")
	}
	if err := s.EliminarCalculo(ctx, emp, 2026, 3); err != nil {
		t.Fatal(err)
	}
	if err := s.AnularReclasificacion(ctx, emp, r202.ID); err != nil {
		t.Fatal(err)
	}
	if u, _ := s.Unidad(ctx, emp, t202); u.Clasificacion != Inversion {
		t.Errorf("clasificación tras anular: %s", u.Clasificacion)
	}
	if list, _ := s.Activos(ctx, emp, 2026, 3, Filtro{UnidadID: t202}); len(list) != 1 || list[0].ID != t202Edi || list[0].Baja != nil {
		t.Errorf("componentes de T202 tras anular: %+v", list)
	}
	if _, err := s.RetirarParcial(ctx, emp, 0, t202Edi, Retiro{Fecha: day("2026-03-26"), Tipo: Castigo, Porcentaje: rate("100")}); err == nil {
		t.Error("retiro parcial del 100 %")
	}
	areas, _ := s.Areas(ctx, emp, t202)
	if err := s.AnularArea(ctx, emp, areas[0].ID); err != nil {
		t.Fatal(err)
	}
	if e, _ := s.Activo(ctx, emp, t202Edi); e.CostoVigente() != p4("10000") || e.AcumNIIF != p4("83.3334") {
		t.Errorf("T202 tras anular el retiro de área: %s %s", e.CostoVigente(), e.AcumNIIF)
	}
}

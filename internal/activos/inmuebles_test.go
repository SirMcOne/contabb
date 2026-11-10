package activos

import (
	"strings"
	"testing"

	"contabb/internal/etiquetas"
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
	// land does not depreciate: it needs no 39 or 68 account
	teri := cat(Categoria{Codigo: "TERI", Descripcion: "TERRENOS INVERSION", Naturaleza: pe.Inversion, CtaActivo: "31111",
		ClaseTributaria: "terrenos"})
	if _, err := s.GuardarCategoria(ctx, emp, Categoria{Codigo: "MAL", Descripcion: "SIN CUENTAS", Naturaleza: pe.Tangible,
		CtaActivo: "33211", VidaUtilMeses: 120}); err == nil {
		t.Error("a depreciable category without 39 and 68 accounts")
	}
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

	m, err := s.MatrizInmobiliaria(ctx, emp, gal, 2026, 1, 3, "niif", 0, false)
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

// TestEtiquetas: a component takes its unit's tag unless it carries its own
// in that dimension, and the reports filter and group by tag.
func TestEtiquetas(t *testing.T) {
	s, _, ctx, emp := setup(t)
	et := etiquetas.New(s.pool)
	dim, err := et.GuardarDimension(ctx, etiquetas.Dimension{Codigo: "proyecto", Nombre: "Proyecto", Activo: true})
	if err != nil {
		t.Fatal(err)
	}
	p1, _ := et.GuardarEtiqueta(ctx, etiquetas.Etiqueta{DimensionID: dim, Codigo: "AMP2011", Nombre: "Ampliación 2011", Activo: true})
	p2, _ := et.GuardarEtiqueta(ctx, etiquetas.Etiqueta{DimensionID: dim, Codigo: "TORRE", Nombre: "Torre B", Activo: true})
	if _, err := et.GuardarEtiqueta(ctx, etiquetas.Etiqueta{DimensionID: dim, Codigo: "amp2011", Nombre: "Otra"}); err == nil {
		t.Error("código de etiqueta repetido")
	}
	cat, _ := s.GuardarCategoria(ctx, emp, Categoria{Codigo: "EQ", Descripcion: "EQUIPOS", Naturaleza: pe.Tangible, CtaActivo: "33611",
		CtaDepreciacion: "39136", CtaGasto: "68143", VidaUtilMeses: 12, TasaTributaria: 1000, ClaseTributaria: "maquinaria", Activo: true})
	inm, _ := s.GuardarInmueble(ctx, emp, Inmueble{Codigo: "ED", Nombre: "EDIFICIO", Activo: true})
	s.GuardarNivel(ctx, emp, Nivel{InmuebleID: inm, Codigo: "1", Nombre: "PISO 1"})
	nv, _ := s.Niveles(ctx, emp, inm)
	u, err := s.GuardarUnidad(ctx, emp, Unidad{InmuebleID: inm, NivelID: nv[0].ID, Numero: "101", Descripcion: "OFICINA", Seccion: Exclusiva,
		Clasificacion: UsoPropio, AreaInicial: rate("50")})
	if err != nil {
		t.Fatal(err)
	}
	nuevo := func(codigo string, unidad int64) int64 {
		a := s.Nuevo(ctx, emp, cat)
		a.Codigo, a.Descripcion, a.Costo, a.UnidadID = codigo, codigo, p4("1200"), unidad
		a.FechaAdquisicion, a.FechaInicioUso = day("2026-01-01"), day("2026-01-01")
		if unidad != 0 {
			a.Componente = Equipos
		}
		id, err := s.Guardar(ctx, emp, a)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	a1, a2, a3 := nuevo("A1", u), nuevo("A2", 0), nuevo("A3", u)
	for _, x := range []struct {
		obj string
		id  int64
		tag int
	}{{etiquetas.Unidad, u, p1}, {etiquetas.Activo, a2, p2}, {etiquetas.Activo, a3, p2}} {
		if err := et.Asignar(ctx, x.obj, x.id, []int{x.tag}); err != nil {
			t.Fatal(err)
		}
	}
	if err := et.Asignar(ctx, etiquetas.Activo, a1, []int{p1, p2}); err == nil {
		t.Error("dos etiquetas de la misma dimensión")
	}
	codigos := func(movs []Movimiento) string {
		var c []string
		for _, m := range movs {
			c = append(c, m.Activo.Codigo)
		}
		return strings.Join(c, " ")
	}
	if m, _ := s.MovimientosEtiqueta(ctx, emp, 2026, 1, 12, p1); codigos(m) != "A1" {
		t.Errorf("filtro por la etiqueta de la unidad: %s", codigos(m))
	}
	if m, _ := s.MovimientosEtiqueta(ctx, emp, 2026, 1, 12, p2); codigos(m) != "A2 A3" {
		t.Errorf("filtro por etiqueta propia: %s", codigos(m))
	}
	ef, err := et.Efectivas(ctx, etiquetas.Activo, dim)
	if err != nil || ef[a1].ID != p1 || ef[a3].ID != p2 || ef[a2].ID != p2 {
		t.Errorf("etiquetas efectivas: %+v %v", ef, err)
	}
	grupos := map[int64]string{}
	for id, e := range ef {
		grupos[id] = e.Nombre
	}
	todos, _ := s.Movimientos(ctx, emp, 2026, 1, 12)
	filas := RollForwardEtiquetas(todos, grupos)
	if len(filas) != 3 || filas[len(filas)-1].Activos != 3 {
		t.Errorf("cuadro por etiqueta: %+v", filas)
	}
	if _, err := s.Calcular(ctx, emp, 0, 2026, 1); err != nil {
		t.Fatal(err)
	}
	g, err := s.GastosDepreciacion(ctx, emp, 2026, 1, 1, FiltroGastos{Etiqueta: p2, Grupos: grupos})
	if err != nil || g.Total != 20000 || len(g.Etiquetas) != 1 || g.Etiquetas[0].Descripcion != "Torre B" {
		t.Errorf("gastos de la etiqueta: %+v %v", g, err)
	}
	if m, _ := s.MatrizInmobiliaria(ctx, emp, inm, 2026, 1, 1, "niif", p2, false); len(m.Filas) != 0 {
		t.Errorf("matriz filtrada por una etiqueta que la unidad no tiene: %+v", m.Filas)
	}
	if m, _ := s.MatrizInmobiliaria(ctx, emp, inm, 2026, 1, 1, "niif", p1, false); m.Total.Costo.Final() != p4("2400") {
		t.Errorf("matriz filtrada: %+v", m.Total)
	}
}

// TestCopropiedad: a unit owned 60/40 by two companies of the group. A
// component is created in both with their share of the cost, each
// depreciates its own, the area movement retires in both books, the
// shares lock once depreciated and change only by a quota transfer.
func TestCopropiedad(t *testing.T) {
	s, cs, ctx, emp := setup(t)
	emp2, err := cs.CrearEmpresa(ctx, "0002", "COPROPIETARIA", "20100070970", "PE")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []string{"33611", "39136", "68143", "65513", "6596"} {
		if _, err := s.pool.Exec(ctx, `INSERT INTO cuentas (empresa_id, codigo, descripcion, imputable) VALUES ($1,$2,$2,true)
			ON CONFLICT (empresa_id, codigo) DO UPDATE SET imputable = true`, emp2, c); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.GuardarConfig(ctx, emp2, Config{Subdiario: "04", CtaBajaVenta: "65513", CtaBajaCastigo: "6596"}); err != nil {
		t.Fatal(err)
	}
	categoria := func(e int) int {
		id, err := s.GuardarCategoria(ctx, e, Categoria{Codigo: "EQ", Descripcion: "EQUIPOS", Naturaleza: pe.Tangible, CtaActivo: "33611",
			CtaDepreciacion: "39136", CtaGasto: "68143", VidaUtilMeses: 12, TasaTributaria: 1000, ClaseTributaria: "maquinaria", Activo: true})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	cat1 := categoria(emp)

	inm, _ := s.GuardarInmueble(ctx, emp, Inmueble{Codigo: "ED", Nombre: "EDIFICIO", Activo: true})
	if err := s.GuardarCuotasInmueble(ctx, inm, []Cuota{{EmpresaID: emp, Porcentaje: rate("60"), Rol: Propietaria},
		{EmpresaID: emp2, Porcentaje: rate("30"), Rol: Propietaria}}); err == nil {
		t.Error("cuotas que suman 90 %")
	}
	if err := s.GuardarCuotasInmueble(ctx, inm, []Cuota{{EmpresaID: emp, Porcentaje: rate("60"), Rol: Propietaria},
		{EmpresaID: emp2, Porcentaje: rate("40"), Rol: Propietaria}}); err != nil {
		t.Fatal(err)
	}
	s.GuardarNivel(ctx, emp, Nivel{InmuebleID: inm, Codigo: "1", Nombre: "PISO 1"})
	nv, _ := s.Niveles(ctx, emp, inm)
	uid, err := s.GuardarUnidad(ctx, emp, Unidad{InmuebleID: inm, NivelID: nv[0].ID, Numero: "101", Descripcion: "OFICINA", Seccion: Exclusiva,
		Clasificacion: UsoPropio, AreaInicial: rate("50")})
	if err != nil {
		t.Fatal(err)
	}
	u2, err := s.Unidad(ctx, emp2, uid)
	if err != nil || u2.Rol != Propietaria || u2.Porcentaje != rate("40") || !u2.Copropiedad() || u2.Clasificacion != UsoPropio {
		t.Fatalf("la unidad vista desde la copropietaria: %+v %v", u2, err)
	}
	if l, _ := s.Inmuebles(ctx, emp2); len(l) != 1 {
		t.Errorf("el inmueble debe figurar en la copropietaria: %+v", l)
	}

	a := s.Nuevo(ctx, emp, cat1)
	a.Codigo, a.Descripcion, a.Costo, a.UnidadID, a.Componente = "EQ-1", "ASCENSOR", p4("1000"), uid, Equipos
	a.FechaAdquisicion, a.FechaInicioUso = day("2026-01-01"), day("2026-01-01")
	if _, err := s.RegistrarComponente(ctx, emp, a); err == nil || !strings.Contains(err.Error(), "cree la categoría EQ") {
		t.Errorf("copropietaria sin la categoría: %v", err)
	}
	categoria(emp2)
	id1, err := s.RegistrarComponente(ctx, emp, a)
	if err != nil {
		t.Fatal(err)
	}
	x1, _ := s.Activo(ctx, emp, id1)
	hs, _ := s.Hermanos(ctx, x1)
	if x1.Costo != p4("600") || len(hs) != 1 || hs[0].Costo != p4("400") {
		t.Fatalf("componente en copropiedad: %s y %+v", x1.Costo, hs)
	}
	id2 := hs[0].ID
	for _, e := range []int{emp, emp2} {
		if _, err := s.Calcular(ctx, e, 0, 2026, 1); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.GuardarCuotasUnidad(ctx, uid, []Cuota{{EmpresaID: emp, Porcentaje: rate("50"), Rol: Propietaria},
		{EmpresaID: emp2, Porcentaje: rate("50"), Rol: Propietaria}}); err == nil || !strings.Contains(err.Error(), "transferencia") {
		t.Errorf("cambio de cuotas con depreciación: %v", err)
	}
	if m, _ := s.MatrizInmobiliaria(ctx, emp, inm, 2026, 1, 1, "niif", 0, true); m.Total.Costo.Final() != p4("1000") ||
		m.Total.Dep.Cargos != p4("83.3333") {
		t.Errorf("matriz consolidada: %+v %+v", m.Total.Costo, m.Total.Dep)
	}
	if m, _ := s.MatrizInmobiliaria(ctx, emp2, inm, 2026, 1, 1, "niif", 0, false); m.Total.Costo.Final() != p4("400") {
		t.Errorf("matriz de la copropietaria: %+v", m.Total.Costo)
	}

	// 10 of 50 m² written off: a fifth of the component in both books
	ar, err := s.MoverArea(ctx, emp, 0, uid, Area{Fecha: day("2026-02-10"), Tipo: RetiroArea, Area: rate("10")})
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := s.Activo(ctx, emp2, id2); b.CostoVigente() != p4("320") {
		t.Errorf("retiro de área en la copropietaria: %s", b.CostoVigente())
	}
	areas, _ := s.Areas(ctx, emp2, uid)
	if err := s.AnularArea(ctx, emp2, areas[0].ID); err != nil {
		t.Fatal(err)
	}
	if b, _ := s.Activo(ctx, emp2, id2); b.CostoVigente() != p4("400") || ar.ComprobanteID == 0 {
		t.Errorf("tras anular el retiro de área: %s", b.CostoVigente())
	}

	// a third of the first company's share (20 points) goes to the second
	if _, err := s.Calcular(ctx, emp, 0, 2026, 2); err != nil {
		t.Fatal(err)
	}
	tr, err := s.TransferirCuota(ctx, 0, TransferenciaCuota{UnidadID: uid, Desde: emp, Hacia: emp2, Porcentaje: rate("20"),
		Fecha: day("2026-03-01"), Precio: 50000})
	if err != nil {
		t.Fatal(err)
	}
	if x, _ := s.Activo(ctx, emp, id1); x.CostoVigente() != p4("400") || x.AcumNIIF != p4("66.6667") {
		t.Errorf("vendedora tras transferir: %s %s", x.CostoVigente(), x.AcumNIIF)
	}
	cu, _ := s.CuotasUnidad(ctx, uid)
	got := map[int]money.Rate{}
	for _, c := range cu {
		got[c.EmpresaID] = c.Porcentaje
	}
	nuevos, _ := s.Activos(ctx, emp2, 2026, 3, Filtro{UnidadID: uid})
	if got[emp] != rate("40") || got[emp2] != rate("60") || len(nuevos) != 2 || nuevos[1].Codigo != "EQ-1-2" || nuevos[1].Costo != p4("500") {
		t.Errorf("cuotas %v y activos de la adquirente %+v", got, nuevos)
	}
	if err := s.AnularTransferencia(ctx, tr.ID); err != nil {
		t.Fatal(err)
	}
	cu, _ = s.CuotasUnidad(ctx, uid)
	for _, c := range cu {
		got[c.EmpresaID] = c.Porcentaje
	}
	if got[emp] != rate("60") || got[emp2] != rate("40") {
		t.Errorf("cuotas tras anular: %v", got)
	}
	if x, _ := s.Activo(ctx, emp, id1); x.CostoVigente() != p4("600") {
		t.Errorf("vendedora tras anular: %s", x.CostoVigente())
	}
}

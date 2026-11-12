package web

import (
	"html/template"
	"strings"
	"testing"
	"time"

	"contabb/internal/activos"
	"contabb/internal/alquileres"
	"contabb/internal/ayuda"
	"contabb/internal/contab"
	"contabb/internal/etiquetas"
	"contabb/internal/facturacion"
	"contabb/internal/letras"
	"contabb/internal/localization/pe/cpe"
	"contabb/internal/localization/pe/gre"
	"contabb/internal/localization/pe/see"
	"contabb/internal/money"
	"contabb/internal/plataforma"
	"contabb/internal/series"
)

// New registers every route and parses every template; conflicting
// patterns or template errors fail here instead of at startup.
func TestNewServer(t *testing.T) {
	if _, err := New(nil); err != nil {
		t.Fatal(err)
	}
}

func TestImpresionRender(t *testing.T) {
	s, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	v := cpe.Comprobante{Tipo: cpe.Factura, Serie: "F001", Numero: 7, FechaEmision: "2026-10-29", Moneda: "PEN", ClienteTipoDoc: "6",
		ClienteDoc: "20123456786", ClienteNombre: "CLIENTE", Items: []cpe.Item{{Descripcion: "X", Cantidad: "1", ValorUnitario: "100", TipoIGV: 1}},
		Cuotas: []cpe.Cuota{{Fecha: "2026-11-29", Importe: "118"}}}
	cpe.Calcular(&v)
	var b strings.Builder
	data := map[string]any{
		"D": &facturacion.Documento{ID: 1, Datos: v, Hash: "abc="}, "C": facturacion.Config{}, "Tipos": cpe.NombreTipo,
		"QR": template.URL("data:image/png;base64,AAAA"), "Letras": "CIENTO DIECIOCHO CON 00/100 SOLES"}
	if err := s.pages["cpe_impresion"].Execute(&b, page{S: &session{}, Data: data}); err != nil {
		t.Fatal(err)
	}
	// the same representation as a standalone page, attached to the mail
	var c strings.Builder
	if err := s.pages["cpe_impresion"].ExecuteTemplate(&c, "correo_impresion", page{Data: data}); err != nil {
		t.Fatal(err)
	}
	for _, html := range []string{b.String(), c.String()} {
		for _, want := range []string{"F001-7", "CIENTO DIECIOCHO", "abc=", "Crédito", "118.00"} {
			if !strings.Contains(html, want) {
				t.Errorf("missing %q", want)
			}
		}
	}
	if !strings.HasPrefix(c.String(), "<!doctype html>") || strings.Contains(c.String(), "/static/") {
		t.Error("the mailed page must stand alone")
	}
}

func TestGuiaRender(t *testing.T) {
	s, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	g := gre.Guia{Serie: "T001", Numero: 4, FechaEmision: "2026-11-03", FechaTraslado: "2026-11-03", DestinatarioTipoDoc: "6",
		DestinatarioDoc: "20101710913", DestinatarioNombre: "CLIENTE", Motivo: "04", Modalidad: gre.Privado, Peso: "5", UnidadPeso: "KGM",
		Placa: "ABC123", Conductor: gre.Conductor{Doc: "12345678", Nombres: "JUAN", Apellidos: "PEREZ", Licencia: "Q1"},
		Partida: gre.Punto{Ubigeo: "150101", Direccion: "AV. 1"}, Llegada: gre.Punto{Ubigeo: "040101", Direccion: "CALLE 2"},
		Documentos: []gre.Documento{{Tipo: "01", Numero: "F001-9"}}, Items: []gre.Item{{Descripcion: "CAJAS", Unidad: "NIU", Cantidad: "2"}}}
	d := &facturacion.DocGuia{ID: 1, Estado: "aceptado", Datos: g, Hash: "abc=", TieneXML: true}
	paginas := map[string]map[string]any{
		"guias":          {"Lista": []facturacion.FilaGuia{{ID: 1, Serie: "T001", Motivo: "04", Estado: "aceptado"}}, "Motivos": gre.Motivos},
		"guia_ver":       {"D": d, "Motivos": gre.Motivos, "Relacionados": gre.Relacionados},
		"guia_impresion": {"D": d, "C": facturacion.Config{}, "QR": template.URL("data:image/png;base64,AAAA"), "Motivos": gre.Motivos, "Relacionados": gre.Relacionados},
		"guia_form":      {"G": g, "Series": []facturacion.Serie{{Serie: "T001"}}, "Motivos": gre.Motivos, "Relacionados": gre.Relacionados},
	}
	for nombre, data := range paginas {
		var b strings.Builder
		if err := s.pages[nombre].Execute(&b, page{S: &session{}, Data: data}); err != nil {
			t.Fatalf("%s: %v", nombre, err)
		}
		for _, want := range []string{"T001", "Traslado entre establecimientos de la misma empresa"} {
			if nombre != "guia_form" && !strings.Contains(b.String(), want) {
				t.Errorf("%s: missing %q", nombre, want)
			}
		}
		if nombre == "guia_form" && !strings.Contains(b.String(), `value="F001-9"`) {
			t.Error("guia_form: related document missing")
		}
	}
}

func TestInmueblesRender(t *testing.T) {
	s, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	r := func(v string) money.Rate { x, _ := money.ParseRate(v); return x }
	inm := activos.Inmueble{ID: 1, Codigo: "GAL", Nombre: "GALERIA CENTRO", Activo: true}
	u := activos.Unidad{ID: 7, InmuebleID: 1, Inmueble: "GAL", NivelID: 2, Nivel: "1", Numero: "T101", Descripcion: "TIENDA",
		Seccion: activos.Exclusiva, Clasificacion: activos.Existencia, AreaInicial: r("50"), Alicuota: r("40"), Rol: activos.Propietaria,
		Porcentaje: r("60"), Cuotas: []activos.Cuota{{EmpresaID: 1, Empresa: "0001 · PROPIETARIA", Porcentaje: r("60"), Rol: activos.Propietaria},
			{EmpresaID: 2, Empresa: "0002 · SOCIA", Porcentaje: r("40"), Rol: activos.Propietaria}}}
	comp := activos.Activo{ID: 3, Codigo: "T101-EDI", Componente: activos.Edificacion, UnidadID: 7, Unidad: "T101", CategoriaID: 1}
	plan := activos.PlanVenta{Unidad: u, Precio: 6000000, Absorbe: true, Alicuota: r("40"), Restante: r("100"),
		Componentes: []activos.LineaVenta{{Activo: comp, Unidad: "T101", Total: true}},
		Comunes:     []activos.LineaVenta{{Activo: activos.Activo{Codigo: "PAS1-EDI"}, Unidad: "PAS1", Porcentaje: r("40")}}}
	fila := activos.FilaMatriz{Unidad: u, SaldoArea: r("50")}
	paginas := map[string]map[string]any{
		"activos_inmuebles": {"Lista": []activos.Inmueble{inm}, "I": activos.Inmueble{}},
		"activos_inmueble": {"I": inm, "Niveles": []activos.Nivel{{ID: 2, Codigo: "1", Nombre: "PISO 1"}}, "Unidades": []activos.Unidad{u},
			"Alicuotas": r("40"), "Area": r("50"), "SinCien": true, "Cuotas": u.Cuotas,
			"FormCuotas": map[string]any{"Accion": "/activos/inmuebles/1/cuotas", "Filas": filasDeCuotas(u.Cuotas), "CSRF": "x"}},
		"activos_unidad": {"U": u, "Inmueble": inm, "Niveles": []activos.Nivel{{ID: 2, Codigo: "1", Nombre: "PISO 1"}},
			"Secciones": seccionesUnidad, "Clasificaciones": clasificacionesUnidad, "Componentes": componentesUnidad, "Usos": usosUnidad,
			"Comps": []activos.Activo{comp}, "Areas": []activos.Area{{ID: 1, Tipo: activos.Ampliacion, Area: r("5")}},
			"Categorias": []activos.Categoria{{ID: 1, Codigo: "EDII", Naturaleza: "inversion"}}, "Plan": plan,
			"Costo": money.Precise(0), "Acum": money.Precise(0), "Neto": money.Precise(0), "AccedeTodas": true,
			"Empresas":       []activos.Empresa{{ID: 1, Codigo: "0001", Nombre: "PROPIETARIA"}, {ID: 2, Codigo: "0002", Nombre: "SOCIA"}},
			"Transferencias": []activos.TransferenciaCuota{{ID: 1, DesdeNombre: "0001 · PROPIETARIA", HaciaNombre: "0002 · SOCIA", Porcentaje: r("20")}},
			"FormCuotas": map[string]any{"Accion": "/activos/unidades/7/cuotas", "Filas": filasDeCuotas(u.Cuotas), "CSRF": "x",
				"Empresas": []activos.Empresa{{ID: 1, Codigo: "0001", Nombre: "PROPIETARIA"}}}},
	}
	for nombre, data := range paginas {
		var b strings.Builder
		if err := s.pages[nombre].Execute(&b, page{S: &session{EsAdmin: true}, Data: data}); err != nil {
			t.Fatalf("%s: %v", nombre, err)
		}
		if nombre == "activos_unidad" && (!strings.Contains(b.String(), "0002 · SOCIA") || !strings.Contains(b.String(), "Transferir parte de la cuota")) {
			t.Error("activos_unidad: missing the shares or the transfer form")
		}
		if !strings.Contains(b.String(), "GALERIA CENTRO") {
			t.Errorf("%s: missing the property", nombre)
		}
	}
	var b strings.Builder
	m := activos.Matriz{Inmueble: inm, Anio: 2026, Desde: 1, Hasta: 3, Libro: "niif", Cuadra: true,
		Filas: []activos.FilaMatriz{fila, {Titulo: "Total nivel 1", Nivel: 2}}, Total: activos.FilaMatriz{Titulo: "Total GALERIA CENTRO", Nivel: 3}}
	if err := s.pages["activos_matriz"].Execute(&b, page{S: &session{}, Data: map[string]any{"M": m, "Filtro": map[string]any{"Etiqueta": 0}}}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "T101") || !strings.Contains(b.String(), "Total nivel 1") {
		t.Error("activos_matriz: missing rows")
	}
}

func TestLetrasRender(t *testing.T) {
	s, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	l := letras.Letra{ID: 4, CanjeID: 1, Tipo: letras.Cobrar, Numero: "L-000001", AnexoCodigo: "CLI1", AnexoNombre: "CLIENTE UNO",
		Importe: 300000, Principal: 300000, Estado: letras.Cartera}
	c := letras.Canje{ID: 1, Tipo: letras.Cobrar, AnexoCodigo: "CLI1", AnexoNombre: "CLIENTE UNO", DocTipo: "FT", DocNumero: "F001-1",
		Principal: 300000, Cantidad: 1, Cuotas: []letras.Cuota{{Numero: "L-000001", Principal: 300000, Importe: 300000}}}
	fila := letras.FilaAntiguedad{AnexoCodigo: "CLI1", AnexoNombre: "CLIENTE UNO", Total: 300000, Letras: 1}
	paginas := map[string]map[string]any{
		"letras":            {"Lista": []letras.Letra{l}, "F": letras.Filtro{Tipo: letras.Cobrar}, "Estado": "", "Total": fila, "Hoy": l.Vencimiento},
		"letras_canje_form": {"C": c, "Cfg": letras.Config{}, "Revisado": true, "Numeros": ""},
		"letras_canje":      {"C": c, "Lista": []letras.Letra{l}, "Total": money.Amount(300000), "Interes": money.Amount(0)},
		"letra": {"L": l, "Eventos": []letras.Evento{{Tipo: letras.EvProtesto}}, "Fecha": l.Vencimiento, "Mora": money.Amount(0),
			"Cfg": letras.Config{}, "NuevoVencimiento": l.Vencimiento, "InteresRenovacion": money.Amount(0), "Anterior": "", "Dias": 3,
			"PlazoProtesto": l.Vencimiento},
		"letras_devengo": {"Devengos": []letras.Devengo{{Mes: 3}}, "Pendientes": []letras.Letra{l}, "Pagar": money.Amount(0),
			"Cobrar": money.Amount(0), "Hecho": false},
		"letras_config": {"Cfg": letras.Config{}, "Subdiarios": []opcion{}, "Documentos": []opcion{}},
	}
	for _, cual := range []string{"antiguedad", "protesto", "devengo"} {
		paginas["letras_reportes_"+cual] = map[string]any{"Cual": cual, "Tipo": letras.Cobrar, "Corte": l.Vencimiento, "Tramos": letras.Tramos,
			"Filas": []letras.FilaAntiguedad{fila}, "Total": fila, "Vencidas": []letras.Alerta{{Letra: l, Dias: 3}}, "Proximas": []letras.Alerta{}}
		if cual == "devengo" {
			paginas["letras_reportes_"+cual]["Filas"] = []letras.FilaDevengo{{Letra: l}}
			paginas["letras_reportes_"+cual]["Total"] = letras.FilaDevengo{}
		}
	}
	for nombre, data := range paginas {
		tpl := nombre
		if strings.HasPrefix(nombre, "letras_reportes") {
			tpl = "letras_reportes"
		}
		var b strings.Builder
		if err := s.pages[tpl].Execute(&b, page{S: &session{Mes: 3}, Data: data}); err != nil {
			t.Fatalf("%s: %v", nombre, err)
		}
		if nombre != "letras_config" && nombre != "letras_reportes_protesto" && !strings.Contains(b.String(), "L-000001") && !strings.Contains(b.String(), "CLIENTE UNO") {
			t.Errorf("%s: missing the bill", nombre)
		}
	}
}

func TestCentrosYGastosRender(t *testing.T) {
	s, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	centros := contab.Jerarquia([]contab.CentroCosto{{Clave: "1", Descripcion: "INMOBILIARIA", CtaCargo: "911101", CtaAbono: "791101"},
		{Clave: "101", Descripcion: "GALERIA"}})
	if err := s.pages["centros_costo"].Execute(&b, page{S: &session{}, Data: map[string]any{"Lista": centros, "N": contab.CentroCosto{}}}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "911101 (de 1)") {
		t.Error("centros_costo: missing the inherited destination")
	}
	b.Reset()
	g := activos.EstadoGastos{Anio: 2026, Desde: 1, Hasta: 3, Total: 10000,
		Centros: []activos.FilaGasto{{Centro: "1", Descripcion: "INMOBILIARIA", Nivel: 1, Total: 10000},
			{Centro: "101", Descripcion: "GALERIA", Nivel: 2, Total: 10000, Cuentas: []activos.ImporteCuenta{{Cuenta: "68143", Importe: 10000}}}},
		Cuentas: []activos.ImporteCuenta{{Cuenta: "68143", Importe: 10000}}}
	filtro := map[string]any{"Dims": []etiquetas.Dimension{{ID: 1, Nombre: "Proyecto", Activo: true,
		Etiquetas: []etiquetas.Etiqueta{{ID: 2, DimensionID: 1, Nombre: "Ampliación 2011", Activo: true}}}}, "Etiqueta": 2, "Dimension": 1}
	g.Etiquetas = []activos.ImporteCuenta{{Descripcion: "Ampliación 2011", Importe: 10000}}
	if err := s.pages["activos_gastos"].Execute(&b, page{S: &session{}, Data: map[string]any{"G": g, "Filtro": filtro}}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "GALERIA") || !strings.Contains(b.String(), "68143") {
		t.Error("activos_gastos: missing rows")
	}
	if !strings.Contains(b.String(), "Por etiqueta") || !strings.Contains(b.String(), `<option value="2" selected>`) {
		t.Error("activos_gastos: missing the tag filter or grouping")
	}
}

func TestAlquileresRender(t *testing.T) {
	s, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	c := alquileres.Contrato{ID: 1, Codigo: "C-001", Estado: alquileres.Vigente, InquilinoNombre: "REAL SYSTEMS SA", InquilinoTipoDoc: "6",
		Unidades:  []alquileres.UnidadContrato{{ID: 7, Numero: "101", Inmueble: "GAM"}},
		Conceptos: []alquileres.Concepto{{ID: 1, Tipo: alquileres.Alquiler, Descripcion: "ALQUILER", EmpresaID: 1, Empresa: "0001 · GUIPOR", Importe: 60000}}}
	g := alquileres.GarantiaContrato{ID: 1, Tipo: alquileres.Garantia, EmpresaID: 1, Empresa: "0001 · GUIPOR", Importe: 200000, Recibido: 200000,
		Movimientos: []alquileres.Movimiento{{Tipo: alquileres.Recepcion, Importe: 200000}}}
	paginas := map[string]map[string]any{
		"alquileres": {"Lista": []alquileres.Contrato{c}, "F": alquileres.Filtro{}, "Mensual": money.Amount(60000)},
		"contrato": {"C": c, "Filas": []filaConcepto{{N: 0, Concepto: c.Conceptos[0]}}, "Unidades": []activos.Unidad{{ID: 7, Numero: "101"}},
			"Sel": map[int64]bool{7: true}, "Empresas": []activos.Empresa{{ID: 1, Codigo: "0001", Nombre: "GUIPOR"}}, "Tipos": tiposConcepto,
			"TiposDoc": tiposDocInquilino, "Garantias": []alquileres.GarantiaContrato{g},
			"Cuotas": []alquileres.Cuota{{Concepto: "ALQUILER", Importe: 60000, Estado: alquileres.Pendiente}}},
		"alquileres_config": {"Cfg": alquileres.Config{}, "Subdiarios": []opcion{}, "Documentos": []opcion{}},
		"alquileres_facturar": {"Pendientes": []alquileres.PorFacturar{{Contrato: c, Subtotal: 60000,
			Cuotas: []alquileres.Cuota{{Concepto: "ALQUILER", Importe: 60000, Estado: alquileres.Pendiente}}}}, "Total": money.Amount(60000),
			"Periodo": time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), "Hoy": time.Date(2026, 11, 4, 0, 0, 0, 0, time.UTC)},
		"activos_depreciacion": {"Causalidad": []alquileres.AvisoCausalidad{{UnidadID: 7, Numero: "101", Inmueble: "GAM"}},
			"Cfg": activos.Config{Subdiario: "04"}},
	}
	for nombre, data := range paginas {
		var b strings.Builder
		if err := s.pages[nombre].Execute(&b, page{S: &session{EsAdmin: true}, Data: data}); err != nil {
			t.Fatalf("%s: %v", nombre, err)
		}
		switch nombre {
		case "alquileres_config":
		case "activos_depreciacion":
			if !strings.Contains(b.String(), "Aviso de causalidad") || !strings.Contains(b.String(), "unidad 101") {
				t.Error("activos_depreciacion: missing the causality warning")
			}
		default:
			if !strings.Contains(b.String(), "C-001") {
				t.Errorf("%s: missing the contract", nombre)
			}
		}
	}
	// a draft shows the editable concepts and the share split
	c.Estado = alquileres.Borrador
	var b strings.Builder
	data := paginas["contrato"]
	data["C"] = c
	if err := s.pages["contrato"].Execute(&b, page{S: &session{EsAdmin: true}, Data: data}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "Repartir un alquiler") || !strings.Contains(b.String(), "Poner en vigencia") {
		t.Error("contrato en borrador: missing the split or the activation")
	}
}

func TestPlantillasRender(t *testing.T) {
	s, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	items := []cpe.Item{{Unidad: "ZZ", Descripcion: "ALQUILER LOCAL", Cantidad: "1", ValorUnitario: "1000", TipoIGV: 1}}
	pl := []facturacion.Plantilla{{ID: 3, Nombre: "ALQUILER MENSUAL", Items: items, Modificado: time.Now()}}
	v := cpe.Comprobante{Tipo: cpe.Factura, Serie: "F001", Moneda: "PEN", Items: items}
	paginas := map[string]map[string]any{
		"cpe_plantillas": {"Lista": pl},
		"cpe_plantilla":  {"ID": int64(3), "Nombre": "ALQUILER MENSUAL", "V": cpe.Comprobante{Items: items}, "TiposIGV": cpe.TiposIGV},
		"cpe_form":       {"ID": int64(0), "V": v, "Series": []facturacion.Serie{{Serie: "F001", Tipo: cpe.Factura, Activo: true}}, "Tipos": cpe.NombreTipo, "TiposIGV": cpe.TiposIGV, "Plantillas": pl},
		"cpe_ver":        {"D": &facturacion.Documento{ID: 9, Estado: "aceptado", Datos: v}, "Tipos": cpe.NombreTipo},
	}
	want := map[string][]string{
		"cpe_plantillas": {"ALQUILER MENSUAL", "ALQUILER LOCAL", "/cpe/nuevo?plantilla=3"},
		"cpe_plantilla":  {`value="ALQUILER MENSUAL"`, `value="ALQUILER LOCAL"`, "/plantillas/3/eliminar"},
		"cpe_form":       {`id="usar-plantilla"`, `<option value="3">ALQUILER MENSUAL</option>`, `value="ALQUILER LOCAL"`},
		"cpe_ver":        {"/cpe/9/copiar", "/cpe/9/plantilla"},
	}
	for nombre, data := range paginas {
		var b strings.Builder
		if err := s.pages[nombre].Execute(&b, page{S: &session{EsAdmin: true}, Data: data}); err != nil {
			t.Fatalf("%s: %v", nombre, err)
		}
		for _, w := range want[nombre] {
			if !strings.Contains(b.String(), w) {
				t.Errorf("%s: missing %q", nombre, w)
			}
		}
	}
}

func TestOrdenesRender(t *testing.T) {
	s, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	v := cpe.Comprobante{FechaEmision: "2026-11-04", ClienteTipoDoc: "6", ClienteDoc: "20101710913", ClienteNombre: "CLIENTE", Moneda: "PEN",
		Items: []cpe.Item{{Unidad: "NIU", Descripcion: "CAJAS", Cantidad: "2", ValorUnitario: "50", TipoIGV: 1}}}
	cpe.Calcular(&v)
	fecha := time.Date(2026, 11, 4, 0, 0, 0, 0, time.UTC)
	pend := facturacion.Orden{ID: 5, Numero: 12, Fecha: fecha, Datos: v, Estado: facturacion.OrdenPendiente}
	canje := facturacion.Orden{ID: 6, Numero: 13, Fecha: fecha, Datos: v, Estado: facturacion.OrdenEnCanje, CpeID: 9, Cpe: "F001-borrador"}
	parcial := facturacion.Orden{ID: 7, Numero: 14, Fecha: fecha, Datos: v, Estado: facturacion.OrdenParcial, CpeID: 9, Cpe: "F001-3",
		Entrega: facturacion.EntregaParcial, Enlace: "tok"}
	lineas := []facturacion.LineaOrden{{Linea: 1, Descripcion: "CAJAS", Unidad: "NIU", Cantidad: "2", Facturada: "1", Entregada: "1.5",
		PorFacturar: "1", PorEntregar: "0.5"}}
	pagos := []facturacion.PagoOrden{{ID: 3, OrdenID: 7, Fecha: fecha, Importe: 5900, Medio: "Yape", Operacion: "OP-77", ArchivoNombre: "voucher.jpg",
		Estado: "pendiente", Creado: fecha}}
	paginas := map[string]map[string]any{
		"ordenes":   {"Lista": []facturacion.Orden{pend, canje, parcial}, "Hoy": "2026-11-05", "PorRevisar": map[int64]int{7: 1}},
		"orden_ver": {"O": canje, "Hoy": "2026-11-05", "Lineas": lineas},
		"orden_publica": {"O": parcial, "C": facturacion.Config{}, "Lineas": lineas, "Pagos": pagos, "P": facturacion.PagoOrden{Fecha: fecha},
			"Medios": facturacion.MediosPago, "Letras": "CIENTO DIECIOCHO CON 00/100 SOLES", "MaxMB": 5},
		"orden_form":      {"ID": int64(5), "V": v, "TiposIGV": cpe.TiposIGV},
		"orden_impresion": {"O": pend, "C": facturacion.Config{}, "Letras": "CIENTO DIECIOCHO CON 00/100 SOLES"},
		"cpe_ver":         {"D": &facturacion.Documento{ID: 9, Estado: "borrador", Datos: v}, "Tipos": cpe.NombreTipo, "Ordenes": []facturacion.Orden{canje}},
	}
	want := map[string][]string{
		"ordenes":         {"OV-000012", `name="orden" value="5"`, `name="orden" value="7"`, "/cpe/9", "en canje", "/ordenes/7#pagos", "entrega parcial"},
		"orden_ver":       {"OV-000013", "F001-borrador", "emítalo o elimínelo", "1.5"},
		"orden_publica":   {"OV-000014", "facturada en parte", "OP-77", "por revisar", `enctype="multipart/form-data"`, "Yape"},
		"orden_form":      {`value="CAJAS"`, `name="cliente_doc" value="20101710913"`},
		"orden_impresion": {"ORDEN DE VENTA", "OV-000012", "no es un comprobante de pago", "118.00"},
		"cpe_ver":         {"/ordenes/6", "OV-000013"},
	}
	for nombre, data := range paginas {
		var b strings.Builder
		if err := s.pages[nombre].Execute(&b, page{S: &session{EsAdmin: true}, Data: data}); err != nil {
			t.Fatalf("%s: %v", nombre, err)
		}
		for _, w := range want[nombre] {
			if !strings.Contains(b.String(), w) {
				t.Errorf("%s: missing %q", nombre, w)
			}
		}
	}
	// an order in exchange cannot be picked again
	var b strings.Builder
	s.pages["ordenes"].Execute(&b, page{S: &session{EsAdmin: true}, Data: paginas["ordenes"]})
	if strings.Contains(b.String(), `name="orden" value="6"`) {
		t.Error("order in exchange offered for exchange")
	}
	// a partly invoiced order offers invoicing the rest, closing it and delivering
	b.Reset()
	if err := s.pages["orden_ver"].Execute(&b, page{S: &session{EsAdmin: true}, Data: map[string]any{"O": parcial, "Hoy": "2026-11-05",
		"Lineas": lineas, "Pagos": pagos, "Enlace": "https://x/p/ov/1/tok"}}); err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{"Facturar el saldo", "Cerrar saldo", "/guias/nuevo?orden=7", `name="cantidad_1"`, "https://x/p/ov/1/tok",
		"/ordenes/7/pagos/3", `value="rechazar"`} {
		if !strings.Contains(b.String(), w) {
			t.Errorf("partial order: missing %q", w)
		}
	}
	if strings.Contains(b.String(), "/ordenes/7/editar") {
		t.Error("partly invoiced order offered for editing")
	}
}

func TestPorEnviarRender(t *testing.T) {
	s, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	fecha := time.Date(2026, 11, 3, 0, 0, 0, 0, time.UTC)
	p := facturacion.PorEnviar{ID: 4, Tipo: cpe.Factura, Serie: "F001", Numero: 8, Fecha: fecha, ClienteDoc: "20101710913", ClienteNombre: "CLIENTE",
		Moneda: "PEN", Total: "118.00", Descripcion: "No se envió: sin conexión"}
	dias := []*diaPorEnviar{{Fecha: fecha, Limite: p.Limite(), Restantes: 0, Lista: []facturacion.PorEnviar{p}}}
	v := cpe.Comprobante{Tipo: cpe.Factura, Serie: "F001", Numero: 8, FechaEmision: "2026-11-03", Moneda: "PEN"}
	paginas := map[string]map[string]any{
		"cpe_por_enviar": {"Dias": dias, "Total": 1, "Tipos": cpe.NombreTipo, "Plazo": facturacion.PlazoEnvio},
		"cpe_ver":        {"D": &facturacion.Documento{ID: 4, Estado: facturacion.Firmado, Datos: v, TieneXML: true}, "Tipos": cpe.NombreTipo, "Canal": "sunat"},
		"cpe_form":       {"ID": int64(0), "V": v, "Tipos": cpe.NombreTipo, "TiposIGV": cpe.TiposIGV, "Canal": "sunat"},
	}
	want := map[string][]string{
		"cpe_por_enviar": {"F001-8", `name="cpe" value="4"`, "06/11/2026", "último día", "sin conexión"},
		"cpe_ver":        {"/cpe/4/enviar", "envíelo hasta el 06/11/2026", "Representación impresa"},
		"cpe_form":       {`value="firmar"`},
	}
	for nombre, data := range paginas {
		var b strings.Builder
		if err := s.pages[nombre].Execute(&b, page{S: &session{EsAdmin: true}, Data: data}); err != nil {
			t.Fatalf("%s: %v", nombre, err)
		}
		for _, w := range want[nombre] {
			if !strings.Contains(b.String(), w) {
				t.Errorf("%s: missing %q", nombre, w)
			}
		}
		if nombre == "cpe_ver" && strings.Contains(b.String(), "/cpe/4/consultar") {
			t.Error("cpe_ver: an unsent voucher offers to query SUNAT")
		}
	}
}

func TestAyudaRender(t *testing.T) {
	s, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	m, ok := s.ayuda.Manual("facturacion-electronica")
	if !ok {
		t.Fatal("manual missing")
	}
	fuentes := s.ayuda.Buscar("¿cómo anulo una factura?", 3)
	paginas := map[string]map[string]any{
		"ayuda":        {"Manuales": s.ayuda.Manuales, "Asistente": true, "Pregunta": "¿cómo anulo una factura?", "R": ayuda.Respuesta{Texto: "1. Abra el comprobante **aceptado** [1].", Fuentes: fuentes}},
		"ayuda_manual": {"M": m, "Manuales": s.ayuda.Manuales},
	}
	want := map[string][]string{
		"ayuda":        {"<strong>aceptado</strong>", fuentes[0].Enlace(), "Primeros pasos", "/ayuda/facturacion-electronica"},
		"ayuda_manual": {"Facturación electrónica", `href="#anular-un-comprobante"`, `id="anular-un-comprobante"`, "/ayuda/primeros-pasos"},
	}
	for nombre, data := range paginas {
		var b strings.Builder
		if err := s.pages[nombre].Execute(&b, page{S: &session{EsAdmin: true}, Data: data}); err != nil {
			t.Fatalf("%s: %v", nombre, err)
		}
		for _, w := range want[nombre] {
			if !strings.Contains(b.String(), w) {
				t.Errorf("%s: missing %q", nombre, w)
			}
		}
	}
	// the public site
	var b strings.Builder
	if err := s.pages["sitio"].ExecuteTemplate(&b, "sitio", sitioData{Paises: plataforma.Paises, C: plataforma.Contacto{Pais: "PE"}}); err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{"/static/sitio.css", `href="/login"`, `href="https://nteccorp.com"`, `action="/contacto"`,
		`<option value="PE" selected>Perú (&#43;51)</option>`, "versión demo"} {
		if !strings.Contains(b.String(), w) {
			t.Errorf("public site: missing %q", w)
		}
	}
	if !strings.HasPrefix(b.String(), "<!doctype html>") || strings.Contains(b.String(), "gracias") || strings.Contains(b.String(), "role=\"alert\"") {
		t.Error("public site: a notice without a request")
	}
	b.Reset()
	if err := s.pages["sitio"].ExecuteTemplate(&b, "sitio", sitioData{Paises: plataforma.Paises, Error: "indique su nombre"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "indique su nombre") || !strings.Contains(b.String(), `aria-labelledby="contacto-titulo" open`) {
		t.Error("public site: the rejected request is not shown")
	}
}

func TestRetencionesYSeriesRender(t *testing.T) {
	s, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	r := facturacion.Retencion{ID: 4, Estado: "aceptado", TotalRetenido: 3540, TotalPagado: 114460, TieneXML: true, Hash: "abc=",
		Datos: see.Retencion{Serie: "R001", Numero: 7, Fecha: "2026-11-10", Tasa: "3.00", Doc: "20100070970", Nombre: "PROVEEDOR SAC",
			Documentos: []see.DocRetencion{{Tipo: "01", Numero: "E001-45", Fecha: "2026-11-02", Moneda: "PEN", Total: "1180.00", Pago: "1180.00",
				FechaPago: "2026-11-10", Retenido: "35.40", Neto: "1144.60"}}}}
	ev := series.Evento{Fecha: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), Tipo: "E", Origen: "M", OrigenID: 3, Producto: "LAP", Serie: "SN-1",
		Documento: "NI-000001"}
	paginas := map[string]map[string]any{
		"retenciones":       {"Lista": []facturacion.Retencion{r}},
		"retencion_ver":     {"R": r, "C": facturacion.Config{}, "Retenido": "35.40", "Pagado": "1144.60", "Letras": "TREINTA Y CINCO CON 40/100 SOLES"},
		"inventario_series": {"Lista": []series.Serie{{Producto: "LAP", Serie: "SN-1", EnStock: true, Entrada: ev, Ultimo: ev}}, "Historial": []series.Evento{ev}},
	}
	want := map[string][]string{
		"retenciones":       {"R001-7", "PROVEEDOR SAC", "35.40", "/retenciones/4"},
		"retencion_ver":     {"COMPROBANTE DE RETENCIÓN ELECTRÓNICO", "E001-45", "1144.60", "/retenciones/4/archivo/xml", "/retenciones/4/revertir"},
		"inventario_series": {"SN-1", "en stock", "NI-000001", "/inventario/movimientos/3"},
	}
	for nombre, data := range paginas {
		var b strings.Builder
		if err := s.pages[nombre].Execute(&b, page{S: &session{EsAdmin: true}, Data: data}); err != nil {
			t.Fatalf("%s: %v", nombre, err)
		}
		for _, w := range want[nombre] {
			if !strings.Contains(b.String(), w) {
				t.Errorf("%s: missing %q", nombre, w)
			}
		}
	}
}

package web

import (
	"html/template"
	"strings"
	"testing"
	"time"

	"contabb/internal/activos"
	"contabb/internal/alquileres"
	"contabb/internal/asistencia"
	"contabb/internal/ayuda"
	"contabb/internal/compras"
	"contabb/internal/contab"
	"contabb/internal/cumplimiento"
	"contabb/internal/etiquetas"
	"contabb/internal/facturacion"
	"contabb/internal/hotel"
	"contabb/internal/inventario"
	"contabb/internal/letras"
	"contabb/internal/localization/pe/cpe"
	"contabb/internal/localization/pe/gre"
	"contabb/internal/localization/pe/see"
	"contabb/internal/money"
	"contabb/internal/plataforma"
	"contabb/internal/pos"
	"contabb/internal/presupuesto"
	"contabb/internal/produccion"
	"contabb/internal/series"
	"contabb/internal/tesoreria"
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
	// the till ticket takes the same data, on a 58 mm roll
	var tk strings.Builder
	data["Ancho"] = 58
	if err := s.pages["po_ticket"].Execute(&tk, page{S: &session{}, Data: data}); err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{"ticket-58", "F001-7", "CIENTO DIECIOCHO", "Hash: abc=", `class="ticket-qr"`} {
		if !strings.Contains(tk.String(), w) {
			t.Errorf("ticket: missing %q", w)
		}
	}
	delete(data, "Ancho")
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

func TestCumplimientoRender(t *testing.T) {
	s, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	vence := time.Date(2026, 11, 10, 0, 0, 0, 0, time.UTC)
	o := cumplimiento.Orden{ID: 3, Numero: 7, ObligacionID: 2, Titulo: "Recarga de extintores", Vence: vence, Prioridad: "critica",
		Estado: cumplimiento.EnRevision, Pasos: 2, Hechos: 2, PideAprob: true, PideEvidencia: true, Modo: "vencimiento", Responsable: "ANA"}
	b := cumplimiento.Obligacion{ID: 2, Codigo: "EXT-01", Nombre: "Recarga de extintores", Tipo: "legal", Norma: "NTP 350.043-1",
		Impacto: 5, Probabilidad: 4, Frecuencia: "anual", Modo: "vencimiento", MultaUIT: "0.5", Activa: true, Checklist: []string{"Retirar"},
		Ejecucion: "tercero", Proveedor: "EXTINTORES SAC"}
	cols := []cuColumna{{Clave: "por_iniciar", Nombre: "Por iniciar"}, {Clave: "en_revision", Nombre: "En revisión", Ordenes: []cumplimiento.Orden{o}}}
	dia := cuDia{Fecha: vence, EnMes: true, Ordenes: []cumplimiento.Orden{o}}
	cerrada := o
	cerrada.Estado, cerrada.Cerrada, cerrada.CerradaPor, cerrada.Sello = cumplimiento.Finalizada, vence, "LUIS", strings.Repeat("a", 64)
	paginas := map[string]map[string]any{
		"cu_tablero": {"Columnas": cols, "F": cumplimiento.FiltroOrdenes{}, "Vencidas": 1},
		"cu_programacion": {"Filas": []struct {
			cumplimiento.Obligacion
			Semaforo string
		}{{b, "vencido"}}, "Cuenta": map[string]int{"vencido": 1}, "Cfg": cumplimiento.Config{DiasAviso: 7},
			"Semanas": [][]cuDia{{dia}}, "Mes": vence, "MesNum": 11, "HoyFecha": vence},
		"cu_obligaciones": {"Lista": []cumplimiento.Obligacion{b}, "F": cumplimiento.FiltroObligaciones{}},
		"cu_obligacion": {"O": b, "Tipos": cumplimiento.Tipos, "Frecuencias": cumplimiento.Frecuencias, "Modos": cumplimiento.Modos,
			"Ordenes": []cumplimiento.Orden{o}, "Docs": []cumplimiento.Archivo{{ID: 9, Nombre: "poliza.pdf"}}},
		"cu_orden": {"O": o, "B": b, "Pasos": []cumplimiento.Paso{{N: 1, Texto: "Retirar", Hecho: vence, HechoPor: "ANA"}},
			"Archivos": []cumplimiento.Archivo{{ID: 4, Nombre: "foto.png", SHA256: strings.Repeat("b", 64)}}, "MaxMB": 10},
		"cu_config": {"Cfg": cumplimiento.Config{DiasAviso: 7}},
	}
	want := map[string][]string{
		"cu_tablero":      {"Recarga de extintores", "CU-000007", "crítica", "/cumplimiento/ordenes/3", "1 vencida"},
		"cu_programacion": {"semaforo-vencido", "EXT-01", "Calendario · Noviembre 2026", "/cumplimiento/ordenes/3"},
		"cu_obligaciones": {"EXT-01", "NTP 350.043-1", "20", "0.5"},
		"cu_obligacion":   {`value="EXT-01"`, "EXTINTORES SAC", "CU-000007", "poliza.pdf", "Retirar\n"},
		"cu_orden":        {"CU-000007", "Aprobar y cerrar", "Observar y devolver", `name="clave"`, "foto.png", "bbbbbbbbbbbbbbbb"},
		"cu_config":       {`name="dias_aviso" value="7"`},
	}
	for nombre, data := range paginas {
		var buf strings.Builder
		if err := s.pages[nombre].Execute(&buf, page{S: &session{EsAdmin: true}, Data: data}); err != nil {
			t.Fatalf("%s: %v", nombre, err)
		}
		for _, w := range want[nombre] {
			if !strings.Contains(buf.String(), w) {
				t.Errorf("%s: missing %q", nombre, w)
			}
		}
	}
	// a closed order shows its seal and offers only a correction
	var buf strings.Builder
	s.pages["cu_orden"].Execute(&buf, page{S: &session{EsAdmin: true}, Data: map[string]any{"O": cerrada, "B": b, "MaxMB": 10}})
	if !strings.Contains(buf.String(), strings.Repeat("a", 64)) || !strings.Contains(buf.String(), "Abrir orden de corrección") ||
		strings.Contains(buf.String(), "Subir evidencia") {
		t.Error("closed order page")
	}
}

func TestCumplimientoEnlacesRender(t *testing.T) {
	s, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	vence := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	o := cumplimiento.Orden{ID: 5, Numero: 2, ObligacionID: 3, Titulo: "Mantenimiento del montacargas", Vence: vence, Prioridad: "media",
		Estado: cumplimiento.EnProceso, Pasos: 1, PideAprob: true, OrdenCompraID: 8, Asistentes: 2, Asistieron: 1}
	b := cumplimiento.Obligacion{ID: 3, Codigo: "MANT-MON", Nombre: "Mantenimiento del montacargas", Ejecucion: "tercero",
		ProveedorDoc: "20100070970", Proveedor: "TALLER DEL NORTE SAC", Costo: 85000, Contrato: "CT-2026-04", Activa: true, PorTrabajador: true}
	oc := compras.Orden{ID: 8, Numero: 12, Estado: compras.Emitida, Moneda: "PEN", Total: 100300}
	asis := []cumplimiento.Asistente{{TrabajadorID: 9, Doc: "40000001", Nombre: "PEREZ, ROSA", Area: "ALM", Asistio: true}}
	data := map[string]any{"O": o, "B": b, "OC": oc, "Conformidad": false, "Asistentes": asis, "MaxMB": 10,
		"Enlace": "https://x/p/cu/1/tok"}
	var buf strings.Builder
	if err := s.pages["cu_orden"].Execute(&buf, page{S: &session{EsAdmin: true}, Data: data}); err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{"OC-000012", "1,003.00", "PEREZ, ROSA", `name="asistio_9" checked`, "https://x/p/cu/1/tok", "1 de 2 asistieron"} {
		if !strings.Contains(buf.String(), w) {
			t.Errorf("cu_orden: missing %q", w)
		}
	}
	buf.Reset()
	pub := map[string]any{"O": o, "B": b, "Pasos": []cumplimiento.Paso{{N: 1, Texto: "Cambio de aceite"}}, "Empresa": "EMPRESA SAC",
		"Docs": []cumplimiento.Archivo{{ID: 4, Nombre: "manual.pdf"}}, "MaxMB": 10, "Base": "/p/cu/1/tok"}
	if err := s.pages["cu_publica"].Execute(&buf, page{Data: pub}); err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{"EMPRESA SAC", "CU-000002", "Cambio de aceite", "/p/cu/1/tok/archivos/4", `value="evidencia"`, "CT-2026-04"} {
		if !strings.Contains(buf.String(), w) {
			t.Errorf("cu_publica: missing %q", w)
		}
	}
	if strings.Contains(buf.String(), "csrf") {
		t.Error("the contractor's page carries the session's token")
	}
}

func TestCumplimientoMejoraRender(t *testing.T) {
	s, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	f := time.Date(2026, 11, 12, 0, 0, 0, 0, time.UTC)
	h := cumplimiento.Hallazgo{ID: 4, Numero: 1, Fecha: f, Origen: "orden", Tipo: "no_conformidad", Severidad: "mayor", OrdenID: 3,
		Orden: "CU-000003", Descripcion: "Extintor con la tarjeta vencida", Limite: f.AddDate(0, 0, 10), Estado: cumplimiento.HPorVerificar,
		Causa: "No estaba programada", Acciones: 1, Hechas: 1}
	acc := []cumplimiento.Accion{{ID: 1, Tipo: "correctiva", Descripcion: "Programar la recarga anual", Limite: f, Hecha: f, HechaPor: "ANA",
		Resultado: "programada"}}
	ind := cumplimiento.Indicadores{Desde: f.AddDate(0, -11, 0), Hasta: f, Finalizadas: 4, ATiempo: 3, Abiertas: 2, Vencidas: 1, MultaUIT: 0.5,
		UIT: 550000, Exposicion: 275000, Meses: []cumplimiento.FilaMes{{Mes: f, Finalizadas: 4, ATiempo: 3}},
		PorArea: []cumplimiento.FilaArea{{Area: "ALM", Finalizadas: 4, ATiempo: 3, Vencidas: 1}}, HPorSeveridad: map[string]int{"mayor": 1}}
	paginas := map[string]map[string]any{
		"cu_hallazgos":      {"Lista": []cumplimiento.Hallazgo{h}, "F": cumplimiento.FiltroHallazgos{}, "Estados": cumplimiento.EstadosHallazgo},
		"cu_hallazgo":       {"H": h, "Acciones": acc, "TiposAccion": cumplimiento.TiposAccion, "MaxMB": 10},
		"cu_hallazgo_nuevo": {"H": h, "Origenes": cumplimiento.OrigenesHallazgo, "Tipos": cumplimiento.TiposHallazgo, "Severidades": cumplimiento.Severidades},
		"cu_plantillas":     {"Grupos": cumplimiento.PlantillasPorCategoria(), "Usadas": map[string]bool{"PDT621": true}},
		"cu_indicadores":    {"I": ind},
	}
	want := map[string][]string{
		"cu_hallazgos":      {"HA-000001", "No conformidad", "Extintor con la tarjeta vencida", "1 / 1", "Por verificar"},
		"cu_hallazgo":       {"HA-000001", "No estaba programada", "Programar la recarga anual", "Registrar la verificación", `name="clave"`},
		"cu_hallazgo_nuevo": {"CU-000003", `name="descripcion"`},
		"cu_plantillas":     {"Ley 29783, art. 35", `value="CTS"`, "Según el cronograma de SUNAT", "Seguridad y salud en el trabajo"},
		"cu_indicadores":    {"75 %", "S/ 2,750", "0.5 UIT", "ALM", `<meter min="0" max="100" value="75"`},
	}
	for nombre, data := range paginas {
		var buf strings.Builder
		if err := s.pages[nombre].Execute(&buf, page{S: &session{EsAdmin: true}, Data: data}); err != nil {
			t.Fatalf("%s: %v", nombre, err)
		}
		for _, w := range want[nombre] {
			if !strings.Contains(buf.String(), w) {
				t.Errorf("%s: missing %q", nombre, w)
			}
		}
	}
	// a template already in use cannot be picked again
	var buf strings.Builder
	s.pages["cu_plantillas"].Execute(&buf, page{S: &session{EsAdmin: true}, Data: paginas["cu_plantillas"]})
	if strings.Contains(buf.String(), `value="PDT621"`) {
		t.Error("used template offered")
	}
	buf.Reset()
	if err := s.pages["plataforma_cronograma"].Execute(&buf, page{P: &plataforma.Sesion{CSRF: "tk"},
		Data: map[string]any{"Resumen": []cumplimiento.ResumenCronograma{{Tipo: "mensuales", Anio: 2026, Meses: 12, Desde: f, Hasta: f}}}}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "Obligaciones mensuales") || !strings.Contains(buf.String(), `value="tk"`) {
		t.Error("schedule page")
	}
}

func TestAsistenciaRender(t *testing.T) {
	s, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	f := time.Date(2026, 10, 2, 0, 0, 0, 0, time.UTC)
	ent := time.Date(2026, 10, 2, 8, 20, 0, 0, asistencia.Peru)
	sal := time.Date(2026, 10, 2, 19, 30, 0, 0, asistencia.Peru)
	tr := asistencia.Trabajador{ID: 7, Doc: "40000001", Nombre: "PEREZ, ROSA", HorarioID: 2, Horario: "OFI · Oficina", TienePIN: true}
	turno := &asistencia.Turno{Entrada: "08:00", Salida: "17:00"}
	dia := asistencia.Dia{Fecha: f, Turno: turno, Entrada: ent, Salida: sal, Estado: asistencia.Tardanza, TardanzaMin: 20, TrabajadoMin: 610,
		ExtraMin: 150}
	h := asistencia.Horario{ID: 2, Codigo: "OFI", Nombre: "Oficina", Refrigerio: 60, Activo: true}
	for i := 0; i < 5; i++ {
		h.Dias[i] = turno
	}
	marca := asistencia.Marca{ID: 3, Momento: ent, Tipo: "entrada", Origen: asistencia.Reloj}
	sol := asistencia.Solicitud{ID: 5, TrabajadorID: 7, Trabajador: "PEREZ, ROSA", Tipo: "vacaciones", Desde: f, Hasta: f.AddDate(0, 0, 4),
		Motivo: "programadas", Estado: "pendiente", PorPortal: true}
	res := asistencia.Resumen{Trabajador: tr, Laborables: 21, Asistidos: 4, Faltas: 12, Vacaciones: 5, Tardanzas: 1, TardanzaMin: 20,
		Extra25: 200, Extra35: 50, ExtraPendienteMin: 30}
	cfg := asistencia.Config{Tolerancia: 5, MarcacionPortal: true, Radio: 150, ExigirUbicacion: true}
	paginas := map[string]map[string]any{
		"as_panel": {"Filas": []filaPanel{{tr, dia}}, "Fecha": f, "Cuenta": map[string]int{"tardanza": 1}, "Anterior": f, "Siguiente": f,
			"Pendientes": 2},
		"as_trabajador": {"T": tr, "Dias": []asistencia.Dia{dia}, "Marcas": []asistencia.Marca{marca}, "Horarios": []asistencia.Horario{h},
			"Solicitudes": []asistencia.Solicitud{sol}, "Mes": 10, "Anio": 2026, "C": facturacion.Config{}, "Hoy": f},
		"as_horarios": {"Lista": []asistencia.Horario{h}, "Abrev": []string{"Lu", "Ma", "Mi", "Ju", "Vi", "Sá", "Do"}},
		"as_horario":  {"H": h, "Dias": asistencia.DiasSemana, "Trabajadores": []asistencia.Trabajador{tr}},
		"as_solicitudes": {"Lista": []asistencia.Solicitud{sol}, "Estado": "pendiente", "Tipos": asistencia.TiposSolicitud, "Hoy": f,
			"Trabajadores": []asistencia.Trabajador{tr}},
		"as_extras": {"Lista": []asistencia.Extra{{TrabajadorID: 7, Trabajador: "PEREZ, ROSA", Fecha: f, Turno: "17:00", Salida: "19:30",
			Minutos: 150}}, "Mes": 10, "Anio": 2026},
		"as_mes":      {"Lista": []asistencia.Resumen{res}, "Mes": 10, "Anio": 2026},
		"as_importar": {"Texto": ""},
		"as_config":   {"C": cfg, "Portal": "https://x/t"},
		"as_quiosco":  {"Hora": ent},
	}
	want := map[string][]string{
		"as_panel":       {"PEREZ, ROSA", "08:20", "19:30", "20 min", "10:10", "Tardanza", "2 solicitudes por revisar"},
		"as_trabajador":  {"REGISTRO DE CONTROL DE ASISTENCIA", "Viernes 02/10/2026", "2:30 por aprobar", "Reloj de marcación", `name="pin"`},
		"as_horarios":    {"OFI", "40.0", "Lu", "60 min"},
		"as_horario":     {`name="labora_0" checked`, `name="entrada_5" value="08:00"`, "Sábado"},
		"as_solicitudes": {"Vacaciones", "5 días", "desde el portal", `value="aprobar"`},
		"as_extras":      {"2:30", `name="minutos" value="150"`},
		"as_mes":         {"Octubre 2026", "Pasar al cuadro de horas", "2.00", "0.50", "0:30 extra por aprobar"},
		"as_config":      {`name="tolerancia" value="5"`, "https://x/t"},
		"as_quiosco":     {`name="documento"`, `name="pin"`},
	}
	for nombre, data := range paginas {
		var buf strings.Builder
		if err := s.pages[nombre].Execute(&buf, page{S: &session{EsAdmin: true}, Data: data}); err != nil {
			t.Fatalf("%s: %v", nombre, err)
		}
		for _, w := range want[nombre] {
			if !strings.Contains(buf.String(), w) {
				t.Errorf("%s: missing %q", nombre, w)
			}
		}
	}
	// the workers' portal renders without a user session
	portal := map[string]map[string]any{
		"t_ingreso": {"Subdominio": false, "Licencia": "prueba"},
		"t_inicio": {"T": tr, "Empresa": "EMPRESA SAC", "CSRF": "tk", "Siguiente": "salida", "Marcas": []asistencia.Marca{marca},
			"Dias": []asistencia.Dia{dia}, "C": cfg, "Ahora": ent},
		"t_solicitudes": {"T": tr, "CSRF": "tk", "Lista": []asistencia.Solicitud{sol}, "Tipos": asistencia.TiposSolicitud, "Hoy": f},
	}
	wantPortal := map[string][]string{
		"t_ingreso":     {`name="licencia" value="prueba"`, `name="documento"`},
		"t_inicio":      {"PEREZ, ROSA", "Marcar salida", `data-geo="exigir"`, "entrada a las 08:20", `value="tk"`},
		"t_solicitudes": {"Vacaciones", "/t/solicitudes/5/anular", `enctype="multipart/form-data"`},
	}
	for nombre, data := range portal {
		var buf strings.Builder
		if err := s.pages[nombre].Execute(&buf, page{Data: data}); err != nil {
			t.Fatalf("%s: %v", nombre, err)
		}
		for _, w := range wantPortal[nombre] {
			if !strings.Contains(buf.String(), w) {
				t.Errorf("%s: missing %q", nombre, w)
			}
		}
	}
}

func TestTesoreriaRender(t *testing.T) {
	s, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	f := time.Date(2026, 10, 31, 0, 0, 0, 0, time.UTC)
	e := tesoreria.Extracto{ID: 4, Cuenta: "104101", Moneda: "MN", Desde: f.AddDate(0, 0, -25), Hasta: f, SaldoInicial: 1000000,
		SaldoFinal: 1128500, Nombre: "octubre.csv", Movimientos: 3, Conciliados: 2}
	linea := tesoreria.LineaLibro{ComprobanteID: 9, Secuencia: 1, Fecha: f, Asiento: "02-0004", Glosa: "CHEQUE 0045", Importe: -50000}
	movs := []filaMovimiento{
		{Movimiento: tesoreria.Movimiento{ID: 1, Fecha: f, Descripcion: "DEPOSITO", Operacion: "778899", Importe: 250000, ComprobanteID: 8,
			Secuencia: 1, Asiento: "02-0002", Automatico: true}},
		{Movimiento: tesoreria.Movimiento{ID: 2, Fecha: f, Descripcion: "COMISION MANTENIMIENTO", Importe: -50000},
			Candidatas: []tesoreria.LineaLibro{linea}},
	}
	c := tesoreria.Conciliacion{Extracto: e, SaldoLibros: 1082000, PagosPendientes: []tesoreria.LineaLibro{linea}, TotalPagos: 50000,
		CargosNoContabilizados: []tesoreria.Movimiento{movs[1].Movimiento}, TotalCargos: 3500}
	cols := []tesoreria.Columna{{Desde: f, Hasta: f.AddDate(0, 0, 6), Etiqueta: "31/10", Inicial: 500000, Cobros: 100000, Egresos: 900000,
		Final: -300000}}
	fl := tesoreria.Flujo{Moneda: "MN", Periodo: "semana", Saldo: 500000, Columnas: cols, VencidoCobrar: 100000, PrimerNegativo: "31/10",
		Cobros: []tesoreria.Linea{{Fecha: f, Concepto: "FT F001-2", Tercero: "CLIENTE SAC", Importe: 100000, Vencido: true}}}
	p := tesoreria.Partida{ID: 3, Fecha: f, Concepto: "Planilla", Tipo: "egreso", Importe: 900000, Moneda: "MN", Mensual: true}
	paginas := map[string]map[string]any{
		"te_bancos": {"Cuentas": []tesoreria.CuentaBanco{{Codigo: "104101", Descripcion: "BANCO DE CREDITO", Moneda: "MN", Saldo: 1082000}},
			"Extractos": []tesoreria.Extracto{e}},
		"te_importar":     {"Cuentas": []tesoreria.CuentaBanco{{Codigo: "104101", Descripcion: "BANCO DE CREDITO"}}, "Cuenta": "104101"},
		"te_extracto":     {"E": e, "Filas": movs, "Pendientes": []tesoreria.LineaLibro{linea}, "Cfg": tesoreria.Config{}},
		"te_conciliacion": {"C": c},
		"te_flujo":        {"F": fl, "Real": []tesoreria.MesReal{{Mes: f, Ingresos: 250000, Egresos: 118000}}},
		"te_partidas":     {"Lista": []tesoreria.Partida{p}, "Hoy": f},
		"te_config":       {"Cfg": tesoreria.Config{Subdiario: "02"}},
	}
	want := map[string][]string{
		"te_bancos":       {"BANCO DE CREDITO", "10,820.00", "/tesoreria/extractos/4", "octubre.csv"},
		"te_importar":     {`<option value="104101" selected>`, `name="saldo_final"`},
		"te_extracto":     {"02-0002", "(automático)", `value="9-1"`, "Registrar asiento", "configuración"},
		"te_conciliacion": {"11,285.00", "10,785.00", "CHEQUE 0045", "COMISION MANTENIMIENTO"},
		"te_flujo":        {"31/10", "-3,000.00", "FT F001-2", "10/2026", "1,320.00"},
		"te_partidas":     {"Planilla", "Mensual", "/tesoreria/partidas/3/eliminar"},
	}
	for nombre, data := range paginas {
		var buf strings.Builder
		if err := s.pages[nombre].Execute(&buf, page{S: &session{EsAdmin: true}, Data: data}); err != nil {
			t.Fatalf("%s: %v", nombre, err)
		}
		for _, w := range want[nombre] {
			if !strings.Contains(buf.String(), w) {
				t.Errorf("%s: missing %q", nombre, w)
			}
		}
	}
}

func TestPresupuestoRender(t *testing.T) {
	s, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	f := time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC)
	p := presupuesto.Presupuesto{ID: 6, Anio: 2026, Nombre: "Presupuesto 2026", Estado: "borrador", Creado: f, Total: 1200000, Lineas: 1}
	l := presupuesto.Linea{Cuenta: "636101", Descripcion: "ENERGIA", Centro: "10", Meses: presupuesto.Repartir(1200000)}
	ap := p
	ap.Estado, ap.Aprobado = "aprobado", &f
	filas := []presupuesto.Fila{{Cuenta: "636101", Descripcion: "ENERGIA", Presupuesto: 100000, Real: 150000},
		{Cuenta: "632101", Descripcion: "ADMINISTRATIVA", Real: 8000, SinPresupuesto: true}}
	e := presupuesto.Ejecucion{Presupuesto: ap, Filtro: presupuesto.Filtro{Desde: 1, Hasta: 3}, Gastos: filas, GastoReal: 158000,
		GastoPresupuesto: 100000}
	paginas := map[string]map[string]any{
		"pr_lista":       {"Lista": []presupuesto.Presupuesto{p}, "Anio": 2026},
		"pr_presupuesto": {"P": p, "Lineas": []presupuesto.Linea{l, {}}, "Total": l.Meses},
		"pr_ejecucion":   {"Lista": []presupuesto.Presupuesto{ap}, "E": e},
	}
	want := map[string][]string{
		"pr_lista":       {"Presupuesto 2026", "Borrador", "12,000.00", `name="anio_base" value="2025"`},
		"pr_presupuesto": {`name="m1" value="1000.00"`, `name="anual"`, "Ene", "Dic", "/presupuestos/6/aprobar", "Importar líneas"},
		"pr_ejecucion":   {"(aprobado)", "150.0 %", "sin presupuesto", "500.00", "Sin movimientos en el periodo."},
	}
	for nombre, data := range paginas {
		var buf strings.Builder
		if err := s.pages[nombre].Execute(&buf, page{S: &session{EsAdmin: true}, Data: data}); err != nil {
			t.Fatalf("%s: %v", nombre, err)
		}
		for _, w := range want[nombre] {
			if !strings.Contains(buf.String(), w) {
				t.Errorf("%s: missing %q", nombre, w)
			}
		}
	}
	// an approved budget is read-only
	var buf strings.Builder
	s.pages["pr_presupuesto"].Execute(&buf, page{S: &session{EsAdmin: true}, Data: map[string]any{"P": ap, "Lineas": []presupuesto.Linea{l},
		"Total": l.Meses}})
	if strings.Contains(buf.String(), `name="m1"`) || !strings.Contains(buf.String(), "/presupuestos/6/reabrir") {
		t.Error("an approved budget can be edited")
	}
}

func TestPOSRender(t *testing.T) {
	s, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	f := time.Date(2026, 11, 12, 9, 30, 0, 0, time.UTC)
	caja := pos.Caja{ID: 1, Codigo: "C1", Nombre: "Caja tienda", SerieBoleta: "B001", SerieFactura: "F001", CtaEfectivo: "101101", Activo: true}
	contado := money.Amount(11300)
	tr := pos.Turno{ID: 4, CajaID: 1, Caja: "Caja tienda", CajaCodigo: "C1", Usuario: "ANA", Abierto: f, Fondo: 10000, Ventas: 2, Total: 3540,
		PorContabilizar: 1}
	res := pos.Resumen{Turno: tr, PorMedio: map[string]money.Amount{"efectivo": 2360, "tarjeta": 1180},
		Ventas: []pos.VentaFila{{ID: 1, CpeID: 9, Documento: "B001-1", Cliente: "CLIENTES VARIOS", Estado: "aceptado", Total: 2360, Creado: f, Pagos: "efectivo"},
			{ID: 2, OrdenID: 6, Documento: "OV-000006", Cliente: "ANA", Estado: "nota de venta", Total: 1180, Creado: f, Pagos: "credito", Cobrado: true}},
		Movimientos: []pos.Movimiento{{ID: 1, Tipo: "retiro", Importe: 1000, Motivo: "A la caja fuerte", Creado: f}}, Retiros: 1000,
		PorDocumento: []pos.Desglose{{Clave: "03", Nombre: "Boletas", Ventas: 1, Total: 2360}, {Clave: "OV", Nombre: "Notas de venta", Ventas: 1, Total: 1180}},
		PorAlmacen:   []pos.Desglose{{Clave: "TDA", Nombre: "TIENDA", Ventas: 1, Total: 2000}},
		PorArea:      []pos.Desglose{{Clave: "BAR", Nombre: "BARRA", Ventas: 1, Total: 2000}}}
	cerrado := res
	cerrado.Cerrado, cerrado.Contado = &f, &contado
	v := pos.Venta{Tipo: "03", Items: []pos.ItemVenta{{Producto: "CAFE", Cantidad: "2"}, {}}, PedidoID: 5, Referencia: "ANA", Lista: "MAY"}
	cajaGrilla := caja
	cajaGrilla.Vista = pos.VistaCuadricula
	cafe := productoPOS{"CAFE", "CAFE AMERICANO", "11.80", "7751234567890", "11.80", "PEN"}
	pedidos := []pos.Pedido{{ID: 5, Numero: 5, Referencia: "ANA", Creado: f, Lineas: []pos.LineaPedido{{Linea: 1, Producto: "CAFE", Cantidad: "2"}}}}
	paginas := map[string]map[string]any{
		"po_inicio": {"Cajas": []pos.Caja{caja, {ID: 2, Codigo: "C2", Nombre: "Caja 2", SerieBoleta: "B002", Turno: 4}}},
		"po_vender": {"T": res, "Caja": cajaGrilla, "V": v, "Productos": []productoPOS{cafe}, "Grupos": []grupoPOS{{"BEB", "BEBIDAS", []productoPOS{cafe}}},
			"Medios": pos.Medios, "NombreMedio": pos.NombreMedio, "Pagos": map[string]string{"efectivo": "50.00"}, "Ultima": "9", "Venta": "3",
			"Almacenes": []inventario.Almacen{{Codigo: "TDA", Descripcion: "TIENDA", Activo: true}}, "Pedidos": pedidos,
			"Listas": []facturacion.ListaPrecios{{Codigo: "MAY", Descripcion: "MAYORISTAS", Activo: true}}, "NotasVenta": true, "Credito": true, "Partes": 3,
			"Habitaciones": []pos.Habitacion{{EstadiaID: 5, Estadia: "E-000005", Habitacion: "101", Huesped: "JOHN SMITH"}},
			"ConTC":        true, "TC": facturacion.TipoCambio{Compra: 3_600_000, Venta: 3_850_000}},
		"po_turno":  {"T": res, "Medios": pos.Medios, "NombreMedio": pos.NombreMedio, "Pedidos": pedidos},
		"po_turnos": {"Lista": []pos.Turno{tr}},
		"po_config": {"Cfg": pos.Config{CtaTarjeta: "104101", CtaFaltante: "659901", Stock: pos.StockAvisar, Descargo: pos.DescargoCierre}, "Cajas": []pos.Caja{caja},
			"Series":    []facturacion.Serie{{Serie: "B001", Tipo: "03", Activo: true}},
			"Areas":     []pos.Area{{Codigo: "BAR", Descripcion: "BARRA", CentroCosto: "101", Activo: true}},
			"Almacenes": []inventario.Almacen{{Codigo: "TDA", Descripcion: "TIENDA", Activo: true}}, "Inventario": true},
		"po_areas": {"Lista": []pos.VentaArea{{Area: "BAR", Nombre: "BARRA", CentroCosto: "101", Lineas: 3, Total: 2000}, {Nombre: "Sin área", Lineas: 1, Total: 500}},
			"Desde": f, "Hasta": f},
	}
	want := map[string][]string{
		"po_inicio": {"/pos/cajas/1/abrir", "/pos/turnos/4/vender", `name="fondo"`},
		"po_vender": {`data-precio="11.80"`, `name="producto" value="CAFE"`, `value="01"`, `name="efectivo" value="50.00"`, `href="/cpe/9"`, "Yape / Plin",
			`<option value="7751234567890" data-precio="11.80" data-moneda="PEN">`, `name="moneda" value="USD"`, `data-pos-tc-venta="3.85`, `list="po-almacenes"`, `colspan="4"`, `data-pos-agregar="CAFE"`, "BEBIDAS",
			`href="/pos/ventas/3/ticket"`, `vender?pedido=5`, "P-000005 · ANA", `name="pedido" value="5"`, `value="MAY" selected`, `name="accion" value="espera"`,
			"Guardar y seguir en espera", `name="tipo" value="nota"`, `name="credito"`, `name="partes" value="3"`, `name="linea"`, "Ver el pedido", "data-pos-cliente",
			`name="tipo" value="habitacion"`, `<option value="5" >101 · JOHN SMITH</option>`, `name="folio"`},
		"po_turno": {"113.60", "A la caja fuerte", "B001-1", "/pos/turnos/4/cerrar", "Yape / Plin", "Por almacén", "TIENDA", "BARRA", "Boletas",
			"1 cuentas en espera", `name="dejar_pedidos"`, `href="/ordenes/6"`, "OV-000006", `name="canjear_notas"`,
			`name="enviar_firmados" checked`},
		"po_turnos": {"/pos/turnos/4", "1 sin cobro"},
		"po_config": {`name="cta_tarjeta" value="104101"`, "C1 · Caja tienda", "Crear caja", "<option selected>B001</option>",
			`name="cta_faltante" value="659901"`, `<option value="avisar" selected>`, "BARRA", `name="almacen"`, `value="TDA"`, `name="vista"`,
			`name="ancho_ticket"`, `name="notas_venta"`, `name="cta_anticipos"`, `<option value="cierre" selected>`, `name="que" value="mesa"`, `name="envio"`},
		"po_areas": {"BARRA", "Sin área", "20.00", `value="2026-11-12"`},
	}
	for nombre, data := range paginas {
		var buf strings.Builder
		if err := s.pages[nombre].Execute(&buf, page{S: &session{EsAdmin: true}, Data: data}); err != nil {
			t.Fatalf("%s: %v", nombre, err)
		}
		for _, w := range want[nombre] {
			if !strings.Contains(buf.String(), w) {
				t.Errorf("%s: missing %q", nombre, w)
			}
		}
	}
	var buf strings.Builder
	if err := s.pages["po_turno"].Execute(&buf, page{S: &session{EsAdmin: true}, Data: map[string]any{"T": cerrado, "Medios": pos.Medios,
		"NombreMedio": pos.NombreMedio}}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "Faltante") || !strings.Contains(buf.String(), "-0.60") || !strings.Contains(buf.String(), "Registrar cobros pendientes") ||
		!strings.Contains(buf.String(), "/pos/turnos/4/diferencia") {
		t.Error("the closed shift does not show the shortage")
	}
	asiento := int64(77)
	cerrado.AsientoDiferencia = &asiento
	cerrado.PorAplicar = 2
	cerrado.Descargos = 2
	cerrado.PorEnviar = 3
	buf.Reset()
	if err := s.pages["po_turno"].Execute(&buf, page{S: &session{EsAdmin: true}, Data: map[string]any{"T": cerrado, "Medios": pos.Medios,
		"NombreMedio": pos.NombreMedio}}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), `href="/comprobantes/77"`) || strings.Contains(buf.String(), "/pos/turnos/4/diferencia") ||
		!strings.Contains(buf.String(), "2 anticipos de notas de venta por aplicar") || !strings.Contains(buf.String(), "Recalcular descargo") ||
		!strings.Contains(buf.String(), "/pos/turnos/4/enviar") {
		t.Error("the posted difference does not link its entry")
	}
}

func TestProduccionRender(t *testing.T) {
	s, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	f := time.Date(2026, 11, 5, 0, 0, 0, 0, time.UTC)
	x := produccion.Receta{ID: 3, Producto: "TOSTADO", Descripcion: "CAFE TOSTADO", Unidad: "KGM", Nombre: "Principal", Cantidad: "10", ManoObra: 5000,
		Indirectos: 3000, Activo: true, Insumos: []produccion.Insumo{{Producto: "VERDE", Descripcion: "CAFE VERDE", Cantidad: "12.5", Merma: "0",
			CostoUnitario: 8}, {}}}
	o := produccion.Orden{ID: 7, Numero: 1, Fecha: f, RecetaID: 3, Receta: "Principal", Producto: "TOSTADO", Descripcion: "CAFE TOSTADO", Cantidad: "20",
		AlmacenInsumos: "MP", AlmacenProducto: "PT", Estado: "planificada", Consumos: []produccion.Consumo{{Producto: "VERDE", Estandar: "25"}}}
	hecha := o
	hecha.Estado, hecha.Producida, hecha.CostoMateriales, hecha.CostoConversion, hecha.Terminada = "terminada", "19.5", 22050, 15600, &f
	hecha.Consumos = []produccion.Consumo{{Producto: "VERDE", Estandar: "25", Real: "26"}}
	paginas := map[string]map[string]any{
		"prod_ordenes": {"Lista": []produccion.Orden{hecha}, "Recetas": []produccion.Receta{x}, "Almacenes": []inventario.Almacen{{Codigo: "MP"}},
			"Hoy": f, "Activo": true},
		"prod_orden":   {"O": o, "Hoy": f},
		"prod_recetas": {"Lista": []produccion.Receta{x}},
		"prod_receta":  {"R": x, "Costo": &produccion.Costo{Materiales: 10500, Conversion: 8000, Unitario: 18.5}},
	}
	want := map[string][]string{
		"prod_ordenes": {"OP-000001", "376.50", "19.3077", "Planificar"},
		"prod_orden":   {`name="real"`, `placeholder="25"`, "/produccion/ordenes/7/terminar", `name="producida" value="20"`},
		"prod_recetas": {"/produccion/recetas/3", "10 KGM", "50.00"},
		"prod_receta":  {`name="insumo" value="VERDE"`, "8.0000", "18.5000", `name="mano_obra" value="50.00"`},
	}
	for nombre, data := range paginas {
		var buf strings.Builder
		if err := s.pages[nombre].Execute(&buf, page{S: &session{EsAdmin: true}, Data: data}); err != nil {
			t.Fatalf("%s: %v", nombre, err)
		}
		for _, w := range want[nombre] {
			if !strings.Contains(buf.String(), w) {
				t.Errorf("%s: missing %q", nombre, w)
			}
		}
	}
	var buf strings.Builder
	if err := s.pages["prod_orden"].Execute(&buf, page{S: &session{EsAdmin: true}, Data: map[string]any{"O": hecha, "Hoy": f}}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "Recalcular costo") || !strings.Contains(buf.String(), "376.50") || strings.Contains(buf.String(), `name="real"`) {
		t.Error("a finished order")
	}
}

func TestSalonRender(t *testing.T) {
	s, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	f := time.Date(2026, 11, 12, 13, 5, 0, 0, time.UTC)
	caja := pos.Caja{ID: 1, Codigo: "C1", Nombre: "Caja salón", SerieBoleta: "B001", Modalidades: []string{"salon", "llevar", "delivery"}, Turno: 4,
		AnchoTicket: 80, Activo: true}
	tr := pos.Turno{ID: 4, CajaID: 1, Caja: "Caja salón", Abierto: f}
	enviado := f
	p := pos.Pedido{ID: 7, CajaID: 1, Numero: 7, Modalidad: "salon", Estado: "abierto", MesaID: 2, Mesa: "Mesa 2", Personas: 3, Creado: f,
		Lineas: []pos.LineaPedido{
			{Linea: 1, Producto: "LOMO", Descripcion: "LOMO SALTADO", Cantidad: "2", Cobrada: "0", Nota: "sin cebolla", Area: "COCINA", Ronda: 1, Enviado: &enviado},
			{Linea: 2, Producto: "CHICHA", Descripcion: "CHICHA MORADA", Cantidad: "1", Cobrada: "0"},
			{Linea: 3, Producto: "PISCO", Descripcion: "PISCO SOUR", Cantidad: "1", Cobrada: "0", Anulada: true, Motivo: "error", Ronda: 1, Enviado: &enviado}}}
	llevar := pos.Pedido{ID: 8, Numero: 8, Modalidad: "llevar", Referencia: "ANA", Creado: f}
	mesas := []pos.Mesa{{ID: 1, Codigo: "1", Nombre: "Mesa 1", Zona: "Salón", Capacidad: 4, Activo: true},
		{ID: 2, Codigo: "2", Nombre: "Mesa 2", Activo: true, PedidoID: 7, Desde: &f, Personas: 3, Lineas: 2}}
	pre := cpe.Comprobante{Tipo: cpe.Boleta, FechaEmision: "2026-11-12", Moneda: "PEN", PorcentajeIGV: "18.00",
		Items: []cpe.Item{{Descripcion: "LOMO SALTADO", Cantidad: "2", ValorUnitario: "25", TipoIGV: 1, Unidad: "NIU"}}}
	cpe.Calcular(&pre)
	comanda := pos.Comanda{ID: 3, Pedido: p, Area: "COCINA", AreaDesc: "Cocina", Ronda: 1, Creado: f, Lineas: p.Lineas[:1]}
	paginas := map[string]map[string]any{
		"po_salon": {"T": tr, "Caja": caja, "Mesas": mesas, "Otros": []pos.Pedido{llevar}, "NombreModalidad": pos.NombreModalidad},
		"po_pedido": {"P": p, "Caja": caja, "Productos": []productoPOS{{"LOMO", "LOMO SALTADO", "29.50", "", "29.50", "PEN"}}, "Filas": make([]struct{}, 2),
			"Mesas": mesas, "Otros": []pos.Pedido{llevar}, "Nuevas": true, "NombreModalidad": pos.NombreModalidad, "Cobrar": true, "Anular": true},
		"po_precuenta": {"P": p, "V": pre, "C": facturacion.Config{NombreComercial: "RESTAURANTE SAC"}, "Ancho": 80, "Partes": []int{2, 3}, "Turno": int64(4)},
		"po_comandas":  {"P": p, "Lista": []pos.Comanda{comanda}, "Ancho": 58, "Imprimir": true, "NombreModalidad": pos.NombreModalidad},
		"po_cocina": {"Lista": []pos.Comanda{comanda}, "Area": "COCINA", "Areas": []pos.Area{{Codigo: "COCINA", Descripcion: "Cocina", Comanda: true}},
			"NombreModalidad": pos.NombreModalidad},
		"po_inicio": {"Cajas": []pos.Caja{caja}},
	}
	want := map[string][]string{
		"po_salon": {`href="/pos/pedidos/7"`, "Abrir mesa", `name="mesa" value="1"`, "3 pers. · 2 productos", "P-000008", `value="delivery"`},
		"po_pedido": {"P-000007 · Mesa 2", "sin cebolla", "por enviar", "Enviar a cocina", `/pos/turnos/4/vender?pedido=7`, "Precuenta",
			`name="motivo"`, "Quitar", "anulada: error", "Mover a", "Unir con", `value="8"`},
		"po_precuenta": {"PRECUENTA", "No es comprobante de pago", "59.00", "RESTAURANTE SAC", "vender?pedido=7&amp;partes=3"},
		"po_comandas":  {"COMANDA · Cocina", "data-autoimprimir", "» sin cebolla", "ticket-58", "ronda 1"},
		"po_cocina":    {`data-recargar="20"`, "/pos/comandas/3/lista", "Mesa 2", "» sin cebolla"},
		"po_inicio":    {"/pos/turnos/4/salon"},
	}
	for nombre, data := range paginas {
		var buf strings.Builder
		if err := s.pages[nombre].Execute(&buf, page{S: &session{EsAdmin: true}, Data: data}); err != nil {
			t.Fatalf("%s: %v", nombre, err)
		}
		for _, w := range want[nombre] {
			if !strings.Contains(buf.String(), w) {
				t.Errorf("%s: missing %q", nombre, w)
			}
		}
	}
	// a waiter sees the tables but neither charges nor opens shifts
	var buf strings.Builder
	if err := s.pages["po_inicio"].Execute(&buf, page{S: &session{Permisos: []string{"pos_pedidos"}}, Data: paginas["po_inicio"]}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "/salon") || strings.Contains(buf.String(), "/vender") {
		t.Error("the waiter's start page")
	}
}

func TestHotelRender(t *testing.T) {
	s, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	d := func(v string) time.Time { x, _ := time.Parse("2006-01-02", v); return x }
	tipo := hotel.Tipo{ID: 1, Codigo: "MAT", Descripcion: "Matrimonial", Adultos: 2, Precio: 15000, Activo: true, Habitaciones: 2}
	hab := hotel.Habitacion{ID: 3, Numero: "101", Piso: "1", TipoID: 1, Tipo: "MAT", Activo: true}
	bloq := d("2026-12-04")
	hab2 := hotel.Habitacion{ID: 4, Numero: "102", TipoID: 1, Tipo: "MAT", Activo: true, BloqueoDesde: &bloq, BloqueoHasta: &bloq, BloqueoMotivo: "Pintura"}
	res := hotel.Reserva{ID: 9, Numero: 9, ClienteNombre: "ANA PEREZ", ClienteDoc: "12345678", Llegada: d("2026-12-03"), Salida: d("2026-12-05"),
		Canal: "directo", Estado: hotel.Tentativa, Creado: d("2026-11-13"),
		Lineas: []hotel.LineaReserva{{Linea: 1, TipoID: 1, Tipo: "MAT", HabitacionID: 3, Habitacion: "101", Adultos: 2, Precio: 17000}}}
	cal := hotel.Calendario{Dias: []time.Time{d("2026-12-03"), d("2026-12-04"), d("2026-12-05")},
		Filas: []hotel.FilaCalendario{{Habitacion: hab, Celdas: []hotel.Celda{{ReservaID: 9, Codigo: "R-000009", Cliente: "ANA PEREZ", Estado: "tentativa",
			Inicio: true}, {ReservaID: 9, Codigo: "R-000009", Cliente: "ANA PEREZ", Estado: "tentativa"}, {}}},
			{Habitacion: hab2, Celdas: []hotel.Celda{{}, {Bloqueo: "Pintura"}, {}}}},
		Tipos:      []hotel.DisponibilidadTipo{{Tipo: tipo, Libres: []int{1, 0, 2}}},
		SinAsignar: []hotel.Reserva{res}}
	paginas := map[string]map[string]any{
		"hot_calendario": {"C": cal, "Desde": d("2026-12-03"), "Antes": d("2026-11-30"), "Despues": d("2026-12-06"), "Dias": 3, "Hoy": d("2026-12-03"),
			"NombreEstado": hotel.NombreEstado},
		"hot_reservas": {"Lista": []hotel.Reserva{res}, "F": hotel.FiltroReservas{Desde: d("2026-12-01"), Hasta: d("2026-12-31")},
			"NombreEstado": hotel.NombreEstado, "Estados": []string{"tentativa", "confirmada"}},
		"hot_reserva": {"R": res, "Filas": append(res.Lineas, hotel.LineaReserva{}), "Tipos": []hotel.Tipo{tipo}, "Habitaciones": []hotel.Habitacion{hab, hab2},
			"Canales": hotel.Canales, "NombreCanal": hotel.NombreCanal, "NombreEstado": hotel.NombreEstado, "Monedas": hotel.Monedas,
			"Simbolo": hotel.SimboloMoneda},
		"hot_config": {"Web": hotel.Web{Activo: true, Codigo: "abcdefgh12", Retencion: 30, LibroURL: "https://libro.example.pe"},
			"EnlaceWeb": "https://x/p/hotel/1/abcdefgh12", "Cfg": hotel.Config{HoraCheckin: "14:00", HoraCheckout: "12:00", ProductoAlojamiento: "ALOJ", DiasTentativa: 2, ProductoAnticipo: "ANT",
				ProductoPenalidad: "PEN"}, "Categorias": hotel.Categorias, "NombreCategoria": hotel.NombreCategoria,
			"Tipos": []hotel.Tipo{tipo}, "Habitaciones": []hotel.Habitacion{hab, hab2},
			"Tarifas": []hotel.Tarifa{{ID: 1, TipoID: 1, Tipo: "MAT", Nombre: "Fin de semana", Desde: d("2026-01-01"), Hasta: d("2026-12-31"), Dias: "56",
				Precio: 18000, EstanciaMinima: 2, Activo: true, Moneda: "PEN"}}, "Simbolo": hotel.SimboloMoneda, "Monedas": hotel.Monedas,
			"Dias": []struct{ Codigo, Nombre string }{{"1", "Lu"}, {"7", "Do"}}},
	}
	want := map[string][]string{
		"hot_calendario": {`href="/hotel/reservas/9"`, "ANA PEREZ", "Bloqueada: Pintura", "MAT · libres", `class="num lleno"`, "nueva?habitacion=4&amp;llegada=2026-12-03",
			"R-000009", "desde=2026-12-06"},
		"hot_reservas": {"R-000009", "ANA PEREZ", "MAT 101", "340.00", "Tentativa"},
		"hot_reserva":  {"Reserva R-000009 · Tentativa", `value="12345678"`, `data-buscar-cliente="/api/hotel/cliente"`, `value="3" data-tipo="1" selected`, `value="170.00"`, "/hotel/reservas/9/confirmar", "/hotel/reservas/9/cancelar", "data-hot-reserva", `name="moneda"`},
		"hot_config": {`href="https://x/p/hotel/1/abcdefgh12"`, `name="web_activo" checked`, `name="web_libro_url" value="https://libro.example.pe"`,
			`name="que" value="web"`, `name="hora_checkin" value="14:00"`, `name="producto_anticipo" value="ANT"`, `name="producto_penalidad" value="PEN"`, "Dobles y matrimoniales", `name="plazas"`, "Matrimonial", "04/12/2026 a 04/12/2026: Pintura", "Fin de semana", "S/ 180.00", `name="que" value="tarifa"`, `name="que" value="tipo_cambio"`},
	}
	for nombre, data := range paginas {
		var buf strings.Builder
		if err := s.pages[nombre].Execute(&buf, page{S: &session{EsAdmin: true}, Data: data}); err != nil {
			t.Fatalf("%s: %v", nombre, err)
		}
		for _, w := range want[nombre] {
			if !strings.Contains(buf.String(), w) {
				t.Errorf("%s: missing %q", nombre, w)
			}
		}
	}
}

// TestLimpiezaRender renders the clean-up section of a licence: without a
// recent backup the button is disabled; a pending one offers to cancel.
func TestLimpiezaRender(t *testing.T) {
	s, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	ahora := time.Now()
	viejo := ahora.Add(-2 * time.Hour)
	l := plataforma.Licencia{ID: 4, Codigo: "uno", Nombre: "UNO", Activo: true, Plan: "mype", Moneda: "PEN", Periodicidad: "mensual"}
	render := func(data map[string]any) string {
		var buf strings.Builder
		data["L"], data["Planes"], data["Periodicidades"], data["Monedas"], data["Hoy"] = l, plataforma.Planes, plataforma.Periodicidades,
			plataforma.Monedas, ahora
		data["Pago"] = plataforma.Pago{Fecha: ahora, Desde: ahora, Hasta: ahora, Moneda: "PEN"}
		if err := s.pages["plataforma_licencia"].Execute(&buf, page{P: &plataforma.Sesion{CSRF: "tk"}, Data: data}); err != nil {
			t.Fatal(err)
		}
		return buf.String()
	}
	out := render(map[string]any{"Respaldo": &viejo, "RespaldoVigente": false})
	for _, w := range []string{`id="limpieza"`, "(vencido)", `action="/plataforma/respaldo"`, `action="/plataforma/licencias/4/limpieza"`,
		`<button class="danger" disabled>Programar limpieza</button>`} {
		if !strings.Contains(out, w) {
			t.Errorf("sin respaldo vigente: missing %q", w)
		}
	}
	hecha := ahora.Add(-time.Hour)
	out = render(map[string]any{"Respaldo": &ahora, "RespaldoVigente": true, "Limpiezas": []plataforma.Limpieza{
		{ID: 2, Creado: ahora, EjecutarEn: ahora.Add(12 * time.Hour), ProgramadaPor: "DUEÑO", RespaldoCreado: ahora},
		{ID: 1, Creado: viejo, EjecutarEn: viejo, ProgramadaPor: "DUEÑO", Ejecutada: &hecha, RespaldoCreado: viejo}}})
	for _, w := range []string{"vigente", "/plataforma/licencias/4/limpieza/cancelar", "Pendiente", "Ejecutada el"} {
		if !strings.Contains(out, w) {
			t.Errorf("pendiente: missing %q", w)
		}
	}
	if strings.Contains(out, "Programar limpieza") {
		t.Error("a pending clean-up offers to schedule another")
	}
}

func TestPersonasRender(t *testing.T) {
	s, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	render := func(nombre string, se *session, data map[string]any) string {
		var b strings.Builder
		if err := s.pages[nombre].Execute(&b, page{S: se, Data: data}); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	out := render("personas", &session{}, map[string]any{"Personas": []personaRow{{ID: 7, Nombre: "PEREZ JUAN", Docs: "10445566779 · 44556677", Anexos: 2}}})
	if !strings.Contains(out, `href="/personas/7"`) || !strings.Contains(out, "10445566779 · 44556677") {
		t.Errorf("list: %s", out)
	}
	data := map[string]any{"P": personaRow{ID: 7, Nombre: "PEREZ JUAN", Direccion: "JR. CUSCO 2"},
		"Docs": []struct{ Tipo, Numero string }{{"DNI", "44556677"}, {"RUC", "10445566779"}},
		"Vinculos": []personaVinculo{{Empresa: "0001 UNO", Clase: "Anexo C", Codigo: "44556677", Enlace: "/anexos/C/44556677"},
			{Empresa: "0002 DOS", Clase: "Trabajador", Codigo: "44556677"}}}
	out = render("persona", &session{EsAdmin: true}, data)
	for _, w := range []string{`action="/personas/7"`, "DNI <span class=\"code\">44556677</span>", `href="/anexos/C/44556677"`, "0002 DOS"} {
		if !strings.Contains(out, w) {
			t.Errorf("ficha: missing %q", w)
		}
	}
	if out = render("persona", &session{}, data); strings.Contains(out, `action="/personas/7"`) || !strings.Contains(out, "JR. CUSCO 2") {
		t.Error("without the anexos permission the person is read only")
	}
}

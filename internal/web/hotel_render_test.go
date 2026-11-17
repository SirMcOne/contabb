package web

import (
	"strings"
	"testing"
	"time"

	"contabb/internal/facturacion"
	"contabb/internal/hotel"
	"contabb/internal/localization/pe/cpe"
	"contabb/internal/pos"
)

func TestHotelEstadiasRender(t *testing.T) {
	s, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	d := func(v string) time.Time { x, _ := time.Parse("2006-01-02", v); return x }
	hoy := d("2026-12-03")
	titular := hotel.Huesped{ID: 1, TipoDoc: "7", NumeroDoc: "X123", Nombres: "JOHN", Apellidos: "SMITH", Nacionalidad: "ESTADOUNIDENSE",
		PaisResidencia: "ESTADOS UNIDOS", TarjetaAndina: "TA99", Titular: true}
	e := hotel.Estadia{ID: 5, Numero: 5, ReservaID: 9, Reserva: "R-000009", HabitacionID: 3, Habitacion: "101", Tipo: "MAT", Llegada: hoy,
		SalidaPrevista: hoy.AddDate(0, 0, 2), Checkin: hoy, Precio: 17700, ClienteTipo: "6", ClienteDoc: "20100070970", ClienteNombre: "EMPRESA SAC",
		Estado: hotel.EnCasa, Huespedes: []hotel.Huesped{titular, {ID: 2, TipoDoc: "1", NumeroDoc: "12345678", Nombres: "ANA", Nacionalidad: "PERUANA"}},
		Cargos: []hotel.Cargo{{ID: 1, Fecha: hoy, Concepto: "noche", Descripcion: "Alojamiento hab. 101 noche del 03/12/2026", Importe: 17700, OrdenID: 4,
			Orden: "OV-000004", Folio: "A"}, {ID: 2, Fecha: hoy, Concepto: "servicio", Descripcion: "LAVANDERÍA", Importe: 4720, Folio: "A", Anulado: true,
			Motivo: "error"}}}
	res := hotel.Reserva{ID: 9, Numero: 9, ClienteNombre: "EMPRESA SAC", ClienteDoc: "20100070970", Llegada: hoy, Salida: hoy.AddDate(0, 0, 2),
		Estado: hotel.Confirmada}
	linea := hotel.LineaReserva{Linea: 1, TipoID: 1, Tipo: "MAT", Adultos: 2, Precio: 17700}
	paginas := map[string]map[string]any{
		"hot_recepcion": {"Hoy": hoy, "Llegadas": []hotel.Llegada{{Reserva: res, Linea: linea}}, "EnCasa": []hotel.Estadia{e}, "Salidas": []hotel.Estadia(nil),
			"Ultimo": &hotel.Dia{Fecha: hoy.AddDate(0, 0, -1), Noches: 4, NoShow: 1}, "Cerrar": hoy, "NombreEstado": hotel.NombreEstado},
		"hot_checkin": {"E": hotel.Entrada{ReservaID: 9, Linea: 1, Huespedes: []hotel.Huesped{titular, {TipoDoc: "1"}}}, "R": res, "L": linea,
			"Habitaciones": []hotel.Habitacion{{ID: 3, Numero: "101", Tipo: "MAT", EstadoLimpieza: "limpia"}, {ID: 4, Numero: "102", Tipo: "MAT",
				EstadoLimpieza: "sucia"}}, "TiposDoc": hotel.TiposDoc, "NombreLimpieza": hotel.NombreLimpieza},
		"hot_estadia": {"E": e, "NombreConcepto": hotel.NombreConcepto, "Anular": true, "PorAplicar": hotel.Saldos{"PEN": 5000}, "Medios": pos.Medios,
			"NombreMedio": pos.NombreMedio, "Adelantos": []hotel.Adelanto{{ID: 1, VentaID: 7, Fecha: hoy, Importe: 5000, Documento: "R-000009",
				Comprobante: "B001-44", Medios: "Efectivo"}, {ID: 2, Fecha: hoy, Importe: 1000, Documento: "E-000005", Medios: "Tarjeta", CpeID: 11, Aplicado: "F001-3"}}},
		"hot_salida": {"E": e, "PorAplicar": hotel.Saldos{"PEN": 5000}, "Medios": pos.Medios, "NombreMedio": pos.NombreMedio, "Credito": true,
			"MedioCredito": pos.MedioCredito, "Adelantos": []hotel.Adelanto(nil), "Folios": []folioVista{
				{F: hotel.Folio{Folio: "A", Cargos: e.Cargos[:1], Total: 35400}, In: hotel.FolioSalida{Folio: "A", ClienteDoc: "20100070970",
					ClienteNombre: "EMPRESA SAC", Adelantos: true}, Noches: 1, ImporteNoches: 17700, Saldo: 30400, Montos: map[string]string{"credito": "304.00"}},
				{F: hotel.Folio{Folio: "B", Total: 4720}, In: hotel.FolioSalida{Folio: "B", ClienteDoc: "X123"}, Saldo: 4720, Montos: map[string]string{}}}},
		"hot_limpieza": {"Estados": hotel.EstadosLimpieza, "NombreLimpieza": hotel.NombreLimpieza, "Total": 2, "Columnas": []columnaLimpieza{
			{Estado: "sucia", Nombre: "Sucia", Habitaciones: []hotel.EstadoHabitacion{{ID: 3, Numero: "101", Piso: "1", Tipo: "MAT", Estado: "sucia",
				Camarera: "ROSA", Nota: "cama extra", Cambio: &hoy, EstadiaID: 5, Huesped: "JOHN SMITH", SaleHoy: true}}},
			{Estado: "inspeccion", Nombre: "Por inspeccionar"},
			{Estado: "limpia", Nombre: "Limpia", Habitaciones: []hotel.EstadoHabitacion{{ID: 4, Numero: "102", Tipo: "MAT", Estado: "limpia", LlegaHoy: true}}},
			{Estado: "mantenimiento", Nombre: "En mantenimiento"}}},
		"po_vale": {"O": facturacion.Orden{ID: 8, Numero: 8, Fecha: hoy, Datos: cpe.Comprobante{Moneda: "PEN", Items: []cpe.Item{{Descripcion: "PISCO SOUR",
			Cantidad: "2", PrecioUnitario: "25.00", Total: "50.00"}}, Totales: cpe.Totales{Total: "50.00"}}},
			"C": facturacion.Config{}, "V": hotel.Vale{Estadia: "E-000005", Habitacion: "101", Huesped: "JOHN SMITH", Folio: "B"},
			"Ancho": 80},
	}
	want := map[string][]string{
		"hot_recepcion": {"checkin?reserva=9&amp;linea=1", `href="/hotel/estadias/5"`, "JOHN SMITH", "2 huéspedes", "EMPRESA SAC", "177.00",
			`name="fecha" value="2026-12-03"`, "Último día cerrado: 02/12/2026"},
		"hot_checkin": {"reserva R-000009", `name="reserva" value="9"`, `value="3"`, `name="h_numero" value="X123"`, `name="h_tarjeta" value="TA99"`,
			"Titular", "Huésped 2", "data-hot-huesped"},
		"hot_estadia": {"Estadía E-000005 · habitación 101", `href="/pos/ventas/7/ticket">B001-44`, "titular", "Pasaporte X123", "TA99", `href="/ordenes/4"`, "OV-000004", "anulado: error",
			"177.00", "/hotel/estadias/5/anular", "/hotel/estadias/5/cargo", "/hotel/estadias/5/salida", "Adelantos por aplicar", "por aplicar",
			`href="/cpe/11"`, "F001-3", "/hotel/estadias/5/adelanto", `name="medio"`},
		"hot_salida": {"Folio A · S/ 354.00", `name="A_folio"`, `name="B_folio"`, `name="A_doc" value="20100070970"`, "1 noche aún no cargada",
			`name="adelantos" value="A" checked`, "Por cobrar: <strong>S/ 304.00</strong>", `name="A_credito" value="304.00"`, `name="B_efectivo"`,
			"Facturar y cerrar la estadía"},
		"hot_limpieza": {"Tablero de limpieza", "kanban-li-sucia", "101", "piso 1", "JOHN SMITH", "Sale hoy", "Llega hoy", `name="camarera" value="ROSA"`,
			`name="nota" value="cama extra"`, `name="estado" value="limpia"`, `name="estado" value="sucia" class="link"`, "Por inspeccionar", "Ninguna."},
		"po_vale": {"VALE DE CARGO A HABITACIÓN", "OV-000008", "Habitación: <strong>101</strong>", "estadía E-000005", "JOHN SMITH", "Folio B",
			"PISCO SOUR", "50.00", "Firma del huésped", "no es un comprobante de pago"},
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

// TestHotelWebRender renders the public booking page (the search, the
// options for each room, the guest's data) and a booking's private page,
// without a session.
func TestHotelWebRender(t *testing.T) {
	s, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	hoy := time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)
	web := hotel.Web{Activo: true, Codigo: "abcdefgh12", Retencion: 30, LibroURL: "https://libro.example.pe", Pago: "BCP 191-1234567-0-12",
		Terminos: "No se admiten mascotas."}
	b := hotel.Busqueda{Llegada: hoy, Salida: hoy.AddDate(0, 0, 2), Moneda: "USD", Habitaciones: []hotel.HabitacionBuscada{{Adultos: 2, Edades: "7"}}}
	op := hotel.OpcionWeb{Clave: "1:4:0", Tipo: hotel.Tipo{ID: 1, Codigo: "MAT", Descripcion: "Matrimonial", Camas: "1 queen"},
		Plan:       hotel.Plan{ID: 4, Nombre: "Tarifa en dólares", Incluye: "Desayuno", Politica: hotel.Politica{PenalidadTipo: "noches", Penalidad: 100}},
		Cotizacion: hotel.Cotizacion{Total: 20000, Moneda: "USD", Noches: []hotel.Noche{{Fecha: hoy, Precio: 10000}, {Fecha: hoy.AddDate(0, 0, 1), Precio: 10000}}},
		Quedan:     1, Soles: 77000}
	filas := []hotel.HabitacionBuscada{{Adultos: 2, Edades: "7"}, {Adultos: 2}, {Adultos: 2}, {Adultos: 2}, {Adultos: 2}}
	res := hotel.Reserva{ID: 9, Numero: 9, ClienteNombre: "ANA RUIZ", ClienteDoc: "12345678", Llegada: hoy, Salida: hoy.AddDate(0, 0, 2), Estado: hotel.Tentativa,
		Moneda: "PEN", Lineas: []hotel.LineaReserva{{Tipo: "MAT", Adultos: 2, Precio: 15000, Plan: "Rack",
			Politica: hotel.Politica{PenalidadTipo: "noches", Penalidad: 100, AdelantoPorcentaje: 5000}}}}
	hasta := hoy.Add(10 * time.Hour)
	paginas := map[string]map[string]any{
		"hot_web": {"C": facturacion.Config{NombreComercial: "HOTEL SOL", Direccion: "AV. SOL 1"}, "W": web, "B": b, "Buscar": true,
			"Opciones": [][]hotel.OpcionWeb{{op}}, "RW": hotel.ReservaWeb{Correo: "ana@example.pe"}, "Elegidas": map[int]string{}, "Cfg": hotel.Config{EdadNinoDesde: 3, EdadAdultoDesde: 12},
			"Simbolo": hotel.SimboloMoneda, "Hoy": hoy, "Max": hotel.MaxHabitacionesWeb, "Filas": filas, "N": 1, "Completa": true},
		"hot_web_reserva": {"C": facturacion.Config{NombreComercial: "HOTEL SOL"}, "W": web, "R": res, "Hasta": &hasta,
			"Constancias": []hotel.Constancia{{ID: 1, Fecha: hoy, Importe: 15000, Moneda: "PEN", Medio: "Yape", Estado: "rechazado", Nota: "monto distinto", Creado: hoy}},
			"P":           hotel.Constancia{Fecha: hoy, Medio: "Transferencia", Moneda: "PEN", Importe: 15000}, "Medios": facturacion.MediosPago,
			"NombreEstado": hotel.NombreEstado, "MaxMB": 5, "Simbolo": hotel.SimboloMoneda},
	}
	want := map[string][]string{
		"hot_web": {"HOTEL SOL", `name="llegada" value="2026-12-03"`, `<option value="USD" selected>`, `data-hot-web-fila="2" hidden`,
			`name="opcion1" value="1:4:0"`, "Matrimonial", "queda 1", "Tarifa en dólares", "Incluye: Desayuno", "US$ 200.00", "S/ 770.00",
			`name="sitio"`, `name="acepto"`, "Ley 29733", "No se admiten mascotas.", `href="https://libro.example.pe"`, "Libro de Reclamaciones",
			`value="ana@example.pe"`},
		"hot_web_reserva": {"Reserva R-000009 · pendiente de confirmación", "ANA RUIZ", "S/ 300.00", "Adelanto para confirmar la reserva", "S/ 150.00",
			"BCP 191-1234567-0-12", `enctype="multipart/form-data"`, `name="archivo"`, "Rechazada: monto distinto", "Envíe la constancia del adelanto hasta el",
			`href="https://libro.example.pe"`},
	}
	for nombre, data := range paginas {
		var buf strings.Builder
		if err := s.pages[nombre].Execute(&buf, page{Data: data}); err != nil {
			t.Fatalf("%s: %v", nombre, err)
		}
		for _, w := range want[nombre] {
			if !strings.Contains(buf.String(), w) {
				t.Errorf("%s: missing %q", nombre, w)
			}
		}
	}
}

func TestHotelReportesRender(t *testing.T) {
	s, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	hoy := time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)
	dias := []hotel.Ocupacion{{Fecha: hoy, Disponibles: 2, Vendidas: 1, Ingreso: 10000}}
	base := func(vista string) map[string]any {
		return map[string]any{"Vista": vista, "Vistas": vistasHotel, "Desde": hoy, "Hasta": hoy, "Anio": 2026, "Mes": 12, "Meses": meses[1:],
			"NombreConcepto": hotel.NombreConcepto}
	}
	casos := map[string]struct {
		data map[string]any
		want []string
	}{
		"ocupacion": {map[string]any{"Dias": dias, "Tipos": []hotel.Ocupacion{{Clave: "MAT", Nombre: "Matrimonial", Disponibles: 2, Vendidas: 1,
			Ingreso: 10000}}, "Total": hotel.SumarOcupacion(dias)}, []string{"50.0 %", "1 de 2", "MAT · Matrimonial", "03/12/2026", "100.00", "50.00",
			`name="desde" value="2026-12-03"`, `name="csv"`, `aria-current="page">Ocupación`}},
		"ingresos": {map[string]any{"Lista": []hotel.Ingreso{{Concepto: "noche", Cargos: 2, Subtotal: 20000, Total: 23600},
			{Concepto: "consumo", Area: "BAR", Nombre: "BARRA", Cargos: 1, Subtotal: 500, Total: 590}}}, []string{"Noche", "Consumo", "BARRA", "236.00", "5.90"}},
		"segmentos": {map[string]any{"Cortes": hotel.CortesSegmento, "Corte": "promocion", "NombreCorte": "Promoción",
			"Lista": []hotel.Segmento{{Nombre: "Verano", Noches: 2, Alojamiento: 30000, Paquete: 5000, Descuento: 4000}},
			"Total": hotel.Segmento{Noches: 4, Alojamiento: 60000, Paquete: 10000, Descuento: 4000}},
			[]string{`<option value="promocion" selected>Promoción</option>`, "<th>Promoción</th>", "Verano", "150.00", "350.00", "50.0 %", "40.00",
				"figura en las dos"}},
		"registro": {map[string]any{"Lista": []hotel.Registrado{{Estadia: 5, Habitacion: "101", Ingreso: hoy, SalidaPrevista: hoy.AddDate(0, 0, 2),
			TipoDoc: "7", NumeroDoc: "X1", Nombres: "JOHN", Apellidos: "SMITH", Nacionalidad: "ESTADOUNIDENSE", Residencia: "ESTADOS UNIDOS",
			TarjetaAndina: "TA9", Titular: true}}}, []string{"101 · E-000005", "SMITH, JOHN", "titular", "Pasaporte X1", "en casa", "TA9"}},
		"estadistica": {map[string]any{"E": hotel.Estadistica{Anio: 2026, Mes: 12, Dias: 31, Habitaciones: 3, Plazas: 6,
			Ocupacion: hotel.Ocupacion{Disponibles: 93, Vendidas: 31}, Origenes: []hotel.Origen{{Residente: true, Lugar: "AREQUIPA", Arribos: 1, Pernoctaciones: 2},
				{Lugar: "ESTADOS UNIDOS", Arribos: 2, Pernoctaciones: 6}}, Nacionales: hotel.Origen{Residente: true, Arribos: 1, Pernoctaciones: 2},
			Extranjeros: hotel.Origen{Arribos: 2, Pernoctaciones: 6}, ArribosDia: make([]int, 31),
			Categorias: []hotel.ClaseT1{{Clave: "doble", Nombre: "Dobles y matrimoniales", ConBano: 3, Plazas: 6, Arribos: 3, HabitacionesNoche: 31,
				Pernoctacion: 8, TarifaConBano: 15000}}, Motivos: []hotel.MotivoT1{{Nombre: "Vacaciones, recreo y ocio", Residentes: 1, NoResidentes: 2}}}},
			[]string{"AREQUIPA", "ESTADOS UNIDOS", "3.00", "33.3 %", "4.3 %", `<option value="12" selected>Diciembre</option>`, "Total países",
				"Total regiones", "2.67", "Dobles y matrimoniales", "150.00", "Vacaciones, recreo y ocio", `<th class="num">31</th>`}},
	}
	for vista, c := range casos {
		data := base(vista)
		for k, v := range c.data {
			data[k] = v
		}
		var buf strings.Builder
		if err := s.pages["hot_reportes"].Execute(&buf, page{S: &session{EsAdmin: true}, Data: data}); err != nil {
			t.Fatalf("%s: %v", vista, err)
		}
		for _, w := range c.want {
			if !strings.Contains(buf.String(), w) {
				t.Errorf("%s: missing %q", vista, w)
			}
		}
	}
}

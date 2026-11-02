package cpe

import "testing"

// The cases reproduce the official NUBEFACT examples: same items, and the
// totals NUBEFACT shows for them.
func TestCalcularComoNubefact(t *testing.T) {
	it := func(cant, vu string, tipo int) Item {
		return Item{Descripcion: "X", Cantidad: cant, ValorUnitario: vu, TipoIGV: tipo}
	}
	base := []Item{it("1", "500", 1), it("5", "20", 1)}
	cases := []struct {
		nombre string
		c      Comprobante
		want   Totales
		items  [][3]string // subtotal, igv, total per item
	}{
		{"gravada", Comprobante{Items: base},
			Totales{Gravada: "600.00", IGV: "108.00", Total: "708.00"},
			[][3]string{{"500.00", "90.00", "590.00"}, {"100.00", "18.00", "118.00"}}},
		{"gratuitas", Comprobante{Items: []Item{it("1", "500", 6), it("5", "20", 6)}},
			Totales{Gratuita: "600.00", Total: "0.00"},
			[][3]string{{"500.00", "0.00", "500.00"}, {"100.00", "0.00", "100.00"}}},
		{"gravadas con gratuitas", Comprobante{Items: []Item{it("1", "500", 1), it("5", "20", 6)}},
			Totales{Gravada: "500.00", IGV: "90.00", Gratuita: "100.00", Total: "590.00"}, nil},
		{"exportación", Comprobante{Operacion: 2, Items: []Item{it("1", "500", 16), it("5", "20", 16)}},
			Totales{Inafecta: "600.00", Total: "600.00"}, nil},
		{"exonerada", Comprobante{Items: []Item{it("1", "500", 8), it("5", "20", 8)}},
			Totales{Exonerada: "600.00", Total: "600.00"}, nil},
		{"descuento global", Comprobante{DescuentoGlobal: "300", Items: base},
			Totales{Gravada: "300.00", IGV: "54.00", Descuento: "300.00", Total: "354.00"}, nil},
		{"descuento por ítem", Comprobante{Items: []Item{{Descripcion: "X", Cantidad: "1", ValorUnitario: "500", Descuento: "200", TipoIGV: 1}, it("5", "20", 1)}},
			Totales{Gravada: "400.00", IGV: "72.00", Descuento: "200.00", Total: "472.00"},
			[][3]string{{"300.00", "54.00", "354.00"}, {"100.00", "18.00", "118.00"}}},
		{"otros cargos", Comprobante{TotalOtrosCargos: "50", Items: base},
			Totales{Gravada: "600.00", IGV: "108.00", OtrosCargos: "50.00", Total: "758.00"}, nil},
		{"percepción", Comprobante{Operacion: 34, PercepcionTipo: 1, Items: base},
			Totales{Gravada: "600.00", IGV: "108.00", Total: "708.00", PercepcionBase: "708.00", Percepcion: "14.16", TotalConPercepcion: "722.16"}, nil},
		{"retención", Comprobante{RetencionTipo: 1, Items: base},
			Totales{Gravada: "600.00", IGV: "108.00", Total: "708.00", RetencionBase: "708.00", Retencion: "21.24"}, nil},
		{"anticipo regularizado", Comprobante{Operacion: 4, Items: []Item{it("1", "2000", 1),
			{Descripcion: "ANTICIPO", Cantidad: "1", ValorUnitario: "500", TipoIGV: 1, AnticipoRegularizacion: true, AnticipoSerie: "FFF1", AnticipoNumero: 14}}},
			Totales{Gravada: "1500.00", IGV: "270.00", Anticipo: "500.00", Total: "1770.00"}, nil},
		{"ISC", Comprobante{Items: []Item{{Descripcion: "X", Cantidad: "1", ValorUnitario: "500", TipoIGV: 1, TipoISC: 1, ISC: "50"},
			{Descripcion: "X", Cantidad: "5", ValorUnitario: "20", TipoIGV: 1, TipoISC: 1, ISC: "10"}}},
			Totales{Gravada: "600.00", ISC: "60.00", IGV: "118.80", Total: "778.80"},
			[][3]string{{"500.00", "99.00", "649.00"}, {"100.00", "19.80", "129.80"}}},
		{"bolsas plásticas", Comprobante{Items: []Item{it("10", "0.1", 1),
			{Descripcion: "BOLSA", Cantidad: "1", ValorUnitario: "0.1", TipoIGV: 2, ImpuestoBolsas: "0.3"}}},
			Totales{Gravada: "1.00", IGV: "0.18", Gratuita: "0.10", Bolsas: "0.30", Total: "1.48"},
			[][3]string{{"1.00", "0.18", "1.18"}, {"0.10", "0.00", "0.30"}}},
		{"IVAP", Comprobante{Items: []Item{{Descripcion: "ARROZ", Cantidad: "1", ValorUnitario: "500", TipoIVAP: 17},
			{Descripcion: "ARROZ", Cantidad: "5", ValorUnitario: "20", TipoIVAP: 17}}},
			Totales{Gravada: "600.00", IGV: "24.00", Total: "624.00"},
			[][3]string{{"500.00", "20.00", "520.00"}, {"100.00", "4.00", "104.00"}}},
	}
	zero := func(s string) string {
		if s == "" {
			return "0.00"
		}
		return s
	}
	for _, tc := range cases {
		c := tc.c
		c.Items = append([]Item(nil), c.Items...)
		if err := Calcular(&c); err != nil {
			t.Errorf("%s: %v", tc.nombre, err)
			continue
		}
		g, w := c.Totales, tc.want
		pairs := [][3]string{{"gravada", g.Gravada, zero(w.Gravada)}, {"exonerada", g.Exonerada, zero(w.Exonerada)},
			{"inafecta", g.Inafecta, zero(w.Inafecta)}, {"gratuita", g.Gratuita, zero(w.Gratuita)}, {"igv", g.IGV, zero(w.IGV)},
			{"isc", g.ISC, zero(w.ISC)}, {"bolsas", g.Bolsas, zero(w.Bolsas)}, {"otros", g.OtrosCargos, zero(w.OtrosCargos)},
			{"descuento", g.Descuento, zero(w.Descuento)}, {"anticipo", g.Anticipo, zero(w.Anticipo)}, {"total", g.Total, w.Total},
			{"percepción", g.Percepcion, w.Percepcion}, {"con percepción", g.TotalConPercepcion, w.TotalConPercepcion},
			{"retención", g.Retencion, w.Retencion}}
		for _, p := range pairs {
			if p[1] != p[2] {
				t.Errorf("%s: %s = %s, want %s", tc.nombre, p[0], p[1], p[2])
			}
		}
		for i, want := range tc.items {
			got := [3]string{c.Items[i].Subtotal, c.Items[i].IGV, c.Items[i].Total}
			if got != want {
				t.Errorf("%s: item %d = %v, want %v", tc.nombre, i+1, got, want)
			}
		}
	}
}

func TestPrecioUnitario(t *testing.T) {
	c := Comprobante{Items: []Item{{Descripcion: "X", Cantidad: "5", ValorUnitario: "20", TipoIGV: 1},
		{Descripcion: "X", Cantidad: "1", ValorUnitario: "500", TipoIGV: 1, ISC: "50"}, {Descripcion: "X", Cantidad: "3", ValorUnitario: "7", TipoIGV: 9}}}
	if err := Calcular(&c); err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"23.6", "649", "7"} {
		if c.Items[i].PrecioUnitario != want {
			t.Errorf("item %d precio %s, want %s", i+1, c.Items[i].PrecioUnitario, want)
		}
	}
}

func TestValidar(t *testing.T) {
	ok := Comprobante{Tipo: Factura, Serie: "f001", FechaEmision: "2026-10-29", Moneda: "PEN", ClienteTipoDoc: "6",
		ClienteDoc: "20101710913", ClienteNombre: "INMUEBLES SAN DIEGO S A", ClienteDireccion: "AV. 28 DE JULIO 2560",
		Items:  []Item{{Descripcion: "SERVICIO", Cantidad: "1", ValorUnitario: "100", Unidad: "ZZ"}},
		Cuotas: []Cuota{{Fecha: "2026-11-29", Importe: "118"}}}
	if err := Calcular(&ok); err != nil {
		t.Fatal(err)
	}
	if err := Validar(&ok); err != nil || ok.Serie != "F001" {
		t.Fatalf("valid factura rejected: %v", err)
	}
	mal := ok
	mal.Serie, mal.ClienteTipoDoc, mal.ClienteDoc = "B001", "1", "123"
	mal.Cuotas = []Cuota{{Fecha: "2026-10-01", Importe: "500"}}
	err := Validar(&mal)
	errs, _ := err.(Errores)
	if len(errs) != 4 { // serie, RUC requerido, fecha de cuota, cuotas > total
		t.Fatalf("want 4 errors, got %v", err)
	}
	boleta := Comprobante{Tipo: Boleta, Serie: "B001", FechaEmision: "2026-10-29", Moneda: "PEN", ClienteTipoDoc: "-", ClienteNombre: "VARIOS",
		Items: []Item{{Descripcion: "X", Cantidad: "1", ValorUnitario: "700"}}}
	Calcular(&boleta)
	if err := Validar(&boleta); err == nil {
		t.Error("boleta over S/ 700 without document accepted")
	}
	nota := Comprobante{Tipo: NotaCredito, Serie: "F001", FechaEmision: "2026-10-29", Moneda: "USD", TipoCambio: "3.45", ClienteTipoDoc: "6",
		ClienteDoc: "20101710913", ClienteNombre: "X", ClienteDireccion: "Y", Items: []Item{{Descripcion: "X", Cantidad: "1", ValorUnitario: "1"}}}
	Calcular(&nota)
	if err := Validar(&nota); err == nil {
		t.Error("credit note without reference accepted")
	}
}

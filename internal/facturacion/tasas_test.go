package facturacion

import (
	"strings"
	"testing"
	"time"

	"contabb/internal/localization/pe/cpe"
)

// TestTasaIGV checks the periods of the IGV rate: the rate of a date, the
// validations, that orders and copies take the rate of the day they are
// invoiced, that notes keep the rate of their voucher, that issued
// vouchers lock their period, and the recomputation of the catalogue.
func TestTasaIGV(t *testing.T) {
	s, _, ctx, emp := setup(t)
	dia := func(f string) time.Time {
		d, _ := time.Parse("2006-01-02", f)
		return d
	}
	ptr := func(f string) *time.Time {
		d := dia(f)
		return &d
	}
	if got := s.TasaIGV(ctx, emp, dia("2026-11-04")); got != "18.00" {
		t.Fatalf("rate without periods %s", got)
	}
	for _, mal := range []TramoIGV{{Desde: dia("2026-01-01"), Porcentaje: "0"}, {Desde: dia("2026-01-01"), Porcentaje: "19"},
		{Desde: dia("2026-01-01"), Hasta: ptr("2025-12-31"), Porcentaje: "10"}, {Porcentaje: "10"}} {
		if err := s.GuardarTramoIGV(ctx, emp, mal); err == nil {
			t.Errorf("period accepted: %+v", mal)
		}
	}
	if err := s.GuardarTramoIGV(ctx, emp, TramoIGV{Desde: dia("2026-01-01"), Porcentaje: "10.5", BaseLegal: "Ley 32219"}); err != nil {
		t.Fatal(err)
	}
	if got := s.TasaIGV(ctx, emp, dia("2025-12-31")); got != "18.00" {
		t.Errorf("day before the period %s", got)
	}
	if got := s.TasaIGV(ctx, emp, dia("2026-01-01")); got != "10.50" {
		t.Errorf("first day of the period %s", got)
	}
	if err := s.GuardarTramoIGV(ctx, emp, TramoIGV{Desde: dia("2026-06-01"), Porcentaje: "10"}); err == nil || !strings.Contains(err.Error(), "se cruza") {
		t.Errorf("overlapping period: %v", err)
	}

	// an order takes the rate of its date; its voucher, the rate of the day it is invoiced
	orden := cpe.Comprobante{FechaEmision: "2026-11-04", ClienteTipoDoc: "6", ClienteDoc: "20101710913", ClienteNombre: "CLIENTE",
		ClienteDireccion: "LIMA", Items: []cpe.Item{{Unidad: "NIU", Descripcion: "CAJAS", Cantidad: "2", ValorUnitario: "50", TipoIGV: 1}}}
	oid, err := s.GuardarOrden(ctx, emp, 0, 0, orden, "")
	if err != nil {
		t.Fatal(err)
	}
	o, _ := s.Orden(ctx, emp, oid)
	if o.Datos.PorcentajeIGV != "10.50" || o.Datos.Totales.IGV != "10.50" || o.Datos.Totales.Total != "110.50" {
		t.Errorf("order %s %+v", o.Datos.PorcentajeIGV, o.Datos.Totales)
	}
	orden.PorcentajeIGV = "18.00" // typed by hand: the voucher still takes the day's rate
	oid2, err := s.GuardarOrden(ctx, emp, 0, 0, orden, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range []Serie{{Serie: "F001", Tipo: cpe.Factura, Activo: true}, {Serie: "FC01", Tipo: cpe.NotaCredito, Activo: true}} {
		if err := s.GuardarSerie(ctx, emp, x); err != nil {
			t.Fatal(err)
		}
	}
	cid, err := s.Canjear(ctx, emp, 0, []int64{oid2}, "2026-11-05")
	if err != nil {
		t.Fatal(err)
	}
	d, _ := s.Documento(ctx, emp, cid)
	if d.Datos.PorcentajeIGV != "10.50" || d.Datos.Totales.Total != "110.50" {
		t.Errorf("exchanged voucher %s %+v", d.Datos.PorcentajeIGV, d.Datos.Totales)
	}
	emitir := func(id int64, numero int) {
		t.Helper()
		if _, err := s.pool.Exec(ctx, `UPDATE cpe SET estado='aceptado', numero=$2, datos = jsonb_set(datos, '{numero}', to_jsonb($2::int)) WHERE id=$1`,
			id, numero); err != nil {
			t.Fatal(err)
		}
	}
	emitir(cid, 1)

	// a credit note keeps the rate of the voucher it changes
	nc := d.Datos
	nc.Tipo, nc.Serie, nc.Numero, nc.FechaEmision, nc.PorcentajeIGV = cpe.NotaCredito, "FC01", 0, "2026-11-06", "18.00"
	nc.RefTipo, nc.RefSerie, nc.RefNumero, nc.TipoNotaCredito, nc.Observaciones = cpe.Factura, "F001", 1, 1, "ANULACION"
	nid, err := s.Guardar(ctx, emp, 0, 0, nc)
	if err != nil {
		t.Fatal(err)
	}
	if n, _ := s.Documento(ctx, emp, nid); n.Datos.PorcentajeIGV != "10.50" || n.Datos.Totales.Total != "110.50" {
		t.Errorf("credit note %s %+v", n.Datos.PorcentajeIGV, n.Datos.Totales)
	}

	// issued vouchers lock their period
	tramos, err := s.TramosIGV(ctx, emp)
	if err != nil || len(tramos) != 1 || tramos[0].Emitidos != 1 || tramos[0].BaseLegal != "Ley 32219" {
		t.Fatalf("periods %+v %v", tramos, err)
	}
	tr := tramos[0]
	tr.Porcentaje = "10"
	if err := s.GuardarTramoIGV(ctx, emp, tr); err == nil || !strings.Contains(err.Error(), "no se cambia el porcentaje") {
		t.Errorf("rate of a used period changed: %v", err)
	}
	tr.Porcentaje, tr.Hasta = "10.50", ptr("2026-11-01")
	if err := s.GuardarTramoIGV(ctx, emp, tr); err == nil || !strings.Contains(err.Error(), "quedarían fuera") {
		t.Errorf("period shrunk past its vouchers: %v", err)
	}
	tr.Hasta = ptr("2026-12-31")
	if err := s.GuardarTramoIGV(ctx, emp, tr); err != nil {
		t.Errorf("closing the period: %v", err)
	}
	if err := s.EliminarTramoIGV(ctx, emp, tr.ID); err == nil {
		t.Error("used period deleted")
	}
	if got := s.TasaIGV(ctx, emp, dia("2027-01-01")); got != "18.00" {
		t.Errorf("after the closed period %s", got)
	}

	// a period cannot take in vouchers issued at another rate
	vieja := factura()
	vieja.FechaEmision, vieja.PorcentajeIGV = "2025-06-01", "18.00"
	vid, err := s.Guardar(ctx, emp, 0, 0, vieja)
	if err != nil {
		t.Fatal(err)
	}
	emitir(vid, 2)
	if err := s.GuardarTramoIGV(ctx, emp, TramoIGV{Desde: dia("2025-01-01"), Hasta: ptr("2025-12-31"), Porcentaje: "10"}); err == nil ||
		!strings.Contains(err.Error(), "otra tasa") {
		t.Errorf("period over vouchers at another rate: %v", err)
	}
	// a copy is a new sale at the rate of its date
	copia, err := s.Copiar(ctx, emp, 0, vid, "2026-11-10")
	if err != nil {
		t.Fatal(err)
	}
	if c, _ := s.Documento(ctx, emp, copia); c.Datos.PorcentajeIGV != "10.50" {
		t.Errorf("copy %s", c.Datos.PorcentajeIGV)
	}
	// an unused period is deleted
	if err := s.GuardarTramoIGV(ctx, emp, TramoIGV{Desde: dia("2028-01-01"), Porcentaje: "12"}); err != nil {
		t.Fatal(err)
	}
	tramos, _ = s.TramosIGV(ctx, emp)
	if err := s.EliminarTramoIGV(ctx, emp, tramos[0].ID); err != nil {
		t.Errorf("unused period: %v", err)
	}

	// the catalogue keeps its prices with IGV
	if err := s.GuardarProducto(ctx, emp, Producto{Codigo: "MENU", Descripcion: "MENU", Unidad: "NIU", ValorUnitario: "100", Moneda: "PEN",
		TipoIGV: 1, Activo: true, Tipo: "S"}); err != nil {
		t.Fatal(err)
	}
	if err := s.GuardarProducto(ctx, emp, Producto{Codigo: "LIBRO", Descripcion: "LIBRO", Unidad: "NIU", ValorUnitario: "50", Moneda: "PEN",
		TipoIGV: 8, Activo: true, Tipo: "B"}); err != nil {
		t.Fatal(err)
	}
	if err := s.GuardarListaPrecios(ctx, emp, ListaPrecios{Codigo: "VIP", Descripcion: "VIP", Moneda: "PEN", Activo: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.GuardarPrecios(ctx, emp, "VIP", map[string]string{"MENU": "84.7457627119"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RecalcularValores(ctx, emp, "18", "18.00", false); err == nil {
		t.Error("same rates accepted")
	}
	cambios, err := s.RecalcularValores(ctx, emp, "18", "10.5", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(cambios) != 2 || cambios[0].Lista != "" || cambios[0].Producto != "MENU" || cambios[0].Despues != "106.7873303167" ||
		cambios[0].PrecioAntes != "118.00" || cambios[0].Precio != "118.00" || cambios[1].Lista != "VIP" || cambios[1].PrecioAntes != "100.01" || cambios[1].Precio != "100.01" {
		t.Fatalf("changes %+v", cambios)
	}
	if p, _ := s.Producto(ctx, emp, "MENU"); p.ValorUnitario != "100" {
		t.Errorf("preview changed the catalogue: %s", p.ValorUnitario)
	}
	if _, err := s.RecalcularValores(ctx, emp, "18", "10.5", true); err != nil {
		t.Fatal(err)
	}
	if p, _ := s.Producto(ctx, emp, "MENU"); p.ValorUnitario != "106.7873303167" {
		t.Errorf("catalogue after %s", p.ValorUnitario)
	}
	if p, _ := s.Producto(ctx, emp, "LIBRO"); p.ValorUnitario != "50" {
		t.Errorf("exempt product changed: %s", p.ValorUnitario)
	}
}

// TestTasaGeneralProducto checks a product outside the main activity: it
// goes at the general rate on its own voucher, a voucher mixing it with the
// company's special rate is refused (SUNAT takes one rate per voucher),
// and the recomputation of the catalogue leaves it alone.
func TestTasaGeneralProducto(t *testing.T) {
	s, _, ctx, emp := setup(t)
	if err := s.GuardarTramoIGV(ctx, emp, TramoIGV{Desde: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), Porcentaje: "10.50"}); err != nil {
		t.Fatal(err)
	}
	for _, p := range []Producto{{Codigo: "MENU", Descripcion: "MENU", Unidad: "NIU", ValorUnitario: "100", Moneda: "PEN", TipoIGV: 1, Activo: true, Tipo: "S"},
		{Codigo: "POLO", Descripcion: "POLO DE RECUERDO", Unidad: "NIU", ValorUnitario: "50", Moneda: "PEN", TipoIGV: 1, Activo: true, Tipo: "B",
			TasaGeneral: true}} {
		if err := s.GuardarProducto(ctx, emp, p); err != nil {
			t.Fatal(err)
		}
	}
	if p, _ := s.Producto(ctx, emp, "POLO"); !p.TasaGeneral {
		t.Fatal("the general rate mark was not kept")
	}
	item := func(codigo string) cpe.Item {
		return cpe.Item{Producto: codigo, Unidad: "NIU", Descripcion: codigo, Cantidad: "1", ValorUnitario: "10", TipoIGV: 1}
	}
	libro := cpe.Item{Unidad: "NIU", Descripcion: "LIBRO", Cantidad: "1", ValorUnitario: "10", TipoIGV: 8}
	for _, c := range []struct {
		items []cpe.Item
		tasa  string
	}{{[]cpe.Item{item("MENU")}, "10.50"}, {[]cpe.Item{item("POLO")}, "18.00"}, {[]cpe.Item{item("POLO"), libro}, "18.00"},
		{[]cpe.Item{libro}, "10.50"}, {[]cpe.Item{{Unidad: "NIU", Descripcion: "LIBRE", Cantidad: "1", ValorUnitario: "5", TipoIGV: 1}}, "10.50"}} {
		if got, err := s.TasaComprobante(ctx, emp, "2026-11-04", c.items); err != nil || got != c.tasa {
			t.Errorf("%+v: %s %v", c.items, got, err)
		}
	}
	if _, err := s.TasaComprobante(ctx, emp, "2026-11-04", []cpe.Item{item("MENU"), item("POLO")}); err == nil ||
		!strings.Contains(err.Error(), "comprobantes separados") || !strings.Contains(err.Error(), "POLO") {
		t.Errorf("mixed rates: %v", err)
	}
	if got, _ := s.TasaComprobante(ctx, emp, "2025-12-31", []cpe.Item{item("MENU"), item("POLO")}); got != "18.00" {
		t.Errorf("before the special rate everything is general: %s", got)
	}
	orden := cpe.Comprobante{FechaEmision: "2026-11-04", ClienteTipoDoc: "1", ClienteDoc: "44556677", ClienteNombre: "CLIENTE",
		Items: []cpe.Item{{Producto: "POLO", Unidad: "NIU", Descripcion: "POLO", Cantidad: "1", ValorUnitario: "50", TipoIGV: 1}}}
	oid, err := s.GuardarOrden(ctx, emp, 0, 0, orden, "")
	if err != nil {
		t.Fatal(err)
	}
	if o, _ := s.Orden(ctx, emp, oid); o.Datos.PorcentajeIGV != "18.00" || o.Datos.Totales.Total != "59.00" {
		t.Errorf("order of a general product %s %+v", o.Datos.PorcentajeIGV, o.Datos.Totales)
	}
	orden.Items = append(orden.Items, item("MENU"))
	if _, err := s.GuardarOrden(ctx, emp, 0, 0, orden, ""); err == nil {
		t.Error("an order mixing rates")
	}
	cambios, err := s.RecalcularValores(ctx, emp, "18", "10.5", false)
	if err != nil || len(cambios) != 1 || cambios[0].Producto != "MENU" {
		t.Errorf("recomputation %+v %v", cambios, err)
	}
}

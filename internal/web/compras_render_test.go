package web

import (
	"strings"
	"testing"
	"time"

	"contabb/internal/compras"
)

// TestPagosBancosRender renders the pages of paying suppliers by file: the
// supplier's bank accounts, the company's in the setup, the SPOT good of a
// scheduled deposit and a batch with its SPOT file and transfers.
func TestPagosBancosRender(t *testing.T) {
	s, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	hoy := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	bancos := []compras.Banco{{Codigo: "002", Nombre: "BANCO DE CRÉDITO DEL PERÚ"}, {Codigo: "018", Nombre: "BANCO DE LA NACIÓN"}}
	bn := compras.CuentaProveedor{ID: 4, Banco: "018", BancoNombre: "BANCO DE LA NACIÓN", Tipo: "detracciones", Moneda: "MN", Numero: "00012345678"}
	bcp := compras.CuentaProveedor{ID: 5, Banco: "002", BancoNombre: "BANCO DE CRÉDITO DEL PERÚ", Tipo: "corriente", Moneda: "MN",
		Numero: "1931234567012", CCI: "00219300123456701255", Principal: true}
	linea := compras.PagoLinea{Cuenta: "421201", Anexo: "20100070970", Proveedor: "PROVEEDOR A", TipoDoc: "FT", NumDoc: "F001-55",
		Importe: 147500, Detraccion: 17700, DetraccionCodigo: "037"}
	pago := compras.Programacion{ID: 7, Numero: 7, Fecha: hoy, Moneda: "MN", CuentaCaja: "104101", Estado: compras.PagoAprobada, Total: 147500,
		Detraccion: 17700, Neto: 129800, DetraccionLote: "260001", Lineas: []compras.PagoLinea{linea}}
	doc := compras.Documento{Cuenta: "421201", Anexo: "20100070970", Proveedor: "PROVEEDOR A", TipoDoc: "FT", NumDoc: "F001-55", Moneda: "MN",
		Importe: 147500, Saldo: 147500}
	paginas := map[string]map[string]any{
		"proveedor_ver": {"P": compras.Proveedor{Doc: "20100070970", Nombre: "PROVEEDOR A"}, "Hoy": hoy, "Cuentas": []compras.CuentaProveedor{bn, bcp},
			"Bancos": bancos, "TiposCuenta": compras.TiposCuenta},
		"compras_config": {"Cfg": compras.Config{}, "Bancos": bancos,
			"Cuentas": []compras.CuentaEmpresa{{Cuenta: "104101", Banco: "002", BancoNombre: "BANCO DE CRÉDITO DEL PERÚ", Numero: "1941234567089"}}},
		"pago_form": {"P": compras.Programacion{Moneda: "MN", Fecha: hoy}, "Detracciones": opcionesDetraccion(),
			"Docs": []propuesta{{Documento: doc, Elegido: true, Importe: 147500, Detraccion: 17700, Codigo: "037"}}},
		"pago_ver": {"P": pago, "NombresDetraccion": compras.NombresDetraccion, "HayCargo": true,
			"Cargo":  compras.CuentaEmpresa{Cuenta: "104101", Banco: "003", BancoNombre: "INTERBANK", Numero: "2003001234567"},
			"Abonos": []compras.Abono{{Doc: "20100070970", Nombre: "PROVEEDOR A", Importe: 129800, Cuenta: bcp, Interbancaria: true}, {Doc: "20100047218", Nombre: "PROVEEDOR B", Problema: "no tiene cuenta en soles"}}},
	}
	want := map[string][]string{
		"proveedor_ver":  {`id="cuentas"`, "Detracciones (Banco de la Nación)", "00012345678", "00219300123456701255", "principal", `<option value="002">`, "/compras/proveedores/20100070970/cuentas/5/eliminar"},
		"compras_config": {"Cuentas bancarias de la empresa", "104101", "1941234567089", `action="/compras/config/cuentas"`},
		"pago_form":      {`name="detraccion_codigo_421201|20100070970|FT|F001-55"`, `<option value="037" selected>037 · Demás servicios gravados con el IGV (12 %)</option>`},
		"pago_ver":       {"bien 037", "Descargar archivo para SUNAT", "Lote 260001", "Desde INTERBANK, cuenta 2003001234567", "interbancaria", "00219300123456701255", "no tiene cuenta en soles", `href="/compras/proveedores/20100070970"`},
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

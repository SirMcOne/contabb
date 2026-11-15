package see

import (
	"strings"
	"testing"

	"contabb/internal/localization/pe/cpe"
)

// TestHospedajeNoDomiciliado checks the voucher of lodging exported to a
// non-domiciled guest: its validation and the 0202 XML with the guest's
// data on each line (catalogue 55).
func TestHospedajeNoDomiciliado(t *testing.T) {
	h := &cpe.Hospedaje{DocTipo: "7", DocNumero: "X1234567", Nombre: "SMITH, JOHN", PaisResidencia: "US", PaisPasaporte: "US", IngresoPais: "2026-11-01",
		Ingreso: "2026-11-02", Salida: "2026-11-05", Dias: 3}
	v := &cpe.Comprobante{Tipo: cpe.Factura, Serie: "F001", Numero: 9, FechaEmision: "2026-11-05", Moneda: "PEN", Operacion: cpe.OperacionHospedaje,
		ClienteTipoDoc: "7", ClienteDoc: "X1234567", ClienteNombre: "JOHN SMITH", Hospedaje: h,
		Items: []cpe.Item{{Unidad: "ZZ", Descripcion: "ALOJAMIENTO", Cantidad: "3", ValorUnitario: "127.1186440678", TipoIGV: cpe.IGVExportacion}}}
	if err := cpe.Calcular(v); err != nil {
		t.Fatal(err)
	}
	if v.Totales.IGV != "0.00" || v.Totales.Inafecta != "381.36" || v.Totales.Total != "381.36" {
		t.Errorf("totals %+v", v.Totales)
	}
	if err := cpe.Validar(v); err != nil {
		t.Fatal(err)
	}
	for _, mal := range []func(c *cpe.Comprobante){
		func(c *cpe.Comprobante) { c.Hospedaje = nil },
		func(c *cpe.Comprobante) { c.Tipo = cpe.Boleta },
		func(c *cpe.Comprobante) { x := *h; x.PaisPasaporte = ""; c.Hospedaje = &x },
		func(c *cpe.Comprobante) { x := *h; x.PaisResidencia = "PE"; c.Hospedaje = &x },
		func(c *cpe.Comprobante) { x := *h; x.Dias = 61; c.Hospedaje = &x },
		func(c *cpe.Comprobante) { x := *h; x.DocTipo = "1"; c.Hospedaje = &x },
		func(c *cpe.Comprobante) { x := *h; x.IngresoPais = ""; c.Hospedaje = &x },
		func(c *cpe.Comprobante) {
			c.Items = []cpe.Item{c.Items[0], {Unidad: "NIU", Descripcion: "AGUA", Cantidad: "1", ValorUnitario: "2", TipoIGV: 1}}
		},
	} {
		c := *v
		mal(&c)
		cpe.Calcular(&c)
		if err := cpe.Validar(&c); err == nil {
			t.Errorf("accepted: %+v %+v", c.Hospedaje, c.Items)
		}
	}
	doc, err := XML(emisor(), v)
	if err != nil {
		t.Fatal(err)
	}
	xml, _ := doc.WriteToString()
	for _, w := range []string{`listID="0202"`, `<cbc:NameCode listName="Propiedad del item" listAgencyName="PE:SUNAT" listURI="urn:pe:gob:sunat:cpe:see:gem:catalogos:catalogo55">4001</cbc:NameCode>`,
		"<cbc:Value>US</cbc:Value>", "<cbc:Value>X1234567</cbc:Value>", "<cbc:Value>SMITH, JOHN</cbc:Value>",
		"<cac:UsabilityPeriod><cbc:StartDate>2026-11-01</cbc:StartDate></cac:UsabilityPeriod>",
		`<cbc:DurationMeasure unitCode="DAY">3</cbc:DurationMeasure>`, "<cbc:TaxExemptionReasonCode"} {
		if !strings.Contains(xml, w) {
			t.Errorf("XML missing %s", w)
		}
	}
	if strings.Count(xml, "AdditionalItemProperty>") != 2*10 || !strings.Contains(xml, ">4000</cbc:NameCode>") {
		t.Errorf("properties %d", strings.Count(xml, "AdditionalItemProperty>")/2)
	}
}

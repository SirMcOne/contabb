package see

import (
	"crypto/x509"
	"strings"
	"testing"

	"github.com/beevik/etree"
	dsig "github.com/russellhaering/goxmldsig"

	"contabb/internal/localization/pe/gre"
)

func guia() *gre.Guia {
	g := &gre.Guia{Serie: "T001", Numero: 5, FechaEmision: "2026-11-03", HoraEmision: "10:15:00", FechaTraslado: "2026-11-03",
		DestinatarioTipoDoc: "6", DestinatarioDoc: "20123456786", DestinatarioNombre: "CLIENTE & HIJOS S.A.", Motivo: "01",
		Modalidad: gre.Privado, Peso: "12.5", Bultos: 3, Placa: "ABC123",
		Conductor: gre.Conductor{TipoDoc: "1", Doc: "12345678", Nombres: "JUAN", Apellidos: "PEREZ", Licencia: "Q12345678"},
		Partida:   gre.Punto{Ubigeo: "150101", Direccion: "AV. PRUEBA 123"}, Llegada: gre.Punto{Ubigeo: "040101", Direccion: "CALLE 2"},
		Documentos: []gre.Documento{{Tipo: "01", Numero: "F001-9"}},
		Items:      []gre.Item{{Codigo: "P1", Descripcion: "CAJAS", Unidad: "NIU", Cantidad: "10.50"}}}
	if err := gre.Validar(g, rucPrueba); err != nil {
		panic(err)
	}
	return g
}

func TestXMLGuia(t *testing.T) {
	cert := certificado(t)
	doc, err := XMLGuia(emisor(), guia())
	if err != nil {
		t.Fatal(err)
	}
	signed, digest, err := Firmar(doc, cert)
	if err != nil || digest == "" {
		t.Fatalf("%v %q", err, digest)
	}
	d := etree.NewDocument()
	if err := d.ReadFromBytes(signed); err != nil {
		t.Fatal(err)
	}
	store := dsig.MemoryX509CertificateStore{Roots: []*x509.Certificate{cert.cert}}
	if _, err := dsig.NewDefaultValidationContext(&store).Validate(d.Root()); err != nil {
		t.Fatalf("signature does not validate: %v", err)
	}
	s := string(signed)
	for _, want := range []string{`<DespatchAdvice xmlns="urn:oasis:names:specification:ubl:schema:xsd:DespatchAdvice-2"`,
		`<cbc:ID>T001-5</cbc:ID>`, `<cbc:IssueTime>10:15:00</cbc:IssueTime>`, `catalogo01">09</cbc:DespatchAdviceTypeCode>`,
		`<cbc:ID>F001-9</cbc:ID>`, `catalogo61">01</cbc:DocumentTypeCode>`, `<cbc:RegistrationName>CLIENTE &amp; HIJOS S.A.</cbc:RegistrationName>`,
		`catalogo20">01</cbc:HandlingCode>`, `<cbc:GrossWeightMeasure unitCode="KGM">12.500</cbc:GrossWeightMeasure>`,
		`<cbc:TotalTransportHandlingUnitQuantity>3</cbc:TotalTransportHandlingUnitQuantity>`, `catalogo18">02</cbc:TransportModeCode>`,
		`<cbc:StartDate>2026-11-03</cbc:StartDate>`, `<cbc:FirstName>JUAN</cbc:FirstName>`, `<cbc:ID>Q12345678</cbc:ID>`,
		`<cac:DeliveryAddress><cbc:ID schemeAgencyName="PE:INEI" schemeName="Ubigeos">040101</cbc:ID>`,
		`<cac:DespatchAddress><cbc:ID schemeAgencyName="PE:INEI" schemeName="Ubigeos">150101</cbc:ID>`,
		`<cac:TransportEquipment><cbc:ID>ABC123</cbc:ID>`, `unitCode="NIU" unitCodeListID="UN/ECE rec 20"`, `>10.5</cbc:DeliveredQuantity>`,
		`<cac:SellersItemIdentification><cbc:ID>P1</cbc:ID>`} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %s", want)
		}
	}
	if strings.Contains(s, "CarrierParty") || NombreGuia(rucPrueba, guia()) != rucPrueba+"-09-T001-5" {
		t.Error("a private transfer has no carrier")
	}

	// public transport: carrier instead of vehicle and driver; between own premises, the annex codes
	g := guia()
	g.Modalidad, g.TransportistaRUC, g.TransportistaNombre, g.TransportistaMTC = gre.Publico, "20100070970", "TRANSPORTES S.A.", "1550123"
	g.Motivo, g.DestinatarioDoc, g.Partida.Establecimiento, g.Llegada.Establecimiento = "04", rucPrueba, "0000", "0001"
	doc, err = XMLGuia(emisor(), g)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := doc.WriteToString()
	for _, want := range []string{`<cac:CarrierParty><cac:PartyIdentification><cbc:ID schemeID="6"`, `<cbc:CompanyID>1550123</cbc:CompanyID>`,
		`listID="` + rucPrueba + `" listAgencyName="PE:SUNAT" listName="Establecimientos anexos">0001</cbc:AddressTypeCode>`} {
		if !strings.Contains(b, want) {
			t.Errorf("missing %s", want)
		}
	}
	if strings.Contains(b, "DriverPerson") || strings.Contains(b, "TransportEquipment") {
		t.Error("public transport carries no driver or vehicle")
	}
}

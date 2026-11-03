package see

import (
	"fmt"
	"math/big"

	"github.com/beevik/etree"

	"contabb/internal/localization/pe/gre"
)

const nsDespatch = "urn:oasis:names:specification:ubl:schema:xsd:DespatchAdvice-2"

// NombreGuia is the SUNAT file name of a guía: RUC-09-SERIE-NUMERO.
func NombreGuia(ruc string, g *gre.Guia) string {
	return fmt.Sprintf("%s-%s-%s-%d", ruc, gre.Remitente, g.Serie, g.Numero)
}

// documento identifies a party: catalogue 06 code and number.
func (b *builder) documento(parent *etree.Element, tipo, numero string) {
	b.cbc(cac(parent, "PartyIdentification"), "ID", numero, "schemeID", tipo, "schemeName", "Documento de Identidad",
		"schemeAgencyName", "PE:SUNAT", "schemeURI", "urn:pe:gob:sunat:cpe:see:gem:catalogos:catalogo06")
}

func (b *builder) direccion(parent *etree.Element, ruc string, p gre.Punto) {
	b.cbc(parent, "ID", p.Ubigeo, "schemeAgencyName", "PE:INEI", "schemeName", "Ubigeos")
	if p.Establecimiento != "" {
		b.cbc(parent, "AddressTypeCode", p.Establecimiento, "listID", ruc, "listAgencyName", "PE:SUNAT", "listName", "Establecimientos anexos")
	}
	b.cbc(cac(parent, "AddressLine"), "Line", recortar(p.Direccion, 500))
}

// XMLGuia builds the unsigned UBL 2.1 DespatchAdvice of a validated guía
// remitente (SUNAT format of 2022).
func XMLGuia(em Emisor, g *gre.Guia) (*etree.Document, error) {
	if !esRUC(em.RUC) || em.RazonSocial == "" {
		return nil, fmt.Errorf("faltan el RUC o la razón social del emisor")
	}
	if g.Numero == 0 {
		return nil, fmt.Errorf("la guía no tiene número")
	}
	b := &builder{doc: etree.NewDocument()}
	b.doc.CreateProcInst("xml", `version="1.0" encoding="UTF-8"`)
	r := b.doc.CreateElement("DespatchAdvice")
	b.root = r
	r.CreateAttr("xmlns", nsDespatch)
	r.CreateAttr("xmlns:cac", nsCAC)
	r.CreateAttr("xmlns:cbc", nsCBC)
	r.CreateAttr("xmlns:ds", nsDS)
	r.CreateAttr("xmlns:ext", nsEXT)
	r.CreateElement("ext:UBLExtensions").CreateElement("ext:UBLExtension").CreateElement("ext:ExtensionContent")
	b.cbc(r, "UBLVersionID", "2.1")
	b.cbc(r, "CustomizationID", "2.0")
	b.cbc(r, "ID", fmt.Sprintf("%s-%d", g.Serie, g.Numero))
	b.cbc(r, "IssueDate", g.FechaEmision)
	b.cbc(r, "IssueTime", or(g.HoraEmision, "00:00:00"))
	b.cbc(r, "DespatchAdviceTypeCode", gre.Remitente, "listAgencyName", "PE:SUNAT", "listName", "Tipo de Documento",
		"listURI", "urn:pe:gob:sunat:cpe:see:gem:catalogos:catalogo01")
	if g.Observaciones != "" {
		b.cbc(r, "Note", recortar(g.Observaciones, 250))
	}
	for _, d := range g.Documentos {
		ref := cac(r, "AdditionalDocumentReference")
		b.cbc(ref, "ID", d.Numero)
		b.cbc(ref, "DocumentTypeCode", d.Tipo, "listAgencyName", "PE:SUNAT", "listName", "Documento relacionado al transporte",
			"listURI", "urn:pe:gob:sunat:cpe:see:gem:catalogos:catalogo61")
		b.cbc(ref, "DocumentType", gre.Nombre(gre.Relacionados, d.Tipo))
		b.documento(cac(ref, "IssuerParty"), "6", or(d.RUC, em.RUC))
	}

	sig := cac(r, "Signature")
	b.cbc(sig, "ID", "SignatureSP")
	sp := cac(sig, "SignatoryParty")
	b.cbc(cac(sp, "PartyIdentification"), "ID", em.RUC)
	b.cbc(cac(sp, "PartyName"), "Name", em.RazonSocial)
	b.cbc(cac(cac(sig, "DigitalSignatureAttachment"), "ExternalReference"), "URI", "#SignatureSP")

	p := cac(cac(r, "DespatchSupplierParty"), "Party")
	b.documento(p, "6", em.RUC)
	b.cbc(cac(p, "PartyLegalEntity"), "RegistrationName", em.RazonSocial)

	p = cac(cac(r, "DeliveryCustomerParty"), "Party")
	b.documento(p, g.DestinatarioTipoDoc, g.DestinatarioDoc)
	b.cbc(cac(p, "PartyLegalEntity"), "RegistrationName", recortar(g.DestinatarioNombre, 250))

	sh := cac(r, "Shipment")
	b.cbc(sh, "ID", "SUNAT_Envio")
	b.cbc(sh, "HandlingCode", g.Motivo, "listAgencyName", "PE:SUNAT", "listName", "Motivo de traslado",
		"listURI", "urn:pe:gob:sunat:cpe:see:gem:catalogos:catalogo20")
	b.cbc(sh, "HandlingInstructions", recortar(or(g.MotivoDescripcion, gre.Nombre(gre.Motivos, g.Motivo)), 100))
	b.cbc(sh, "GrossWeightMeasure", dec(rat(g.Peso), 3), "unitCode", g.UnidadPeso)
	if g.Bultos > 0 {
		b.cbc(sh, "TotalTransportHandlingUnitQuantity", fmt.Sprint(g.Bultos))
	}
	privado := g.Modalidad == gre.Privado
	if privado && g.VehiculoM1L {
		b.cbc(sh, "SpecialInstructions", "SUNAT_Envio_IndicadorTrasladoVehiculoM1L")
	}
	st := cac(sh, "ShipmentStage")
	b.cbc(st, "TransportModeCode", g.Modalidad, "listName", "Modalidad de traslado", "listAgencyName", "PE:SUNAT",
		"listURI", "urn:pe:gob:sunat:cpe:see:gem:catalogos:catalogo18")
	b.cbc(cac(st, "TransitPeriod"), "StartDate", g.FechaTraslado)
	if !privado {
		cp := cac(st, "CarrierParty")
		b.documento(cp, "6", g.TransportistaRUC)
		le := cac(cp, "PartyLegalEntity")
		b.cbc(le, "RegistrationName", recortar(g.TransportistaNombre, 250))
		if g.TransportistaMTC != "" {
			b.cbc(le, "CompanyID", g.TransportistaMTC)
		}
	}
	c := g.Conductor
	if privado && c.Doc != "" {
		dp := cac(st, "DriverPerson")
		b.cbc(dp, "ID", c.Doc, "schemeID", or(c.TipoDoc, "1"), "schemeName", "Documento de Identidad", "schemeAgencyName", "PE:SUNAT",
			"schemeURI", "urn:pe:gob:sunat:cpe:see:gem:catalogos:catalogo06")
		b.cbc(dp, "FirstName", c.Nombres)
		b.cbc(dp, "FamilyName", c.Apellidos)
		b.cbc(dp, "JobTitle", "Principal")
		b.cbc(cac(dp, "IdentityDocumentReference"), "ID", c.Licencia)
	}
	dl := cac(sh, "Delivery")
	b.direccion(cac(dl, "DeliveryAddress"), em.RUC, g.Llegada)
	b.direccion(cac(cac(dl, "Despatch"), "DespatchAddress"), em.RUC, g.Partida)
	if privado && g.Placa != "" {
		b.cbc(cac(cac(sh, "TransportHandlingUnit"), "TransportEquipment"), "ID", g.Placa)
	}

	for i, it := range g.Items {
		l := cac(r, "DespatchLine")
		b.cbc(l, "ID", fmt.Sprint(i+1))
		q, _ := new(big.Rat).SetString(it.Cantidad)
		b.cbc(l, "DeliveredQuantity", trim(dec(q, 10)), "unitCode", it.Unidad, "unitCodeListID", "UN/ECE rec 20",
			"unitCodeListAgencyName", "United Nations Economic Commission for Europe")
		b.cbc(cac(l, "OrderLineReference"), "LineID", fmt.Sprint(i+1))
		item := cac(l, "Item")
		b.cbc(item, "Description", recortar(it.Descripcion, 500))
		if it.Codigo != "" {
			b.cbc(cac(item, "SellersItemIdentification"), "ID", it.Codigo)
		}
		if it.CodigoSunat != "" {
			b.cbc(cac(item, "CommodityClassification"), "ItemClassificationCode", it.CodigoSunat, "listID", "UNSPSC",
				"listAgencyName", "GS1 US", "listName", "Item Classification")
		}
	}
	return b.doc, nil
}

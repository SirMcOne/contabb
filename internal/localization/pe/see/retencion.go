package see

import (
	"fmt"

	"github.com/beevik/etree"
)

// The comprobante de retención electrónico (type 20) is UBL 2.0 and goes to
// SUNAT's billService for other vouchers. It is reverted with a
// comunicación de reversión (RR-AAAAMMDD-n), built like a baja.
const (
	URLOtrosBeta       = "https://e-beta.sunat.gob.pe/ol-ti-itemision-otroscpe-gem-beta/billService"
	URLOtrosProduccion = "https://e-factura.sunat.gob.pe/ol-ti-itemision-otroscpe-gem/billService"

	nsRetention = "urn:sunat:names:specification:ubl:peru:schema:xsd:Retention-1"

	// TipoRetencion is the comprobante de retención in catalogue 01.
	TipoRetencion = "20"
)

// Retencion is a comprobante de retención: the IGV the company, as a
// withholding agent, kept from paying a supplier's invoices.
type Retencion struct {
	Serie       string
	Numero      int
	Fecha       string // YYYY-MM-DD
	Regimen     string // catalogue 23: 01 tasa 3 %
	Tasa        string // "3.00"
	TipoDoc     string // the supplier's: 6 RUC
	Doc         string
	Nombre      string
	Observacion string
	Documentos  []DocRetencion
}

// DocRetencion is an invoice of the supplier paid and withheld.
type DocRetencion struct {
	Tipo       string // 01 factura, 07 nota de crédito, 08 nota de débito, 12 ticket
	Numero     string // serie-número
	Fecha      string // its issue date
	Moneda     string // PEN or USD
	Total      string // the invoice's total, in its currency
	Pago       string // paid now, in its currency
	FechaPago  string
	Retenido   string // in soles
	Neto       string // paid net of the withholding, in soles
	TipoCambio string // when the invoice is not in soles
}

// NombreRetencion is the file name: RUC-20-SERIE-NUMERO.
func NombreRetencion(ruc string, r Retencion) string {
	return fmt.Sprintf("%s-%s-%s-%d", ruc, TipoRetencion, r.Serie, r.Numero)
}

// Totales are the withheld amount and the net paid, in soles.
func (r Retencion) Totales() (retenido, pagado string) {
	ret, net := rat("0"), rat("0")
	for _, d := range r.Documentos {
		ret.Add(ret, rat(d.Retenido))
		net.Add(net, rat(d.Neto))
	}
	return m2(ret), m2(net)
}

// XMLRetencion builds the comprobante de retención.
func XMLRetencion(em Emisor, r Retencion) (*etree.Document, error) {
	if len(r.Documentos) == 0 {
		return nil, fmt.Errorf("el comprobante de retención no tiene documentos")
	}
	b := &builder{doc: etree.NewDocument(), moneda: "PEN"}
	b.doc.CreateProcInst("xml", `version="1.0" encoding="UTF-8"`)
	root := b.doc.CreateElement("Retention")
	b.root = root
	root.CreateAttr("xmlns", nsRetention)
	root.CreateAttr("xmlns:cac", nsCAC)
	root.CreateAttr("xmlns:cbc", nsCBC)
	root.CreateAttr("xmlns:ds", nsDS)
	root.CreateAttr("xmlns:ext", nsEXT)
	root.CreateAttr("xmlns:sac", nsSAC)
	root.CreateElement("ext:UBLExtensions").CreateElement("ext:UBLExtension").CreateElement("ext:ExtensionContent")
	b.cbc(root, "UBLVersionID", "2.0")
	b.cbc(root, "CustomizationID", "1.0")
	sig := cac(root, "Signature")
	b.cbc(sig, "ID", "SignatureSP")
	sp := cac(sig, "SignatoryParty")
	b.cbc(cac(sp, "PartyIdentification"), "ID", em.RUC)
	b.cbc(cac(sp, "PartyName"), "Name", em.RazonSocial)
	b.cbc(cac(cac(sig, "DigitalSignatureAttachment"), "ExternalReference"), "URI", "#SignatureSP")
	b.cbc(root, "ID", fmt.Sprintf("%s-%d", r.Serie, r.Numero))
	b.cbc(root, "IssueDate", r.Fecha)

	agente := cac(root, "AgentParty")
	b.cbc(cac(agente, "PartyIdentification"), "ID", em.RUC, "schemeID", "6")
	nombre := em.NombreComercial
	if nombre == "" {
		nombre = em.RazonSocial
	}
	b.cbc(cac(agente, "PartyName"), "Name", nombre)
	dir := cac(agente, "PostalAddress")
	b.cbc(dir, "ID", em.Ubigeo)
	b.cbc(dir, "StreetName", em.Direccion)
	if em.Urbanizacion != "" {
		b.cbc(dir, "CitySubdivisionName", em.Urbanizacion)
	}
	b.cbc(dir, "CityName", em.Provincia)
	b.cbc(dir, "CountrySubentity", em.Departamento)
	b.cbc(dir, "District", em.Distrito)
	b.cbc(cac(dir, "Country"), "IdentificationCode", "PE")
	b.cbc(cac(agente, "PartyLegalEntity"), "RegistrationName", em.RazonSocial)

	receptor := cac(root, "ReceiverParty")
	b.cbc(cac(receptor, "PartyIdentification"), "ID", r.Doc, "schemeID", r.TipoDoc)
	b.cbc(cac(receptor, "PartyLegalEntity"), "RegistrationName", r.Nombre)

	root.CreateElement("sac:SUNATRetentionSystemCode").SetText(r.Regimen)
	root.CreateElement("sac:SUNATRetentionPercent").SetText(r.Tasa)
	if r.Observacion != "" {
		b.cbc(root, "Note", recortar(r.Observacion, 250))
	}
	retenido, pagado := r.Totales()
	b.cbc(root, "TotalInvoiceAmount", retenido, "currencyID", "PEN")
	root.CreateElement("sac:SUNATTotalPaid").SetText(pagado)
	root.FindElement("sac:SUNATTotalPaid").CreateAttr("currencyID", "PEN")

	for _, d := range r.Documentos {
		ref := root.CreateElement("sac:SUNATRetentionDocumentReference")
		b.cbc(ref, "ID", d.Numero, "schemeID", d.Tipo)
		b.cbc(ref, "IssueDate", d.Fecha)
		b.cbc(ref, "TotalInvoiceAmount", m2(rat(d.Total)), "currencyID", d.Moneda)
		pago := cac(ref, "Payment")
		b.cbc(pago, "ID", "1")
		b.cbc(pago, "PaidAmount", m2(rat(d.Pago)), "currencyID", d.Moneda)
		b.cbc(pago, "PaidDate", d.FechaPago)
		info := ref.CreateElement("sac:SUNATRetentionInformation")
		monto := info.CreateElement("sac:SUNATRetentionAmount")
		monto.SetText(m2(rat(d.Retenido)))
		monto.CreateAttr("currencyID", "PEN")
		info.CreateElement("sac:SUNATRetentionDate").SetText(d.FechaPago)
		neto := info.CreateElement("sac:SUNATNetTotalPaid")
		neto.SetText(m2(rat(d.Neto)))
		neto.CreateAttr("currencyID", "PEN")
		if d.Moneda != "PEN" {
			tc := cac(info, "ExchangeRate")
			b.cbc(tc, "SourceCurrencyCode", d.Moneda)
			b.cbc(tc, "TargetCurrencyCode", "PEN")
			b.cbc(tc, "CalculationRate", dec(rat(d.TipoCambio), 6))
			b.cbc(tc, "Date", d.FechaPago)
		}
	}
	return b.doc, nil
}

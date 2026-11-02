package see

import (
	"fmt"
	"math/big"
	"strings"

	"github.com/beevik/etree"

	"contabb/internal/localization/pe/cpe"
)

const (
	nsVoided  = "urn:sunat:names:specification:ubl:peru:schema:xsd:VoidedDocuments-1"
	nsSummary = "urn:sunat:names:specification:ubl:peru:schema:xsd:SummaryDocuments-1"
	nsSAC     = "urn:sunat:names:specification:ubl:peru:schema:xsd:SunatAggregateComponents-1"
)

// TipoBaja tells how SUNAT cancels a voucher: invoices and their notes go
// in a comunicación de baja (RA); sales slips (boletas) and their notes in
// a resumen diario (RC) with status 3.
func TipoBaja(v *cpe.Comprobante) string {
	if v.Tipo == cpe.Boleta || strings.HasPrefix(v.Serie, "B") {
		return "RC"
	}
	return "RA"
}

func cabeceraResumen(root, ns, id, customization, fechaRef, fechaEmision string, em Emisor) (*etree.Document, *builder) {
	b := &builder{doc: etree.NewDocument(), moneda: "PEN"}
	b.doc.CreateProcInst("xml", `version="1.0" encoding="UTF-8"`)
	r := b.doc.CreateElement(root)
	b.root = r
	r.CreateAttr("xmlns", ns)
	r.CreateAttr("xmlns:cac", nsCAC)
	r.CreateAttr("xmlns:cbc", nsCBC)
	r.CreateAttr("xmlns:ds", nsDS)
	r.CreateAttr("xmlns:ext", nsEXT)
	r.CreateAttr("xmlns:sac", nsSAC)
	r.CreateElement("ext:UBLExtensions").CreateElement("ext:UBLExtension").CreateElement("ext:ExtensionContent")
	b.cbc(r, "UBLVersionID", "2.0")
	b.cbc(r, "CustomizationID", customization)
	b.cbc(r, "ID", id)
	b.cbc(r, "ReferenceDate", fechaRef)
	b.cbc(r, "IssueDate", fechaEmision)
	sig := cac(r, "Signature")
	b.cbc(sig, "ID", "SignatureSP")
	sp := cac(sig, "SignatoryParty")
	b.cbc(cac(sp, "PartyIdentification"), "ID", em.RUC)
	b.cbc(cac(sp, "PartyName"), "Name", em.RazonSocial)
	b.cbc(cac(cac(sig, "DigitalSignatureAttachment"), "ExternalReference"), "URI", "#SignatureSP")
	sup := cac(r, "AccountingSupplierParty")
	b.cbc(sup, "CustomerAssignedAccountID", em.RUC)
	b.cbc(sup, "AdditionalAccountID", "6")
	b.cbc(cac(cac(sup, "Party"), "PartyLegalEntity"), "RegistrationName", em.RazonSocial)
	return b.doc, b
}

// XMLBaja builds a comunicación de baja for vouchers issued on fechaRef.
// id is RA-AAAAMMDD-n, with the date it is sent.
func XMLBaja(em Emisor, id, fechaEnvio string, docs []*cpe.Comprobante, motivo string) (*etree.Document, error) {
	if len(docs) == 0 {
		return nil, fmt.Errorf("no hay comprobantes que dar de baja")
	}
	doc, b := cabeceraResumen("VoidedDocuments", nsVoided, id, "1.0", docs[0].FechaEmision, fechaEnvio, em)
	for i, v := range docs {
		if v.FechaEmision != docs[0].FechaEmision {
			return nil, fmt.Errorf("una comunicación de baja solo agrupa comprobantes de la misma fecha")
		}
		l := b.root.CreateElement("sac:VoidedDocumentsLine")
		b.cbc(l, "LineID", fmt.Sprint(i+1))
		b.cbc(l, "DocumentTypeCode", v.Tipo)
		l.CreateElement("sac:DocumentSerialID").SetText(v.Serie)
		l.CreateElement("sac:DocumentNumberID").SetText(fmt.Sprint(v.Numero))
		l.CreateElement("sac:VoidReasonDescription").SetText(recortar(motivo, 100))
	}
	return doc, nil
}

// XMLResumen builds a resumen diario that reports sales slips and their
// notes with a condition (1 add, 2 modify, 3 cancel). id is RC-AAAAMMDD-n.
func XMLResumen(em Emisor, id, fechaEnvio string, docs []*cpe.Comprobante, condicion int) (*etree.Document, error) {
	if len(docs) == 0 {
		return nil, fmt.Errorf("no hay comprobantes para el resumen")
	}
	doc, b := cabeceraResumen("SummaryDocuments", nsSummary, id, "1.1", docs[0].FechaEmision, fechaEnvio, em)
	for i, v := range docs {
		if v.FechaEmision != docs[0].FechaEmision {
			return nil, fmt.Errorf("un resumen diario solo agrupa comprobantes de la misma fecha")
		}
		b.moneda = v.Moneda
		t := v.Totales
		l := b.root.CreateElement("sac:SummaryDocumentsLine")
		b.cbc(l, "LineID", fmt.Sprint(i+1))
		b.cbc(l, "DocumentTypeCode", v.Tipo)
		b.cbc(l, "ID", fmt.Sprintf("%s-%d", v.Serie, v.Numero))
		tipoDoc, nro := v.ClienteTipoDoc, v.ClienteDoc
		if tipoDoc == "-" || nro == "" {
			tipoDoc, nro = "0", "-"
		}
		cust := cac(l, "AccountingCustomerParty")
		b.cbc(cust, "CustomerAssignedAccountID", nro)
		b.cbc(cust, "AdditionalAccountID", tipoDoc)
		if v.Tipo == cpe.NotaCredito || v.Tipo == cpe.NotaDebito {
			ref := cac(cac(l, "BillingReference"), "InvoiceDocumentReference")
			b.cbc(ref, "ID", fmt.Sprintf("%s-%d", v.RefSerie, v.RefNumero))
			b.cbc(ref, "DocumentTypeCode", v.RefTipo)
		}
		b.cbc(cac(l, "Status"), "ConditionCode", fmt.Sprint(condicion))
		l.CreateElement("sac:TotalAmount").SetText(m2(rat(t.Total)))
		l.FindElement("sac:TotalAmount").CreateAttr("currencyID", v.Moneda)
		pago := func(monto, codigo string) {
			if rat(monto).Sign() == 0 {
				return
			}
			bp := l.CreateElement("sac:BillingPayment")
			b.monto(bp, "PaidAmount", rat(monto))
			b.cbc(bp, "InstructionID", codigo)
		}
		gravada := new(big.Rat).Set(rat(t.Gravada))
		exportacion := new(big.Rat)
		inafecta := rat(t.Inafecta)
		if v.Operacion == 2 || v.Operacion == 18 {
			exportacion, inafecta = inafecta, new(big.Rat)
		}
		pago(m2(gravada), "01")
		pago(t.Exonerada, "02")
		pago(m2(inafecta), "03")
		pago(m2(exportacion), "04")
		pago(t.Gratuita, "05")
		if rat(t.OtrosCargos).Sign() > 0 {
			ac := cac(l, "AllowanceCharge")
			b.cbc(ac, "ChargeIndicator", "true")
			b.monto(ac, "Amount", rat(t.OtrosCargos))
		}
		impuesto := func(monto string, base *big.Rat, tasa string, e esquema, siempre bool) {
			if rat(monto).Sign() == 0 && !siempre {
				return
			}
			tt := cac(l, "TaxTotal")
			b.monto(tt, "TaxAmount", rat(monto))
			ts := cac(tt, "TaxSubtotal")
			if base != nil {
				b.monto(ts, "TaxableAmount", base)
			}
			b.monto(ts, "TaxAmount", rat(monto))
			tc := cac(ts, "TaxCategory")
			if tasa != "" {
				b.cbc(tc, "Percent", tasa)
			}
			sc := cac(tc, "TaxScheme")
			b.cbc(sc, "ID", e.id)
			b.cbc(sc, "Name", e.nombre)
			b.cbc(sc, "TaxTypeCode", e.tipo)
		}
		impuesto(t.ISC, nil, "", esquema{"2000", "ISC", "EXC"}, false)
		impuesto(t.IGV, gravada, or(v.PorcentajeIGV, "18.00"), esquema{"1000", "IGV", "VAT"}, true)
		impuesto(t.Bolsas, nil, "", esquema{"7152", "ICBPER", "OTH"}, false)
	}
	return doc, nil
}

// Package see builds, signs and sends electronic vouchers directly to
// SUNAT (Sistema de Emisión Electrónica desde los sistemas del
// contribuyente): UBL 2.1 XML, XMLDSig signature, SOAP billService and
// the CDR (constancia de recepción).
package see

import (
	"fmt"
	"math/big"
	"strings"

	"github.com/beevik/etree"

	"contabb/internal/localization/pe/cpe"
)

// Emisor is the issuing company.
type Emisor struct {
	RUC             string
	RazonSocial     string
	NombreComercial string
	Ubigeo          string // 6 digits
	Direccion       string
	Urbanizacion    string
	Distrito        string
	Provincia       string
	Departamento    string
	Establecimiento string // código de establecimiento anexo, "0000" the main address
}

const (
	nsInvoice    = "urn:oasis:names:specification:ubl:schema:xsd:Invoice-2"
	nsCreditNote = "urn:oasis:names:specification:ubl:schema:xsd:CreditNote-2"
	nsDebitNote  = "urn:oasis:names:specification:ubl:schema:xsd:DebitNote-2"
	nsCAC        = "urn:oasis:names:specification:ubl:schema:xsd:CommonAggregateComponents-2"
	nsCBC        = "urn:oasis:names:specification:ubl:schema:xsd:CommonBasicComponents-2"
	nsEXT        = "urn:oasis:names:specification:ubl:schema:xsd:CommonExtensionComponents-2"
	nsDS         = "http://www.w3.org/2000/09/xmldsig#"
)

// afectacion maps the NUBEFACT item tax kind to SUNAT catalogue 07.
var afectacion = map[int]string{1: "10", 2: "11", 3: "12", 4: "13", 5: "14", 6: "15", 7: "16", 8: "20", 9: "30", 10: "31", 11: "32",
	12: "33", 13: "34", 14: "35", 15: "36", 16: "40", 17: "21", 20: "37"}

// operacion maps NUBEFACT sunat_transaction to SUNAT catalogue 51.
var operacion = map[int]string{1: "0101", 2: "0200", 4: "0101", 18: "0201", 29: "0401", 30: "1001", 31: "1002", 32: "1003", 33: "1004",
	34: "2001", 35: "0101", cpe.OperacionHospedaje: "0202"}

// catalogue 54 (detracción goods and services) from the NUBEFACT numbering
var bienDetraccion = map[int]string{1: "001", 2: "002", 3: "003", 4: "004", 5: "005", 7: "007", 8: "008", 9: "009", 10: "010", 11: "011",
	12: "012", 13: "014", 14: "016", 15: "017", 17: "019", 18: "020", 19: "021", 20: "022", 21: "023", 22: "024", 23: "025", 24: "026",
	25: "027", 26: "028", 28: "030", 29: "031", 30: "032", 32: "034", 33: "035", 34: "036", 35: "037", 37: "039", 38: "040", 39: "041",
	40: "013", 41: "015", 42: "099", 43: "044", 44: "045"}

// catalogue 59 (means of payment) from the NUBEFACT numbering
var medioPago = map[int]string{1: "001", 2: "002", 3: "003", 4: "004", 5: "005", 6: "006", 7: "007", 8: "008", 9: "009", 10: "010",
	11: "011", 12: "012", 13: "013", 14: "101", 15: "102", 16: "103", 17: "104", 18: "105", 19: "106", 20: "107", 21: "108", 22: "999"}

var notaDebito = map[int]string{1: "01", 2: "02", 3: "03", 4: "10", 5: "11"}

type esquema struct{ id, nombre, tipo string }

func esquemaDe(cod string) esquema {
	switch {
	case cod == "10":
		return esquema{"1000", "IGV", "VAT"}
	case cod == "17":
		return esquema{"1016", "IVAP", "VAT"}
	case cod == "20":
		return esquema{"9997", "EXO", "VAT"}
	case cod == "30":
		return esquema{"9998", "INA", "FRE"}
	case cod == "40":
		return esquema{"9995", "EXP", "FRE"}
	}
	return esquema{"9996", "GRA", "FRE"} // free transfers
}

// Nombre is the SUNAT file name without extension: RUC-TT-SERIE-NUMERO.
func Nombre(ruc string, v *cpe.Comprobante) string {
	return fmt.Sprintf("%s-%s-%s-%d", ruc, v.Tipo, v.Serie, v.Numero)
}

func rat(s string) *big.Rat {
	r, ok := new(big.Rat).SetString(strings.TrimSpace(s))
	if !ok {
		return new(big.Rat)
	}
	return r
}

func dec(r *big.Rat, n int) string {
	s := new(big.Rat).Set(r).FloatString(n)
	return s
}

func m2(r *big.Rat) string { return dec(round2(r), 2) }

// round2 rounds to cents, half away from zero, exactly.
func round2(r *big.Rat) *big.Rat {
	x := new(big.Rat).Mul(r, big.NewRat(100, 1))
	num := new(big.Int).Abs(x.Num())
	q, m := new(big.Int).QuoRem(num, x.Denom(), new(big.Int))
	if new(big.Int).Mul(m, big.NewInt(2)).Cmp(x.Denom()) >= 0 {
		q.Add(q, big.NewInt(1))
	}
	if x.Sign() < 0 {
		q.Neg(q)
	}
	return new(big.Rat).SetFrac(q, big.NewInt(100))
}

// trim drops trailing zeros of a quantity or unit price.
func trim(s string) string {
	if strings.Contains(s, ".") {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	if s == "" {
		return "0"
	}
	return s
}

type builder struct {
	doc    *etree.Document
	root   *etree.Element
	moneda string
}

func (b *builder) cbc(parent *etree.Element, tag, text string, attrs ...string) *etree.Element {
	e := parent.CreateElement("cbc:" + tag)
	e.SetText(text)
	for i := 0; i+1 < len(attrs); i += 2 {
		e.CreateAttr(attrs[i], attrs[i+1])
	}
	return e
}

func (b *builder) monto(parent *etree.Element, tag string, r *big.Rat) *etree.Element {
	return b.cbc(parent, tag, m2(r), "currencyID", b.moneda)
}

func cac(parent *etree.Element, tag string) *etree.Element { return parent.CreateElement("cac:" + tag) }

// linea is an item with its SUNAT amounts.
type linea struct {
	it                    cpe.Item
	codigo                string // catalogue 07
	base, igv, isc, bolsa *big.Rat
	pct                   *big.Rat
}

// XML builds the unsigned UBL 2.1 document of a computed voucher.
func XML(em Emisor, v *cpe.Comprobante) (*etree.Document, error) {
	if !esRUC(em.RUC) || em.RazonSocial == "" {
		return nil, fmt.Errorf("faltan el RUC o la razón social del emisor")
	}
	if em.Ubigeo == "" || em.Direccion == "" {
		return nil, fmt.Errorf("faltan el ubigeo o la dirección fiscal del emisor (configuración de facturación)")
	}
	if em.Establecimiento == "" {
		em.Establecimiento = "0000"
	}
	b := &builder{doc: etree.NewDocument(), moneda: v.Moneda}
	b.doc.CreateProcInst("xml", `version="1.0" encoding="UTF-8"`)
	var rootTag, ns, lineTag, qtyTag string
	switch v.Tipo {
	case cpe.Factura, cpe.Boleta:
		rootTag, ns, lineTag, qtyTag = "Invoice", nsInvoice, "InvoiceLine", "InvoicedQuantity"
	case cpe.NotaCredito:
		rootTag, ns, lineTag, qtyTag = "CreditNote", nsCreditNote, "CreditNoteLine", "CreditedQuantity"
	case cpe.NotaDebito:
		rootTag, ns, lineTag, qtyTag = "DebitNote", nsDebitNote, "DebitNoteLine", "DebitedQuantity"
	default:
		return nil, fmt.Errorf("tipo de comprobante %q", v.Tipo)
	}
	r := b.doc.CreateElement(rootTag)
	b.root = r
	r.CreateAttr("xmlns", ns)
	r.CreateAttr("xmlns:cac", nsCAC)
	r.CreateAttr("xmlns:cbc", nsCBC)
	r.CreateAttr("xmlns:ds", nsDS)
	r.CreateAttr("xmlns:ext", nsEXT)
	r.CreateElement("ext:UBLExtensions").CreateElement("ext:UBLExtension").CreateElement("ext:ExtensionContent")
	b.cbc(r, "UBLVersionID", "2.1")
	b.cbc(r, "CustomizationID", "2.0")
	b.cbc(r, "ID", fmt.Sprintf("%s-%d", v.Serie, v.Numero))
	b.cbc(r, "IssueDate", v.FechaEmision)
	b.cbc(r, "IssueTime", "00:00:00")

	// lines and their taxes
	pctIGV := new(big.Rat).Quo(rat(v.PorcentajeIGV), big.NewRat(100, 1))
	var lineas []linea
	var anticipos []cpe.Item
	for _, it := range v.Items {
		if it.AnticipoRegularizacion {
			// not a line: a global allowance (04) and a prepaid payment
			anticipos = append(anticipos, it)
			continue
		}
		l := linea{it: it, base: rat(it.Subtotal), isc: rat(it.ISC), bolsa: rat(it.ImpuestoBolsas), igv: rat(it.IGV)}
		switch {
		case it.TipoIVAP == cpe.IVAPGravado:
			l.codigo, l.pct = "17", big.NewRat(4, 100)
		case it.TipoIVAP != 0:
			return nil, fmt.Errorf("el IVAP gratuito no está disponible en el envío directo")
		default:
			l.codigo = afectacion[it.TipoIGV]
			l.pct = new(big.Rat)
			if c := l.codigo; c >= "10" && c <= "16" {
				l.pct = pctIGV
			}
			if c := l.codigo; c >= "11" && c <= "16" { // free taxable transfer: tax on the reference value
				l.igv = round2(new(big.Rat).Mul(l.base, pctIGV))
			}
		}
		if l.codigo == "" {
			return nil, fmt.Errorf("tipo de IGV %d sin equivalente en el catálogo 07", it.TipoIGV)
		}
		lineas = append(lineas, l)
	}

	esFactura := v.Tipo == cpe.Factura || v.Tipo == cpe.Boleta
	if esFactura {
		if v.FechaVencimiento != "" {
			b.cbc(r, "DueDate", v.FechaVencimiento)
		}
		b.cbc(r, "InvoiceTypeCode", v.Tipo, "listID", or(operacion[v.Operacion], "0101"), "listAgencyName", "PE:SUNAT",
			"listName", "Tipo de Documento", "listURI", "urn:pe:gob:sunat:cpe:see:gem:catalogos:catalogo01", "name", "Tipo de Operacion",
			"listSchemeURI", "urn:pe:gob:sunat:cpe:see:gem:catalogos:catalogo51")
	}
	b.cbc(r, "Note", Letras(v.Totales.Total, v.Moneda), "languageLocaleID", "1000")
	if rat(v.Totales.Gratuita).Sign() > 0 {
		b.cbc(r, "Note", "TRANSFERENCIA GRATUITA DE UN BIEN Y/O SERVICIO PRESTADO GRATUITAMENTE", "languageLocaleID", "1002")
	}
	if v.Detraccion {
		b.cbc(r, "Note", "OPERACIÓN SUJETA A DETRACCIÓN", "languageLocaleID", "2006")
	}
	if v.Observaciones != "" {
		b.cbc(r, "Note", recortar(v.Observaciones, 200))
	}
	b.cbc(r, "DocumentCurrencyCode", v.Moneda, "listID", "ISO 4217 Alpha", "listName", "Currency",
		"listAgencyName", "United Nations Economic Commission for Europe")
	if esFactura {
		b.cbc(r, "LineCountNumeric", fmt.Sprint(len(lineas)))
	}
	if !esFactura {
		dr := cac(r, "DiscrepancyResponse")
		b.cbc(dr, "ReferenceID", fmt.Sprintf("%s-%d", v.RefSerie, v.RefNumero))
		if v.Tipo == cpe.NotaCredito {
			b.cbc(dr, "ResponseCode", fmt.Sprintf("%02d", v.TipoNotaCredito))
		} else {
			b.cbc(dr, "ResponseCode", notaDebito[v.TipoNotaDebito])
		}
		b.cbc(dr, "Description", or(recortar(v.Observaciones, 250), "NOTA "+cpe.NombreTipo[v.Tipo]))
		br := cac(cac(r, "BillingReference"), "InvoiceDocumentReference")
		b.cbc(br, "ID", fmt.Sprintf("%s-%d", v.RefSerie, v.RefNumero))
		b.cbc(br, "DocumentTypeCode", v.RefTipo)
	}
	if v.OrdenCompra != "" && esFactura {
		b.cbc(cac(r, "OrderReference"), "ID", v.OrdenCompra)
	}
	for _, g := range v.Guias {
		d := cac(r, "DespatchDocumentReference")
		b.cbc(d, "ID", g.SerieNumero)
		b.cbc(d, "DocumentTypeCode", map[int]string{1: "09", 2: "31"}[g.Tipo])
	}
	for _, a := range anticipos {
		d := cac(r, "AdditionalDocumentReference")
		b.cbc(d, "ID", fmt.Sprintf("%s-%d", a.AnticipoSerie, a.AnticipoNumero))
		tipo := "02" // catalogue 12: factura issued for advances
		if strings.HasPrefix(a.AnticipoSerie, "B") {
			tipo = "03" // boleta issued for advances
		}
		b.cbc(d, "DocumentTypeCode", tipo)
		b.cbc(d, "DocumentStatusCode", fmt.Sprintf("%s-%d", a.AnticipoSerie, a.AnticipoNumero))
		ip := cac(cac(d, "IssuerParty"), "PartyIdentification")
		b.cbc(ip, "ID", em.RUC, "schemeID", "6")
	}

	// signature reference
	sig := cac(r, "Signature")
	b.cbc(sig, "ID", "SignatureSP")
	sp := cac(sig, "SignatoryParty")
	b.cbc(cac(sp, "PartyIdentification"), "ID", em.RUC)
	b.cbc(cac(sp, "PartyName"), "Name", em.RazonSocial)
	b.cbc(cac(cac(sig, "DigitalSignatureAttachment"), "ExternalReference"), "URI", "#SignatureSP")

	// supplier
	p := cac(cac(r, "AccountingSupplierParty"), "Party")
	b.cbc(cac(p, "PartyIdentification"), "ID", em.RUC, "schemeID", "6")
	b.cbc(cac(p, "PartyName"), "Name", or(em.NombreComercial, em.RazonSocial))
	le := cac(p, "PartyLegalEntity")
	b.cbc(le, "RegistrationName", em.RazonSocial)
	ad := cac(le, "RegistrationAddress")
	b.cbc(ad, "ID", em.Ubigeo)
	b.cbc(ad, "AddressTypeCode", em.Establecimiento)
	if em.Urbanizacion != "" {
		b.cbc(ad, "CitySubdivisionName", em.Urbanizacion)
	}
	b.cbc(ad, "CityName", em.Provincia)
	b.cbc(ad, "CountrySubentity", em.Departamento)
	b.cbc(ad, "District", em.Distrito)
	b.cbc(cac(ad, "AddressLine"), "Line", em.Direccion)
	b.cbc(cac(ad, "Country"), "IdentificationCode", "PE")

	// customer
	p = cac(cac(r, "AccountingCustomerParty"), "Party")
	tipoDoc, doc := v.ClienteTipoDoc, v.ClienteDoc
	if tipoDoc == "-" {
		tipoDoc = "0"
		if doc == "" {
			doc = "-"
		}
	}
	b.cbc(cac(p, "PartyIdentification"), "ID", doc, "schemeID", tipoDoc)
	le = cac(p, "PartyLegalEntity")
	b.cbc(le, "RegistrationName", v.ClienteNombre)
	if v.ClienteDireccion != "" {
		b.cbc(cac(cac(le, "RegistrationAddress"), "AddressLine"), "Line", v.ClienteDireccion)
	}

	total := rat(v.Totales.Total)
	if v.Detraccion {
		pm := cac(r, "PaymentMeans")
		b.cbc(pm, "ID", "Detraccion")
		b.cbc(pm, "PaymentMeansCode", or(medioPago[v.DetraccionMedioPago], "001"))
		if cta, _ := v.Extra["cuenta_detracciones"].(string); cta != "" {
			b.cbc(cac(pm, "PayeeFinancialAccount"), "ID", cta)
		}
		pt := cac(r, "PaymentTerms")
		b.cbc(pt, "ID", "Detraccion")
		b.cbc(pt, "PaymentMeansID", bienDetraccion[v.DetraccionTipo])
		if v.DetraccionPorcentaje != "" {
			b.cbc(pt, "PaymentPercent", v.DetraccionPorcentaje)
		}
		b.cbc(pt, "Amount", m2(rat(v.DetraccionTotal)), "currencyID", "PEN")
	}
	if v.PercepcionTipo != 0 {
		pt := cac(r, "PaymentTerms")
		b.cbc(pt, "ID", "Percepcion")
		b.cbc(pt, "Amount", v.Totales.TotalConPercepcion, "currencyID", "PEN")
	}
	if v.Tipo == cpe.Factura || (v.Tipo == cpe.NotaCredito && v.TipoNotaCredito == 13) {
		pt := cac(r, "PaymentTerms")
		b.cbc(pt, "ID", "FormaPago")
		if len(v.Cuotas) == 0 {
			b.cbc(pt, "PaymentMeansID", "Contado")
		} else {
			b.cbc(pt, "PaymentMeansID", "Credito")
			pendiente := new(big.Rat)
			for _, q := range v.Cuotas {
				pendiente.Add(pendiente, rat(q.Importe))
			}
			b.monto(pt, "Amount", pendiente)
			for i, q := range v.Cuotas {
				c := cac(r, "PaymentTerms")
				b.cbc(c, "ID", "FormaPago")
				b.cbc(c, "PaymentMeansID", fmt.Sprintf("Cuota%03d", i+1))
				b.monto(c, "Amount", rat(q.Importe))
				b.cbc(c, "PaymentDueDate", q.Fecha)
			}
		}
	}
	anticipoTotal := new(big.Rat)
	for _, a := range anticipos {
		con := new(big.Rat).Add(rat(a.Subtotal), rat(a.IGV))
		anticipoTotal.Add(anticipoTotal, con)
		pp := cac(r, "PrepaidPayment")
		b.cbc(pp, "ID", fmt.Sprintf("%s-%d", a.AnticipoSerie, a.AnticipoNumero))
		b.monto(pp, "PaidAmount", con)
	}

	// global allowances and charges
	gravadaIGV, gravadaIVAP, iscBase, igv, ivap, isc, bolsas := new(big.Rat), new(big.Rat), new(big.Rat), new(big.Rat), new(big.Rat), new(big.Rat), new(big.Rat)
	exo, ina, exp, gra, graTax := new(big.Rat), new(big.Rat), new(big.Rat), new(big.Rat), new(big.Rat)
	for _, l := range lineas {
		switch {
		case l.codigo == "10":
			gravadaIGV.Add(gravadaIGV, l.base)
		case l.codigo == "17":
			gravadaIVAP.Add(gravadaIVAP, l.base)
		case l.codigo == "20":
			exo.Add(exo, l.base)
		case l.codigo == "30":
			ina.Add(ina, l.base)
		case l.codigo == "40":
			exp.Add(exp, l.base)
		default:
			gra.Add(gra, l.base)
			graTax.Add(graTax, l.igv)
		}
		if l.isc.Sign() > 0 {
			iscBase.Add(iscBase, l.base)
			isc.Add(isc, l.isc)
		}
		bolsas.Add(bolsas, l.bolsa)
	}
	dg := rat(v.DescuentoGlobal)
	if dg.Sign() > 0 {
		ac := cac(r, "AllowanceCharge")
		b.cbc(ac, "ChargeIndicator", "false")
		b.cbc(ac, "AllowanceChargeReasonCode", "02")
		b.cbc(ac, "MultiplierFactorNumeric", dec(new(big.Rat).Quo(dg, gravadaIGV), 5))
		b.monto(ac, "Amount", dg)
		b.monto(ac, "BaseAmount", gravadaIGV)
	}
	antBase := new(big.Rat)
	for _, a := range anticipos {
		antBase.Add(antBase, rat(a.Subtotal))
	}
	if antBase.Sign() > 0 {
		ac := cac(r, "AllowanceCharge")
		b.cbc(ac, "ChargeIndicator", "false")
		b.cbc(ac, "AllowanceChargeReasonCode", "04")
		b.cbc(ac, "MultiplierFactorNumeric", dec(new(big.Rat).Quo(antBase, new(big.Rat).Sub(gravadaIGV, dg)), 5))
		b.monto(ac, "Amount", antBase)
		b.monto(ac, "BaseAmount", new(big.Rat).Sub(gravadaIGV, dg))
	}
	otros := rat(v.TotalOtrosCargos)
	if otros.Sign() > 0 {
		ac := cac(r, "AllowanceCharge")
		b.cbc(ac, "ChargeIndicator", "true")
		b.cbc(ac, "AllowanceChargeReasonCode", "50")
		b.cbc(ac, "MultiplierFactorNumeric", dec(new(big.Rat).Quo(otros, total), 5))
		b.monto(ac, "Amount", otros)
		b.monto(ac, "BaseAmount", total)
	}
	if v.PercepcionTipo != 0 {
		ac := cac(r, "AllowanceCharge")
		b.cbc(ac, "ChargeIndicator", "true")
		b.cbc(ac, "AllowanceChargeReasonCode", map[int]string{1: "51", 2: "52", 3: "53"}[v.PercepcionTipo])
		b.cbc(ac, "MultiplierFactorNumeric", map[int]string{1: "0.02", 2: "0.01", 3: "0.005"}[v.PercepcionTipo])
		b.cbc(ac, "Amount", v.Totales.Percepcion, "currencyID", "PEN")
		b.cbc(ac, "BaseAmount", v.Totales.PercepcionBase, "currencyID", "PEN")
	}

	// taxes of the voucher: the free-transfer tax is informative and not
	// part of the total
	netoIGV := new(big.Rat).Sub(new(big.Rat).Sub(gravadaIGV, dg), antBase)
	igv.Set(round2(new(big.Rat).Mul(new(big.Rat).Add(netoIGV, isc), pctIGV)))
	ivap.Set(round2(new(big.Rat).Mul(gravadaIVAP, big.NewRat(4, 100))))
	impuestos := new(big.Rat).Add(new(big.Rat).Add(igv, ivap), new(big.Rat).Add(isc, bolsas))
	tt := cac(r, "TaxTotal")
	b.monto(tt, "TaxAmount", impuestos)
	sub := func(base, tax *big.Rat, e esquema, siempre bool) {
		if base.Sign() == 0 && tax.Sign() == 0 && !siempre {
			return
		}
		ts := cac(tt, "TaxSubtotal")
		b.monto(ts, "TaxableAmount", base)
		b.monto(ts, "TaxAmount", tax)
		sc := cac(cac(ts, "TaxCategory"), "TaxScheme")
		b.cbc(sc, "ID", e.id)
		b.cbc(sc, "Name", e.nombre)
		b.cbc(sc, "TaxTypeCode", e.tipo)
	}
	sub(iscBase, isc, esquema{"2000", "ISC", "EXC"}, false)
	sub(netoIGV, igv, esquema{"1000", "IGV", "VAT"}, netoIGV.Sign() > 0) // taxable value without ISC
	sub(gravadaIVAP, ivap, esquema{"1016", "IVAP", "VAT"}, false)
	sub(exp, new(big.Rat), esquema{"9995", "EXP", "FRE"}, false)
	sub(exo, new(big.Rat), esquema{"9997", "EXO", "VAT"}, false)
	sub(ina, new(big.Rat), esquema{"9998", "INA", "FRE"}, false)
	sub(gra, graTax, esquema{"9996", "GRA", "FRE"}, false)
	if bolsas.Sign() > 0 {
		ts := cac(tt, "TaxSubtotal")
		b.monto(ts, "TaxAmount", bolsas)
		sc := cac(cac(ts, "TaxCategory"), "TaxScheme")
		b.cbc(sc, "ID", "7152")
		b.cbc(sc, "Name", "ICBPER")
		b.cbc(sc, "TaxTypeCode", "OTH")
	}
	if impuestos.Sign() == 0 && exo.Sign() == 0 && ina.Sign() == 0 && exp.Sign() == 0 && gra.Sign() == 0 {
		sub(new(big.Rat), new(big.Rat), esquema{"1000", "IGV", "VAT"}, true)
	}

	// monetary totals
	valorVenta := new(big.Rat).Add(new(big.Rat).Add(netoIGV, gravadaIVAP), new(big.Rat).Add(new(big.Rat).Add(exo, ina), exp))
	conImpuestos := new(big.Rat).Add(valorVenta, impuestos)
	totTag := "LegalMonetaryTotal"
	if v.Tipo == cpe.NotaDebito {
		totTag = "RequestedMonetaryTotal"
	}
	lm := cac(r, totTag)
	// with advances SUNAT takes the sale before deducting them: the value
	// includes their base and the total their amount with taxes, and the
	// payable is that total less the advances (checked in its beta)
	lineExt, inclusive := valorVenta, conImpuestos
	if anticipoTotal.Sign() > 0 {
		lineExt = new(big.Rat).Add(valorVenta, antBase)
		inclusive = new(big.Rat).Add(conImpuestos, anticipoTotal)
	}
	b.monto(lm, "LineExtensionAmount", lineExt)
	b.monto(lm, "TaxInclusiveAmount", inclusive)
	if otros.Sign() > 0 {
		b.monto(lm, "ChargeTotalAmount", otros)
	}
	if anticipoTotal.Sign() > 0 {
		b.monto(lm, "PrepaidAmount", anticipoTotal)
	}
	b.monto(lm, "PayableAmount", total)

	// lines
	for i, l := range lineas {
		it := l.it
		ln := cac(r, lineTag)
		b.cbc(ln, "ID", fmt.Sprint(i+1))
		b.cbc(ln, qtyTag, trim(it.Cantidad), "unitCode", or(it.Unidad, "NIU"), "unitCodeListID", "UN/ECE rec 20",
			"unitCodeListAgencyName", "United Nations Economic Commission for Europe")
		b.monto(ln, "LineExtensionAmount", l.base)
		acp := cac(cac(ln, "PricingReference"), "AlternativeConditionPrice")
		gratis := cpe.EsGratuito(it)
		if gratis {
			b.cbc(acp, "PriceAmount", trim(it.ValorUnitario), "currencyID", v.Moneda)
			b.cbc(acp, "PriceTypeCode", "02", "listName", "Tipo de Precio", "listAgencyName", "PE:SUNAT",
				"listURI", "urn:pe:gob:sunat:cpe:see:gem:catalogos:catalogo16")
		} else {
			// unit price with taxes, after the line discount: (value + IGV + ISC) / quantity
			conImp := new(big.Rat).Add(new(big.Rat).Add(l.base, l.igv), l.isc)
			b.cbc(acp, "PriceAmount", trim(dec(new(big.Rat).Quo(conImp, rat(it.Cantidad)), 10)), "currencyID", v.Moneda)
			b.cbc(acp, "PriceTypeCode", "01", "listName", "Tipo de Precio", "listAgencyName", "PE:SUNAT",
				"listURI", "urn:pe:gob:sunat:cpe:see:gem:catalogos:catalogo16")
		}
		if d := rat(it.Descuento); d.Sign() > 0 {
			bruto := new(big.Rat).Add(l.base, d)
			ac := cac(ln, "AllowanceCharge")
			b.cbc(ac, "ChargeIndicator", "false")
			b.cbc(ac, "AllowanceChargeReasonCode", "00")
			b.cbc(ac, "MultiplierFactorNumeric", dec(new(big.Rat).Quo(d, bruto), 5))
			b.monto(ac, "Amount", d)
			b.monto(ac, "BaseAmount", bruto)
		}
		ltax := new(big.Rat).Add(new(big.Rat).Add(l.igv, l.isc), l.bolsa)
		lt := cac(ln, "TaxTotal")
		b.monto(lt, "TaxAmount", ltax)
		if l.isc.Sign() > 0 {
			ts := cac(lt, "TaxSubtotal")
			b.monto(ts, "TaxableAmount", l.base)
			b.monto(ts, "TaxAmount", l.isc)
			tc := cac(ts, "TaxCategory")
			b.cbc(tc, "Percent", dec(new(big.Rat).Mul(new(big.Rat).Quo(l.isc, l.base), big.NewRat(100, 1)), 2))
			b.cbc(tc, "TierRange", fmt.Sprintf("%02d", or1(it.TipoISC)))
			sc := cac(tc, "TaxScheme")
			b.cbc(sc, "ID", "2000")
			b.cbc(sc, "Name", "ISC")
			b.cbc(sc, "TaxTypeCode", "EXC")
		}
		e := esquemaDe(l.codigo)
		ts := cac(lt, "TaxSubtotal")
		b.monto(ts, "TaxableAmount", new(big.Rat).Add(l.base, l.isc))
		b.monto(ts, "TaxAmount", l.igv)
		tc := cac(ts, "TaxCategory")
		b.cbc(tc, "Percent", dec(new(big.Rat).Mul(l.pct, big.NewRat(100, 1)), 2))
		b.cbc(tc, "TaxExemptionReasonCode", l.codigo, "listAgencyName", "PE:SUNAT", "listName", "Afectacion del IGV",
			"listURI", "urn:pe:gob:sunat:cpe:see:gem:catalogos:catalogo07")
		sc := cac(tc, "TaxScheme")
		b.cbc(sc, "ID", e.id)
		b.cbc(sc, "Name", e.nombre)
		b.cbc(sc, "TaxTypeCode", e.tipo)
		if l.bolsa.Sign() > 0 {
			ts := cac(lt, "TaxSubtotal")
			b.monto(ts, "TaxAmount", l.bolsa)
			b.cbc(ts, "BaseUnitMeasure", trim(it.Cantidad), "unitCode", "NIU")
			tc := cac(ts, "TaxCategory")
			b.cbc(tc, "PerUnitAmount", m2(new(big.Rat).Quo(l.bolsa, rat(it.Cantidad))), "currencyID", v.Moneda)
			sc := cac(tc, "TaxScheme")
			b.cbc(sc, "ID", "7152")
			b.cbc(sc, "Name", "ICBPER")
			b.cbc(sc, "TaxTypeCode", "OTH")
		}
		item := cac(ln, "Item")
		b.cbc(item, "Description", recortar(it.Descripcion, 500))
		if it.Producto != "" {
			b.cbc(cac(item, "SellersItemIdentification"), "ID", it.Producto)
		}
		if it.CodigoSunat != "" {
			b.cbc(cac(item, "CommodityClassification"), "ItemClassificationCode", it.CodigoSunat, "listID", "UNSPSC",
				"listAgencyName", "GS1 US", "listName", "Item Classification")
		}
		if h := v.Hospedaje; h != nil && v.Operacion == cpe.OperacionHospedaje {
			b.hospedaje(item, h)
		}
		precio := trim(it.ValorUnitario)
		if gratis {
			precio = "0"
		}
		b.cbc(cac(ln, "Price"), "PriceAmount", precio, "currencyID", v.Moneda)
	}
	return b.doc, nil
}

// hospedaje adds to a line the non-domiciled guest of an exported lodging
// (catalogue 55): the values, and the dates and days as a usability period.
func (b *builder) hospedaje(item *etree.Element, h *cpe.Hospedaje) {
	propiedad := func(codigo, nombre string) *etree.Element {
		p := cac(item, "AdditionalItemProperty")
		b.cbc(p, "Name", nombre)
		b.cbc(p, "NameCode", codigo, "listName", "Propiedad del item", "listAgencyName", "PE:SUNAT",
			"listURI", "urn:pe:gob:sunat:cpe:see:gem:catalogos:catalogo55")
		return p
	}
	valor := func(codigo, nombre, v string) {
		if v != "" {
			b.cbc(propiedad(codigo, nombre), "Value", v)
		}
	}
	fecha := func(codigo, nombre, f string) {
		b.cbc(cac(propiedad(codigo, nombre), "UsabilityPeriod"), "StartDate", f)
	}
	valor("4009", "Numero de documento del huesped", h.DocNumero)
	valor("4008", "Tipo de documento de identidad del huesped", h.DocTipo)
	valor("4000", "Codigo pais de emision del pasaporte", strings.ToUpper(h.PaisPasaporte))
	valor("4007", "Apellidos y nombres del huesped", recortar(h.Nombre, 200))
	valor("4001", "Codigo del pais de residencia del sujeto no domiciliado", strings.ToUpper(h.PaisResidencia))
	fecha("4002", "Fecha de ingreso al pais", h.IngresoPais)
	fecha("4003", "Fecha de ingreso al establecimiento", h.Ingreso)
	fecha("4004", "Fecha de salida del establecimiento", h.Salida)
	fecha("4006", "Fecha de consumo", h.Ingreso)
	b.cbc(cac(propiedad("4005", "Numero de dias de permanencia"), "UsabilityPeriod"), "DurationMeasure", fmt.Sprint(h.Dias), "unitCode", "DAY")
}

func or(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func or1(n int) int {
	if n == 0 {
		return 1
	}
	return n
}

func recortar(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) > n {
		r = r[:n]
	}
	return string(r)
}

func esRUC(s string) bool { return len(s) == 11 && strings.Trim(s, "0123456789") == "" }

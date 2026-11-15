// Package cpe models Peruvian electronic payment vouchers (comprobantes de
// pago electrónicos: factura, boleta, notas de crédito y débito) and
// computes their totals the way SUNAT and the OSE NUBEFACT expect them.
package cpe

import (
	"fmt"
	"math/big"
	"strings"
	"time"
)

// Document types (SUNAT catalogue 01).
const (
	Factura     = "01"
	Boleta      = "03"
	NotaCredito = "07"
	NotaDebito  = "08"
)

var NombreTipo = map[string]string{Factura: "Factura", Boleta: "Boleta de venta", NotaCredito: "Nota de crédito", NotaDebito: "Nota de débito"}

// Comprobante is a voucher as entered by the user; Calcular fills the
// computed fields (item totals and Totales).
type Comprobante struct {
	Tipo             string `json:"tipo"`
	Serie            string `json:"serie"`
	Numero           int    `json:"numero"`
	FechaEmision     string `json:"fecha_emision"` // YYYY-MM-DD
	FechaVencimiento string `json:"fecha_vencimiento,omitempty"`

	ClienteTipoDoc   string `json:"cliente_tipo_doc"` // 6 RUC, 1 DNI, - varios, 4, 7, A, B, 0, G
	ClienteDoc       string `json:"cliente_doc"`
	ClienteNombre    string `json:"cliente_nombre"`
	ClienteDireccion string `json:"cliente_direccion,omitempty"`
	ClienteEmail     string `json:"cliente_email,omitempty"`
	ClienteEmail1    string `json:"cliente_email_1,omitempty"`
	ClienteEmail2    string `json:"cliente_email_2,omitempty"`

	Moneda        string `json:"moneda"` // PEN, USD, EUR, GBP
	TipoCambio    string `json:"tipo_cambio,omitempty"`
	Operacion     int    `json:"operacion"`      // sunat_transaction: 1 venta interna, 2 exportación…
	PorcentajeIGV string `json:"porcentaje_igv"` // "18.00"

	DescuentoGlobal  string `json:"descuento_global,omitempty"`
	TotalOtrosCargos string `json:"total_otros_cargos,omitempty"`

	PercepcionTipo int `json:"percepcion_tipo,omitempty"` // 1 2 %, 2 1 %, 3 0.5 %
	RetencionTipo  int `json:"retencion_tipo,omitempty"`  // 1 3 %, 2 6 %

	Detraccion           bool   `json:"detraccion,omitempty"`
	DetraccionTipo       int    `json:"detraccion_tipo,omitempty"` // código NUBEFACT del bien o servicio
	DetraccionPorcentaje string `json:"detraccion_porcentaje,omitempty"`
	DetraccionTotal      string `json:"detraccion_total,omitempty"` // en soles; se calcula si está vacío
	DetraccionMedioPago  int    `json:"detraccion_medio_pago,omitempty"`

	RefTipo         string `json:"ref_tipo,omitempty"` // 01 o 03: documento que modifica la nota
	RefSerie        string `json:"ref_serie,omitempty"`
	RefNumero       int    `json:"ref_numero,omitempty"`
	TipoNotaCredito int    `json:"tipo_nota_credito,omitempty"`
	TipoNotaDebito  int    `json:"tipo_nota_debito,omitempty"`

	Observaciones   string `json:"observaciones,omitempty"`
	CondicionesPago string `json:"condiciones_pago,omitempty"`
	MedioPago       string `json:"medio_pago,omitempty"`
	OrdenCompra     string `json:"orden_compra,omitempty"`
	Placa           string `json:"placa,omitempty"`
	FormatoPDF      string `json:"formato_pdf,omitempty"` // A4, A5, TICKET
	Contingencia    bool   `json:"contingencia,omitempty"`
	BienesSelva     bool   `json:"bienes_selva,omitempty"`
	ServiciosSelva  bool   `json:"servicios_selva,omitempty"`
	CodigoPais      string `json:"codigo_pais,omitempty"`
	EnviarCliente   bool   `json:"enviar_cliente,omitempty"`

	// Extra carries the less common NUBEFACT fields as they are named in
	// its API (transport and fishing detracción data, NubeCont codes…).
	Extra map[string]any `json:"extra,omitempty"`

	// Hospedaje is the guest of a lodging service exported to a non-domiciled
	// person (Operacion OperacionHospedaje): each line carries it.
	Hospedaje *Hospedaje `json:"hospedaje,omitempty"`

	Items  []Item  `json:"items"`
	Cuotas []Cuota `json:"cuotas,omitempty"`
	Guias  []Guia  `json:"guias,omitempty"`

	Totales Totales `json:"totales"`
}

// OperacionHospedaje is the operation type of lodging exported to a
// non-domiciled person (SUNAT catalogue 51, 0202). It is contabb's own code:
// NUBEFACT's is not confirmed, so only the direct channel issues it.
const OperacionHospedaje = 202

// EsExportacion tells an export operation: its lines go without IGV.
func EsExportacion(operacion int) bool {
	return operacion == 2 || operacion == 18 || operacion == OperacionHospedaje
}

// Hospedaje is the data of the non-domiciled guest SUNAT asks for on each
// line of an exported lodging (catalogue 55, codes 4001 to 4006 and the
// guest's 4007 to 4009). Countries go as catalogue 04 codes (ISO 3166, two
// letters); dates as YYYY-MM-DD.
type Hospedaje struct {
	DocTipo        string `json:"doc_tipo"` // catalogue 06: 7 passport, A national ID of another country…
	DocNumero      string `json:"doc_numero"`
	Nombre         string `json:"nombre"`
	PaisPasaporte  string `json:"pais_pasaporte"`
	PaisResidencia string `json:"pais_residencia"`
	IngresoPais    string `json:"ingreso_pais"`
	Ingreso        string `json:"ingreso"` // to the establishment
	Salida         string `json:"salida"`
	Dias           int    `json:"dias"`
}

type Item struct {
	Producto               string   `json:"producto,omitempty"` // código del catálogo
	Unidad                 string   `json:"unidad"`             // NIU bienes, ZZ servicios…
	CodigoSunat            string   `json:"codigo_sunat,omitempty"`
	Descripcion            string   `json:"descripcion"`
	Cantidad               string   `json:"cantidad"`
	ValorUnitario          string   `json:"valor_unitario"` // sin IGV
	Descuento              string   `json:"descuento,omitempty"`
	TipoIGV                int      `json:"tipo_igv,omitempty"`  // catálogo 07 en la numeración de NUBEFACT
	TipoIVAP               int      `json:"tipo_ivap,omitempty"` // 17 gravado, 101 gratuito (en lugar de tipo_igv)
	TipoISC                int      `json:"tipo_isc,omitempty"`
	ISC                    string   `json:"isc,omitempty"`
	ImpuestoBolsas         string   `json:"impuesto_bolsas,omitempty"`
	AnticipoRegularizacion bool     `json:"anticipo_regularizacion,omitempty"`
	AnticipoSerie          string   `json:"anticipo_serie,omitempty"`
	AnticipoNumero         int      `json:"anticipo_numero,omitempty"`
	CuentaVentas           string   `json:"cuenta_ventas,omitempty"`
	Series                 []string `json:"series,omitempty"` // serial numbers of a good kept by unit
	// internal, never sent: where a stocked good leaves from (empty: the
	// inventory setup's warehouse), the point-of-sale area and the cost
	// centre of the sales line
	Almacen     string `json:"almacen,omitempty"`
	Area        string `json:"area,omitempty"`
	CentroCosto string `json:"centro_costo,omitempty"`

	// computed
	PrecioUnitario string `json:"precio_unitario"`
	Subtotal       string `json:"subtotal"`
	IGV            string `json:"igv"`
	Total          string `json:"total"`
}

type Cuota struct {
	Fecha   string `json:"fecha"` // YYYY-MM-DD
	Importe string `json:"importe"`
}

type Guia struct {
	Tipo        int    `json:"tipo"` // 1 remitente, 2 transportista
	SerieNumero string `json:"serie_numero"`
}

type Totales struct {
	Gravada            string `json:"gravada"`
	Exonerada          string `json:"exonerada"`
	Inafecta           string `json:"inafecta"`
	Gratuita           string `json:"gratuita"`
	IGV                string `json:"igv"`
	ISC                string `json:"isc"`
	Bolsas             string `json:"bolsas"`
	OtrosCargos        string `json:"otros_cargos"`
	Descuento          string `json:"descuento"`
	Anticipo           string `json:"anticipo"`
	Total              string `json:"total"`
	PercepcionBase     string `json:"percepcion_base,omitempty"`
	Percepcion         string `json:"percepcion,omitempty"`
	TotalConPercepcion string `json:"total_con_percepcion,omitempty"`
	RetencionBase      string `json:"retencion_base,omitempty"`
	Retencion          string `json:"retencion,omitempty"`
}

// Tax kinds of an item (NUBEFACT numbering of SUNAT catalogue 07).
const (
	IGVGravado     = 1
	IGVExonerado   = 8
	IGVInafecto    = 9
	IGVExportacion = 16
	IVAPGravado    = 17
	IVAPGratuito   = 101
)

// TiposIGV lists the item tax kinds for the form.
var TiposIGV = []struct {
	Codigo int
	Nombre string
}{
	{1, "Gravado - operación onerosa"}, {2, "Gravado - retiro por premio"}, {3, "Gravado - retiro por donación"},
	{4, "Gravado - retiro"}, {5, "Gravado - retiro por publicidad"}, {6, "Gravado - bonificaciones"},
	{7, "Gravado - retiro por entrega a trabajadores"}, {8, "Exonerado - operación onerosa"},
	{9, "Inafecto - operación onerosa"}, {10, "Inafecto - retiro por bonificación"}, {11, "Inafecto - retiro"},
	{12, "Inafecto - retiro por muestras médicas"}, {13, "Inafecto - retiro por convenio colectivo"},
	{14, "Inafecto - retiro por premio"}, {15, "Inafecto - retiro por publicidad"}, {16, "Exportación"},
	{17, "Exonerado - transferencia gratuita"}, {20, "Inafecto - transferencia gratuita"},
}

// EsGratuito tells whether an item is a free transfer (no sale amount).
func EsGratuito(it Item) bool {
	if it.TipoIVAP != 0 {
		return it.TipoIVAP == IVAPGratuito
	}
	t := it.TipoIGV
	return (t >= 2 && t <= 7) || (t >= 10 && t <= 15) || t == 17 || t == 20
}

var tasaPercepcion = map[int]string{1: "2", 2: "1", 3: "0.5"}
var tasaRetencion = map[int]string{1: "3", 2: "6"}

// Calcular computes item and voucher totals. Input amounts are validated;
// the computed fields are overwritten.
func Calcular(c *Comprobante) error {
	var errs Errores
	if c.PorcentajeIGV == "" {
		c.PorcentajeIGV = "18.00"
	}
	igvPct, err := parse(c.PorcentajeIGV)
	if err != nil {
		return Errores{"porcentaje de IGV inválido"}
	}
	igvPct = quo(igvPct, big.NewRat(100, 1))
	ivapPct := big.NewRat(4, 100)
	zero := new(big.Rat)

	gravadaIGV, gravadaIVAP := new(big.Rat), new(big.Rat)
	exonerada, inafecta, gratuita, isc, bolsas, descItems, anticipo := new(big.Rat), new(big.Rat), new(big.Rat), new(big.Rat), new(big.Rat), new(big.Rat), new(big.Rat)

	if len(c.Items) == 0 {
		errs = append(errs, "agregue al menos un ítem")
	}
	for i := range c.Items {
		it := &c.Items[i]
		n := i + 1
		num := func(campo, v string) *big.Rat {
			r, err := parse(v)
			if err != nil || r.Sign() < 0 {
				errs = append(errs, fmt.Sprintf("ítem %d: %s inválido", n, campo))
				return new(big.Rat)
			}
			return r
		}
		cant, vu := num("cantidad", it.Cantidad), num("valor unitario", it.ValorUnitario)
		desc, iscItem, bolsa := num("descuento", it.Descuento), num("ISC", it.ISC), num("impuesto a las bolsas", it.ImpuestoBolsas)
		if strings.TrimSpace(it.Descripcion) == "" {
			errs = append(errs, fmt.Sprintf("ítem %d: falta la descripción", n))
		}
		if cant.Sign() == 0 {
			errs = append(errs, fmt.Sprintf("ítem %d: la cantidad debe ser mayor que cero", n))
			continue
		}
		if it.TipoIGV == 0 && it.TipoIVAP == 0 {
			it.TipoIGV = IGVGravado
		}
		if it.Unidad == "" {
			it.Unidad = "NIU"
		}
		subtotal := round(sub(mul(cant, vu), desc), 2)
		if subtotal.Sign() < 0 {
			errs = append(errs, fmt.Sprintf("ítem %d: el descuento supera el valor", n))
		}
		var igv, total, precio *big.Rat
		switch {
		case EsGratuito(*it):
			igv, precio = zero, vu
			total = subtotal
			if bolsa.Sign() > 0 {
				total = bolsa
			}
			gratuita = add(gratuita, subtotal)
		case it.TipoIVAP == IVAPGravado:
			igv = round(mul(subtotal, ivapPct), 2)
			total = add(add(subtotal, igv), bolsa)
			precio = mul(vu, add(big.NewRat(1, 1), ivapPct))
			if it.AnticipoRegularizacion { // the advance already invoiced is deducted
				anticipo = add(anticipo, subtotal)
				gravadaIVAP = sub(gravadaIVAP, subtotal)
			} else {
				gravadaIVAP = add(gravadaIVAP, subtotal)
			}
		case it.TipoIGV >= 1 && it.TipoIGV <= 7:
			base := add(subtotal, iscItem)
			igv = round(mul(base, igvPct), 2)
			total = add(add(base, igv), bolsa)
			precio = quo(mul(add(mul(vu, cant), iscItem), add(big.NewRat(1, 1), igvPct)), cant)
			isc = add(isc, iscItem)
			if it.AnticipoRegularizacion { // the advance already invoiced is deducted
				anticipo = add(anticipo, subtotal)
				gravadaIGV = sub(gravadaIGV, subtotal)
			} else {
				gravadaIGV = add(gravadaIGV, subtotal)
			}
		case it.TipoIGV == IGVExonerado:
			igv, precio, total = zero, vu, add(subtotal, bolsa)
			exonerada = add(exonerada, subtotal)
		case it.TipoIGV == IGVInafecto || it.TipoIGV == IGVExportacion:
			igv, precio, total = zero, vu, add(subtotal, bolsa)
			inafecta = add(inafecta, subtotal)
		default:
			errs = append(errs, fmt.Sprintf("ítem %d: tipo de IGV %d no admitido", n, it.TipoIGV))
			continue
		}
		descItems = add(descItems, desc)
		bolsas = add(bolsas, bolsa)
		it.Subtotal, it.IGV, it.Total = format(subtotal, 2), format(igv, 2), format(total, 2)
		it.PrecioUnitario = format(precio, 10)
		it.PrecioUnitario = strings.TrimRight(strings.TrimRight(it.PrecioUnitario, "0"), ".")
	}

	dg, err := parse(c.DescuentoGlobal)
	if err != nil || dg.Sign() < 0 {
		errs = append(errs, "descuento global inválido")
		dg = new(big.Rat)
	}
	otros, err := parse(c.TotalOtrosCargos)
	if err != nil || otros.Sign() < 0 {
		errs = append(errs, "otros cargos inválidos")
		otros = new(big.Rat)
	}
	gravadaIGV = sub(gravadaIGV, dg)
	if gravadaIGV.Sign() < 0 {
		errs = append(errs, "el descuento global supera el valor gravado")
	}
	if len(errs) > 0 {
		return errs
	}
	igv := add(round(mul(add(gravadaIGV, isc), igvPct), 2), round(mul(gravadaIVAP, ivapPct), 2))
	gravada := add(gravadaIGV, gravadaIVAP)
	total := add(add(add(add(add(add(gravada, exonerada), inafecta), igv), isc), bolsas), otros)

	t := Totales{
		Gravada: format(gravada, 2), Exonerada: format(exonerada, 2), Inafecta: format(inafecta, 2), Gratuita: format(gratuita, 2),
		IGV: format(igv, 2), ISC: format(isc, 2), Bolsas: format(bolsas, 2), OtrosCargos: format(otros, 2),
		Descuento: format(add(descItems, dg), 2), Anticipo: format(anticipo, 2), Total: format(total, 2),
	}
	if c.PercepcionTipo != 0 {
		tasa, ok := tasaPercepcion[c.PercepcionTipo]
		if !ok {
			return Errores{"tipo de percepción inválido"}
		}
		p := round(mul(total, pct(tasa)), 2)
		t.PercepcionBase, t.Percepcion, t.TotalConPercepcion = t.Total, format(p, 2), format(add(total, p), 2)
	}
	if c.RetencionTipo != 0 {
		tasa, ok := tasaRetencion[c.RetencionTipo]
		if !ok {
			return Errores{"tipo de retención inválido"}
		}
		t.RetencionBase, t.Retencion = t.Total, format(mul(total, pct(tasa)), 2)
	}
	if c.Detraccion && c.DetraccionTotal == "" && c.DetraccionPorcentaje != "" {
		d := mul(total, pct(c.DetraccionPorcentaje))
		if c.Moneda != "" && c.Moneda != "PEN" {
			tc, err := parse(c.TipoCambio)
			if err != nil || tc.Sign() <= 0 {
				return Errores{"indique el tipo de cambio para calcular la detracción en soles"}
			}
			d = mul(d, tc)
		}
		c.DetraccionTotal = format(d, 2) // SUNAT rounds the deposit to whole soles in practice; NUBEFACT accepts decimals
	}
	c.Totales = t
	return nil
}

// Errores lists every problem found in a voucher.
type Errores []string

func (e Errores) Error() string { return strings.Join(e, "; ") }

// Validar checks the voucher against the SUNAT rules NUBEFACT enforces,
// after Calcular.
func Validar(c *Comprobante) error {
	var errs Errores
	c.Serie = strings.ToUpper(strings.TrimSpace(c.Serie))
	if _, ok := NombreTipo[c.Tipo]; !ok {
		errs = append(errs, "tipo de comprobante inválido")
	}
	if len(c.Serie) != 4 {
		errs = append(errs, "la serie debe tener 4 caracteres")
	} else if !c.Contingencia {
		pref := c.Serie[:1]
		switch {
		case c.Tipo == Factura && pref != "F", c.Tipo == Boleta && pref != "B":
			errs = append(errs, "la serie de una factura empieza con F y la de una boleta con B")
		case (c.Tipo == NotaCredito || c.Tipo == NotaDebito) && pref != "F" && pref != "B":
			errs = append(errs, "la serie de una nota empieza con F (de factura) o B (de boleta)")
		}
	}
	emision, err := time.Parse("2006-01-02", c.FechaEmision)
	if err != nil {
		errs = append(errs, "fecha de emisión inválida")
	}
	if c.FechaVencimiento != "" {
		if v, err := time.Parse("2006-01-02", c.FechaVencimiento); err != nil || v.Before(emision) {
			errs = append(errs, "la fecha de vencimiento debe ser posterior a la emisión")
		}
	}
	switch c.Moneda {
	case "PEN":
	case "USD", "EUR", "GBP":
		if tc, err := parse(c.TipoCambio); err != nil || tc.Sign() <= 0 {
			errs = append(errs, "indique el tipo de cambio")
		}
	default:
		errs = append(errs, "moneda inválida")
	}
	if c.Operacion == 0 {
		c.Operacion = 1
	}
	c.ClienteNombre = strings.TrimSpace(c.ClienteNombre)
	c.ClienteDoc = strings.TrimSpace(c.ClienteDoc)
	if c.ClienteNombre == "" {
		errs = append(errs, "falta el nombre o razón social del cliente")
	}
	esFactura := c.Tipo == Factura || ((c.Tipo == NotaCredito || c.Tipo == NotaDebito) && strings.HasPrefix(c.Serie, "F"))
	exportacion := EsExportacion(c.Operacion) || c.Operacion == 29
	switch {
	case esFactura && !exportacion && c.ClienteTipoDoc != "6":
		errs = append(errs, "una factura requiere el RUC del cliente")
	case esFactura && c.ClienteDireccion == "" && !exportacion:
		errs = append(errs, "una factura requiere la dirección del cliente")
	case c.ClienteTipoDoc == "6" && !validRUC(c.ClienteDoc):
		errs = append(errs, "el RUC del cliente no es válido")
	case c.ClienteTipoDoc == "1" && (len(c.ClienteDoc) != 8 || strings.Trim(c.ClienteDoc, "0123456789") != ""):
		errs = append(errs, "el DNI del cliente debe tener 8 dígitos")
	case c.ClienteTipoDoc == "-" && c.Tipo == Boleta && c.Moneda == "PEN" && mustParse(c.Totales.Total).Cmp(big.NewRat(700, 1)) > 0:
		errs = append(errs, "una boleta de más de S/ 700 requiere el documento del cliente")
	case c.ClienteTipoDoc != "-" && c.ClienteDoc == "":
		errs = append(errs, "falta el número de documento del cliente")
	}
	if c.Tipo == NotaCredito || c.Tipo == NotaDebito {
		if c.RefTipo != Factura && c.RefTipo != Boleta || len(c.RefSerie) != 4 || c.RefNumero <= 0 {
			errs = append(errs, "indique el comprobante que modifica la nota (tipo, serie y número)")
		}
		if c.Tipo == NotaCredito && (c.TipoNotaCredito < 1 || c.TipoNotaCredito > 13) {
			errs = append(errs, "indique el tipo de nota de crédito")
		}
		if c.Tipo == NotaDebito && (c.TipoNotaDebito < 1 || c.TipoNotaDebito > 5) {
			errs = append(errs, "indique el tipo de nota de débito")
		}
	}
	if c.Operacion == OperacionHospedaje {
		errs = append(errs, validarHospedaje(c)...)
	}
	if c.Detraccion && (c.DetraccionTipo == 0 || c.DetraccionTotal == "") {
		errs = append(errs, "una operación con detracción requiere el tipo y el porcentaje o monto")
	}
	if len(c.Cuotas) > 0 {
		suma := new(big.Rat)
		for i, q := range c.Cuotas {
			v, err := parse(q.Importe)
			if err != nil || v.Sign() <= 0 {
				errs = append(errs, fmt.Sprintf("cuota %d: importe inválido", i+1))
				continue
			}
			if f, err := time.Parse("2006-01-02", q.Fecha); err != nil || !f.After(emision) {
				errs = append(errs, fmt.Sprintf("cuota %d: la fecha de pago debe ser posterior a la emisión", i+1))
			}
			suma = add(suma, v)
		}
		if suma.Cmp(mustParse(c.Totales.Total)) > 0 {
			errs = append(errs, "las cuotas suman más que el total del comprobante")
		}
	}
	if len(errs) > 0 {
		return errs
	}
	return nil
}

func validRUC(s string) bool {
	if len(s) != 11 || strings.Trim(s, "0123456789") != "" {
		return false
	}
	w := []int{5, 4, 3, 2, 7, 6, 5, 4, 3, 2}
	sum := 0
	for i, x := range w {
		sum += int(s[i]-'0') * x
	}
	d := 11 - sum%11
	if d == 10 {
		d = 0
	} else if d == 11 {
		d = 1
	}
	return int(s[10]-'0') == d
}

// validarHospedaje checks an exported lodging: the guest's data, a stay of
// at most 60 days and every line exported, with no advance deducted.
func validarHospedaje(c *Comprobante) Errores {
	var errs Errores
	h := c.Hospedaje
	if h == nil {
		return Errores{"la exportación de hospedaje requiere los datos del huésped no domiciliado"}
	}
	fecha := func(nombre, v string) time.Time {
		f, err := time.Parse("2006-01-02", v)
		if err != nil {
			errs = append(errs, "exportación de hospedaje: falta la "+nombre)
		}
		return f
	}
	if strings.TrimSpace(h.DocNumero) == "" || strings.TrimSpace(h.DocTipo) == "" || strings.TrimSpace(h.Nombre) == "" {
		errs = append(errs, "exportación de hospedaje: falta el documento o el nombre del huésped")
	}
	if h.DocTipo == "1" || h.DocTipo == "6" {
		errs = append(errs, "exportación de hospedaje: el huésped no domiciliado se identifica con pasaporte u otro documento extranjero")
	}
	if len(h.PaisResidencia) != 2 || strings.EqualFold(h.PaisResidencia, "PE") {
		errs = append(errs, "exportación de hospedaje: el país de residencia del huésped debe ser otro país (código de dos letras)")
	}
	// SUNAT (catalogue 51 and rule 3138): only a factura, with the country
	// that issued the guest's document
	if c.Tipo != Factura {
		errs = append(errs, "la exportación de hospedaje se emite en factura")
	}
	if len(h.PaisPasaporte) != 2 {
		errs = append(errs, "exportación de hospedaje: indique el país de emisión del pasaporte (código de dos letras)")
	}
	pais, ingreso, salida := fecha("fecha de ingreso al país", h.IngresoPais), fecha("fecha de ingreso al establecimiento", h.Ingreso),
		fecha("fecha de salida del establecimiento", h.Salida)
	switch {
	case len(errs) > 0:
	case ingreso.Before(pais):
		errs = append(errs, "exportación de hospedaje: el ingreso al establecimiento es anterior al ingreso al país")
	case salida.Before(ingreso):
		errs = append(errs, "exportación de hospedaje: la salida es anterior al ingreso")
	case h.Dias < 1 || h.Dias > 60:
		errs = append(errs, "exportación de hospedaje: solo es exportación una permanencia de 1 a 60 días")
	}
	for i, it := range c.Items {
		if it.TipoIGV != IGVExportacion || it.AnticipoRegularizacion {
			errs = append(errs, fmt.Sprintf("ítem %d: en la exportación de hospedaje todos los ítems son de exportación, sin anticipos", i+1))
		}
	}
	return errs
}

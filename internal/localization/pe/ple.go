package pe

import (
	"fmt"
	"strings"
	"time"

	"contabb/internal/money"
)

// Documento is one register entry as the electronic books need it.
type Documento struct {
	CUO              string // unique operation code: subdiario-voucher
	Correlativo      string // M + line sequence
	FechaEmision     time.Time
	FechaVenc        time.Time
	TipoComprobante  string // table 10
	Serie, Numero    string
	DocIdentidadTipo string
	DocIdentidad     string
	RazonSocial      string
	Columna          string // purchases: 1, 2 or 3
	Moneda           string // MN / US
	TipoCambio       money.Rate
	Exportacion      money.Amount
	Base, IGV        money.Amount
	NoGravado        money.Amount
	ISC, ICBPER      money.Amount
	Otros, Total     money.Amount
	RefFecha         time.Time
	RefTipo          string // table 10
	RefSerie         string
	RefNumero        string
	DetraccionNumero string
	DetraccionFecha  time.Time
	Anulado          bool
}

// Libro codes of the electronic books (SUNAT table 8).
const (
	LibroCompras        = "080100"
	LibroNoDomiciliados = "080200"
	LibroVentas         = "140100"
)

// FileName follows the PLE naming rule:
// LE + RUC + AAAA + MM + 00 + libro + 00 + operación(1) + contenido(1/0) + moneda(1 soles) + PLE(1).
func FileName(ruc string, anio, mes int, libro string, conInformacion bool) string {
	info := 0
	if conInformacion {
		info = 1
	}
	return fmt.Sprintf("LE%s%04d%02d00%s001%d11.txt", ruc, anio, mes, libro, info)
}

func fecha(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format("02/01/2006")
}

func importe(a money.Amount) string { return a.String() }

// tasa writes the exchange rate with three decimals, as PLE validates.
func tasa(r money.Rate) string {
	s := r.String() // six decimals
	return s[:len(s)-3]
}

// clean removes the field separator and line breaks from free text.
func clean(s string) string {
	s = strings.NewReplacer("|", " ", "\r", " ", "\n", " ").Replace(strings.TrimSpace(s))
	return s
}

// signed returns credit notes as negative amounts, whatever sign they were
// stored with.
func signed(d Documento, a money.Amount) money.Amount {
	if EsNotaCredito(d.TipoComprobante) && a > 0 {
		return -a
	}
	return a
}

func docIdentidad(d Documento) (string, string) {
	tipo, num := d.DocIdentidadTipo, clean(d.DocIdentidad)
	if tipo == "" {
		tipo = "0"
	}
	if num == "" {
		num = "-"
	}
	return tipo, num
}

func periodo(anio, mes int) string { return fmt.Sprintf("%04d%02d00", anio, mes) }

func join(fields []string) string { return strings.Join(fields, "|") + "|\r\n" }

// Ventas builds the sales register (format 14.1).
func Ventas(anio, mes int, docs []Documento) string {
	var b strings.Builder
	for _, d := range docs {
		tipoDoc, numDoc := docIdentidad(d)
		estado := "1"
		if d.Anulado || d.Total == 0 {
			estado = "2"
		}
		ref := func(s string) string {
			if d.RefNumero == "" {
				return ""
			}
			return s
		}
		b.WriteString(join([]string{
			periodo(anio, mes),                // 1 periodo
			clean(d.CUO),                      // 2 CUO
			d.Correlativo,                     // 3 correlativo del asiento
			fecha(d.FechaEmision),             // 4 fecha de emisión
			fecha(d.FechaVenc),                // 5 fecha de vencimiento o pago
			d.TipoComprobante,                 // 6 tipo de comprobante (tabla 10)
			clean(d.Serie),                    // 7 serie
			clean(d.Numero),                   // 8 número
			"",                                // 9 número final (resúmenes diarios)
			tipoDoc,                           // 10 tipo de documento de identidad
			numDoc,                            // 11 número de documento de identidad
			clean(d.RazonSocial),              // 12 razón social
			importe(signed(d, d.Exportacion)), // 13 valor facturado de exportación
			importe(signed(d, d.Base)),        // 14 base imponible gravada
			"0.00",                            // 15 descuento de la base imponible
			importe(signed(d, d.IGV)),         // 16 IGV
			"0.00",                            // 17 descuento del IGV
			"0.00",                            // 18 importe exonerado
			importe(signed(d, d.NoGravado)),   // 19 importe inafecto
			importe(signed(d, d.ISC)),         // 20 ISC
			"0.00",                            // 21 base imponible IVAP
			"0.00",                            // 22 IVAP
			importe(signed(d, d.ICBPER)),      // 23 ICBPER
			importe(signed(d, d.Otros)),       // 24 otros tributos
			importe(signed(d, d.Total)),       // 25 importe total
			Moneda(d.Moneda),                  // 26 moneda
			tasa(d.TipoCambio),                // 27 tipo de cambio
			ref(fecha(d.RefFecha)),            // 28 fecha del documento modificado
			ref(d.RefTipo),                    // 29 tipo del documento modificado
			ref(clean(d.RefSerie)),            // 30 serie del documento modificado
			clean(d.RefNumero),                // 31 número del documento modificado
			"",                                // 32 identificación del contrato
			"",                                // 33 error tipo 1
			"",                                // 34 indicador de medios de pago
			estado,                            // 35 estado
		}))
	}
	return b.String()
}

// estadoCompra applies the PLE 8.1 status: 1 issued in the period, 6 issued
// up to twelve months before, 7 older, 0 without tax credit.
func estadoCompra(d Documento, anio, mes int) string {
	if d.IGV == 0 {
		return "0"
	}
	months := (anio*12 + mes) - (d.FechaEmision.Year()*12 + int(d.FechaEmision.Month()))
	switch {
	case months <= 0:
		return "1"
	case months <= 12:
		return "6"
	}
	return "7"
}

// Compras builds the purchase register (format 8.1).
func Compras(anio, mes int, docs []Documento) string {
	var b strings.Builder
	for _, d := range docs {
		tipoDoc, numDoc := docIdentidad(d)
		cols := [3][2]money.Amount{}
		c := 0
		switch d.Columna {
		case "2":
			c = 1
		case "3":
			c = 2
		}
		cols[c] = [2]money.Amount{signed(d, d.Base), signed(d, d.IGV)}
		ref := func(s string) string {
			if d.RefNumero == "" {
				return ""
			}
			return s
		}
		b.WriteString(join([]string{
			periodo(anio, mes),              // 1 periodo
			clean(d.CUO),                    // 2 CUO
			d.Correlativo,                   // 3 correlativo
			fecha(d.FechaEmision),           // 4 fecha de emisión
			fecha(d.FechaVenc),              // 5 fecha de vencimiento o pago
			d.TipoComprobante,               // 6 tipo de comprobante
			clean(d.Serie),                  // 7 serie
			"",                              // 8 año de emisión de la DUA o DSI
			clean(d.Numero),                 // 9 número
			"",                              // 10 importe total de operaciones diarias sin crédito fiscal
			tipoDoc,                         // 11 tipo de documento del proveedor
			numDoc,                          // 12 número de documento del proveedor
			clean(d.RazonSocial),            // 13 razón social
			importe(cols[0][0]),             // 14 base gravada destinada a operaciones gravadas
			importe(cols[0][1]),             // 15 IGV
			importe(cols[1][0]),             // 16 base gravada destinada a operaciones gravadas y no gravadas
			importe(cols[1][1]),             // 17 IGV
			importe(cols[2][0]),             // 18 base gravada destinada a operaciones no gravadas
			importe(cols[2][1]),             // 19 IGV
			importe(signed(d, d.NoGravado)), // 20 adquisiciones no gravadas
			importe(signed(d, d.ISC)),       // 21 ISC
			importe(signed(d, d.ICBPER)),    // 22 ICBPER
			importe(signed(d, d.Otros)),     // 23 otros tributos
			importe(signed(d, d.Total)),     // 24 importe total
			Moneda(d.Moneda),                // 25 moneda
			tasa(d.TipoCambio),              // 26 tipo de cambio
			ref(fecha(d.RefFecha)),          // 27 fecha del documento modificado
			ref(d.RefTipo),                  // 28 tipo del documento modificado
			ref(clean(d.RefSerie)),          // 29 serie del documento modificado
			"",                              // 30 código de la dependencia aduanera
			clean(d.RefNumero),              // 31 número del documento modificado
			fecha(d.DetraccionFecha),        // 32 fecha de la constancia de detracción
			clean(d.DetraccionNumero),       // 33 número de la constancia de detracción
			"",                              // 34 marca de retención
			"",                              // 35 clasificación de bienes y servicios
			"",                              // 36 identificación del contrato
			"", "", "", "",                  // 37-40 errores tipo 1 a 4
			"",                         // 41 indicador de medios de pago
			estadoCompra(d, anio, mes), // 42 estado
		}))
	}
	return b.String()
}

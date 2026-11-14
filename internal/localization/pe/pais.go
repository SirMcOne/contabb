package pe

import (
	_ "embed"

	L "contabb/internal/localization"
)

func init() { L.Registrar(Peru{}) }

// Peru implements localization.Pais with the PCGE and SUNAT rules.
type Peru struct{}

func (Peru) Codigo() string { return "PE" }
func (Peru) Nombre() string { return "Perú" }
func (Peru) Moneda() string { return "PEN" }

func (Peru) IDFiscalValido(numero string) bool          { return ValidRUC(numero) }
func (Peru) TipoIDFiscal(numero string) string          { return DocIdentidadTipo(numero) }
func (Peru) DocIdentidadValido(numero string) bool      { return DocIdentidadTipo(numero) != "0" }
func (Peru) TipoComprobante(codigoFiscal string) string { return TipoComprobante(codigoFiscal) }

// ClasificarBalance follows the PCGE worksheet. Account 79 (cargas
// imputables) only mirrors the class 9 destinations, so it stays out of
// both result columns; class 8 holds closing balances computed from 6 and
// 7 and is left out too, to avoid counting results twice.
func (Peru) ClasificarBalance(cuenta string) L.Columnas {
	c := cuenta
	if len(c) == 1 {
		c += "0"
	}
	switch {
	case c[0] >= '1' && c[0] <= '5':
		return L.Columnas{Inventario: true}
	case c[0] == '6':
		// 69 costo de ventas also belongs to the function view
		return L.Columnas{Naturaleza: true, Funcion: c[:2] == "69"}
	case c[0] == '7' && c[:2] != "79":
		return L.Columnas{Naturaleza: true, Funcion: true}
	case c[0] == '9':
		return L.Columnas{Funcion: true}
	}
	return L.Columnas{}
}

func (Peru) EsDestino(cuenta string) bool { return cuenta != "" && cuenta[0] == '9' }

func (Peru) Registro() L.ReglasRegistro {
	return L.ReglasRegistro{
		CuentasPorPagar:  []string{"42", "43", "46"},
		CuentasPorCobrar: []string{"12", "13", "16"},
		CuentaImpuesto:   "4011", // IGV - cuenta propia
		TasaImpuesto:     180_000,
		TipoDocIDFiscal:  "6",
		// PCGE: 776 diferencia de cambio (ingresos financieros), 676 (gastos financieros)
		DifCambioGanancia: "776101",
		DifCambioPerdida:  "676101",
	}
}

func (Peru) Semilla() ([]L.FilaTabla, []L.CuentaSemilla) { return semillaTablas, semillaCuentas }

// planPCGE is the full chart of accounts (PCGE, 6-digit detail accounts
// with their annex, document and cost-centre rules and the 6x -> 9x / 79
// destinations); planIntermedio follows the official PCGE down to its
// 5-digit sub-divisionary accounts, without destinations.
var (
	//go:embed plan_pcge.csv
	planPCGE []byte
	//go:embed plan_pcge_intermedio.csv
	planIntermedio []byte
)

func (Peru) Planes() []L.PlanCuentas {
	return []L.PlanCuentas{
		{Clave: "intermedio", Nombre: "Intermedio PCGE (1 765 cuentas, hasta 5 dígitos)", CSV: planIntermedio},
		{Clave: "completo", Nombre: "Completo PCGE (2 439 cuentas, con destinos y reglas)", CSV: planPCGE},
	}
}

var semillaTablas = []L.FilaTabla{
	fila(L.TablaSubdiarios, "00", "APERTURA", ""),
	fila(L.TablaSubdiarios, "01", "REGISTRO DE COMPRAS", ""),
	fila(L.TablaSubdiarios, "02", "REGISTRO DE VENTAS", ""),
	fila(L.TablaSubdiarios, "03", "CAJA Y BANCOS", ""),
	fila(L.TablaSubdiarios, "04", "OPERACIONES DIVERSAS", ""),
	fila(L.TablaMonedas, "MN", "SOLES", ""),
	fila(L.TablaMonedas, "US", "DOLARES AMERICANOS", ""),
	fila(L.TablaCentrosCosto, "100", "ADMINISTRACION", ""),
	fila(L.TablaCentrosCosto, "200", "VENTAS", ""),
	fila(L.TablaTiposDocumento, "FT", "FACTURA", "01"),
	fila(L.TablaTiposDocumento, "RH", "RECIBO POR HONORARIOS", "02"),
	fila(L.TablaTiposDocumento, "BV", "BOLETA DE VENTA", "03"),
	fila(L.TablaTiposDocumento, "NC", "NOTA DE CREDITO", "07"),
	fila(L.TablaTiposDocumento, "ND", "NOTA DE DEBITO", "08"),
	fila(L.TablaTiposDocumento, "TK", "TICKET", "12"),
	fila(L.TablaTiposDocumento, "LE", "LETRA DE CAMBIO", ""),
	fila(L.TablaTiposDocumento, "OT", "OTROS", "00"),
	fila(L.TablaTiposAnexo, "C", "CLIENTES", ""),
	fila(L.TablaTiposAnexo, "P", "PROVEEDORES", ""),
	fila(L.TablaTiposAnexo, "T", "TRABAJADORES", ""),
	fila(L.TablaTiposAnexo, "0", "CTAS CTES BANCOS", ""),
	fila(L.TablaTiposAnexo, "A", "ACCIONISTAS", ""),
	fila(L.TablaTiposAnexo, "B", "ENTIDAD FINANCIERA", ""),
	fila(L.TablaTiposAnexo, "F", "FONDOS FIJOS", ""),
	fila(L.TablaTiposAnexo, "H", "HONORARIOS", ""),
	fila(L.TablaTiposAnexo, "N", "CONCEPTOS PATRIMONIALES", ""),
	fila(L.TablaTiposAnexo, "V", "VARIOS", ""),
	fila(L.TablaTiposCuenta, "A", "ACTIVO", ""),
	fila(L.TablaTiposCuenta, "P", "PASIVO Y PATRIMONIO", ""),
	fila(L.TablaTiposCuenta, "G", "RESULTADOS", ""),
	fila(L.TablaTiposCuenta, "O", "ORDEN", ""),
	fila(L.TablaTiposCuenta, "X", "TITULO", ""),
	fila(L.TablaNivelesSaldo, "1", "CUENTA", ""),
	fila(L.TablaNivelesSaldo, "2", "CUENTA Y ANEXO", ""),
	fila(L.TablaNivelesSaldo, "3", "CUENTA, ANEXO Y DOCUMENTO", ""),
	fila(L.TablaTiposConversion, L.ConvVenta, "VENTA", ""),
	fila(L.TablaTiposConversion, L.ConvCompra, "COMPRA", ""),
	fila(L.TablaTiposConversion, L.ConvEspecial, "CAMBIO ESPECIAL", ""),
	fila(L.TablaTiposConversion, L.ConvFecha, "DE ACUERDO A FECHA", ""),
}

// semillaCuentas is a short PCGE chart to start recording vouchers; the
// company completes it from the accounts screen or by importing a file.
var semillaCuentas = []L.CuentaSemilla{
	cuenta("10", "EFECTIVO Y EQUIVALENTES DE EFECTIVO", "X", "1", "", false),
	cuenta("1011", "CAJA", "A", "1", "", true),
	cuenta("1041", "CUENTAS CORRIENTES OPERATIVAS", "A", "1", "", true),
	cuenta("12", "CUENTAS POR COBRAR COMERCIALES - TERCEROS", "X", "1", "", false),
	cuenta("1212", "FACTURAS, BOLETAS Y OTROS EMITIDOS EN CARTERA", "A", "3", "C", true),
	cuenta("40", "TRIBUTOS POR PAGAR", "X", "1", "", false),
	cuenta("4011", "IGV - CUENTA PROPIA", "P", "1", "", true),
	cuenta("4017", "IMPUESTO A LA RENTA", "P", "1", "", true),
	cuenta("42", "CUENTAS POR PAGAR COMERCIALES - TERCEROS", "X", "1", "", false),
	cuenta("4212", "FACTURAS, BOLETAS Y OTROS EMITIDOS", "P", "3", "P", true),
	cuenta("50", "CAPITAL", "X", "1", "", false),
	cuenta("5011", "ACCIONES", "P", "1", "", true),
	cuenta("59", "RESULTADOS ACUMULADOS", "X", "1", "", false),
	cuenta("5911", "UTILIDADES ACUMULADAS", "P", "1", "", true),
	cuenta("60", "COMPRAS", "X", "1", "", false),
	cuenta("6011", "MERCADERIAS", "G", "1", "", true),
	cuenta("63", "GASTOS DE SERVICIOS PRESTADOS POR TERCEROS", "X", "1", "", false),
	cuenta("6361", "ENERGIA ELECTRICA", "G", "1", "", true),
	cuenta("6365", "INTERNET Y TELEFONIA", "G", "1", "", true),
	cuenta("70", "VENTAS", "X", "1", "", false),
	cuenta("7011", "MERCADERIAS", "G", "1", "", true),
	cuenta("7032", "PRESTACION DE SERVICIOS", "G", "1", "", true),
}

func fila(tabla, clave, descripcion, fiscal string) L.FilaTabla {
	return L.FilaTabla{Tabla: tabla, Clave: clave, Descripcion: descripcion, CodigoFiscal: fiscal}
}

func cuenta(codigo, descripcion, tipo, nivel, anexo string, imputable bool) L.CuentaSemilla {
	return L.CuentaSemilla{Codigo: codigo, Descripcion: descripcion, Tipo: tipo, Nivel: nivel, Anexo: anexo, Imputable: imputable}
}

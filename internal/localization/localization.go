// Package localization separates country rules from the accounting core.
// The core (contab) posts double-entry vouchers and builds the journal,
// ledger and trial balance; each country package implements Pais with its
// chart-of-accounts conventions, tax identifiers and starting data, and
// registers itself with Registrar.
package localization

import (
	"fmt"
	"sort"
	"sync"

	"contabb/internal/money"
)

// Names of the general tables (tablas_generales.tabla) the core relies on.
const (
	TablaIndice          = "tablas" // describes the other tables
	TablaSubdiarios      = "subdiarios"
	TablaMonedas         = "monedas"
	TablaCentrosCosto    = "centros_costo"
	TablaTiposDocumento  = "tipos_documento"
	TablaTiposAnexo      = "tipos_anexo"
	TablaTiposCuenta     = "tipos_cuenta"
	TablaNivelesSaldo    = "niveles_saldo"
	TablaTiposConversion = "tipos_conversion"
)

// Exchange-rate conversion of a voucher (comprobantes.tipo_conversion).
const (
	ConvVenta    = "venta"    // daily selling rate
	ConvCompra   = "compra"   // daily buying rate
	ConvEspecial = "especial" // rate typed by the user
	ConvFecha    = "fecha"    // rate of a given date, typed by the user
)

// Columnas tells which worksheet columns of the trial balance an account
// feeds: inventory (assets / liabilities), results by nature and results
// by function.
type Columnas struct {
	Inventario, Naturaleza, Funcion bool
}

// ReglasRegistro describes how a purchase or sales voucher becomes a
// document of the purchase/sales register.
type ReglasRegistro struct {
	CuentasPorPagar  []string   // account prefixes holding the supplier document
	CuentasPorCobrar []string   // account prefixes holding the customer document
	CuentaImpuesto   string     // prefix of the sales tax (VAT) account
	TasaImpuesto     money.Rate // sales tax rate, in millionths (0.18 = 180_000)
	TipoDocIDFiscal  string     // identity-document type that holds a tax ID ("6" RUC in Peru)
	// the accounts of the realized exchange difference, gain and loss, when
	// the company sets none
	DifCambioGanancia, DifCambioPerdida string
}

// FilaTabla is a row of a general table.
type FilaTabla struct{ Tabla, Clave, Descripcion, CodigoFiscal string }

// CuentaSemilla is an account of the starting chart of accounts.
type CuentaSemilla struct {
	Codigo, Descripcion string
	Tipo, Nivel, Anexo  string
	Imputable           bool
}

// PlanCuentas is a chart of accounts a country ships, offered instead of
// the short starting one when a company is created. CSV is in contabb's
// import format.
type PlanCuentas struct {
	Clave, Nombre string
	CSV           []byte
}

// ConPlanes is a country that ships charts of accounts, smallest first.
type ConPlanes interface {
	Planes() []PlanCuentas
}

// Pais is the set of rules of one country.
type Pais interface {
	Codigo() string // ISO 3166 alpha-2, e.g. "PE"
	Nombre() string
	Moneda() string // ISO 4217 code of the national currency

	// IDFiscalValido checks a taxpayer number (RUC, RFC…).
	IDFiscalValido(numero string) bool
	// DocIdentidadValido accepts any identity number usable for a
	// customer or supplier (RUC or DNI in Peru).
	DocIdentidadValido(numero string) bool
	// TipoIDFiscal returns the identity-document type code the tax
	// authority expects for a number ("6" RUC, "1" DNI, "0" other in Peru).
	TipoIDFiscal(numero string) string
	// TipoComprobante normalises the stored fiscal code of a document type.
	TipoComprobante(codigoFiscal string) string

	// ClasificarBalance places an account in the worksheet columns.
	ClasificarBalance(cuenta string) Columnas
	// EsDestino reports whether an account is an analytic cost destination
	// (class 9 in Peru); posting any enables the function columns.
	EsDestino(cuenta string) bool

	Registro() ReglasRegistro

	// Semilla returns the starting tables and chart of a new company.
	Semilla() ([]FilaTabla, []CuentaSemilla)
}

// Defecto is the country of companies that do not say otherwise.
const Defecto = "PE"

var (
	mu     sync.RWMutex
	paises = map[string]Pais{}
)

// Registrar makes a country available; country packages call it in init.
func Registrar(p Pais) {
	mu.Lock()
	defer mu.Unlock()
	paises[p.Codigo()] = p
}

// Obtener returns the rules of a country.
func Obtener(codigo string) (Pais, error) {
	if codigo == "" {
		codigo = Defecto
	}
	mu.RLock()
	defer mu.RUnlock()
	p, ok := paises[codigo]
	if !ok {
		return nil, fmt.Errorf("país %q sin localización", codigo)
	}
	return p, nil
}

// Disponibles lists the registered countries by code.
func Disponibles() []Pais {
	mu.RLock()
	defer mu.RUnlock()
	out := make([]Pais, 0, len(paises))
	for _, p := range paises {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Codigo() < out[j].Codigo() })
	return out
}

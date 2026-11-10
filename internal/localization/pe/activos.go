package pe

import (
	"fmt"
	"strings"
	"time"

	"contabb/internal/money"
)

// LibroActivosFijos is format 7.1, Registro de Activos Fijos - detalle de
// los activos fijos revaluados y no revaluados (annual).
const LibroActivosFijos = "070100"

// TasaRenta is the corporate income tax rate (third category), used to
// measure deferred tax under NIC 12.
const TasaRenta = 2950 // 29.50 %, in hundredths of a percent

// ClaseTributaria is a depreciation class of art. 22 RLIR (or art. 39 LIR
// for buildings) with its maximum annual rate.
type ClaseTributaria struct {
	Codigo      string
	Descripcion string
	TasaMaxima  money.Amount // percent with two decimals: 2000 = 20.00 %
}

// ClasesTributarias lists the maximum depreciation rates.
var ClasesTributarias = []ClaseTributaria{
	{"edificios", "Edificios y construcciones (art. 39 LIR)", 500},
	{"ganado", "Ganado de trabajo y reproducción; redes de pesca", 2500},
	{"vehiculos", "Vehículos de transporte terrestre (excepto ferrocarriles); hornos en general", 2000},
	{"maquinaria_mineria", "Maquinaria y equipo de las actividades minera, petrolera y de construcción", 2000},
	{"computo", "Equipos de procesamiento de datos", 2500},
	{"maquinaria", "Maquinaria y equipo adquiridos a partir del 1.1.1991", 1000},
	{"otros", "Otros bienes del activo fijo", 1000},
	{"terrenos", "Terrenos (no se deprecian)", 0},
}

// Clase returns the class with codigo.
func Clase(codigo string) (ClaseTributaria, bool) {
	for _, c := range ClasesTributarias {
		if c.Codigo == codigo {
			return c, true
		}
	}
	return ClaseTributaria{}, false
}

// Natures of a fixed asset and the PCGE accounts they live in.
const (
	Tangible   = "tangible"   // 33 propiedad, planta y equipo (32 leasing)
	Inversion  = "inversion"  // 31 propiedades de inversión
	Intangible = "intangible" // 34 intangibles
)

// Tax options for intangibles of limited duration (art. 44 g LIR).
const (
	IntangibleUnico  = "unico"  // whole cost deducted in one year
	IntangibleLineal = "lineal" // straight line over up to 10 years
)

// TasaMinimaIntangible is the lowest straight-line rate: up to ten years.
const TasaMinimaIntangible = money.Amount(1000)

// ValidarCuentasActivo checks the PCGE accounts of an asset or category.
// What is not depreciated (land, intangibles of indefinite life) needs no
// accumulated-depreciation (39) or expense (68) account; given, they are
// still checked.
func ValidarCuentasActivo(naturaleza, activo, depreciacion, gasto string, deprecia bool) []string {
	var errs []string
	prefijos := map[string][]string{Tangible: {"33", "32"}, Inversion: {"31"}, Intangible: {"34"}}[naturaleza]
	ok := false
	for _, p := range prefijos {
		ok = ok || strings.HasPrefix(activo, p)
	}
	if !ok {
		errs = append(errs, fmt.Sprintf("la cuenta del activo debe ser de la %s", strings.Join(prefijos, " o la ")))
	}
	if !deprecia && depreciacion == "" && gasto == "" {
		return errs
	}
	if !strings.HasPrefix(depreciacion, "39") {
		errs = append(errs, "la cuenta de depreciación o amortización acumulada debe ser de la 39")
	}
	if !strings.HasPrefix(gasto, "68") {
		errs = append(errs, "la cuenta de gasto debe ser de la 68")
	}
	return errs
}

// ActivoPLE is one asset of the 7.1 register for a year, in soles.
type ActivoPLE struct {
	CUO, Correlativo string
	Codigo           string
	Catalogo         string // table 13 (1 UNSPSC, 3 GTIN) or empty
	CodigoExistencia string
	Cuenta           string
	Estado           string // table 19
	Descripcion      string
	Marca, Modelo    string
	Serie            string
	SaldoInicial     money.Amount
	Adquisiciones    money.Amount
	Retiros          money.Amount // positive; written negative
	OtrosAjustes     money.Amount // transfers between accounts (reclassifications), signed
	FechaAdquisicion time.Time
	FechaInicioUso   time.Time
	Porcentaje       money.Amount // annual tax rate, two decimals
	DepAnterior      money.Amount // accumulated at the end of the previous year
	DepEjercicio     money.Amount
	DepRetiros       money.Amount // positive; written negative
	DepOtrosAjustes  money.Amount // depreciation carried by transfers, signed
}

// orGuion returns "-" for an empty value, as 7.1 asks for brand, model
// and serial number.
func orGuion(s string, n int) string {
	s = clean(s)
	if s == "" {
		return "-"
	}
	return recortar(s, n)
}

func recortar(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		r = r[:n]
	}
	return string(r)
}

// ActivosFijos writes format 7.1 for a year (fields 1 to 37 of SUNAT's
// structure, R.S. 315-2018 with fields 6 and 7 as R.S. 278-2019). contabb
// records no revaluations, improvements or inflation adjustments, so those
// fields are zero, the asset type is 1 and the method straight line;
// reclassifications between accounts go to the other adjustments (fields
// 19 and 32).
func ActivosFijos(anio int, activos []ActivoPLE) string {
	var b strings.Builder
	cero := importe(0)
	for _, a := range activos {
		correlativo := a.Correlativo
		if correlativo == "" {
			correlativo = "M1"
		}
		f := []string{
			fmt.Sprintf("%04d0000", anio), // 1
			recortar(clean(a.CUO), 40),    // 2
			correlativo,                   // 3
			"9",                           // 4 own catalogue (table 13: otros)
			recortar(clean(a.Codigo), 24), // 5
			a.Catalogo,                    // 6
			"",                            // 7
			"1",                           // 8 table 18: not revalued
			a.Cuenta,                      // 9
			a.Estado,                      // 10
			recortar(clean(a.Descripcion), 40),
			orGuion(a.Marca, 20),
			orGuion(a.Modelo, 20),
			orGuion(a.Serie, 30),
			importe(a.SaldoInicial),  // 15
			importe(a.Adquisiciones), // 16
			cero,                     // 17 improvements
			importe(-a.Retiros),      // 18
			importe(a.OtrosAjustes),  // 19
			cero, cero, cero, cero,   // 20 to 23
			fecha(a.FechaAdquisicion),  // 24
			fecha(a.FechaInicioUso),    // 25
			"1",                        // 26 table 20: straight line
			"-",                        // 27 no authorisation to change the method
			a.Porcentaje.String(),      // 28
			importe(a.DepAnterior),     // 29
			importe(a.DepEjercicio),    // 30
			importe(-a.DepRetiros),     // 31
			importe(a.DepOtrosAjustes), // 32
			cero, cero, cero, cero,     // 33 to 36
			"1", // 37
		}
		if a.Catalogo != "" {
			f[6] = recortar(clean(a.CodigoExistencia), 128)
		}
		if f[9] == "" {
			f[9] = "9"
		}
		b.WriteString(join(f))
	}
	return b.String()
}

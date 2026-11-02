package pe

import (
	"strings"
	"testing"
	"time"

	"contabb/internal/money"
)

func amt(s string) money.Amount { a, _ := money.ParseAmount(s); return a }
func day(s string) time.Time    { t, _ := time.Parse("2006-01-02", s); return t }

func TestFileName(t *testing.T) {
	if got := FileName("20101710913", 2025, 1, LibroVentas, true); got != "LE2010171091320250100140100001111.txt" {
		t.Errorf("FileName = %s", got)
	}
	if got := FileName("20101710913", 2025, 1, LibroNoDomiciliados, false); !strings.HasSuffix(got, "080200001011.txt") {
		t.Errorf("sin información = %s", got)
	}
}

func TestVentas(t *testing.T) {
	docs := []Documento{
		{CUO: "05-010001", Correlativo: "M0001", FechaEmision: day("2025-01-02"), TipoComprobante: "03", Serie: "B001", Numero: "15103",
			DocIdentidadTipo: "1", DocIdentidad: "40987858", RazonSocial: "HUAYCANE|HERRERA", Moneda: "MN", TipoCambio: 3_770_000,
			Base: amt("381.36"), IGV: amt("68.64"), Total: amt("450.00")},
		{CUO: "05-010002", Correlativo: "M0001", FechaEmision: day("2025-01-03"), TipoComprobante: "07", Serie: "F001", Numero: "9",
			DocIdentidadTipo: "6", DocIdentidad: "20101710913", Moneda: "MN", TipoCambio: 3_770_000,
			Base: amt("100.00"), IGV: amt("18.00"), Total: amt("118.00"), RefFecha: day("2024-12-20"), RefTipo: "01", RefSerie: "F001", RefNumero: "5"},
	}
	out := Ventas(2025, 1, docs)
	lines := strings.Split(strings.TrimSuffix(out, "\r\n"), "\r\n")
	if len(lines) != 2 {
		t.Fatalf("%d líneas", len(lines))
	}
	f := strings.Split(lines[0], "|")
	if len(f) != 36 { // 35 fields plus the trailing separator
		t.Fatalf("14.1 debe tener 35 campos, tiene %d", len(f)-1)
	}
	if f[0] != "20250100" || f[3] != "02/01/2025" || f[5] != "03" || f[11] != "HUAYCANE HERRERA" || f[13] != "381.36" ||
		f[24] != "450.00" || f[25] != "PEN" || f[26] != "3.770" || f[34] != "1" {
		t.Errorf("campos: %q", f)
	}
	nc := strings.Split(lines[1], "|")
	if nc[13] != "-100.00" || nc[24] != "-118.00" || nc[27] != "20/12/2024" || nc[30] != "5" {
		t.Errorf("nota de crédito: %q", nc)
	}
}

func TestCompras(t *testing.T) {
	d := Documento{CUO: "11-010001", Correlativo: "M0001", FechaEmision: day("2024-11-15"), TipoComprobante: "01", Serie: "FE01",
		Numero: "40121", DocIdentidadTipo: "6", DocIdentidad: "20331898008", RazonSocial: "LUZ DEL SUR", Columna: "1", Moneda: "MN",
		TipoCambio: 3_760_000, Base: amt("101.69"), IGV: amt("18.31"), Total: amt("120.00"),
		DetraccionNumero: "123", DetraccionFecha: day("2025-01-10")}
	f := strings.Split(strings.TrimSuffix(Compras(2025, 1, []Documento{d}), "\r\n"), "|")
	if len(f) != 43 {
		t.Fatalf("8.1 debe tener 42 campos, tiene %d", len(f)-1)
	}
	if f[13] != "101.69" || f[14] != "18.31" || f[15] != "0.00" || f[23] != "120.00" || f[31] != "10/01/2025" || f[32] != "123" {
		t.Errorf("campos: %q", f)
	}
	if f[41] != "6" {
		t.Errorf("estado de documento de periodo anterior = %s, esperado 6", f[41])
	}
	d.Columna = "3"
	f = strings.Split(Compras(2025, 1, []Documento{d}), "|")
	if f[13] != "0.00" || f[17] != "101.69" || f[18] != "18.31" {
		t.Errorf("columna 3: %q", f[13:19])
	}
}

const propuestaRVIE = "RUC|Apellidos y Nombres o Razón social|Periodo|CAR SUNAT|Fecha de emisión|Fecha Vcto/Pago|Tipo CP/Doc.|Serie del CDP|" +
	"Nro CP o Doc. Nro Inicial (Rango)|Nro Final (Rango)|Tipo Doc Identidad|Nro Doc Identidad|Apellidos Nombres/ Razón  Social|" +
	"Valor Facturado Exportación|BI Gravada|Dscto BI|IGV / IPM|Dscto IGV / IPM|Mto Exonerado|Mto Inafecto|ISC|BI Grav IVAP|IVAP|ICBPER|" +
	"Otros Tributos|Total CP|Moneda|Tipo Cambio|Fecha Emisión Doc Modificado|Tipo CP Modificado|Serie CP Modificado|Nro CP Modificado\n" +
	"20101710913|INMUEBLES SAN DIEGO S A|202501|X|02/01/2025||03|B001|0015103||1|40987858|HUAYCANE HERRERA IVONNE|0.00|381.36|0.00|68.64|0.00|0.00|0.00|0.00|0.00|0.00|0.00|0.00|450.00|PEN|1.000||||\n" +
	"20101710913|INMUEBLES SAN DIEGO S A|202501|X|02/01/2025||03|B001|15104||1|07296969|GUERE|0.00|254.24|0.00|45.76|0.00|0.00|0.00|0.00|0.00|0.00|0.00|0.00|300.50|PEN|1.000||||\n" +
	"20101710913|INMUEBLES SAN DIEGO S A|202501|X|03/01/2025||01|F001|77||6|20331898008|LUZ DEL SUR|0.00|10.00|0.00|1.80|0.00|0.00|0.00|0.00|0.00|0.00|0.00|0.00|11.80|PEN|1.000||||\n"

func TestParseAndCompare(t *testing.T) {
	docs, err := ParsePropuesta([]byte(propuestaRVIE))
	if err != nil {
		t.Fatal(err)
	}
	if len(docs) != 3 || docs[0].Numero != "0015103" || docs[0].RazonSocial != "HUAYCANE HERRERA IVONNE" || docs[0].Total != amt("450.00") ||
		docs[0].IGV != amt("68.64") || docs[0].Base != amt("381.36") {
		t.Fatalf("parse: %+v", docs[0])
	}
	mine := []Documento{
		{TipoComprobante: "03", Serie: "B001", Numero: "15103", Total: amt("450.00"), IGV: amt("68.64")},
		{TipoComprobante: "03", Serie: "B001", Numero: "15104", Total: amt("300.00"), IGV: amt("45.76")},
		{TipoComprobante: "03", Serie: "B001", Numero: "15105", Total: amt("10.00")},
	}
	c := Comparar(docs, mine, false)
	if c.Coinciden != 1 {
		t.Errorf("coinciden %d", c.Coinciden)
	}
	kinds := map[string]int{}
	for _, d := range c.Diferencias {
		kinds[d.Tipo]++
	}
	if kinds["importe"] != 1 || kinds["solo_sunat"] != 1 || kinds["solo_contabb"] != 1 {
		t.Errorf("diferencias: %+v", c.Diferencias)
	}
	if _, err := ParsePropuesta([]byte("a|b|c\n1|2|3\n")); err == nil {
		t.Error("una cabecera desconocida debe fallar")
	}
}

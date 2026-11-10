package pe

import (
	"strings"
	"testing"
)

func TestActivosFijos(t *testing.T) {
	a := ActivoPLE{CUO: "21-120001", Correlativo: "M0002", Codigo: "AF-0001", Cuenta: "33611", Estado: "9",
		Descripcion: "LAPTOP|DELL LATITUDE 5440 CON DOCKING STATION Y MONITOR", Serie: "SN123",
		SaldoInicial: amt("3000.00"), Adquisiciones: amt("1200.50"), Retiros: amt("3000.00"),
		FechaAdquisicion: day("2024-03-15"), FechaInicioUso: day("2024-04-01"), Porcentaje: 2500,
		DepAnterior: amt("1312.50"), DepEjercicio: amt("875.10"), DepRetiros: amt("1937.50")}
	out := ActivosFijos(2025, []ActivoPLE{a})
	if !strings.HasSuffix(out, "|\r\n") || strings.Count(out, "\r\n") != 1 {
		t.Fatalf("línea mal terminada: %q", out)
	}
	f := strings.Split(strings.TrimSuffix(out, "\r\n"), "|")
	if len(f) != 38 { // 37 fields plus the trailing separator
		t.Fatalf("7.1 debe tener 37 campos, tiene %d", len(f)-1)
	}
	want := map[int]string{1: "20250000", 2: "21-120001", 3: "M0002", 4: "9", 5: "AF-0001", 6: "", 7: "", 8: "1", 9: "33611",
		10: "9", 11: "LAPTOP DELL LATITUDE 5440 CON DOCKING ST", 12: "-", 13: "-", 14: "SN123", 15: "3000.00", 16: "1200.50",
		17: "0.00", 18: "-3000.00", 23: "0.00", 24: "15/03/2024", 25: "01/04/2024", 26: "1", 27: "-", 28: "25.00",
		29: "1312.50", 30: "875.10", 31: "-1937.50", 36: "0.00", 37: "1"}
	for n, v := range want {
		if f[n-1] != v {
			t.Errorf("campo %d = %q, se esperaba %q", n, f[n-1], v)
		}
	}
	if len([]rune(f[10])) > 40 {
		t.Error("descripción mayor a 40")
	}

	a.Catalogo, a.CodigoExistencia, a.Estado = "1", "43211503", ""
	f = strings.Split(ActivosFijos(2025, []ActivoPLE{a}), "|")
	if f[5] != "1" || f[6] != "43211503" || f[9] != "9" {
		t.Errorf("catálogo UNSPSC: %q %q, estado %q", f[5], f[6], f[9])
	}
	if FileName("20101710913", 2025, 0, LibroActivosFijos, true) != "LE2010171091320250000070100001111.txt" {
		t.Error("nombre del archivo 7.1")
	}
}

func TestValidarCuentasActivo(t *testing.T) {
	if errs := ValidarCuentasActivo(Tangible, "33611", "39132", "68142", true); len(errs) != 0 {
		t.Error(errs)
	}
	if errs := ValidarCuentasActivo(Intangible, "33611", "38", "65", true); len(errs) != 3 {
		t.Errorf("se esperaban 3 errores: %v", errs)
	}
	if errs := ValidarCuentasActivo(Tangible, "33111", "", "", false); len(errs) != 0 {
		t.Errorf("land without depreciation accounts: %v", errs)
	}
	if errs := ValidarCuentasActivo(Tangible, "33111", "", "", true); len(errs) != 2 {
		t.Errorf("a depreciable asset without its accounts: %v", errs)
	}
	if errs := ValidarCuentasActivo(Tangible, "33111", "38", "", false); len(errs) != 2 {
		t.Errorf("accounts given are still checked: %v", errs)
	}
	if errs := ValidarCuentasActivo(Inversion, "3121", "3911", "6811", true); len(errs) != 0 {
		t.Error(errs)
	}
}

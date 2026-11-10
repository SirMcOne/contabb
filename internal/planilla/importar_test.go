package planilla

import (
	"strings"
	"testing"

	"golang.org/x/text/encoding/charmap"

	"contabb/internal/contab"
)

func TestLectorCeldas(t *testing.T) {
	if c := columna(" Fecha de Nacimiento "); c != "fecha_de_nacimiento" {
		t.Errorf("header: %q", c)
	}
	l := &lector{m: map[string]string{"a": "2,800.50", "b": "2800,50", "c": "2.800,50", "d": "2800", "e": "3,5", "f": "1.94E+13",
		"g": "45962", "h": "5/1/2026", "s": "Sí", "n": "no"}}
	for k, want := range map[string]string{"a": "2800.50", "b": "2800.50", "c": "2800.50", "d": "2800.00", "e": "3.50"} {
		if got := l.monto(k, k).String(); got != want {
			t.Errorf("amount %s = %s, want %s", l.m[k], got, want)
		}
	}
	if l.cuenta("f"); len(l.errs) != 1 {
		t.Errorf("an account in scientific notation passed: %v", l.errs)
	}
	if d := l.fecha("g", "g"); d != day("2025-11-01") {
		t.Errorf("Excel serial date: %v", d)
	}
	if d := l.fecha("h", "h"); d != day("2026-01-05") {
		t.Errorf("short date: %v", d)
	}
	if !l.sino("s", false) || l.sino("n", true) || !l.sino("z", true) {
		t.Error("yes/no cells")
	}
	if c := l.codigo("x", 2, "21"); c != "21" {
		t.Errorf("default code: %q", c)
	}
	l.m["x"] = "1"
	if c := l.codigo("x", 2, ""); c != "01" {
		t.Errorf("leading zero: %q", c)
	}
}

func TestImportar(t *testing.T) {
	s, _, ctx, emp := setup(t)

	// the template, saved by Excel in Windows-1252 with a name that has Ñ
	plantilla := strings.TrimPrefix(string(PlantillaTrabajadores()), string(rune(0xFEFF)))
	plantilla = strings.Replace(plantilla, "EJEMPLO", "ÑAHUI", 1)
	plantilla = strings.Replace(plantilla, ";12345678;", ";2345678;", 1) // Excel dropped the leading zero
	ansi, _ := charmap.Windows1252.NewEncoder().String(plantilla)
	filas, err := contab.LeerFilas("trabajadores.csv", strings.NewReader(ansi))
	if err != nil {
		t.Fatal(err)
	}
	// a second row with errors: nothing is saved
	malo := append([]string(nil), filas[1]...)
	malo[1], malo[8] = "87654321", "X"
	n, malas, err := s.ImportarTrabajadores(ctx, emp, "PE", append(filas, malo))
	if err != nil || n != 0 || len(malas) != 1 || malas[0].Fila != 3 {
		t.Fatalf("file with an error: %d %+v %v", n, malas, err)
	}
	if list, _ := s.Trabajadores(ctx, emp, Filtro{Estado: "todos"}); len(list) != 0 {
		t.Fatalf("saved despite errors: %d", len(list))
	}
	n, malas, err = s.ImportarTrabajadores(ctx, emp, "PE", filas)
	if err != nil || n != 1 || len(malas) != 0 {
		t.Fatalf("import: %d %+v %v", n, malas, err)
	}
	list, _ := s.Trabajadores(ctx, emp, Filtro{})
	w := list[0]
	if w.NumeroDoc != "02345678" || w.ApPaterno != "ÑAHUI" || w.Sexo != "2" || w.Remuneracion != amt("2800") || !w.AsignacionFamiliar ||
		w.RegimenPensionario != "24" || w.CuentaFin != "8901" || w.FechaIngreso != day("2026-11-01") {
		t.Errorf("imported worker: %+v", w)
	}
	if _, malas, _ := s.ImportarTrabajadores(ctx, emp, "PE", filas); len(malas) != 1 || malas[0].Errores[0] != "ya está registrado" {
		t.Errorf("imported twice: %+v", malas)
	}

	// the month's time sheet: downloaded, filled in and imported back
	csv, err := s.TareoCSV(ctx, emp, 2026, 11)
	if err != nil {
		t.Fatal(err)
	}
	filas, _ = contab.LeerFilas("tareo.csv", strings.NewReader(string(csv)))
	if len(filas) != 2 || filas[1][0] != "02345678" {
		t.Fatalf("time sheet file: %v", filas)
	}
	filas[1][2], filas[1][10], filas[1][16] = "2", "3,5", "150"
	if n, malas, err := s.ImportarTareos(ctx, emp, 2026, 11, filas); err != nil || n != 1 || len(malas) != 0 {
		t.Fatalf("time sheet import: %d %+v %v", n, malas, err)
	}
	tareos, _ := s.Tareos(ctx, emp, 2026, 11)
	if td := tareos[0]; td.Faltas != 2 || td.Extra25 != amt("3.5") || td.Adelanto != amt("150") {
		t.Errorf("time sheet saved: %+v", td)
	}
	filas[1][0] = "99999999"
	if _, malas, _ := s.ImportarTareos(ctx, emp, 2026, 11, filas); len(malas) != 1 {
		t.Errorf("unknown worker accepted: %+v", malas)
	}
	filas[1][0], filas[1][2] = "2345678", "40"
	if _, _, err := s.ImportarTareos(ctx, emp, 2026, 11, filas); err == nil {
		t.Error("more absences than days accepted")
	}
}

package pe

import (
	"strings"
	"testing"
	"time"
)

func TestTRegistroArchivos(t *testing.T) {
	d := func(s string) time.Time { x, _ := time.Parse("2006-01-02", s); return x }
	tr := TRegTrabajador{Alta: true, TipoDoc: "01", NumeroDoc: "03300605", FechaNac: d("1970-12-12"), ApPaterno: "NOE", ApMaterno: "LIU",
		Nombres: "DANIEL", Sexo: "1", Nacionalidad: "9589", Telefono: "987654321", Correo: "dnoe@correo.pe",
		Direccion: TRegDireccion{ViaTipo: "02", ViaNombre: "LIMA", ViaNumero: "435", Ubigeo: "070101"}, RegimenLaboral: "01",
		SituacionEducativa: "11", Ocupacion: "239001", SCTRPension: "0", TipoContrato: "03", JornadaMaxima: true, Sindicalizado: true,
		Periodicidad: "1", Remuneracion: 430000, SituacionEspecial: "0", TipoPago: "2", Convenio: "0", Establecimiento: "0001",
		Banco: "002", Cuenta: "00221234567812123456",
		Periodos: []TRegPeriodo{{Tipo: "1", Inicio: d("2014-07-12")}, {Tipo: "2", Inicio: d("2014-07-12"), Valor: "21"},
			{Tipo: "3", Inicio: d("2014-07-12"), Valor: "00"}, {Tipo: "4", Inicio: d("2014-07-12"), Valor: "02"}}}
	files := TRegistroArchivos("20179316103", d("2026-11-10"), []TRegTrabajador{tr}, nil)
	want := map[string]int{".ide": 41, ".tra": 23, ".per": 9, ".est": 5, ".cta": 5}
	if len(files) != len(want) {
		t.Fatalf("files: %v", files)
	}
	for ext, n := range want {
		txt := string(files["RP_20179316103"+ext])
		if !strings.HasSuffix(txt, "|\r\n") {
			t.Errorf("%s: lines end with |CRLF: %q", ext, txt)
		}
		linea := strings.Split(txt, "\r\n")[0]
		if c := strings.Count(linea, "|"); c != n {
			t.Errorf("%s: %d fields, want %d: %q", ext, c, n, linea)
		}
	}
	if got := strings.Split(string(files["RP_20179316103.tra"]), "\r\n")[0]; got != "01|03300605||01|11|239001|0||0|03|0|1|0|1|1|4300.00|1|0|0|2||0||" {
		t.Errorf(".tra: %q", got)
	}
	if got := string(files["RP_20179316103.est"]); got != "01|03300605||20179316103|0001|\r\n" {
		t.Errorf(".est: %q", got)
	}
	if got := strings.Split(string(files["RP_20179316103.per"]), "\r\n")[3]; got != "01|03300605||1|4|12/07/2014||02||" {
		t.Errorf(".per: %q", got)
	}

	// a termination sends only its period
	tr.Alta, tr.Cesado = false, true
	tr.Periodos = []TRegPeriodo{{Tipo: "1", Inicio: d("2014-07-12"), Fin: d("2026-10-31"), Valor: "01"}}
	files = TRegistroArchivos("20179316103", d("2026-11-10"), []TRegTrabajador{tr}, nil)
	if len(files) != 1 || string(files["RP_20179316103.per"]) != "01|03300605||1|1|12/07/2014|31/10/2026|01||\r\n" {
		t.Errorf("termination: %q", files)
	}
}

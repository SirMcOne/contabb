package pe

import (
	"archive/zip"
	"bytes"
	"strings"
	"time"

	"golang.org/x/text/encoding/charmap"

	"contabb/internal/money"
)

// T-Registro bulk upload (Anexo 3 of the electronic payroll, SUNAT): one
// text file per structure, fields separated and ended by "|", one line per
// person. The PVS T-Registro validates them and packs the .zip uploaded in
// SOL > T-Registro > Carga masiva.

// TRegDireccion is an address of the structures 4 and 13.
type TRegDireccion struct {
	ViaTipo, ViaNombre, ViaNumero, Departamento, Interior, Manzana, Lote string
	Kilometro, Block, Etapa, ZonaTipo, ZonaNombre, Referencia, Ubigeo    string
}

func (d TRegDireccion) campos() []string {
	return []string{d.ViaTipo, d.ViaNombre, d.ViaNumero, d.Departamento, d.Interior, d.Manzana, d.Lote, d.Kilometro, d.Block, d.Etapa,
		d.ZonaTipo, d.ZonaNombre, d.Referencia, d.Ubigeo}
}

// TRegPeriodo is a line of structure 11: Tipo 1 (employment, Valor = end
// reason), 2 worker type, 3 health, 4 pension, 5 SCTR health.
type TRegPeriodo struct {
	Tipo        string
	Inicio, Fin time.Time
	Valor, EPS  string
}

// TRegTrabajador is what the upload needs of a worker. Alta sends the
// personal data, the workplace and every period; otherwise only the data
// and the periods given (changes).
type TRegTrabajador struct {
	Alta                                              bool
	TipoDoc, NumeroDoc, PaisEmisor                    string
	FechaNac                                          time.Time
	ApPaterno, ApMaterno, Nombres, Sexo, Nacionalidad string
	Telefono, Correo                                  string
	Direccion                                         TRegDireccion
	RegimenLaboral, SituacionEducativa, Ocupacion     string
	Discapacidad                                      bool
	CUSPP, SCTRPension, TipoContrato                  string
	JornadaAtipica, JornadaMaxima, HorarioNocturno    bool
	Sindicalizado                                     bool
	Periodicidad                                      string
	Remuneracion                                      money.Amount
	Cesado, QuintaExonerada                           bool
	SituacionEspecial, TipoPago, Categoria, Convenio  string
	Establecimiento, Banco, Cuenta                    string
	Periodos                                          []TRegPeriodo
}

// TRegDerechohabiente is a line of structure 13 (alta) or 24 (Baja set).
type TRegDerechohabiente struct {
	TitularTipoDoc, TitularNumero                string
	TipoDoc, NumeroDoc, PaisEmisor               string
	FechaNac                                     time.Time
	ApPaterno, ApMaterno, Nombres, Sexo, Vinculo string
	DocVinculoTipo, DocVinculoNum, MesConcepcion string
	Direccion                                    TRegDireccion // only for passports, foreigner cards and minors
	Telefono, Correo                             string
	Baja                                         time.Time
	MotivoBaja                                   string
}

func uno(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

func linea(campos ...string) string {
	for i, c := range campos {
		campos[i] = strings.ReplaceAll(c, "|", " ")
	}
	return strings.Join(campos, "|") + "|\r\n"
}

// TRegistroArchivos builds the upload files of an employer: RP_ruc.ide,
// .tra, .per, .est and .cta for workers, RD_ruc_fecha_ALTA.TXT and _BAJA.TXT
// for dependants. Files without lines are left out. Text is Windows-1252.
func TRegistroArchivos(ruc string, envio time.Time, trabajadores []TRegTrabajador, dhs []TRegDerechohabiente) map[string][]byte {
	var ide, tra, per, est, cta, alta, baja strings.Builder
	for _, t := range trabajadores {
		id := []string{t.TipoDoc, t.NumeroDoc, t.PaisEmisor}
		if !t.Cesado {
			// structure 4: personal data and address 1 (address 2 left empty)
			c := append(append([]string{}, id...), fecha(t.FechaNac), t.ApPaterno, t.ApMaterno, t.Nombres, t.Sexo, t.Nacionalidad,
				"", t.Telefono, t.Correo)
			c = append(c, t.Direccion.campos()...)
			c = append(c, make([]string, 15)...) // address 2 and the EsSalud centre indicator
			ide.WriteString(linea(c...))

			// structure 5: employment data
			categoria := t.Categoria
			tra.WriteString(linea(append(append([]string{}, id...), t.RegimenLaboral, t.SituacionEducativa, t.Ocupacion, uno(t.Discapacidad),
				t.CUSPP, t.SCTRPension, t.TipoContrato, uno(t.JornadaAtipica), uno(t.JornadaMaxima), uno(t.HorarioNocturno),
				uno(t.Sindicalizado), t.Periodicidad, t.Remuneracion.String(), "1", uno(t.QuintaExonerada), t.SituacionEspecial,
				t.TipoPago, categoria, t.Convenio, "")...))
			if t.Alta {
				est.WriteString(linea(append(append([]string{}, id...), ruc, t.Establecimiento)...))
			}
			if t.TipoPago == "2" && t.Cuenta != "" {
				cta.WriteString(linea(append(append([]string{}, id...), t.Banco, t.Cuenta)...))
			}
		}
		// structure 11: category 1 (worker)
		for _, p := range t.Periodos {
			per.WriteString(linea(append(append([]string{}, id...), "1", p.Tipo, fecha(p.Inicio), fecha(p.Fin), p.Valor, p.EPS)...))
		}
	}
	for _, d := range dhs {
		if !d.Baja.IsZero() {
			baja.WriteString(linea(d.TitularTipoDoc, d.TitularNumero, d.TipoDoc, d.NumeroDoc, d.PaisEmisor, fecha(d.FechaNac), d.ApPaterno,
				d.ApMaterno, d.Nombres, d.Vinculo, fecha(d.Baja), d.MotivoBaja))
			continue
		}
		c := []string{d.TitularTipoDoc, d.TitularNumero, d.TipoDoc, d.NumeroDoc, d.PaisEmisor, fecha(d.FechaNac), d.ApPaterno, d.ApMaterno,
			d.Nombres, d.Sexo, d.Vinculo, d.DocVinculoTipo, d.DocVinculoNum, d.MesConcepcion}
		c = append(c, d.Direccion.campos()...)
		c = append(c, make([]string, 15)...) // address 2 and the EsSalud centre indicator
		c = append(c, "", d.Telefono, d.Correo)
		alta.WriteString(linea(c...))
	}

	dia := envio.Format("02012006")
	out := map[string][]byte{}
	for nombre, b := range map[string]*strings.Builder{"RP_" + ruc + ".ide": &ide, "RP_" + ruc + ".tra": &tra, "RP_" + ruc + ".per": &per,
		"RP_" + ruc + ".est": &est, "RP_" + ruc + ".cta": &cta, "RD_" + ruc + "_" + dia + "_ALTA.TXT": &alta,
		"RD_" + ruc + "_" + dia + "_BAJA.TXT": &baja} {
		if b.Len() > 0 {
			out[nombre] = ansi(b.String())
		}
	}
	return out
}

// ansi encodes text as Windows-1252, replacing what it cannot hold.
func ansi(s string) []byte {
	var b bytes.Buffer
	enc := charmap.Windows1252.NewEncoder()
	for _, r := range s {
		e, err := enc.String(string(r))
		if err != nil {
			e = "?"
		}
		b.WriteString(e)
	}
	return b.Bytes()
}

// Zip packs files (name -> content) in a zip archive.
func Zip(files map[string][]byte) ([]byte, error) {
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for nombre, contenido := range files {
		f, err := w.Create(nombre)
		if err != nil {
			return nil, err
		}
		if _, err := f.Write(contenido); err != nil {
			return nil, err
		}
	}
	err := w.Close()
	return b.Bytes(), err
}

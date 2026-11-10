package planilla

import (
	"bytes"
	"context"
	"encoding/csv"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"contabb/internal/contab"
	"contabb/internal/money"
)

// Importing workers and the time sheet from a spreadsheet (CSV or .xlsx):
// the first row names the columns (as in the downloadable template; case,
// accents and spaces do not matter) and every row is checked before
// anything is saved, so a file with errors changes nothing.

// ErrorFila names what is wrong in a row of an imported file.
type ErrorFila struct {
	Fila      int // as the spreadsheet numbers it (the header is row 1)
	Documento string
	Errores   []string
}

// columna normalises a header: lower case, no accents, words joined by _.
func columna(s string) string {
	var b strings.Builder
	for _, r := range norm.NFD.String(strings.ToLower(strings.TrimSpace(s))) {
		switch {
		case unicode.Is(unicode.Mn, r):
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
		default:
			if b.Len() > 0 && !strings.HasSuffix(b.String(), "_") {
				b.WriteByte('_')
			}
		}
	}
	return strings.TrimSuffix(b.String(), "_")
}

// Other names spreadsheets give the columns.
var aliasColumnas = map[string]string{"dni": "numero_doc", "documento": "numero_doc", "numero_documento": "numero_doc",
	"numero_de_documento": "numero_doc", "tipo_documento": "tipo_doc", "tipo_de_documento": "tipo_doc", "apellido_paterno": "ap_paterno",
	"apellido_materno": "ap_materno", "nombre": "nombres", "fecha_nacimiento": "fecha_nac", "fecha_de_nacimiento": "fecha_nac",
	"fecha_ingreso": "fecha_ingreso", "fecha_de_ingreso": "fecha_ingreso", "sueldo": "remuneracion", "remuneracion_basica": "remuneracion",
	"email": "correo", "correo_electronico": "correo", "celular": "telefono", "telefono_movil": "telefono",
	"horas_extra_25": "extra25", "horas_extra_35": "extra35", "tardanza_min": "tardanza", "tardanza_minutos": "tardanza",
	"otros_descuentos": "otros", "feriados_trabajados": "feriados", "descanso_medico": "descanso_medico",
	"licencia_sin_goce": "sin_goce", "licencia_con_goce": "con_goce", "subsidio_pagado": "subsidio"}

// tabla turns rows into one map per data row, keyed by normalised column,
// with the header found among the first rows by the document column.
func tabla(filas [][]string) ([]map[string]string, []int, error) {
	cab := -1
	var nombres []string
	for i := 0; i < len(filas) && i < 10 && cab < 0; i++ {
		for _, c := range filas[i] {
			n := columna(c)
			if a, ok := aliasColumnas[n]; ok {
				n = a
			}
			if n == "numero_doc" {
				cab = i
			}
		}
	}
	if cab < 0 {
		return nil, nil, contab.ValidationError{"el archivo no tiene la columna numero_doc (número de documento): use la plantilla"}
	}
	for _, c := range filas[cab] {
		n := columna(c)
		if a, ok := aliasColumnas[n]; ok {
			n = a
		}
		nombres = append(nombres, n)
	}
	var out []map[string]string
	var numeros []int
	for i := cab + 1; i < len(filas); i++ {
		m := map[string]string{}
		vacia := true
		for j, v := range filas[i] {
			if j < len(nombres) && nombres[j] != "" {
				v = strings.TrimSpace(v)
				m[nombres[j]] = v
				vacia = vacia && v == ""
			}
		}
		if !vacia {
			out = append(out, m)
			numeros = append(numeros, i+1)
		}
	}
	return out, numeros, nil
}

// lector parses one row's cells and gathers what is wrong with them.
type lector struct {
	m    map[string]string
	errs []string
}

func (l *lector) texto(k string) string { return l.m[k] }

// codigo is a table code, with the leading zeros Excel drops put back.
func (l *lector) codigo(k string, ancho int, def string) string {
	v := strings.TrimSpace(l.m[k])
	if v == "" {
		return def
	}
	if _, err := strconv.Atoi(v); err == nil && len(v) < ancho {
		v = strings.Repeat("0", ancho-len(v)) + v
	}
	return v
}

func (l *lector) fecha(k, nombre string) time.Time {
	v := strings.TrimSpace(l.m[k])
	if v == "" {
		return time.Time{}
	}
	for _, f := range []string{"02/01/2006", "2/1/2006", "2006-01-02", "02-01-2006", "2006/01/02"} {
		if t, err := time.Parse(f, v); err == nil {
			return t
		}
	}
	// Excel keeps dates as days since 30/12/1899
	if n, err := strconv.Atoi(v); err == nil && n > 1000 && n < 100000 {
		return time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC).AddDate(0, 0, n)
	}
	l.errs = append(l.errs, fmt.Sprintf("%s: fecha no válida %q (use dd/mm/aaaa)", nombre, v))
	return time.Time{}
}

func (l *lector) entero(k, nombre string) int {
	v := strings.TrimSpace(l.m[k])
	if v == "" {
		return 0
	}
	n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimSuffix(v, ".00"), ".0"))
	if err != nil {
		l.errs = append(l.errs, fmt.Sprintf("%s: número entero no válido %q", nombre, v))
	}
	return n
}

// monto reads an amount written "2800", "2,800.50", "2800,50" or "2.800,50".
func (l *lector) monto(k, nombre string) money.Amount {
	v := strings.ReplaceAll(strings.TrimSpace(l.m[k]), " ", "")
	if v == "" {
		return 0
	}
	coma, punto := strings.LastIndex(v, ","), strings.LastIndex(v, ".")
	switch {
	case coma >= 0 && punto >= 0 && coma > punto:
		v = strings.ReplaceAll(strings.ReplaceAll(v, ".", ""), ",", ".")
	case coma >= 0 && punto >= 0:
		v = strings.ReplaceAll(v, ",", "")
	case coma >= 0 && len(v)-coma-1 <= 2:
		v = strings.Replace(v, ",", ".", 1)
	case coma >= 0:
		v = strings.ReplaceAll(v, ",", "")
	}
	a, err := money.ParseAmount(v)
	if err != nil || a < 0 {
		l.errs = append(l.errs, fmt.Sprintf("%s: importe no válido %q", nombre, l.m[k]))
	}
	return a
}

func (l *lector) sino(k string, def bool) bool {
	switch strings.ToUpper(columna(l.m[k])) {
	case "":
		return def
	case "S", "SI", "1", "X", "TRUE", "VERDADERO", "Y", "YES":
		return true
	}
	return false
}

// cuenta is a bank account number; Excel turns long numbers into 1.94E+13.
func (l *lector) cuenta(k string) string {
	v := strings.ReplaceAll(strings.ReplaceAll(strings.TrimSpace(l.m[k]), "-", ""), " ", "")
	if strings.ContainsAny(v, "Ee+") {
		l.errs = append(l.errs, k+": Excel cambió el número de cuenta a notación científica; escríbalo como texto")
		return ""
	}
	return v
}

// trabajadorDeFila reads a worker; empty columns take what the form
// suggests for a new worker.
func trabajadorDeFila(m map[string]string, cfg Config) (Trabajador, []string) {
	l := &lector{m: m}
	t := Trabajador{TipoDoc: l.codigo("tipo_doc", 2, "01"), NumeroDoc: strings.ToUpper(l.texto("numero_doc")),
		PaisEmisor: l.codigo("pais_emisor", 3, ""), FechaNac: l.fecha("fecha_nac", "fecha de nacimiento"), ApPaterno: l.texto("ap_paterno"),
		ApMaterno: l.texto("ap_materno"), Nombres: l.texto("nombres"), Nacionalidad: l.codigo("nacionalidad", 4, "9589"),
		Telefono: l.texto("telefono"), Correo: l.texto("correo"), ViaTipo: l.codigo("via_tipo", 2, ""), ViaNombre: l.texto("via_nombre"),
		ViaNumero: l.texto("via_numero"), Departamento: l.texto("departamento"), Interior: l.texto("interior"), Manzana: l.texto("manzana"),
		Lote: l.texto("lote"), Kilometro: l.texto("kilometro"), Block: l.texto("block"), Etapa: l.texto("etapa"),
		ZonaTipo: l.codigo("zona_tipo", 2, ""), ZonaNombre: l.texto("zona_nombre"), Referencia: l.texto("referencia"),
		Ubigeo: l.codigo("ubigeo", 6, ""), FechaIngreso: l.fecha("fecha_ingreso", "fecha de ingreso"),
		RegimenLaboral: l.codigo("regimen_laboral", 2, cfg.Regimen), TipoTrabajador: l.codigo("tipo_trabajador", 2, "21"),
		Categoria: l.codigo("categoria", 2, ""), Ocupacion: l.codigo("ocupacion", 6, ""), Cargo: l.texto("cargo"),
		SituacionEducativa: l.codigo("situacion_educativa", 2, ""), TipoContrato: l.codigo("tipo_contrato", 2, "01"),
		ContratoFin: l.fecha("contrato_fin", "fin del contrato"), JornadaMaxima: l.sino("jornada_maxima", true),
		JornadaAtipica: l.sino("jornada_atipica", false), HorarioNocturno: l.sino("horario_nocturno", false),
		SituacionEspecial: l.codigo("situacion_especial", 1, "0"), Discapacidad: l.sino("discapacidad", false),
		Sindicalizado: l.sino("sindicalizado", false), QuintaExonerada: l.sino("quinta_exonerada", false),
		Convenio: l.codigo("convenio", 1, "0"), Periodicidad: l.codigo("periodicidad", 1, cfg.Periodicidad),
		Remuneracion: l.monto("remuneracion", "remuneración"), AsignacionFamiliar: l.sino("asignacion_familiar", false),
		CentroCosto: l.texto("centro_costo"), RegimenPensionario: l.codigo("regimen_pensionario", 2, ""),
		CUSPP: l.texto("cuspp"), ComisionAFP: strings.ToLower(l.texto("comision_afp")), RegimenSalud: l.codigo("regimen_salud", 2, "00"),
		EPS: l.texto("eps"), SCTRSalud: l.texto("sctr_salud"), SCTRPension: l.codigo("sctr_pension", 1, "0"),
		Banco: l.codigo("banco", 3, ""), Cuenta: l.cuenta("cuenta"), BancoCTS: l.codigo("banco_cts", 3, ""), CuentaCTS: l.cuenta("cuenta_cts"),
		VacacionesPrevias: l.entero("vacaciones_previas", "vacaciones gozadas antes de contabb")}
	switch strings.ToUpper(columna(l.texto("sexo"))) {
	case "1", "M", "MASCULINO", "H", "HOMBRE":
		t.Sexo = "1"
	case "2", "F", "FEMENINO", "MUJER":
		t.Sexo = "2"
	}
	// Excel drops the leading zeros of a DNI too
	if t.TipoDoc == "01" && len(t.NumeroDoc) < 8 {
		if _, err := strconv.Atoi(t.NumeroDoc); err == nil {
			t.NumeroDoc = strings.Repeat("0", 8-len(t.NumeroDoc)) + t.NumeroDoc
		}
	}
	t.TipoPago = l.codigo("tipo_pago", 1, "")
	if t.TipoPago == "" {
		t.TipoPago = map[bool]string{true: pagoDeposito, false: "1"}[t.Cuenta != ""]
	}
	return t, l.errs
}

// ImportarTrabajadores registers the workers of a file. Every row is
// checked first; if one has errors, nobody is saved and the errors come
// back by row. Workers already registered are not changed.
func (s *Service) ImportarTrabajadores(ctx context.Context, empresa int, pais string, filas [][]string) (int, []ErrorFila, error) {
	datos, numeros, err := tabla(filas)
	if err != nil {
		return 0, nil, err
	}
	if len(datos) == 0 {
		return 0, nil, contab.ValidationError{"el archivo no tiene trabajadores"}
	}
	cfg, err := s.Config(ctx, empresa)
	if err != nil {
		return 0, nil, err
	}
	existentes := map[string]bool{}
	list, err := s.Trabajadores(ctx, empresa, Filtro{Estado: "todos"})
	if err != nil {
		return 0, nil, err
	}
	for _, t := range list {
		existentes[t.TipoDoc+"/"+t.NumeroDoc] = true
	}
	vistos := map[string]int{}
	var trabs []Trabajador
	var malas []ErrorFila
	for i, m := range datos {
		t, errs := trabajadorDeFila(m, cfg)
		clave := t.TipoDoc + "/" + strings.ToUpper(strings.TrimSpace(t.NumeroDoc))
		switch {
		case existentes[clave]:
			errs = append(errs, "ya está registrado")
		case vistos[clave] > 0:
			errs = append(errs, fmt.Sprintf("se repite en la fila %d", vistos[clave]))
		}
		vistos[clave] = numeros[i]
		v, err := s.validar(ctx, empresa, pais, &t, Trabajador{})
		if err != nil {
			return 0, nil, err
		}
		if errs = append(errs, v...); len(errs) > 0 {
			malas = append(malas, ErrorFila{Fila: numeros[i], Documento: t.NumeroDoc, Errores: errs})
		}
		trabs = append(trabs, t)
	}
	if len(malas) > 0 {
		return 0, malas, nil
	}
	n := 0
	for i := range trabs {
		if err := s.GuardarTrabajador(ctx, empresa, pais, &trabs[i], trabs[i].FechaIngreso); err != nil {
			if v, ok := err.(contab.ValidationError); ok {
				return n, []ErrorFila{{Fila: numeros[i], Documento: trabs[i].NumeroDoc, Errores: v}}, nil
			}
			return n, nil, err
		}
		n++
	}
	return n, nil, nil
}

// columnasTrabajadorCSV are the template's columns, in the form's order.
var columnasTrabajadorCSV = []string{"tipo_doc", "numero_doc", "pais_emisor", "ap_paterno", "ap_materno", "nombres", "fecha_nac", "sexo",
	"nacionalidad", "telefono", "correo", "via_tipo", "via_nombre", "via_numero", "departamento", "interior", "manzana", "lote",
	"kilometro", "block", "etapa", "zona_tipo", "zona_nombre", "referencia", "ubigeo", "fecha_ingreso", "regimen_laboral",
	"tipo_trabajador", "categoria", "ocupacion", "cargo", "situacion_educativa", "tipo_contrato", "contrato_fin", "periodicidad",
	"situacion_especial", "jornada_maxima", "jornada_atipica", "horario_nocturno", "sindicalizado", "discapacidad", "remuneracion",
	"asignacion_familiar", "quinta_exonerada", "convenio", "centro_costo", "regimen_pensionario", "cuspp", "comision_afp",
	"regimen_salud", "eps", "sctr_salud", "sctr_pension", "tipo_pago", "banco", "cuenta", "banco_cts", "cuenta_cts", "vacaciones_previas"}

// hojaCSV writes rows as the spreadsheets of the other exports: UTF-8
// with BOM and semicolons.
func hojaCSV(filas [][]string) []byte {
	var b bytes.Buffer
	b.WriteString(string(rune(0xFEFF)))
	w := csv.NewWriter(&b)
	w.Comma = ';'
	w.WriteAll(filas)
	return b.Bytes()
}

// PlantillaTrabajadores is the import template, with one example row.
func PlantillaTrabajadores() []byte {
	ejemplo := map[string]string{"tipo_doc": "01", "numero_doc": "12345678", "ap_paterno": "EJEMPLO", "ap_materno": "PRUEBA",
		"nombres": "BORRE ESTA FILA", "fecha_nac": "15/08/1992", "sexo": "F", "nacionalidad": "9589", "telefono": "912345678",
		"correo": "trabajador@empresa.pe", "via_tipo": "01", "via_nombre": "AREQUIPA", "via_numero": "1450", "ubigeo": "150122",
		"fecha_ingreso": "01/11/2026", "regimen_laboral": "01", "tipo_trabajador": "21", "ocupacion": "213012", "cargo": "ASISTENTE",
		"situacion_educativa": "13", "tipo_contrato": "01", "periodicidad": "1", "situacion_especial": "0", "jornada_maxima": "S",
		"jornada_atipica": "N", "horario_nocturno": "N", "sindicalizado": "N", "discapacidad": "N", "remuneracion": "2800.00",
		"asignacion_familiar": "S", "quinta_exonerada": "N", "convenio": "0", "regimen_pensionario": "24", "cuspp": "584930RNTRE1",
		"comision_afp": "mixta", "regimen_salud": "00", "sctr_pension": "0", "tipo_pago": "2", "banco": "002", "cuenta": "19412345678901",
		"vacaciones_previas": "0"}
	fila := make([]string, len(columnasTrabajadorCSV))
	for i, c := range columnasTrabajadorCSV {
		fila[i] = ejemplo[c]
	}
	return hojaCSV([][]string{columnasTrabajadorCSV, fila})
}

// columnasTareo are the time sheet's columns in its spreadsheet.
var columnasTareo = []string{"numero_doc", "trabajador", "faltas", "vacaciones", "descanso_medico", "incapacidad", "maternidad", "sin_goce",
	"con_goce", "feriados", "extra25", "extra35", "tardanza", "bonificacion", "movilidad", "subsidio", "adelanto", "otros"}

// TareoCSV is the month's time sheet as a spreadsheet, to fill in and import.
func (s *Service) TareoCSV(ctx context.Context, empresa, anio, mes int) ([]byte, error) {
	filas, err := s.Tareos(ctx, empresa, anio, mes)
	if err != nil {
		return nil, err
	}
	out := [][]string{columnasTareo}
	n := func(v int) string {
		if v == 0 {
			return ""
		}
		return strconv.Itoa(v)
	}
	a := func(v money.Amount) string {
		if v == 0 {
			return ""
		}
		return v.String()
	}
	for _, f := range filas {
		out = append(out, []string{f.Documento, f.Nombre, n(f.Faltas), n(f.Vacaciones), n(f.DescansoMedico), n(f.Incapacidad),
			n(f.Maternidad), n(f.SinGoce), n(f.ConGoce), n(f.Feriados), a(f.Extra25), a(f.Extra35), n(f.TardanzaMinutos), a(f.Bonificacion),
			a(f.Movilidad), a(f.Subsidio), a(f.Adelanto), a(f.OtrosD)})
	}
	return hojaCSV(out), nil
}

// ImportarTareos loads a month's time sheet from a file: each row names
// the worker by document number and replaces what was recorded for them;
// workers not in the file keep theirs. Nothing is saved if a row is wrong.
func (s *Service) ImportarTareos(ctx context.Context, empresa, anio, mes int, filas [][]string) (int, []ErrorFila, error) {
	datos, numeros, err := tabla(filas)
	if err != nil {
		return 0, nil, err
	}
	del, err := s.Tareos(ctx, empresa, anio, mes)
	if err != nil {
		return 0, nil, err
	}
	por := map[string]int64{}
	for _, f := range del {
		por[f.Documento] = f.TrabajadorID
	}
	var tareos []Tareo
	var malas []ErrorFila
	vistos := map[int64]int{}
	for i, m := range datos {
		l := &lector{m: m}
		doc := strings.ToUpper(strings.TrimSpace(m["numero_doc"]))
		id, ok := por[doc]
		if !ok && len(doc) < 8 {
			id, ok = por[strings.Repeat("0", 8-len(doc))+doc]
		}
		td := Tareo{TrabajadorID: id, Faltas: l.entero("faltas", "faltas"), Vacaciones: l.entero("vacaciones", "vacaciones"),
			DescansoMedico: l.entero("descanso_medico", "descanso médico"), Incapacidad: l.entero("incapacidad", "incapacidad"),
			Maternidad: l.entero("maternidad", "maternidad"), SinGoce: l.entero("sin_goce", "licencia sin goce"),
			ConGoce: l.entero("con_goce", "licencia con goce"), Feriados: l.entero("feriados", "feriados"),
			Extra25: l.monto("extra25", "horas extra 25 %"), Extra35: l.monto("extra35", "horas extra 35 %"),
			TardanzaMinutos: l.entero("tardanza", "tardanza"), Bonificacion: l.monto("bonificacion", "bonificación"),
			Movilidad: l.monto("movilidad", "movilidad"), Subsidio: l.monto("subsidio", "subsidio"), Adelanto: l.monto("adelanto", "adelanto"),
			OtrosD: l.monto("otros", "otros descuentos")}
		switch {
		case !ok:
			l.errs = append(l.errs, "no hay un trabajador con ese documento en el mes")
		case vistos[id] > 0:
			l.errs = append(l.errs, fmt.Sprintf("se repite en la fila %d", vistos[id]))
		}
		vistos[id] = numeros[i]
		if len(l.errs) > 0 {
			malas = append(malas, ErrorFila{Fila: numeros[i], Documento: doc, Errores: l.errs})
		}
		tareos = append(tareos, td)
	}
	if len(malas) > 0 {
		return 0, malas, nil
	}
	if len(tareos) == 0 {
		return 0, nil, contab.ValidationError{"el archivo no tiene filas"}
	}
	if err := s.GuardarTareos(ctx, empresa, anio, mes, tareos); err != nil {
		return 0, nil, err
	}
	return len(tareos), nil, nil
}

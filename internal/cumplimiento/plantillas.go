package cumplimiento

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// Plantilla is a typical obligation of a Peruvian company, to import into
// the register and adjust. The fine is left blank: it depends on the size
// of the company and the infringement. When the due date depends on the
// company, it is left unscheduled for the user to set.
type Plantilla struct {
	Codigo, Nombre, Tipo, Categoria, Norma, Autoridad, Descripcion string
	Frecuencia                                                     string
	CadaDias                                                       int
	Modo, Cronograma                                               string
	Impacto, Probabilidad, Anticipacion                            int
	PorTrabajador, Evidencia, Aprobacion                           bool
	Checklist                                                      []string
	// proxima is the next due date on fixed days (CTS, bonuses…); nil: to set
	proxima func(hoy time.Time) time.Time
}

// enDias is the next of the given (month, day) dates from hoy on.
func enDias(fechas ...[2]int) func(time.Time) time.Time {
	return func(hoy time.Time) time.Time {
		var mejor time.Time
		for _, anio := range []int{hoy.Year(), hoy.Year() + 1} {
			for _, f := range fechas {
				d := time.Date(anio, time.Month(f[0]), f[1], 0, 0, 0, 0, time.UTC)
				if !d.Before(hoy) && (mejor.IsZero() || d.Before(mejor)) {
					mejor = d
				}
			}
		}
		return mejor
	}
}

// Plantillas of Peru, by category.
var Plantillas = []Plantilla{
	// seguridad y salud en el trabajo
	{Codigo: "SST-CAP", Nombre: "Capacitaciones en seguridad y salud en el trabajo", Tipo: "legal", Categoria: "Seguridad y salud en el trabajo",
		Norma: "Ley 29783, art. 35: no menos de cuatro capacitaciones al año", Autoridad: "SUNAFIL", Frecuencia: "trimestral", Modo: "calendario",
		Impacto: 4, Probabilidad: 3, Anticipacion: 15, PorTrabajador: true, Evidencia: true, Aprobacion: true,
		Checklist: []string{"Definir el tema según el programa anual de capacitación", "Convocar a los trabajadores",
			"Dictar la capacitación", "Llenar el registro de capacitación con las firmas", "Evaluar lo aprendido"}},
	{Codigo: "SST-CSST", Nombre: "Reunión del Comité o Supervisor de SST", Tipo: "legal", Categoria: "Seguridad y salud en el trabajo",
		Norma: "Reglamento de la Ley 29783 (D.S. 005-2012-TR): reunión ordinaria mensual", Autoridad: "SUNAFIL", Frecuencia: "mensual",
		Modo: "calendario", Impacto: 3, Probabilidad: 3, Anticipacion: 7, Evidencia: true, Aprobacion: false,
		Checklist: []string{"Convocar con la agenda", "Revisar accidentes, incidentes y el avance del programa", "Firmar el acta en el libro de actas"}},
	{Codigo: "SST-EMO", Nombre: "Exámenes médicos ocupacionales periódicos", Tipo: "legal", Categoria: "Seguridad y salud en el trabajo",
		Norma: "Ley 29783, art. 49 (modificado por la Ley 30222): cada dos años", Autoridad: "SUNAFIL", Frecuencia: "dias", CadaDias: 730,
		Modo: "ultima", Impacto: 4, Probabilidad: 3, Anticipacion: 30, PorTrabajador: true, Evidencia: true, Aprobacion: true,
		Checklist: []string{"Programar con la clínica", "Realizar los exámenes", "Recibir y archivar los certificados de aptitud",
			"Entregar los resultados a cada trabajador"}},
	{Codigo: "SST-IPERC", Nombre: "Actualización de la matriz IPERC", Tipo: "legal", Categoria: "Seguridad y salud en el trabajo",
		Norma: "Reglamento de la Ley 29783 (D.S. 005-2012-TR): al menos una vez al año", Autoridad: "SUNAFIL", Frecuencia: "anual",
		Modo: "ultima", Impacto: 4, Probabilidad: 3, Anticipacion: 30, Evidencia: true, Aprobacion: true,
		Checklist: []string{"Recorrer los puestos con los trabajadores", "Identificar peligros y evaluar riesgos",
			"Definir controles", "Aprobar con el comité y publicar el mapa de riesgos"}},
	{Codigo: "SST-PROG", Nombre: "Programa anual de SST y plan de capacitación", Tipo: "legal", Categoria: "Seguridad y salud en el trabajo",
		Norma: "Ley 29783 y su reglamento (D.S. 005-2012-TR)", Autoridad: "SUNAFIL", Frecuencia: "anual", Modo: "calendario",
		Impacto: 4, Probabilidad: 3, Anticipacion: 30, Evidencia: true, Aprobacion: true,
		Checklist: []string{"Evaluar el programa del año anterior", "Elaborar el programa y el plan de capacitación", "Aprobarlo con el comité"}},
	{Codigo: "SST-EPP", Nombre: "Entrega y reposición de equipos de protección personal", Tipo: "legal", Categoria: "Seguridad y salud en el trabajo",
		Norma: "Ley 29783 y su reglamento (D.S. 005-2012-TR)", Autoridad: "SUNAFIL", Frecuencia: "semestral", Modo: "calendario",
		Impacto: 3, Probabilidad: 3, Anticipacion: 15, PorTrabajador: true, Evidencia: true, Aprobacion: false,
		Checklist: []string{"Revisar el estado de los equipos", "Entregar los equipos nuevos", "Firmar el registro de entrega"}},
	{Codigo: "SST-SIM", Nombre: "Simulacro de evacuación", Tipo: "interna", Categoria: "Seguridad y salud en el trabajo",
		Norma: "Plan de seguridad o de contingencia del local", Autoridad: "", Frecuencia: "semestral", Modo: "calendario",
		Impacto: 3, Probabilidad: 2, Anticipacion: 15, PorTrabajador: true, Evidencia: true, Aprobacion: false,
		Checklist: []string{"Planificar el escenario", "Ejecutar el simulacro", "Medir el tiempo de evacuación", "Registrar mejoras"}},
	// defensa civil, municipal y sanitario
	{Codigo: "ITSE", Nombre: "Renovación del certificado de ITSE", Tipo: "legal", Categoria: "Municipal y Defensa Civil",
		Norma: "D.S. 002-2018-PCM: el certificado de ITSE vence a los dos años", Autoridad: "Municipalidad",
		Frecuencia: "dias", CadaDias: 730, Modo: "vencimiento", Impacto: 5, Probabilidad: 3, Anticipacion: 60, Evidencia: true, Aprobacion: true,
		Checklist: []string{"Verificar las condiciones de seguridad del local", "Solicitar la renovación", "Atender la inspección",
			"Recibir el nuevo certificado"}},
	{Codigo: "EXT", Nombre: "Mantenimiento y recarga de extintores", Tipo: "legal", Categoria: "Municipal y Defensa Civil",
		Norma: "NTP 350.043-1", Autoridad: "Municipalidad (ITSE)", Frecuencia: "anual", Modo: "vencimiento", Impacto: 4, Probabilidad: 3,
		Anticipacion: 30, Evidencia: true, Aprobacion: true,
		Checklist: []string{"Retirar los extintores", "Verificar la recarga, la prueba y la tarjeta de control", "Reinstalarlos señalizados"}},
	{Codigo: "LUC", Nombre: "Prueba de luces de emergencia", Tipo: "mantenimiento", Categoria: "Municipal y Defensa Civil",
		Norma: "Condiciones de seguridad que revisa la ITSE", Autoridad: "Municipalidad (ITSE)", Frecuencia: "mensual", Modo: "calendario",
		Impacto: 3, Probabilidad: 3, Anticipacion: 5, Evidencia: true, Aprobacion: false,
		Checklist: []string{"Prueba de encendido", "Limpieza de bornes", "Medición de la batería"}},
	{Codigo: "PAT", Nombre: "Medición del pozo a tierra", Tipo: "mantenimiento", Categoria: "Municipal y Defensa Civil",
		Norma: "Código Nacional de Electricidad; lo revisa la ITSE", Autoridad: "Municipalidad (ITSE)", Frecuencia: "anual", Modo: "vencimiento",
		Impacto: 4, Probabilidad: 2, Anticipacion: 30, Evidencia: true, Aprobacion: true,
		Checklist: []string{"Medir la resistencia", "Mantener el pozo si no cumple", "Recibir el protocolo firmado por un ingeniero"}},
	{Codigo: "SAN", Nombre: "Fumigación, desinfección y limpieza de reservorios de agua", Tipo: "legal", Categoria: "Sanitario",
		Norma: "D.S. 022-2001-SA (saneamiento ambiental); la frecuencia la fija la ordenanza municipal", Autoridad: "Municipalidad",
		Frecuencia: "semestral", Modo: "ultima", Impacto: 3, Probabilidad: 3, Anticipacion: 15, Evidencia: true, Aprobacion: true,
		Checklist: []string{"Coordinar con una empresa autorizada", "Ejecutar el servicio", "Recibir el certificado de saneamiento"}},
	// seguros
	{Codigo: "SCTR", Nombre: "Renovación del SCTR (salud y pensión)", Tipo: "legal", Categoria: "Seguros",
		Norma: "Ley 26790 y D.S. 003-98-SA (actividades de riesgo)", Autoridad: "SUNAFIL", Frecuencia: "anual", Modo: "vencimiento",
		Impacto: 5, Probabilidad: 3, Anticipacion: 30, Evidencia: true, Aprobacion: true,
		Checklist: []string{"Actualizar la planilla asegurada", "Renovar la póliza", "Archivar las constancias"}},
	{Codigo: "VIDA", Nombre: "Seguro Vida Ley", Tipo: "legal", Categoria: "Seguros", Norma: "Decreto Legislativo 688",
		Autoridad: "SUNAFIL", Frecuencia: "anual", Modo: "vencimiento", Impacto: 4, Probabilidad: 3, Anticipacion: 30, Evidencia: true,
		Aprobacion: true, Checklist: []string{"Incluir a los trabajadores desde su ingreso", "Renovar la póliza", "Archivar la póliza y las constancias"}},
	{Codigo: "SEG", Nombre: "Renovación de las pólizas patrimoniales", Tipo: "contrato", Categoria: "Seguros", Frecuencia: "anual",
		Modo: "vencimiento", Impacto: 4, Probabilidad: 2, Anticipacion: 30, Evidencia: true, Aprobacion: true,
		Checklist: []string{"Revisar sumas aseguradas y coberturas", "Cotizar", "Renovar y archivar la póliza"}},
	// laboral
	{Codigo: "CTS", Nombre: "Depósito de la CTS", Tipo: "legal", Categoria: "Laboral",
		Norma: "D.S. 001-97-TR: hasta el 15 de mayo y el 15 de noviembre", Autoridad: "SUNAFIL", Frecuencia: "semestral", Modo: "calendario",
		Impacto: 4, Probabilidad: 2, Anticipacion: 10, Evidencia: true, Aprobacion: true, proxima: enDias([2]int{5, 15}, [2]int{11, 15}),
		Checklist: []string{"Calcular la CTS del semestre", "Depositar en la entidad elegida por cada trabajador",
			"Entregar la liquidación a cada trabajador"}},
	{Codigo: "GRATI", Nombre: "Pago de gratificaciones", Tipo: "legal", Categoria: "Laboral",
		Norma: "Ley 27735: hasta el 15 de julio y el 15 de diciembre", Autoridad: "SUNAFIL", Frecuencia: "semestral", Modo: "calendario",
		Impacto: 4, Probabilidad: 2, Anticipacion: 10, Evidencia: true, Aprobacion: true, proxima: enDias([2]int{7, 15}, [2]int{12, 15}),
		Checklist: []string{"Calcular la gratificación y la bonificación extraordinaria", "Pagar", "Entregar las boletas"}},
	{Codigo: "AFP", Nombre: "Declaración y pago de aportes a las AFP (AFPnet)", Tipo: "legal", Categoria: "Laboral",
		Norma: "Dentro de los cinco primeros días hábiles del mes siguiente: ajuste la fecha de cada mes", Autoridad: "SBS",
		Frecuencia: "mensual", Modo: "calendario", Impacto: 3, Probabilidad: 2, Anticipacion: 3, Evidencia: true, Aprobacion: false,
		proxima: enDias([2]int{1, 5}, [2]int{2, 5}, [2]int{3, 5}, [2]int{4, 5}, [2]int{5, 5}, [2]int{6, 5}, [2]int{7, 5}, [2]int{8, 5},
			[2]int{9, 5}, [2]int{10, 5}, [2]int{11, 5}, [2]int{12, 5}),
		Checklist: []string{"Generar la planilla de AFPnet", "Declarar y pagar", "Archivar las constancias"}},
	{Codigo: "VAC", Nombre: "Programación del rol de vacaciones", Tipo: "interna", Categoria: "Laboral", Frecuencia: "anual", Modo: "calendario",
		Impacto: 2, Probabilidad: 2, Anticipacion: 30, Evidencia: false, Aprobacion: true,
		Checklist: []string{"Recoger las preferencias de los trabajadores", "Aprobar el rol", "Comunicarlo"}},
	// tributario
	{Codigo: "PDT621", Nombre: "Declaración y pago del IGV-Renta (PDT 621)", Tipo: "legal", Categoria: "Tributario",
		Norma: "Cronograma de obligaciones mensuales de SUNAT", Autoridad: "SUNAT", Modo: "sunat", Cronograma: "mensuales", Frecuencia: "mensual",
		Impacto: 5, Probabilidad: 2, Anticipacion: 5, Evidencia: true, Aprobacion: true,
		Checklist: []string{"Cuadrar los registros de ventas y compras", "Calcular el IGV y el pago a cuenta", "Presentar y pagar",
			"Archivar la constancia"}},
	{Codigo: "PLAME", Nombre: "Declaración de la PLAME (planilla electrónica)", Tipo: "legal", Categoria: "Tributario",
		Norma: "Cronograma de obligaciones mensuales de SUNAT", Autoridad: "SUNAT", Modo: "sunat", Cronograma: "mensuales", Frecuencia: "mensual",
		Impacto: 4, Probabilidad: 2, Anticipacion: 5, Evidencia: true, Aprobacion: true,
		Checklist: []string{"Cerrar la planilla del mes", "Importar los archivos de la PLAME", "Presentar y pagar", "Archivar la constancia"}},
	{Codigo: "PLE", Nombre: "Libros electrónicos (PLE o SIRE)", Tipo: "legal", Categoria: "Tributario",
		Norma: "Cronograma de libros electrónicos de SUNAT", Autoridad: "SUNAT", Modo: "sunat", Cronograma: "ple", Frecuencia: "mensual",
		Impacto: 4, Probabilidad: 2, Anticipacion: 5, Evidencia: true, Aprobacion: false,
		Checklist: []string{"Generar los libros del periodo", "Validarlos", "Presentarlos y archivar las constancias"}},
	{Codigo: "RENTA", Nombre: "Declaración jurada anual del Impuesto a la Renta", Tipo: "legal", Categoria: "Tributario",
		Norma: "Fecha según el cronograma anual de SUNAT", Autoridad: "SUNAT", Frecuencia: "anual", Modo: "calendario",
		Impacto: 5, Probabilidad: 2, Anticipacion: 30, Evidencia: true, Aprobacion: true,
		Checklist: []string{"Cerrar el ejercicio", "Determinar la renta neta", "Presentar el formulario virtual", "Calcular la participación de utilidades"}},
	// prevención de lavado de activos
	{Codigo: "PLAFT", Nombre: "Capacitación anual en prevención del lavado de activos", Tipo: "legal",
		Categoria: "Prevención de lavado de activos", Norma: "Ley 27693 y normas de la UIF-Perú (sujetos obligados)", Autoridad: "UIF-Perú",
		Frecuencia: "anual", Modo: "calendario", Impacto: 4, Probabilidad: 2, Anticipacion: 30, PorTrabajador: true, Evidencia: true,
		Aprobacion: true, Checklist: []string{"Programar la capacitación con el oficial de cumplimiento", "Dictarla", "Registrar la asistencia"}},
}

// ImportarPlantillas adds the chosen templates to the register, active and
// without responsible (to complete). Those whose code is already in use
// are skipped. It returns how many it added and the codes skipped.
func (s *Service) ImportarPlantillas(ctx context.Context, empresa int, codigos []string) (int, []string, error) {
	elegidas := map[string]bool{}
	for _, c := range codigos {
		elegidas[c] = true
	}
	n := 0
	var saltadas []string
	for _, p := range Plantillas {
		if !elegidas[p.Codigo] {
			continue
		}
		var existe bool
		s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM cumplimiento_obligaciones WHERE empresa_id=$1 AND codigo=$2)`, empresa, p.Codigo).
			Scan(&existe)
		if existe {
			saltadas = append(saltadas, p.Codigo)
			continue
		}
		o := Obligacion{Codigo: p.Codigo, Nombre: p.Nombre, Tipo: p.Tipo, Categoria: p.Categoria, Norma: p.Norma, Autoridad: p.Autoridad,
			Descripcion: p.Descripcion, Ejecucion: "interno", Impacto: p.Impacto, Probabilidad: p.Probabilidad, Frecuencia: p.Frecuencia,
			CadaDias: p.CadaDias, Modo: p.Modo, Cronograma: p.Cronograma, Anticipacion: p.Anticipacion, Checklist: p.Checklist,
			Evidencia: p.Evidencia, Aprobacion: p.Aprobacion, PorTrabajador: p.PorTrabajador, Activa: true, MultaUIT: "0", Plantilla: p.Codigo}
		if p.proxima != nil {
			o.Proxima = p.proxima(hoy())
		}
		if _, err := s.GuardarObligacion(ctx, empresa, o); err != nil {
			return n, saltadas, fmt.Errorf("%s: %w", p.Codigo, err)
		}
		n++
	}
	return n, saltadas, nil
}

// PlantillasPorCategoria groups the templates, in their order.
func PlantillasPorCategoria() [][]Plantilla {
	var out [][]Plantilla
	for _, p := range Plantillas {
		if n := len(out); n > 0 && strings.EqualFold(out[n-1][0].Categoria, p.Categoria) {
			out[n-1] = append(out[n-1], p)
			continue
		}
		out = append(out, []Plantilla{p})
	}
	return out
}

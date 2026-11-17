package web

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"contabb/internal/hotel"
	"contabb/internal/money"
)

// ---- hotel: reportes ----

// Vistas of the hotel reports, in the order of their tabs.
var vistasHotel = []struct{ Codigo, Nombre string }{{"ocupacion", "Ocupación"}, {"ingresos", "Ingresos"}, {"segmentos", "Segmentos"}, {"registro", "Registro de huéspedes"},
	{"estadistica", "Estadística mensual"}}

// hotReportes shows a hotel report (?vista=) for a range of dates or a
// month, or downloads it as CSV (?csv=1).
func (s *Server) hotReportes(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	ctx := r.Context()
	hoy := hotel.Hoy()
	vista := r.FormValue("vista")
	if vista == "" {
		vista = "ocupacion"
	}
	desde, hasta := fechaDe(r, "desde"), fechaDe(r, "hasta")
	if desde.IsZero() {
		desde = time.Date(hoy.Year(), hoy.Month(), 1, 0, 0, 0, 0, time.UTC)
	}
	if hasta.IsZero() || hasta.Before(desde) {
		hasta = hoy
	}
	if hasta.Sub(desde) > 366*24*time.Hour {
		hasta = desde.AddDate(1, 0, -1)
	}
	anio, mes := atoi(r.FormValue("anio"), hoy.Year()), atoi(r.FormValue("mes"), int(hoy.Month()))
	if mes < 1 || mes > 12 {
		mes = int(hoy.Month())
	}
	data := map[string]any{"Vista": vista, "Vistas": vistasHotel, "Desde": desde, "Hasta": hasta, "Anio": anio, "Mes": mes,
		"Meses": meses[1:], "NombreConcepto": hotel.NombreConcepto, "Cortes": hotel.CortesSegmento}
	var filas [][]string // the CSV
	var err error
	switch vista {
	case "ingresos":
		var list []hotel.Ingreso
		if list, err = s.hot.Ingresos(ctx, se.EmpresaID, desde, hasta); err == nil {
			data["Lista"] = list
			filas = append(filas, []string{"Concepto", "Área", "Cargos", "Valor sin IGV", "Total con IGV"})
			for _, x := range list {
				filas = append(filas, []string{hotel.NombreConcepto[x.Concepto], primeroNoVacio(x.Nombre, x.Area), strconv.Itoa(x.Cargos), x.Subtotal.String(),
					x.Total.String()})
			}
		}
	case "segmentos":
		corte := r.FormValue("corte")
		nombre := ""
		for _, c := range hotel.CortesSegmento {
			if c.Codigo == corte {
				nombre = c.Nombre
			}
		}
		if nombre == "" {
			corte, nombre = hotel.CortesSegmento[0].Codigo, hotel.CortesSegmento[0].Nombre
		}
		data["Corte"], data["NombreCorte"] = corte, nombre
		var list []hotel.Segmento
		var t hotel.Segmento
		if list, t, err = s.hot.Segmentos(ctx, se.EmpresaID, desde, hasta, corte); err == nil {
			data["Lista"], data["Total"] = list, t
			filas = append(filas, []string{nombre, "Noches", "Alojamiento sin IGV", "ADR", "Paquete sin IGV", "Total sin IGV", "Participación (%)",
				"Descuentos sin IGV"})
			for _, x := range append(list, hotel.Segmento{Nombre: "TOTAL", Noches: t.Noches, Alojamiento: t.Alojamiento, Paquete: t.Paquete,
				Descuento: t.Descuento}) {
				filas = append(filas, []string{x.Nombre, strconv.Itoa(x.Noches), x.Alojamiento.String(), x.ADR().String(), x.Paquete.String(),
					x.Total().String(), x.Participacion(t), x.Descuento.String()})
			}
		}
	case "registro":
		var list []hotel.Registrado
		if list, err = s.hot.RegistroHuespedes(ctx, se.EmpresaID, desde, hasta); err == nil {
			data["Lista"] = list
			filas = append(filas, []string{"Estadía", "Habitación", "Ingreso", "Salida", "Documento", "Apellidos", "Nombres", "Nacionalidad",
				"País de residencia", "Procedencia", "Nacimiento", "Sexo", "Profesión", "Motivo del viaje", "Tarjeta andina", "Titular"})
			for _, x := range list {
				salida := "en casa (sale " + x.SalidaPrevista.Format("02/01/2006") + ")"
				if x.Salida != nil {
					salida = x.Salida.Format("02/01/2006")
				}
				nac := ""
				if x.FechaNacimiento != nil {
					nac = x.FechaNacimiento.Format("02/01/2006")
				}
				titular := ""
				if x.Titular {
					titular = "sí"
				}
				filas = append(filas, []string{x.Codigo(), x.Habitacion, x.Ingreso.Format("02/01/2006"), salida, x.Documento(), x.Apellidos, x.Nombres,
					x.Nacionalidad, x.Residencia, x.Procedencia, nac, x.Sexo, x.Profesion, x.Motivo, x.TarjetaAndina, titular})
			}
		}
	case "estadistica":
		var e hotel.Estadistica
		if e, err = s.hot.EstadisticaMensual(ctx, se.EmpresaID, anio, mes); err == nil {
			data["E"] = e
			filas = append(filas, []string{"CAPÍTULO II"}, []string{"Tipo de habitación", "Con baño", "Sin baño", "Plazas-cama", "Arribos",
				"Habitaciones-noche", "Pernoctaciones", "Tarifa con baño", "Tarifa sin baño"})
			soles := func(a money.Amount) string {
				if a == 0 {
					return ""
				}
				return strconv.FormatInt(int64(a)/100, 10)
			}
			for _, c := range e.Categorias {
				filas = append(filas, []string{c.Nombre, strconv.Itoa(c.ConBano), strconv.Itoa(c.SinBano), strconv.Itoa(c.Plazas), strconv.Itoa(c.Arribos),
					strconv.Itoa(c.HabitacionesNoche), strconv.Itoa(c.Pernoctacion), soles(c.TarifaConBano), soles(c.TarifaSinBano)})
			}
			dias := []string{"Día"}
			arribos := []string{"Arribos"}
			for i, n := range e.ArribosDia {
				dias, arribos = append(dias, strconv.Itoa(i+1)), append(arribos, strconv.Itoa(n))
			}
			filas = append(filas, []string{}, []string{"CAPÍTULO III"}, dias, arribos, []string{}, []string{"CAPÍTULO IV"},
				[]string{"Residencia", "País o región", "Arribos", "Pernoctaciones", "Permanencia promedio"})
			fila := func(res, lugar string, o hotel.Origen) {
				filas = append(filas, []string{res, lugar, strconv.Itoa(o.Arribos), strconv.Itoa(o.Pernoctaciones), o.Permanencia()})
			}
			for _, o := range e.Origenes {
				if !o.Residente {
					fila("No residente", o.Lugar, o)
				}
			}
			fila("No residentes", "TOTAL PAÍSES", e.Extranjeros)
			for _, o := range e.Origenes {
				if o.Residente {
					fila("Residente en el Perú", o.Lugar, o)
				}
			}
			fila("Residentes en el Perú", "TOTAL REGIONES", e.Nacionales)
			fila("Total", "", e.Total())
			filas = append(filas, []string{}, []string{"CAPÍTULO V"}, []string{"Motivo", "No residentes", "Residentes"})
			for _, m := range e.Motivos {
				filas = append(filas, []string{m.Nombre, strconv.Itoa(m.NoResidentes), strconv.Itoa(m.Residentes)})
			}
			filas = append(filas, []string{}, []string{"Días del mes", strconv.Itoa(e.Dias)}, []string{"Ocupación de habitaciones (%)", e.Ocupacion.Porcentaje()},
				[]string{"Ocupación de plazas (%)", e.TasaCamas()})
		}
	default:
		vista = "ocupacion"
		data["Vista"] = vista
		var dias, tipos []hotel.Ocupacion
		if dias, err = s.hot.OcupacionDiaria(ctx, se.EmpresaID, desde, hasta); err == nil {
			tipos, err = s.hot.OcupacionPorTipo(ctx, se.EmpresaID, desde, hasta)
		}
		if err == nil {
			data["Dias"], data["Tipos"], data["Total"] = dias, tipos, hotel.SumarOcupacion(dias)
			filas = append(filas, []string{"Día", "Disponibles", "Vendidas", "Ocupación (%)", "Ingreso sin IGV", "ADR", "RevPAR"})
			for _, o := range append(dias, hotel.SumarOcupacion(dias)) {
				dia := "TOTAL"
				if !o.Fecha.IsZero() {
					dia = o.Fecha.Format("02/01/2006")
				}
				filas = append(filas, []string{dia, strconv.Itoa(o.Disponibles), strconv.Itoa(o.Vendidas), o.Porcentaje(), o.Ingreso.String(),
					o.ADR().String(), o.RevPAR().String()})
			}
		}
	}
	if err != nil {
		s.serverError(w, err)
		return
	}
	if r.FormValue("csv") != "" {
		var buf bytes.Buffer
		buf.WriteString("\xef\xbb\xbf") // so spreadsheets read the accents
		cw := csv.NewWriter(&buf)
		cw.WriteAll(filas)
		periodo := desde.Format("20060102") + "-" + hasta.Format("20060102")
		if vista == "estadistica" {
			periodo = fmt.Sprintf("%d-%02d", anio, mes)
		}
		if vista == "segmentos" {
			vista += "-" + data["Corte"].(string)
		}
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="hotel-%s-%s.csv"`, vista, periodo))
		w.Write(buf.Bytes())
		return
	}
	s.render(w, r, "hot_reportes", page{Title: "Reportes del hotel", S: se, Active: "hot-reportes", Data: data})
}

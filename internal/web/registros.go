package web

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"contabb/internal/contab"
	"contabb/internal/facturacion"
	"contabb/internal/localization/pe"
	"contabb/internal/money"
)

var libros = map[string]struct {
	Code, Nombre, PLE, Formato string
	ConDocumento               bool // purchases are matched including the supplier's RUC
}{
	"compras": {"C", "Registro de compras", pe.LibroCompras, "8.1", true},
	"ventas":  {"V", "Registro de ventas", pe.LibroVentas, "14.1", false},
}

func (s *Server) empresaRUC(r *http.Request) string {
	var ruc string
	s.pool.QueryRow(r.Context(), `SELECT ruc FROM empresas WHERE id=$1`, sess(r).EmpresaID).Scan(&ruc)
	return ruc
}

func (s *Server) registros(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	key := r.PathValue("libro")
	lb, ok := libros[key]
	if !ok {
		http.NotFound(w, r)
		return
	}
	mes := se.Mes
	if mes == 0 {
		mes = 1
	}
	list, tot, err := s.svc.Registros(r.Context(), se.EmpresaID, lb.Code, se.Anio, mes)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "registros", page{Title: lb.Nombre, S: se, Active: "reg-" + key, Data: map[string]any{
		"Libro": key, "Nombre": lb.Nombre, "Formato": lb.Formato, "Mes": mes, "Lista": list, "T": tot, "RUC": s.empresaRUC(r),
	}})
}

func (s *Server) registrosDocs(r *http.Request, libro string) ([]pe.Documento, int, error) {
	se := sess(r)
	mes := se.Mes
	if mes == 0 {
		mes = 1
	}
	list, _, err := s.svc.Registros(r.Context(), se.EmpresaID, libros[libro].Code, se.Anio, mes)
	if err != nil {
		return nil, mes, err
	}
	docs := make([]pe.Documento, len(list))
	for i, reg := range list {
		docs[i] = documentoPLE(reg)
	}
	return docs, mes, nil
}

// documentoPLE converts a register entry to what the SUNAT electronic
// books expect.
func documentoPLE(r contab.Registro) pe.Documento {
	return pe.Documento{
		CUO: r.Subdiario + "-" + r.Comprobante, Correlativo: "M0001",
		FechaEmision: r.FechaEmision, FechaVenc: r.FechaVenc, TipoComprobante: r.TipoFiscal, Serie: r.Serie, Numero: r.Numero,
		DocIdentidadTipo: r.DocIdentidadTipo, DocIdentidad: r.DocIdentidad, RazonSocial: r.RazonSocial, Columna: r.Columna,
		Moneda: r.Moneda, TipoCambio: r.TipoCambio, Exportacion: r.Exportacion, Base: r.Base, IGV: r.IGV, NoGravado: r.NoGravado,
		ISC: r.ISC, ICBPER: r.ICBPER, Otros: r.Otros, Total: r.Total, RefFecha: r.RefFecha,
		RefTipo: r.RefTipoFiscal, RefSerie: r.RefSerie, RefNumero: r.RefNumero,
		DetraccionNumero: r.DetraccionNumero, DetraccionFecha: r.DetraccionFecha, Anulado: r.Anulado,
	}
}

// registrosPLE downloads the electronic book of the working month.
func (s *Server) registrosPLE(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("libro")
	lb, ok := libros[key]
	if !ok || !sess(r).EsPeru() {
		http.NotFound(w, r)
		return
	}
	ruc := s.empresaRUC(r)
	if !pe.ValidRUC(ruc) {
		setFlash(w, "Registre un RUC válido para la empresa antes de generar el PLE.")
		http.Redirect(w, r, "/empresa", http.StatusSeeOther)
		return
	}
	docs, mes, err := s.registrosDocs(r, key)
	if err != nil {
		s.serverError(w, err)
		return
	}
	se := sess(r)
	var content, libro string
	switch {
	case r.URL.Query().Get("libro") == "080200": // purchases from non-residents: contabb sends it empty
		libro, content = pe.LibroNoDomiciliados, ""
	case key == "compras":
		libro, content = lb.PLE, pe.Compras(se.Anio, mes, docs)
	default:
		libro, content = lb.PLE, pe.Ventas(se.Anio, mes, docs)
	}
	name := pe.FileName(ruc, se.Anio, mes, libro, content != "")
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	io.WriteString(w, content)
}

// registrosCSV exports the month for spreadsheets (UTF-8 with BOM so Excel
// shows accents, semicolons as Excel in Spanish expects).
func (s *Server) registrosCSV(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("libro")
	lb, ok := libros[key]
	if !ok {
		http.NotFound(w, r)
		return
	}
	se := sess(r)
	mes := max(se.Mes, 1)
	list, _, err := s.svc.Registros(r.Context(), se.EmpresaID, lb.Code, se.Anio, mes)
	if err != nil {
		s.serverError(w, err)
		return
	}
	var buf bytes.Buffer
	buf.WriteString("\ufeff")
	cw := csv.NewWriter(&buf)
	cw.Comma = ';'
	cw.Write([]string{"Comprobante", "Fecha emisión", "Fecha vencimiento", "Tipo", "Tipo SUNAT", "Serie", "Número", "Tipo doc.",
		"Nro doc.", "Razón social", "Moneda", "T.C.", "Exportación", "Base imponible", "IGV", "No gravado", "ISC", "ICBPER",
		"Otros", "Total", "Ref. tipo", "Ref. serie", "Ref. número", "Detracción", "Estado"})
	for _, d := range list {
		estado := "Vigente"
		if d.Anulado {
			estado = "Anulado"
		}
		cw.Write([]string{d.Subdiario + "-" + d.Comprobante, fmtDate(d.FechaEmision), fmtDate(d.FechaVenc), d.TipoDoc, d.TipoFiscal,
			d.Serie, d.Numero, d.DocIdentidadTipo, d.DocIdentidad, d.RazonSocial, d.Moneda, d.TipoCambio.Display(),
			d.Exportacion.String(), d.Base.String(), d.IGV.String(), d.NoGravado.String(), d.ISC.String(), d.ICBPER.String(),
			d.Otros.String(), d.Total.String(), d.RefTipo, d.RefSerie, d.RefNumero, d.DetraccionNumero, estado})
	}
	cw.Flush()
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s-%d-%02d.csv"`, key, se.Anio, mes))
	w.Write(buf.Bytes())
}

// registrosSIRE compares the month with the proposal downloaded from SUNAT.
func (s *Server) registrosSIRE(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("libro")
	lb, ok := libros[key]
	if !ok || !sess(r).EsPeru() {
		http.NotFound(w, r)
		return
	}
	se := sess(r)
	data := map[string]any{"Libro": key, "Nombre": lb.Nombre, "Mes": max(se.Mes, 1)}
	// the ticket SUNAT is still preparing, read after any download attempt
	ticket := func() {
		if t, err := s.fac.TicketPendienteSIRE(r.Context(), se.EmpresaID, lb.Code, se.Anio, max(se.Mes, 1)); err == nil && t != nil {
			data["Ticket"] = t
		}
	}
	if r.Method == http.MethodPost {
		r.Body = http.MaxBytesReader(w, r.Body, 32<<20)
		var raw []byte
		var archivo string
		if r.FormValue("origen") == "sunat" {
			// downloaded from the SIRE API with the company's credentials
			var err error
			if raw, err = s.fac.PropuestaSIRE(r.Context(), se.EmpresaID, lb.Code, se.Anio, max(se.Mes, 1),
				r.FormValue("nuevo") == "1"); err != nil {
				msg, ok := msgError(err)
				if !ok {
					msg = err.Error()
				}
				ticket()
				s.render(w, r, "sire", page{Title: "Comparar con SIRE", S: se, Active: "reg-" + key, Data: data, Errors: []string{msg}})
				return
			}
			archivo = "descargada de SUNAT"
		} else {
			file, hdr, err := r.FormFile("propuesta")
			if err != nil {
				s.render(w, r, "sire", page{Title: "Comparar con SIRE", S: se, Active: "reg-" + key, Data: data,
					Errors: []string{"Seleccione el archivo de la propuesta (.txt o .zip)."}})
				return
			}
			raw, err = io.ReadAll(file)
			file.Close()
			if err != nil {
				s.serverError(w, err)
				return
			}
			archivo = hdr.Filename
		}
		prop, err := pe.ParsePropuesta(raw)
		if err != nil {
			s.render(w, r, "sire", page{Title: "Comparar con SIRE", S: se, Active: "reg-" + key, Data: data, Errors: []string{err.Error()}})
			return
		}
		docs, _, err := s.registrosDocs(r, key)
		if err != nil {
			s.serverError(w, err)
			return
		}
		cmp := pe.Comparar(prop, docs, lb.ConDocumento)
		data["Archivo"] = archivo
		data["Propuesta"] = len(prop)
		data["Registro"] = len(docs)
		data["C"] = cmp
	}
	ticket()
	s.render(w, r, "sire", page{Title: "Comparar con SIRE", S: se, Active: "reg-" + key, Data: data})
}

// registrosValidar checks with SUNAT the vouchers of the month not yet
// known as valid.
func (s *Server) registrosValidar(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("libro")
	lb, ok := libros[key]
	if !ok || !sess(r).EsPeru() {
		http.NotFound(w, r)
		return
	}
	se := sess(r)
	res, err := s.fac.ValidarRegistros(r.Context(), se.EmpresaID, lb.Code, se.Anio, max(se.Mes, 1))
	var msg string
	switch {
	case err != nil:
		if m, ok := msgError(err); ok {
			msg = m
		} else {
			msg = err.Error()
		}
	case res.Consultados == 0:
		msg = "No hay comprobantes por validar en el mes."
	default:
		msg = fmt.Sprintf("SUNAT respondió %d de %d comprobantes: %d válidos", res.Consultados-len(res.Errores), res.Consultados, res.Validos)
		if n := len(res.Observados); n > 0 {
			msg += fmt.Sprintf(", %d observados (%s)", n, strings.Join(primeros(res.Observados, 3), "; "))
		}
		if n := len(res.Errores); n > 0 {
			msg += fmt.Sprintf(", %d sin respuesta (%s)", n, strings.Join(primeros(res.Errores, 2), "; "))
		}
		msg += "."
	}
	if res.Omitidos > 0 && err == nil {
		msg += fmt.Sprintf(" %d no se consultaron (sin RUC, otros tipos de documento o más de %d por vez).", res.Omitidos, facturacion.MaxValidar)
	}
	setFlash(w, msg)
	http.Redirect(w, r, "/registros/"+key, http.StatusSeeOther)
}

func primeros(s []string, n int) []string {
	if len(s) > n {
		return append(s[:n:n], "…")
	}
	return s
}

func (s *Server) registroForm(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	reg, err := s.svc.Registro(r.Context(), sess(r).EmpresaID, id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	s.renderRegistroForm(w, r, *reg, nil)
}

func (s *Server) renderRegistroForm(w http.ResponseWriter, r *http.Request, reg contab.Registro, errs []string) {
	key := "compras"
	if reg.Libro == "V" {
		key = "ventas"
	}
	s.render(w, r, "registro_form", page{Title: "Documento del registro", S: sess(r), Active: "reg-" + key, Errors: errs,
		Data: map[string]any{"R": reg, "Libro": key, "Docs": s.tabla(r, contab.TablaTiposDocumento)}})
}

func (s *Server) registroGuardar(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	reg, err := s.svc.Registro(r.Context(), se.EmpresaID, id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	var errs []string
	amount := func(name string) money.Amount {
		a, err := money.ParseAmount(r.FormValue(name))
		if err != nil {
			errs = append(errs, name+": "+err.Error())
		}
		return a
	}
	reg.FechaEmision = parseDate(r.FormValue("fecha_emision"))
	reg.FechaVenc = parseDate(r.FormValue("fecha_venc"))
	reg.TipoDoc = r.FormValue("tipo_doc")
	reg.Serie = r.FormValue("serie")
	reg.Numero = r.FormValue("numero")
	reg.DocIdentidadTipo = r.FormValue("doc_identidad_tipo")
	reg.DocIdentidad = r.FormValue("doc_identidad")
	reg.RazonSocial = strings.ToUpper(strings.TrimSpace(r.FormValue("razon_social")))
	reg.Columna = r.FormValue("columna")
	reg.Exportacion = amount("exportacion")
	reg.Base = amount("base")
	reg.IGV = amount("igv")
	reg.NoGravado = amount("no_gravado")
	reg.ISC = amount("isc")
	reg.ICBPER = amount("icbper")
	reg.Otros = amount("otros")
	reg.Total = amount("total")
	reg.RefFecha = parseDate(r.FormValue("ref_fecha"))
	reg.RefTipo = r.FormValue("ref_tipo")
	reg.RefSerie = strings.ToUpper(strings.TrimSpace(r.FormValue("ref_serie")))
	reg.RefNumero = strings.TrimSpace(r.FormValue("ref_numero"))
	reg.DetraccionNumero = strings.TrimSpace(r.FormValue("detraccion_numero"))
	reg.DetraccionFecha = parseDate(r.FormValue("detraccion_fecha"))
	if len(errs) == 0 {
		err = s.svc.SaveRegistro(r.Context(), se.EmpresaID, *reg)
		var verr contab.ValidationError
		if errors.As(err, &verr) {
			errs = verr
		} else if err != nil {
			s.serverError(w, err)
			return
		}
	}
	if len(errs) > 0 {
		s.renderRegistroForm(w, r, *reg, errs)
		return
	}
	setFlash(w, "Documento "+reg.Serie+"-"+reg.Numero+" actualizado.")
	key := "compras"
	if reg.Libro == "V" {
		key = "ventas"
	}
	http.Redirect(w, r, "/registros/"+key, http.StatusSeeOther)
}

// ---- Datos de la empresa ----

func (s *Server) empresaForm(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	var codigo, nombre, ruc, ganancia, perdida string
	s.pool.QueryRow(r.Context(), `SELECT codigo, nombre, ruc, cta_dif_cambio_ganancia, cta_dif_cambio_perdida FROM empresas WHERE id=$1`, se.EmpresaID).
		Scan(&codigo, &nombre, &ruc, &ganancia, &perdida)
	reglas := se.Localizacion().Registro()
	s.render(w, r, "empresa", page{Title: "Empresa", S: se, Active: "empresa",
		Data: map[string]string{"Codigo": codigo, "Nombre": nombre, "RUC": ruc, "Ganancia": ganancia, "Perdida": perdida,
			"GananciaDef": reglas.DifCambioGanancia, "PerdidaDef": reglas.DifCambioPerdida}})
}

func (s *Server) empresaGuardar(w http.ResponseWriter, r *http.Request) {
	nombre := strings.ToUpper(strings.TrimSpace(r.FormValue("nombre")))
	ruc := strings.TrimSpace(r.FormValue("ruc"))
	if nombre == "" || (ruc != "" && !sess(r).Localizacion().IDFiscalValido(ruc)) {
		setFlash(w, "Indique el nombre y un número de identificación fiscal válido.")
	} else if _, err := s.pool.Exec(r.Context(), `UPDATE empresas SET nombre=$2, ruc=$3 WHERE id=$1`, sess(r).EmpresaID, nombre, ruc); err != nil {
		s.serverError(w, err)
		return
	} else if err := s.svc.GuardarCuentasDifCambio(r.Context(), sess(r).EmpresaID, r.FormValue("dif_ganancia"), r.FormValue("dif_perdida")); err != nil {
		if s.flashError(w, err) {
			return
		}
	} else {
		setFlash(w, "Datos de la empresa guardados.")
	}
	http.Redirect(w, r, "/empresa", http.StatusSeeOther)
}

package web

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"contabb/internal/contab"
	"contabb/internal/money"
)

func (s *Server) comprobantes(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	sub := r.URL.Query().Get("subdiario")
	list, err := s.svc.List(r.Context(), se.EmpresaID, se.Anio, se.Mes, sub)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "comprobantes", page{Title: "Comprobantes", S: se, Active: "comprobantes",
		Data: map[string]any{"Lista": list, "Subdiario": sub, "Subdiarios": s.tabla(r, contab.TablaSubdiarios)}})
}

func (s *Server) comprobanteVer(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	v, err := s.svc.Get(r.Context(), sess(r).EmpresaID, id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	reg, err := s.svc.RegistroDeComprobante(r.Context(), sess(r).EmpresaID, id)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "comprobante_ver", page{Title: "Comprobante " + v.Subdiario + "-" + v.Numero, S: sess(r), Active: "comprobantes",
		Data: map[string]any{"V": v, "Reg": reg}})
}

// formLine mirrors one editable row of the voucher form.
type formLine struct {
	Cuenta, CuentaDesc, Anexo, CentroCosto, DH, Importe, TipoDoc, NumDoc, FechaDoc, FechaVen, Glosa string
}

type voucherForm struct {
	ID                                   int64
	Numero                               string
	Subdiario, Fecha, Moneda, Conversion string
	TipoCambio, Glosa                    string
	Lines                                []formLine
}

func (s *Server) comprobanteForm(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	f := voucherForm{Moneda: "MN", Conversion: contab.ConvVenta, Subdiario: r.URL.Query().Get("subdiario")}
	// default date: today when it falls in the working period, else the 1st of that month
	today := time.Now()
	if today.Year() == se.Anio && int(today.Month()) == se.Mes {
		f.Fecha = today.Format("2006-01-02")
	} else {
		m := max(se.Mes, 1)
		f.Fecha = fmt.Sprintf("%04d-%02d-01", se.Anio, m)
	}
	if idStr := r.PathValue("id"); idStr != "" {
		id, _ := strconv.ParseInt(idStr, 10, 64)
		v, err := s.svc.Get(r.Context(), se.EmpresaID, id)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		if v.Estado == "A" {
			setFlash(w, "El comprobante está anulado; no se puede editar.")
			http.Redirect(w, r, fmt.Sprintf("/comprobantes/%d", id), http.StatusSeeOther)
			return
		}
		for _, l := range v.Lines {
			if l.MN != 0 || l.US != 0 {
				// the form carries no fixed soles: it would lose them
				setFlash(w, "El comprobante tiene importes en soles fijados por la diferencia de cambio; para cambiarlo, anúlelo y regístrelo de nuevo desde su módulo.")
				http.Redirect(w, r, fmt.Sprintf("/comprobantes/%d", id), http.StatusSeeOther)
				return
			}
		}
		f = voucherForm{ID: v.ID, Numero: v.Numero, Subdiario: v.Subdiario, Fecha: v.Fecha.Format("2006-01-02"), Moneda: v.Moneda,
			Conversion: v.Conversion, TipoCambio: v.TipoCambio.String(), Glosa: v.Glosa}
		for _, l := range v.Lines {
			if l.Automatica {
				continue // regenerated on save
			}
			f.Lines = append(f.Lines, formLine{Cuenta: l.Cuenta, CuentaDesc: l.CuentaDesc, Anexo: l.AnexoCodigo, CentroCosto: l.CentroCosto,
				DH: l.DH, Importe: l.Importe.String(), TipoDoc: l.TipoDoc, NumDoc: l.NumDoc, FechaDoc: iso(l.FechaDoc),
				FechaVen: iso(l.FechaVen), Glosa: l.Glosa})
		}
	}
	for len(f.Lines) < 4 {
		f.Lines = append(f.Lines, formLine{DH: "D"})
	}
	s.renderVoucherForm(w, r, f, nil)
}

func iso(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format("2006-01-02")
}

func (s *Server) renderVoucherForm(w http.ResponseWriter, r *http.Request, f voucherForm, errs []string) {
	s.render(w, r, "comprobante_form", page{Title: "Comprobante", S: sess(r), Active: "comprobantes", Errors: errs, Data: map[string]any{
		"F": f, "Subdiarios": s.tabla(r, contab.TablaSubdiarios), "Centros": s.tabla(r, contab.TablaCentrosCosto), "Docs": s.tabla(r, contab.TablaTiposDocumento),
		"TiposAnexo": s.tabla(r, contab.TablaTiposAnexo),
	}})
}

func (s *Server) comprobanteGuardar(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "formulario inválido", http.StatusBadRequest)
		return
	}
	f := voucherForm{
		Subdiario:  r.FormValue("subdiario"),
		Fecha:      r.FormValue("fecha"),
		Moneda:     r.FormValue("moneda"),
		Conversion: r.FormValue("conversion"),
		TipoCambio: r.FormValue("tipo_cambio"),
		Glosa:      strings.ToUpper(strings.TrimSpace(r.FormValue("glosa"))),
	}
	f.ID, _ = strconv.ParseInt(r.FormValue("id"), 10, 64)
	f.Numero = r.FormValue("numero")
	in := contab.VoucherInput{ID: f.ID, Subdiario: f.Subdiario, Fecha: parseDate(f.Fecha), Moneda: f.Moneda, Conversion: f.Conversion, Glosa: f.Glosa}
	var errs []string
	if f.Conversion == contab.ConvEspecial || f.Conversion == contab.ConvFecha {
		rate, err := money.ParseRate(f.TipoCambio)
		if err != nil {
			errs = append(errs, "tipo de cambio: "+err.Error())
		}
		in.TipoCambio = rate
	}
	field := func(name string, i int) string {
		v := r.PostForm[name]
		if i < len(v) {
			return strings.TrimSpace(v[i])
		}
		return ""
	}
	for i := range r.PostForm["cuenta"] {
		fl := formLine{
			Cuenta: field("cuenta", i), CuentaDesc: field("cuenta_desc", i), Anexo: field("anexo", i), CentroCosto: field("cc", i),
			DH: field("dh", i), Importe: field("importe", i), TipoDoc: field("tipo_doc", i), NumDoc: field("num_doc", i),
			FechaDoc: field("fecha_doc", i), FechaVen: field("fecha_ven", i), Glosa: strings.ToUpper(field("glosa_linea", i)),
		}
		if fl.Cuenta == "" && fl.Importe == "" {
			continue // blank row
		}
		f.Lines = append(f.Lines, fl)
		imp, err := money.ParseAmount(fl.Importe)
		if err != nil {
			errs = append(errs, fmt.Sprintf("línea %d: importe inválido", len(f.Lines)))
		}
		in.Lines = append(in.Lines, contab.LineInput{Cuenta: fl.Cuenta, AnexoCodigo: fl.Anexo, CentroCosto: fl.CentroCosto, DH: fl.DH,
			Importe: imp, TipoDoc: fl.TipoDoc, NumDoc: fl.NumDoc, FechaDoc: parseDate(fl.FechaDoc), FechaVen: parseDate(fl.FechaVen),
			Glosa: fl.Glosa})
	}
	if len(errs) == 0 {
		id, notice, err := s.svc.SaveWithNotice(r.Context(), se.EmpresaID, se.UsuarioID, in)
		var verr contab.ValidationError
		if errors.As(err, &verr) {
			errs = verr
		} else if err != nil {
			s.serverError(w, err)
			return
		} else {
			v, _ := s.svc.Get(r.Context(), se.EmpresaID, id)
			msg := "Comprobante guardado."
			if v != nil {
				msg = fmt.Sprintf("Comprobante %s-%s guardado.", v.Subdiario, v.Numero)
			}
			if notice != "" {
				msg += " " + notice
			}
			setFlash(w, msg)
			if r.FormValue("siguiente") == "1" {
				http.Redirect(w, r, "/comprobantes/nuevo?subdiario="+f.Subdiario, http.StatusSeeOther)
				return
			}
			http.Redirect(w, r, fmt.Sprintf("/comprobantes/%d", id), http.StatusSeeOther)
			return
		}
	}
	for len(f.Lines) < 2 {
		f.Lines = append(f.Lines, formLine{DH: "D"})
	}
	s.renderVoucherForm(w, r, f, errs)
}

func (s *Server) comprobanteAnular(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	err := s.svc.Annul(r.Context(), sess(r).EmpresaID, id)
	var verr contab.ValidationError
	if errors.As(err, &verr) {
		setFlash(w, verr.Error())
	} else if err != nil {
		s.serverError(w, err)
		return
	} else {
		setFlash(w, "Comprobante anulado.")
	}
	http.Redirect(w, r, fmt.Sprintf("/comprobantes/%d", id), http.StatusSeeOther)
}

// ---- Reportes ----

type reportParams struct {
	Desde, Hasta int
	Moneda       string
	CtaDesde     string
	CtaHasta     string
	Digitos      int
}

func readParams(r *http.Request, se *session) reportParams {
	q := r.URL.Query()
	p := reportParams{
		Desde:    atoi(q.Get("desde"), se.Mes),
		Hasta:    atoi(q.Get("hasta"), se.Mes),
		Moneda:   q.Get("moneda"),
		CtaDesde: strings.TrimSpace(q.Get("cta_desde")),
		CtaHasta: strings.TrimSpace(q.Get("cta_hasta")),
		Digitos:  atoi(q.Get("digitos"), 0),
	}
	if p.Moneda != "US" {
		p.Moneda = "MN"
	}
	p.Desde = min(max(p.Desde, 0), 12)
	p.Hasta = min(max(p.Hasta, p.Desde), 12)
	return p
}

func (s *Server) reporteDiario(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	p := readParams(r, se)
	d, err := s.svc.Diario(r.Context(), se.EmpresaID, se.Anio, p.Desde, p.Hasta, p.Moneda)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "diario", page{Title: "Libro diario", S: se, Active: "diario", Data: map[string]any{"P": p, "D": d}})
}

func (s *Server) reporteMayor(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	p := readParams(r, se)
	hasta := p.CtaHasta
	if hasta != "" {
		hasta += "99999999"[:8-min(len(hasta), 8)] // include sub-accounts of the upper bound
	}
	m, err := s.svc.Mayor(r.Context(), se.EmpresaID, se.Anio, p.Desde, p.Hasta, p.CtaDesde, hasta, p.Moneda)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "mayor", page{Title: "Libro mayor", S: se, Active: "mayor", Data: map[string]any{"P": p, "M": m}})
}

func (s *Server) reporteBalance(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	p := readParams(r, se)
	b, err := s.svc.Balance(r.Context(), se.EmpresaID, se.Anio, p.Hasta, p.Digitos, p.Moneda)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "balance", page{Title: "Balance de comprobación", S: se, Active: "balance", Data: map[string]any{"P": p, "B": b}})
}

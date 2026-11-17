package web

import (
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"contabb/internal/compras"
	"contabb/internal/contab"
	"contabb/internal/cumplimiento"
	"contabb/internal/money"
	"contabb/internal/series"
)

// flashError shows a validation error as the flash message, or answers a
// server error; it reports whether the request was answered.
func (s *Server) flashError(w http.ResponseWriter, err error) bool {
	msg, ok := msgError(err)
	if !ok {
		s.serverError(w, err)
		return true
	}
	setFlash(w, msg)
	return false
}

func idDe(r *http.Request, campo string) int64 {
	id, _ := strconv.ParseInt(r.PathValue(campo), 10, 64)
	return id
}

// formCol reads the i-th value of a repeated form field.
func formCol(r *http.Request, k string, i int) string {
	if v := r.Form[k]; i < len(v) {
		return v[i]
	}
	return ""
}

func hoy() time.Time {
	t := time.Now().In(time.FixedZone("PET", -5*3600))
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

// ---- requerimientos ----

func (s *Server) requerimientos(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	f := compras.Filtro{Anio: se.Anio, Mes: se.Mes, Estado: r.URL.Query().Get("estado"), Texto: r.URL.Query().Get("q")}
	list, err := s.cmp.Requerimientos(r.Context(), se.EmpresaID, f)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "requerimientos", page{Title: "Requerimientos", S: se, Active: "compras-req", Data: map[string]any{"Lista": list, "F": f}})
}

func (s *Server) requerimientoVer(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	q, err := s.cmp.Requerimiento(r.Context(), se.EmpresaID, idDe(r, "id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	s.render(w, r, "requerimiento_ver", page{Title: "Requerimiento", S: se, Active: "compras-req", Data: map[string]any{
		"Q": q, "C": compras.Comparar(q)}})
}

func (s *Server) requerimientoForm(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	q := compras.Requerimiento{Fecha: hoy()}
	if id := idDe(r, "id"); id != 0 {
		var err error
		if q, err = s.cmp.Requerimiento(r.Context(), se.EmpresaID, id); err != nil {
			http.NotFound(w, r)
			return
		}
		if !q.Editable() {
			http.Redirect(w, r, fmt.Sprintf("/compras/requerimientos/%d", id), http.StatusSeeOther)
			return
		}
	}
	s.renderRequerimientoForm(w, r, q, nil)
}

func (s *Server) renderRequerimientoForm(w http.ResponseWriter, r *http.Request, q compras.Requerimiento, errs []string) {
	for len(q.Lineas) < 3 {
		q.Lineas = append(q.Lineas, compras.RequerimientoLinea{Unidad: "NIU"})
	}
	s.render(w, r, "requerimiento_form", page{Title: "Requerimiento", S: sess(r), Active: "compras-req", Errors: errs,
		Data: map[string]any{"Q": q, "Centros": s.tabla(r, contab.TablaCentrosCosto)}})
}

func (s *Server) requerimientoGuardar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	r.ParseForm()
	id, _ := strconv.ParseInt(r.FormValue("id"), 10, 64)
	q := compras.Requerimiento{ID: id, Fecha: fechaDe(r, "fecha"), Solicitante: r.FormValue("solicitante"), CentroCosto: r.FormValue("centro_costo"),
		Motivo: r.FormValue("motivo"), FechaRequerida: fechaDe(r, "fecha_requerida")}
	for i := range r.Form["l_descripcion"] {
		q.Lineas = append(q.Lineas, compras.RequerimientoLinea{Producto: formCol(r, "l_producto", i), Descripcion: formCol(r, "l_descripcion", i),
			Unidad: formCol(r, "l_unidad", i), Cantidad: formCol(r, "l_cantidad", i)})
	}
	nuevo, err := s.cmp.GuardarRequerimiento(r.Context(), se.EmpresaID, se.UsuarioID, q)
	if err != nil {
		msg, ok := msgError(err)
		if !ok {
			s.serverError(w, err)
			return
		}
		s.renderRequerimientoForm(w, r, q, strings.Split(msg, "; "))
		return
	}
	setFlash(w, "Requerimiento guardado: queda pendiente de aprobación.")
	http.Redirect(w, r, fmt.Sprintf("/compras/requerimientos/%d", nuevo), http.StatusSeeOther)
}

func (s *Server) requerimientoRevisar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	id := idDe(r, "id")
	aprobar := r.FormValue("decision") == "aprobar"
	if err := s.cmp.RevisarRequerimiento(r.Context(), se.EmpresaID, se.UsuarioID, id, aprobar, r.FormValue("nota")); err != nil {
		if s.flashError(w, err) {
			return
		}
	} else if aprobar {
		setFlash(w, "Requerimiento aprobado: ya puede registrar las cotizaciones.")
	} else {
		setFlash(w, "Requerimiento rechazado.")
	}
	http.Redirect(w, r, fmt.Sprintf("/compras/requerimientos/%d", id), http.StatusSeeOther)
}

func (s *Server) requerimientoAnular(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	id := idDe(r, "id")
	if err := s.cmp.AnularRequerimiento(r.Context(), sess(r).EmpresaID, id); err != nil {
		if s.flashError(w, err) {
			return
		}
	} else {
		setFlash(w, "Requerimiento anulado.")
	}
	http.Redirect(w, r, fmt.Sprintf("/compras/requerimientos/%d", id), http.StatusSeeOther)
}

// ---- cotizaciones ----

func (s *Server) cotizacionForm(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	var c compras.Cotizacion
	var q compras.Requerimiento
	var err error
	if id := idDe(r, "cot"); id != 0 {
		c, q, err = s.cmp.Cotizacion(r.Context(), se.EmpresaID, id)
	} else {
		q, err = s.cmp.Requerimiento(r.Context(), se.EmpresaID, idDe(r, "id"))
		c = compras.Cotizacion{RequerimientoID: q.ID, Fecha: hoy(), ProveedorTipoDoc: "6", Moneda: "PEN"}
		for i := range q.Lineas {
			c.Precios = append(c.Precios, compras.CotizacionLinea{Linea: i + 1, TipoIGV: 1})
		}
	}
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if !q.Cotizable() || c.Elegida {
		setFlash(w, "Solo se registran cotizaciones de los requerimientos aprobados que aún no tienen orden de compra.")
		http.Redirect(w, r, fmt.Sprintf("/compras/requerimientos/%d", q.ID), http.StatusSeeOther)
		return
	}
	s.renderCotizacionForm(w, r, c, q, nil)
}

func (s *Server) renderCotizacionForm(w http.ResponseWriter, r *http.Request, c compras.Cotizacion, q compras.Requerimiento, errs []string) {
	s.render(w, r, "cotizacion_form", page{Title: "Cotización", S: sess(r), Active: "compras-req", Errors: errs,
		Data: map[string]any{"C": c, "Q": q}})
}

func (s *Server) cotizacionGuardar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	r.ParseForm()
	id, _ := strconv.ParseInt(r.FormValue("id"), 10, 64)
	req, _ := strconv.ParseInt(r.FormValue("requerimiento_id"), 10, 64)
	c := compras.Cotizacion{ID: id, RequerimientoID: req, Fecha: fechaDe(r, "fecha"), Referencia: r.FormValue("referencia"),
		ProveedorTipoDoc: r.FormValue("proveedor_tipo_doc"), ProveedorDoc: r.FormValue("proveedor_doc"), ProveedorNombre: r.FormValue("proveedor_nombre"),
		ProveedorEmail: r.FormValue("proveedor_email"), Moneda: r.FormValue("moneda"), CondicionPago: r.FormValue("condicion_pago"),
		PlazoEntrega: atoi(r.FormValue("plazo_entrega"), 0), Validez: fechaDe(r, "validez"), Observaciones: r.FormValue("observaciones")}
	for i := range r.Form["p_valor"] {
		c.Precios = append(c.Precios, compras.CotizacionLinea{Linea: i + 1, ValorUnitario: formCol(r, "p_valor", i),
			TipoIGV: atoi(formCol(r, "p_tipo_igv", i), 1)})
	}
	if _, err := s.cmp.GuardarCotizacion(r.Context(), se.EmpresaID, c); err != nil {
		msg, ok := msgError(err)
		if !ok {
			s.serverError(w, err)
			return
		}
		q, err := s.cmp.Requerimiento(r.Context(), se.EmpresaID, req)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		s.renderCotizacionForm(w, r, c, q, strings.Split(msg, "; "))
		return
	}
	setFlash(w, "Cotización guardada.")
	http.Redirect(w, r, fmt.Sprintf("/compras/requerimientos/%d#comparativo", req), http.StatusSeeOther)
}

func (s *Server) cotizacionEliminar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	req, err := s.cmp.EliminarCotizacion(r.Context(), sess(r).EmpresaID, idDe(r, "cot"))
	if err != nil {
		if s.flashError(w, err) {
			return
		}
	} else {
		setFlash(w, "Cotización eliminada.")
	}
	http.Redirect(w, r, fmt.Sprintf("/compras/requerimientos/%d", req), http.StatusSeeOther)
}

// cotizacionOrden makes the purchase order from the chosen quote.
func (s *Server) cotizacionOrden(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	cot := idDe(r, "cot")
	id, err := s.cmp.GenerarOrden(r.Context(), se.EmpresaID, se.UsuarioID, cot, hoy())
	if err != nil {
		if s.flashError(w, err) {
			return
		}
		c, _, _ := s.cmp.Cotizacion(r.Context(), se.EmpresaID, cot)
		http.Redirect(w, r, fmt.Sprintf("/compras/requerimientos/%d", c.RequerimientoID), http.StatusSeeOther)
		return
	}
	setFlash(w, "Orden de compra generada con la cotización elegida. Revísela antes de enviarla al proveedor.")
	http.Redirect(w, r, fmt.Sprintf("/compras/ordenes/%d", id), http.StatusSeeOther)
}

// ---- aprobación y recepción de órdenes ----

func (s *Server) compraAprobar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	id := idDe(r, "id")
	if err := s.cmp.Aprobar(r.Context(), se.EmpresaID, se.UsuarioID, id); err != nil {
		if s.flashError(w, err) {
			return
		}
	} else {
		setFlash(w, "Orden de compra aprobada.")
	}
	http.Redirect(w, r, fmt.Sprintf("/compras/ordenes/%d", id), http.StatusSeeOther)
}

func (s *Server) compraRecibir(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	id := idDe(r, "id")
	r.ParseForm()
	rc := compras.Recepcion{Fecha: fechaDe(r, "fecha"), Guia: r.FormValue("guia"), Almacen: r.FormValue("almacen"),
		Observaciones: r.FormValue("observaciones")}
	for i := range r.Form["r_cantidad"] {
		venc, _ := time.Parse("2006-01-02", formCol(r, "r_vencimiento", i))
		rc.Lineas = append(rc.Lineas, compras.RecepcionLinea{Linea: i + 1, Cantidad: formCol(r, "r_cantidad", i), Lote: formCol(r, "r_lote", i), Series: series.Parse(formCol(r, "r_series", i)),
			Vencimiento: venc})
	}
	if _, err := s.cmp.Recibir(r.Context(), se.EmpresaID, se.UsuarioID, id, rc); err != nil {
		if s.flashError(w, err) {
			return
		}
	} else {
		setFlash(w, "Recepción registrada.")
	}
	http.Redirect(w, r, fmt.Sprintf("/compras/ordenes/%d#recepciones", id), http.StatusSeeOther)
}

func (s *Server) recepcionAnular(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	id := idDe(r, "id")
	if err := s.cmp.AnularRecepcion(r.Context(), sess(r).EmpresaID, id, idDe(r, "rec")); err != nil {
		if s.flashError(w, err) {
			return
		}
	} else {
		setFlash(w, "Recepción anulada.")
	}
	http.Redirect(w, r, fmt.Sprintf("/compras/ordenes/%d#recepciones", id), http.StatusSeeOther)
}

// ---- cuentas por pagar y programación de pagos ----

func (s *Server) porPagar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	f := compras.FiltroCxP{Hasta: fechaDe(r, "hasta"), Texto: r.URL.Query().Get("q"), Moneda: r.URL.Query().Get("moneda")}
	if f.Hasta.IsZero() {
		f.Hasta = hoy()
	}
	docs, err := s.cmp.CuentasPorPagar(r.Context(), se.EmpresaID, f)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "cuentas_pagar", page{Title: "Cuentas por pagar", S: se, Active: "compras-cxp", Data: map[string]any{
		"Docs": docs, "F": f, "Resumen": compras.Resumir(docs), "Tramos": compras.Tramos}})
}

func (s *Server) pagos(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	f := compras.Filtro{Anio: se.Anio, Mes: se.Mes, Estado: r.URL.Query().Get("estado")}
	list, err := s.cmp.Programaciones(r.Context(), se.EmpresaID, f)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "pagos", page{Title: "Programación de pagos", S: se, Active: "compras-pagos", Data: map[string]any{"Lista": list, "F": f}})
}

// propuesta is an open payable with the payment proposed for it.
type propuesta struct {
	compras.Documento
	Elegido                        bool
	Importe, Detraccion, Retencion money.Amount
	Codigo                         string // of the detracción
}

// opcionDetraccion is a good or service of SUNAT table 54 to choose.
type opcionDetraccion struct {
	Codigo, Nombre string
	Tasa           float64
}

// opcionesDetraccion lists the goods and services of TasasDetraccion by code.
func opcionesDetraccion() []opcionDetraccion {
	var out []opcionDetraccion
	for c, t := range compras.TasasDetraccion {
		out = append(out, opcionDetraccion{c, compras.NombresDetraccion[c], t})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Codigo < out[j].Codigo })
	return out
}

func (s *Server) pagoForm(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	moneda := r.URL.Query().Get("moneda")
	if moneda != "US" {
		moneda = "MN"
	}
	s.renderPagoForm(w, r, compras.Programacion{Fecha: hoy(), Moneda: moneda}, nil, nil)
}

// renderPagoForm shows the open payables of the batch's currency, with the
// payment proposed for each (or what the user chose, after an error).
func (s *Server) renderPagoForm(w http.ResponseWriter, r *http.Request, p compras.Programacion, elegidos map[string]compras.PagoLinea, errs []string) {
	se := sess(r)
	cfg, err := s.cmp.Config(r.Context(), se.EmpresaID)
	if err != nil {
		s.serverError(w, err)
		return
	}
	docs, err := s.cmp.CuentasPorPagar(r.Context(), se.EmpresaID, compras.FiltroCxP{Moneda: p.Moneda, Texto: r.URL.Query().Get("q")})
	if err != nil {
		s.serverError(w, err)
		return
	}
	var props []propuesta
	for _, d := range docs {
		if d.PorProgramar() <= 0 {
			continue
		}
		pr := propuesta{Documento: d, Importe: d.PorProgramar()}
		if l, ok := elegidos[d.Clave()]; ok {
			pr.Elegido, pr.Importe, pr.Detraccion, pr.Retencion, pr.Codigo = true, l.Importe, l.Detraccion, l.Retencion, l.DetraccionCodigo
		} else {
			pr.Detraccion, pr.Retencion = s.cmp.Sugerir(r.Context(), se.EmpresaID, cfg, d)
		}
		if pr.Codigo == "" {
			pr.Codigo = s.cmp.CodigoDetraccion(r.Context(), se.EmpresaID, d)
		}
		props = append(props, pr)
	}
	s.render(w, r, "pago_form", page{Title: "Programar pagos", S: se, Active: "compras-pagos", Errors: errs,
		Data: map[string]any{"P": p, "Docs": props, "Q": r.URL.Query().Get("q"), "Detracciones": opcionesDetraccion()}})
}

func (s *Server) pagoGuardar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	r.ParseForm()
	p := compras.Programacion{Fecha: fechaDe(r, "fecha"), Moneda: r.FormValue("moneda"), CuentaCaja: r.FormValue("cuenta_caja"),
		AnexoCaja: r.FormValue("anexo_caja"), Referencia: r.FormValue("referencia"), Observaciones: r.FormValue("observaciones")}
	monto := func(v string) money.Amount {
		a, _ := money.ParseAmount(strings.ReplaceAll(strings.TrimSpace(v), ",", ""))
		return a
	}
	elegidos := map[string]compras.PagoLinea{}
	for _, k := range r.Form["doc"] {
		parts := strings.SplitN(k, "|", 4)
		if len(parts) != 4 {
			continue
		}
		l := compras.PagoLinea{Cuenta: parts[0], Anexo: parts[1], TipoDoc: parts[2], NumDoc: parts[3], Importe: monto(r.FormValue("importe_" + k)),
			Detraccion: monto(r.FormValue("detraccion_" + k)), Retencion: monto(r.FormValue("retencion_" + k)),
			DetraccionCodigo: r.FormValue("detraccion_codigo_" + k)}
		p.Lineas = append(p.Lineas, l)
		elegidos[k] = l
	}
	id, err := s.cmp.GuardarProgramacion(r.Context(), se.EmpresaID, se.UsuarioID, p)
	if err != nil {
		msg, ok := msgError(err)
		if !ok {
			s.serverError(w, err)
			return
		}
		s.renderPagoForm(w, r, p, elegidos, strings.Split(msg, "; "))
		return
	}
	setFlash(w, "Pagos programados: quedan pendientes de aprobación.")
	http.Redirect(w, r, fmt.Sprintf("/compras/pagos/%d", id), http.StatusSeeOther)
}

func (s *Server) pagoVer(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	p, err := s.cmp.Programacion(r.Context(), se.EmpresaID, idDe(r, "id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	rets, _ := s.fac.RetencionesDePago(r.Context(), se.EmpresaID, p.ID)
	abonos, cargo, hayCargo, err := s.cmp.Abonos(r.Context(), se.EmpresaID, p)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "pago_ver", page{Title: "Programación de pagos", S: se, Active: "compras-pagos", Data: map[string]any{"P": p, "Retenciones": rets,
		"Abonos": abonos, "Cargo": cargo, "HayCargo": hayCargo, "NombresDetraccion": compras.NombresDetraccion}})
}

// pagoDetracciones downloads SUNAT's mass deposit file of a batch's SPOT deposits.
func (s *Server) pagoDetracciones(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	id := idDe(r, "id")
	nombre, data, err := s.cmp.ArchivoDetracciones(r.Context(), sess(r).EmpresaID, id, hoy())
	if err != nil {
		if s.flashError(w, err) {
			return
		}
		http.Redirect(w, r, fmt.Sprintf("/compras/pagos/%d", id), http.StatusSeeOther)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=us-ascii")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, nombre))
	w.Write(data)
}

func (s *Server) pagoAprobar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	id := idDe(r, "id")
	if err := s.cmp.AprobarProgramacion(r.Context(), se.EmpresaID, se.UsuarioID, id); err != nil {
		if s.flashError(w, err) {
			return
		}
	} else {
		setFlash(w, "Programación aprobada: ya se puede pagar.")
	}
	http.Redirect(w, r, fmt.Sprintf("/compras/pagos/%d", id), http.StatusSeeOther)
}

func (s *Server) pagoAnular(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	id := idDe(r, "id")
	if err := s.cmp.AnularProgramacion(r.Context(), sess(r).EmpresaID, id); err != nil {
		if s.flashError(w, err) {
			return
		}
	} else {
		setFlash(w, "Programación anulada.")
	}
	http.Redirect(w, r, fmt.Sprintf("/compras/pagos/%d", id), http.StatusSeeOther)
}

// pagoPagar posts the payment of an approved batch.
func (s *Server) pagoPagar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	id := idDe(r, "id")
	r.ParseForm()
	vid, aviso, err := s.cmp.Pagar(r.Context(), se.EmpresaID, se.UsuarioID, id, fechaDe(r, "fecha"), r.Form["constancia"])
	if err != nil {
		if s.flashError(w, err) {
			return
		}
		http.Redirect(w, r, fmt.Sprintf("/compras/pagos/%d", id), http.StatusSeeOther)
		return
	}
	setFlash(w, strings.TrimSpace("Pago registrado: se generó el asiento en el subdiario de pagos. "+aviso))
	http.Redirect(w, r, fmt.Sprintf("/comprobantes/%d", vid), http.StatusSeeOther)
}

// ---- proveedores ----

func (s *Server) proveedores(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	q := r.URL.Query().Get("q")
	list, err := s.cmp.Proveedores(r.Context(), se.EmpresaID, q)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "proveedores", page{Title: "Proveedores", S: se, Active: "compras-prov", Data: map[string]any{"Lista": list, "Q": q}})
}

func (s *Server) proveedorVer(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	doc := r.PathValue("doc")
	p, err := s.cmp.Proveedor(r.Context(), se.EmpresaID, doc)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	cuentas, err := s.cmp.CuentasProveedor(r.Context(), se.EmpresaID, doc)
	if err != nil {
		s.serverError(w, err)
		return
	}
	bancos, err := s.cmp.Bancos(r.Context())
	if err != nil {
		s.serverError(w, err)
		return
	}
	evs, err := s.cmp.Evaluaciones(r.Context(), se.EmpresaID, doc)
	if err != nil {
		s.serverError(w, err)
		return
	}
	ords, err := s.cmp.OrdenesDe(r.Context(), se.EmpresaID, doc)
	if err != nil {
		s.serverError(w, err)
		return
	}
	docs, err := s.cmp.CuentasPorPagar(r.Context(), se.EmpresaID, compras.FiltroCxP{Texto: doc})
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "proveedor_ver", page{Title: "Proveedor", S: se, Active: "compras-prov", Data: map[string]any{
		"P": p, "Evaluaciones": evs, "Ordenes": ords, "Docs": docs, "Hoy": hoy(), "Cuentas": cuentas, "Bancos": bancos, "TiposCuenta": compras.TiposCuenta,
		"Cumplimientos": s.cuVinculos(r, cumplimiento.Vinculo{ProveedorDoc: doc}), "Plazo": s.cuPlazo(r, doc)}})
}

// proveedorCuenta adds a bank account to a supplier.
func (s *Server) proveedorCuenta(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	doc := r.PathValue("doc")
	c := compras.CuentaProveedor{ProveedorDoc: doc, Banco: r.FormValue("banco"), Tipo: r.FormValue("tipo"), Moneda: r.FormValue("moneda"),
		Numero: r.FormValue("numero"), CCI: r.FormValue("cci"), Principal: r.FormValue("principal") == "on"}
	if err := s.cmp.GuardarCuentaProveedor(r.Context(), sess(r).EmpresaID, c); err != nil {
		if s.flashError(w, err) {
			return
		}
	} else {
		setFlash(w, "Cuenta bancaria registrada.")
	}
	http.Redirect(w, r, "/compras/proveedores/"+url.PathEscape(doc)+"#cuentas", http.StatusSeeOther)
}

func (s *Server) proveedorCuentaEliminar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	doc := r.PathValue("doc")
	if err := s.cmp.EliminarCuentaProveedor(r.Context(), sess(r).EmpresaID, int(idDe(r, "id"))); err != nil {
		s.serverError(w, err)
		return
	}
	setFlash(w, "Cuenta bancaria eliminada.")
	http.Redirect(w, r, "/compras/proveedores/"+url.PathEscape(doc)+"#cuentas", http.StatusSeeOther)
}

func (s *Server) proveedorEvaluar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	doc := r.PathValue("doc")
	orden, _ := strconv.ParseInt(r.FormValue("orden_id"), 10, 64)
	e := compras.Evaluacion{ProveedorDoc: doc, Fecha: fechaDe(r, "fecha"), OrdenID: orden, Calidad: atoi(r.FormValue("calidad"), 0),
		Plazo: atoi(r.FormValue("plazo"), 0), Precio: atoi(r.FormValue("precio"), 0), Servicio: atoi(r.FormValue("servicio"), 0),
		Comentario: r.FormValue("comentario")}
	if err := s.cmp.Evaluar(r.Context(), se.EmpresaID, se.UsuarioID, e); err != nil {
		if s.flashError(w, err) {
			return
		}
	} else {
		setFlash(w, "Evaluación registrada.")
	}
	http.Redirect(w, r, "/compras/proveedores/"+doc, http.StatusSeeOther)
}

func (s *Server) evaluacionEliminar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	if err := s.cmp.EliminarEvaluacion(r.Context(), sess(r).EmpresaID, idDe(r, "id")); err != nil {
		s.serverError(w, err)
		return
	}
	setFlash(w, "Evaluación eliminada.")
	http.Redirect(w, r, "/compras/proveedores/"+r.FormValue("doc"), http.StatusSeeOther)
}

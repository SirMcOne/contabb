package web

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"contabb/internal/activos"
	"contabb/internal/contab"
	"contabb/internal/etiquetas"
	"contabb/internal/letras"
	"contabb/internal/money"
)

// ---- letras de cambio ----

func tipoLetras(r *http.Request) string {
	if t := r.FormValue("tipo"); t == letras.Pagar {
		return t
	}
	return letras.Cobrar
}

// fechaConsulta is the date a page computes alerts and suggestions for:
// ?fecha=, else today.
func fechaConsulta(r *http.Request) time.Time {
	if f := parseDate(r.URL.Query().Get("fecha")); !f.IsZero() {
		return f
	}
	n := time.Now()
	return time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, time.UTC)
}

func (s *Server) letrasLista(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	q := r.URL.Query()
	filtro := s.filtroEtiquetas(r)
	f := letras.Filtro{Tipo: tipoLetras(r), Texto: q.Get("q"), Estado: q.Get("estado"), Etiqueta: filtro["Etiqueta"].(int)}
	if f.Estado == "" {
		f.Estado = "pendientes"
	}
	if f.Estado == "todas" {
		f.Estado = ""
	}
	list, err := s.let.Letras(r.Context(), se.EmpresaID, f)
	if err != nil {
		s.serverError(w, err)
		return
	}
	hoy := fechaConsulta(r)
	_, total, err := s.let.Antiguedad(r.Context(), se.EmpresaID, f.Tipo, hoy, f.Etiqueta)
	if err != nil {
		s.serverError(w, err)
		return
	}
	titulo := map[string]string{letras.Cobrar: "Letras por cobrar", letras.Pagar: "Letras por pagar"}[f.Tipo]
	s.render(w, r, "letras", page{Title: titulo, S: se, Active: "letras-" + f.Tipo, Data: map[string]any{
		"Lista": list, "F": f, "Estado": q.Get("estado"), "Total": total, "Hoy": hoy, "Filtro": filtro}})
}

func (s *Server) letraCanjeForm(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	ctx := r.Context()
	q := r.URL.Query()
	hoy := fechaConsulta(r)
	c := letras.Canje{Tipo: tipoLetras(r), Fecha: hoy, Cantidad: 3, PrimerVencimiento: hoy.AddDate(0, 1, 0), Metodo: letras.Constante}
	c.UnidadVentaID, _ = strconv.ParseInt(q.Get("venta"), 10, 64)
	c.ActivoID, _ = strconv.ParseInt(q.Get("activo"), 10, 64)
	// a unit sale or an asset purchase prefills what it finances
	if c.UnidadVentaID != 0 {
		c.Tipo = letras.Cobrar
		if u, err := s.act.Unidad(ctx, se.EmpresaID, int64(atoi(q.Get("unidad"), 0))); err == nil {
			for _, v := range s.ventasDe(r, u.ID) {
				if v.ID == c.UnidadVentaID {
					c.Fecha, c.Principal, c.Glosa = v.Fecha, v.PrecioVenta, v.Glosa
				}
			}
		}
	}
	if c.ActivoID != 0 {
		c.Tipo = letras.Pagar
		if a, err := s.act.Activo(ctx, se.EmpresaID, c.ActivoID); err == nil {
			c.Fecha, c.Principal = a.FechaAdquisicion, a.Costo.Cents()
			c.Glosa = strings.ToUpper("COMPRA " + a.Codigo + " " + a.Descripcion)
			c.PrimerVencimiento = a.FechaAdquisicion.AddDate(0, 1, 0)
		}
	}
	s.renderCanje(w, r, c, nil, false)
}

func (s *Server) ventasDe(r *http.Request, unidad int64) []activos.VentaUnidad {
	v, _ := s.act.Ventas(r.Context(), sess(r).EmpresaID, unidad)
	return v
}

func (s *Server) renderCanje(w http.ResponseWriter, r *http.Request, c letras.Canje, errs []string, revisado bool) {
	se := sess(r)
	cfg, _ := s.let.Config(r.Context(), se.EmpresaID)
	s.render(w, r, "letras_canje_form", page{Title: "Canje por letras", S: se, Active: "letras-" + c.Tipo, Errors: errs,
		Data: map[string]any{"C": c, "Cfg": cfg, "Revisado": revisado, "Numeros": strings.Join(c.Numeros, ", ")}})
}

func (s *Server) letraCanjeGuardar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	f := func(k string) string { return strings.TrimSpace(r.FormValue(k)) }
	var errs []string
	c := letras.Canje{Tipo: tipoLetras(r), Fecha: parseDate(f("fecha")), AnexoCodigo: f("anexo"), CtaOrigen: f("cta_origen"),
		DocTipo: f("doc_tipo"), DocNumero: f("doc_numero"), DocVencimiento: parseDate(f("doc_vencimiento")), Metodo: f("metodo"),
		Glosa: f("glosa"), Cantidad: atoi(f("cantidad"), 0), PrimerVencimiento: parseDate(f("primer_vencimiento")), Dias: atoi(f("dias"), 0)}
	c.UnidadVentaID, _ = strconv.ParseInt(f("venta"), 10, 64)
	c.ActivoID, _ = strconv.ParseInt(f("activo"), 10, 64)
	principal, err := money.ParseAmount(f("principal"))
	if err != nil {
		errs = append(errs, "importe: "+err.Error())
	}
	c.Principal = principal
	c.Tasa = leerRate(&errs, "tasa", f("tasa"))
	for _, n := range strings.FieldsFunc(f("numeros"), func(r rune) bool { return r == ',' || r == ' ' || r == '\n' }) {
		c.Numeros = append(c.Numeros, n)
	}
	if len(errs) > 0 {
		s.renderCanje(w, r, c, errs, false)
		return
	}
	if f("confirmar") != "1" {
		plan, err := s.let.Planificar(r.Context(), se.EmpresaID, c)
		if err != nil {
			msg, ok := msgError(err)
			if !ok {
				s.serverError(w, err)
				return
			}
			s.renderCanje(w, r, c, strings.Split(msg, "; "), false)
			return
		}
		s.renderCanje(w, r, plan, nil, true)
		return
	}
	hecho, err := s.let.Canjear(r.Context(), se.EmpresaID, se.UsuarioID, c)
	if err != nil {
		msg, ok := msgError(err)
		if !ok {
			s.serverError(w, err)
			return
		}
		s.renderCanje(w, r, c, strings.Split(msg, "; "), false)
		return
	}
	setFlash(w, fmt.Sprintf("Canje registrado: %d letras por %s.", len(hecho.Cuotas), hecho.Total().Display()))
	http.Redirect(w, r, fmt.Sprintf("/letras/canjes/%d", hecho.ID), http.StatusSeeOther)
}

func (s *Server) letraCanjeVer(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	c, err := s.let.Canje(r.Context(), se.EmpresaID, id)
	if err != nil {
		if _, ok := msgError(err); ok {
			http.NotFound(w, r)
			return
		}
		s.serverError(w, err)
		return
	}
	list, err := s.let.Letras(r.Context(), se.EmpresaID, letras.Filtro{CanjeID: id})
	if err != nil {
		s.serverError(w, err)
		return
	}
	var total, interes money.Amount
	for _, l := range list {
		if l.RenovadaDe == 0 {
			total += l.Importe
			interes += l.Interes
		}
	}
	s.render(w, r, "letras_canje", page{Title: "Canje " + c.DocTipo + " " + c.DocNumero, S: se, Active: "letras-" + c.Tipo,
		Data: map[string]any{"C": c, "Lista": list, "Total": total, "Interes": interes}})
}

func (s *Server) letraCanjeAnular(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	c, _ := s.let.Canje(r.Context(), se.EmpresaID, id)
	if err := s.let.AnularCanje(r.Context(), se.EmpresaID, id); err != nil {
		msg, ok := msgError(err)
		if !ok {
			s.serverError(w, err)
			return
		}
		setFlash(w, msg)
		http.Redirect(w, r, fmt.Sprintf("/letras/canjes/%d", id), http.StatusSeeOther)
		return
	}
	setFlash(w, "Canje anulado y su asiento anulado.")
	http.Redirect(w, r, "/letras?tipo="+c.Tipo, http.StatusSeeOther)
}

func (s *Server) letraVer(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	ctx := r.Context()
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	l, err := s.let.Letra(ctx, se.EmpresaID, id)
	if err != nil {
		if _, ok := msgError(err); ok {
			http.NotFound(w, r)
			return
		}
		s.serverError(w, err)
		return
	}
	evs, err := s.let.Eventos(ctx, se.EmpresaID, id)
	if err != nil {
		s.serverError(w, err)
		return
	}
	cfg, _ := s.let.Config(ctx, se.EmpresaID)
	fecha := fechaConsulta(r)
	nuevoVenc := fecha.AddDate(0, 1, 0)
	sugerido, _ := s.let.InteresRenovacion(ctx, se.EmpresaID, id, fecha, nuevoVenc, 0)
	var anterior string
	if l.RenovadaDe != 0 {
		if a, err := s.let.Letra(ctx, se.EmpresaID, l.RenovadaDe); err == nil {
			anterior = a.Numero
		}
	}
	s.render(w, r, "letra", page{Title: "Letra " + l.Numero, S: se, Active: "letras-" + l.Tipo, Data: map[string]any{
		"L": l, "Eventos": evs, "Fecha": fecha, "Mora": letras.InteresMoratorio(l, fecha, cfg.TasaMoratoria), "Cfg": cfg,
		"NuevoVencimiento": nuevoVenc, "InteresRenovacion": sugerido, "Anterior": anterior, "Dias": l.DiasVencida(fecha),
		"PlazoProtesto": l.Vencimiento.AddDate(0, 0, letras.DiasProtesto), "Etq": s.bloqueEtiquetas(r, etiquetas.Letra, l.ID, se.Puede("letras"))}})
}

// letraOperacion runs the operations of a bill.
func (s *Server) letraOperacion(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	ctx := r.Context()
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	volver := fmt.Sprintf("/letras/%d", id)
	f := func(k string) string { return strings.TrimSpace(r.FormValue(k)) }
	monto := func(k string) (money.Amount, error) {
		if f(k) == "" {
			return 0, nil
		}
		return money.ParseAmount(f(k))
	}
	interes, ierr := monto("interes")
	if ierr != nil {
		setFlash(w, "Interés: "+ierr.Error())
		http.Redirect(w, r, volver, http.StatusSeeOther)
		return
	}
	e := letras.Evento{Fecha: parseDate(f("fecha")), Banco: f("banco"), NumeroUnico: f("numero_unico"), Cuenta: f("cuenta"),
		CuentaAnexo: f("cuenta_anexo"), Interes: interes, Glosa: f("glosa")}
	var msg string
	var err error
	switch r.PathValue("accion") {
	case "cobranza":
		e.Tipo = f("modalidad")
		_, err = s.let.EnviarCobranza(ctx, se.EmpresaID, se.UsuarioID, id, e)
		msg = "Letra enviada a cobranza."
	case "cartera":
		_, err = s.let.RetornarCartera(ctx, se.EmpresaID, se.UsuarioID, id, e)
		msg = "Letra devuelta a cartera."
	case "descuento":
		_, err = s.let.Descontar(ctx, se.EmpresaID, se.UsuarioID, id, e)
		msg = "Descuento registrado."
	case "cancelacion-banco":
		_, err = s.let.CancelacionBanco(ctx, se.EmpresaID, se.UsuarioID, id, e)
		msg = "Cancelación al banco registrada."
	case "devolucion-banco":
		_, err = s.let.DevolucionBanco(ctx, se.EmpresaID, se.UsuarioID, id, e)
		msg = "Devolución del banco registrada: la letra queda protestada."
	case "protesto":
		_, err = s.let.Protestar(ctx, se.EmpresaID, se.UsuarioID, id, e)
		msg = "Protesto registrado."
	case "pago":
		_, err = s.let.Pagar(ctx, se.EmpresaID, se.UsuarioID, id, e)
		msg = "Pago registrado."
	case "renovar":
		amort, aerr := monto("amortizacion")
		if aerr != nil {
			setFlash(w, "Amortización: "+aerr.Error())
			http.Redirect(w, r, volver, http.StatusSeeOther)
			return
		}
		var nueva letras.Letra
		nueva, err = s.let.Renovar(ctx, se.EmpresaID, se.UsuarioID, id, letras.Renovacion{Fecha: e.Fecha, Vencimiento: parseDate(f("vencimiento")),
			Amortizacion: amort, Interes: interes, Cuenta: e.Cuenta, CuentaAnexo: e.CuentaAnexo, Numero: f("numero"), Glosa: e.Glosa})
		if err == nil {
			msg, volver = fmt.Sprintf("Letra renovada por la %s de %s.", nueva.Numero, nueva.Importe.Display()), fmt.Sprintf("/letras/%d", nueva.ID)
		}
	case "anular-evento":
		err, msg = s.let.AnularEvento(ctx, se.EmpresaID, id), "Último movimiento anulado."
	case "datos":
		err, msg = s.let.ActualizarDatos(ctx, se.EmpresaID, id, e.Banco, e.NumeroUnico), "Datos actualizados."
	default:
		http.NotFound(w, r)
		return
	}
	if err != nil {
		m, ok := msgError(err)
		if !ok {
			s.serverError(w, err)
			return
		}
		msg = m
	}
	setFlash(w, msg)
	http.Redirect(w, r, volver, http.StatusSeeOther)
}

func (s *Server) letrasDevengo(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	devs, err := s.let.Devengos(r.Context(), se.EmpresaID, se.Anio)
	if err != nil {
		s.serverError(w, err)
		return
	}
	var pendientes []letras.Letra
	hecho := false
	if se.Mes >= 1 {
		if pendientes, err = s.let.PorDevengar(r.Context(), se.EmpresaID, se.Anio, se.Mes); err != nil {
			s.serverError(w, err)
			return
		}
		for _, d := range devs {
			hecho = hecho || d.Mes == se.Mes
		}
	}
	var pagar, cobrar money.Amount
	for _, l := range pendientes {
		if l.Tipo == letras.Pagar {
			pagar += l.Interes
		} else {
			cobrar += l.Interes
		}
	}
	s.render(w, r, "letras_devengo", page{Title: "Devengo de intereses de letras", S: se, Active: "letras-devengo", Data: map[string]any{
		"Devengos": devs, "Pendientes": pendientes, "Pagar": pagar, "Cobrar": cobrar, "Hecho": hecho}})
}

func (s *Server) letrasDevengar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	var msg string
	var err error
	if r.FormValue("accion") == "eliminar" {
		err, msg = s.let.EliminarDevengo(r.Context(), se.EmpresaID, se.Anio, se.Mes), "Devengo eliminado y su asiento anulado."
	} else {
		var d letras.Devengo
		d, err = s.let.Devengar(r.Context(), se.EmpresaID, se.UsuarioID, se.Anio, se.Mes)
		msg = fmt.Sprintf("Intereses devengados: %d letras, gasto %s, ingreso %s.", d.Letras, d.Pagar.Display(), d.Cobrar.Display())
	}
	if err != nil {
		m, ok := msgError(err)
		if !ok {
			s.serverError(w, err)
			return
		}
		msg = "No se devengó: " + m
	}
	setFlash(w, msg)
	http.Redirect(w, r, "/letras/devengo", http.StatusSeeOther)
}

func (s *Server) letrasReporte(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	ctx := r.Context()
	cual := r.PathValue("cual")
	tipo := tipoLetras(r)
	corte := fechaConsulta(r)
	filtro := s.filtroEtiquetas(r)
	data := map[string]any{"Cual": cual, "Tipo": tipo, "Corte": corte, "Tramos": letras.Tramos, "Filtro": filtro}
	var titulo string
	switch cual {
	case "antiguedad":
		filas, total, err := s.let.Antiguedad(ctx, se.EmpresaID, tipo, corte, filtro["Etiqueta"].(int))
		if err != nil {
			s.serverError(w, err)
			return
		}
		if r.URL.Query().Get("formato") == "csv" {
			antiguedadCSV(w, tipo, corte, filas, total)
			return
		}
		data["Filas"], data["Total"] = filas, total
		titulo = "Antigüedad de letras " + map[string]string{letras.Cobrar: "por cobrar", letras.Pagar: "por pagar"}[tipo]
	case "protesto":
		vencidas, proximas, err := s.let.PorProtestar(ctx, se.EmpresaID, corte, 7)
		if err != nil {
			s.serverError(w, err)
			return
		}
		data["Vencidas"], data["Proximas"] = vencidas, proximas
		titulo = "Letras por protestar y por vencer"
	case "devengo":
		filas, total, err := s.let.CuadroDevengo(ctx, se.EmpresaID, tipo, corte)
		if err != nil {
			s.serverError(w, err)
			return
		}
		data["Filas"], data["Total"] = filas, total
		titulo = "Cuadro de intereses diferidos " + map[string]string{letras.Cobrar: "(49) de letras por cobrar", letras.Pagar: "(37) de letras por pagar"}[tipo]
	default:
		http.NotFound(w, r)
		return
	}
	s.render(w, r, "letras_reportes", page{Title: titulo, S: se, Active: "letras-reportes", Data: data})
}

func antiguedadCSV(w http.ResponseWriter, tipo string, corte time.Time, filas []letras.FilaAntiguedad, total letras.FilaAntiguedad) {
	var buf bytes.Buffer
	buf.WriteString("\ufeff")
	cw := csv.NewWriter(&buf)
	cw.Comma = ';'
	cab := []string{"Anexo", "Nombre", "Letras"}
	for _, t := range letras.Tramos {
		cab = append(cab, "Por vencer "+t)
	}
	for _, t := range letras.Tramos {
		cab = append(cab, "Vencidas "+t)
	}
	cw.Write(append(cab, "En descuento", "Total"))
	fila := func(f letras.FilaAntiguedad) {
		row := []string{f.AnexoCodigo, f.AnexoNombre, strconv.Itoa(f.Letras)}
		for _, v := range f.PorVencer {
			row = append(row, v.String())
		}
		for _, v := range f.Vencidas {
			row = append(row, v.String())
		}
		cw.Write(append(row, f.Descuento.String(), f.Total.String()))
	}
	for _, f := range filas {
		fila(f)
	}
	total.AnexoNombre = "TOTAL"
	fila(total)
	cw.Flush()
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="letras-%s-antiguedad-%s.csv"`, tipo, corte.Format("20060102")))
	w.Write(buf.Bytes())
}

func (s *Server) letrasConfig(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	cfg, err := s.let.Config(r.Context(), se.EmpresaID)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.renderLetrasConfig(w, r, cfg, nil)
}

func (s *Server) renderLetrasConfig(w http.ResponseWriter, r *http.Request, cfg letras.Config, errs []string) {
	s.render(w, r, "letras_config", page{Title: "Configuración de letras", S: sess(r), Active: "letras-config", Errors: errs,
		Data: map[string]any{"Cfg": cfg, "Subdiarios": s.tabla(r, contab.TablaSubdiarios), "Documentos": s.tabla(r, contab.TablaTiposDocumento)}})
}

func (s *Server) letrasConfigGuardar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	f := func(k string) string { return strings.TrimSpace(r.FormValue(k)) }
	var errs []string
	cfg := letras.Config{Subdiario: f("subdiario"), TipoDocumento: f("tipo_documento"), CtaCartera: f("cta_cartera"), CtaCobranza: f("cta_cobranza"),
		CtaDescuento: f("cta_descuento"), CtaFinanciamiento: f("cta_financiamiento"), CtaPagar: f("cta_pagar"), CtaIntDifPagar: f("cta_int_dif_pagar"),
		CtaIntDifCobrar: f("cta_int_dif_cobrar"), CtaGastoInteres: f("cta_gasto_interes"), CtaIngresoInteres: f("cta_ingreso_interes")}
	cfg.TasaMoratoria = leerRate(&errs, "tasa moratoria", f("tasa_moratoria"))
	if len(errs) == 0 {
		if err := s.let.GuardarConfig(r.Context(), se.EmpresaID, cfg); err != nil {
			msg, ok := msgError(err)
			if !ok {
				s.serverError(w, err)
				return
			}
			errs = strings.Split(msg, "; ")
		}
	}
	if len(errs) > 0 {
		s.renderLetrasConfig(w, r, cfg, errs)
		return
	}
	setFlash(w, "Configuración guardada.")
	http.Redirect(w, r, "/letras/config", http.StatusSeeOther)
}

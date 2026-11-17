package web

import (
	"bytes"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"contabb/internal/compras"
	"contabb/internal/contab"
	"contabb/internal/correo"
	"contabb/internal/localization/pe/see"
	"contabb/internal/money"
)

// ---- órdenes de compra ----

func fechaDe(r *http.Request, campo string) time.Time {
	t, _ := time.Parse("2006-01-02", r.FormValue(campo))
	return t
}

func (s *Server) comprasOrdenes(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	f := compras.Filtro{Anio: se.Anio, Mes: se.Mes, Estado: r.URL.Query().Get("estado"), Texto: r.URL.Query().Get("q")}
	list, err := s.cmp.Ordenes(r.Context(), se.EmpresaID, f)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "compras_ordenes", page{Title: "Órdenes de compra", S: se, Active: "compras-ordenes", Data: map[string]any{
		"Lista": list, "F": f}})
}

func (s *Server) compraVer(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	o, err := s.cmp.Orden(r.Context(), se.EmpresaID, id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	data := map[string]any{"O": o, "Hoy": time.Now().Format("2006-01-02"), "Documentos": s.tabla(r, contab.TablaTiposDocumento)}
	if s.inv.Activo(r.Context(), se.EmpresaID) {
		data["Inventario"] = true
		data["Almacenes"], _ = s.inv.Almacenes(r.Context(), se.EmpresaID, true)
	}
	s.render(w, r, "compra_ver", page{Title: "Orden de compra", S: se, Active: "compras-ordenes", Data: data})
}

// compraForm shows a new purchase order or one still to be registered.
func (s *Server) compraForm(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	cfg, err := s.cmp.Config(r.Context(), se.EmpresaID)
	if err != nil {
		s.serverError(w, err)
		return
	}
	o := compras.Orden{Fecha: time.Now(), ProveedorTipoDoc: "6", Moneda: "PEN", CondicionPago: cfg.CondicionPago}
	if id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64); id != 0 {
		if o, err = s.cmp.Orden(r.Context(), se.EmpresaID, id); err != nil {
			http.NotFound(w, r)
			return
		}
		if !o.Editable() {
			http.Redirect(w, r, fmt.Sprintf("/compras/ordenes/%d", id), http.StatusSeeOther)
			return
		}
	}
	s.renderCompraForm(w, r, o, nil)
}

func (s *Server) renderCompraForm(w http.ResponseWriter, r *http.Request, o compras.Orden, errs []string) {
	for len(o.Lineas) < 3 {
		o.Lineas = append(o.Lineas, compras.Linea{Unidad: "NIU", TipoIGV: 1})
	}
	s.render(w, r, "compra_form", page{Title: "Orden de compra", S: sess(r), Active: "compras-ordenes", Errors: errs,
		Data: map[string]any{"O": o, "Centros": s.tabla(r, contab.TablaCentrosCosto)}})
}

func (s *Server) compraGuardar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	id, _ := strconv.ParseInt(r.FormValue("id"), 10, 64)
	o := compras.Orden{ID: id, Fecha: fechaDe(r, "fecha"), ProveedorTipoDoc: r.FormValue("proveedor_tipo_doc"),
		ProveedorDoc: r.FormValue("proveedor_doc"), ProveedorNombre: r.FormValue("proveedor_nombre"), ProveedorEmail: r.FormValue("proveedor_email"),
		Moneda: r.FormValue("moneda"), CondicionPago: strings.TrimSpace(r.FormValue("condicion_pago")), FechaEntrega: fechaDe(r, "fecha_entrega"),
		LugarEntrega: strings.TrimSpace(r.FormValue("lugar_entrega")), Observaciones: strings.TrimSpace(r.FormValue("observaciones"))}
	col := func(k string, i int) string {
		if v := r.Form[k]; i < len(v) {
			return v[i]
		}
		return ""
	}
	for i := range r.Form["l_descripcion"] {
		o.Lineas = append(o.Lineas, compras.Linea{Producto: col("l_producto", i), Descripcion: col("l_descripcion", i), Unidad: col("l_unidad", i),
			Cantidad: col("l_cantidad", i), ValorUnitario: col("l_valor", i), TipoIGV: atoi(col("l_tipo_igv", i), 1),
			Cuenta: col("l_cuenta", i), CentroCosto: col("l_centro", i)})
	}
	nuevo, err := s.cmp.Guardar(r.Context(), se.EmpresaID, se.UsuarioID, o)
	if err != nil {
		msg, ok := msgError(err)
		if !ok {
			s.serverError(w, err)
			return
		}
		s.renderCompraForm(w, r, o, strings.Split(msg, "; "))
		return
	}
	setFlash(w, "Orden de compra guardada.")
	http.Redirect(w, r, fmt.Sprintf("/compras/ordenes/%d", nuevo), http.StatusSeeOther)
}

func (s *Server) compraAnular(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	msg := "Orden de compra anulada."
	if err := s.cmp.Anular(r.Context(), sess(r).EmpresaID, id); err != nil {
		m, ok := msgError(err)
		if !ok {
			s.serverError(w, err)
			return
		}
		msg = m
	}
	setFlash(w, msg)
	http.Redirect(w, r, fmt.Sprintf("/compras/ordenes/%d", id), http.StatusSeeOther)
}

// compraRegistrar registers the order as a purchase with the supplier's invoice.
func (s *Server) compraRegistrar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	f := compras.Factura{TipoDoc: r.FormValue("doc_tipo"), Numero: r.FormValue("doc_numero"), Emision: fechaDe(r, "emision"),
		Vencimiento: fechaDe(r, "vencimiento"), FechaContable: fechaDe(r, "fecha_contable"), TipoCambio: r.FormValue("tipo_cambio"),
		Total: r.FormValue("total")}
	vid, aviso, err := s.cmp.Registrar(r.Context(), se.EmpresaID, se.UsuarioID, id, f)
	if err != nil {
		msg, ok := msgError(err)
		if !ok {
			s.serverError(w, err)
			return
		}
		setFlash(w, msg)
		http.Redirect(w, r, fmt.Sprintf("/compras/ordenes/%d", id), http.StatusSeeOther)
		return
	}
	setFlash(w, strings.TrimSpace("Compra registrada: se generó el asiento y entró al registro de compras. "+aviso))
	http.Redirect(w, r, fmt.Sprintf("/comprobantes/%d", vid), http.StatusSeeOther)
}

// datosCompra gathers what the printed order and its mail show.
func (s *Server) datosCompra(r *http.Request, id int64) (map[string]any, error) {
	se := sess(r)
	o, err := s.cmp.Orden(r.Context(), se.EmpresaID, id)
	if err != nil {
		return nil, err
	}
	cfg, err := s.fac.Config(r.Context(), se.EmpresaID)
	if err != nil {
		return nil, err
	}
	return map[string]any{"O": o, "C": cfg, "Letras": see.Letras(o.Total.String(), o.Moneda)}, nil
}

func (s *Server) compraImpresion(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	data, err := s.datosCompra(r, id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	s.render(w, r, "compra_impresion", page{Title: "Orden de compra", S: sess(r), Active: "compras-ordenes", Data: data})
}

// compraCorreo mails the order to the supplier.
func (s *Server) compraCorreo(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	volver := fmt.Sprintf("/compras/ordenes/%d", id)
	para, err := correo.Direcciones(r.FormValue("para"))
	if err != nil || len(para) == 0 {
		setFlash(w, "Escriba el correo del proveedor.")
		http.Redirect(w, r, volver, http.StatusSeeOther)
		return
	}
	data, err := s.datosCompra(r, id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	o := data["O"].(compras.Orden)
	if o.Estado == compras.Anulada {
		setFlash(w, "La orden está anulada.")
		http.Redirect(w, r, volver, http.StatusSeeOther)
		return
	}
	cuenta, err := s.fac.CuentaCorreo(r.Context(), se.EmpresaID)
	if err != nil {
		setFlash(w, err.Error())
		http.Redirect(w, r, volver, http.StatusSeeOther)
		return
	}
	var html bytes.Buffer
	if err := s.pages["compra_impresion"].ExecuteTemplate(&html, "correo_compra", page{Data: data}); err != nil {
		s.serverError(w, err)
		return
	}
	if err := correo.Enviar(r.Context(), cuenta, correo.Mensaje{Para: para, Asunto: fmt.Sprintf("Orden de compra %s", o.Codigo()),
		HTML: html.String()}); err != nil {
		setFlash(w, "No se pudo enviar el correo: "+err.Error())
		http.Redirect(w, r, volver, http.StatusSeeOther)
		return
	}
	if err := s.cmp.MarcarEnviada(r.Context(), se.EmpresaID, id, strings.Join(para, ", ")); err != nil {
		s.serverError(w, err)
		return
	}
	setFlash(w, "Orden enviada a "+strings.Join(para, ", ")+".")
	http.Redirect(w, r, volver, http.StatusSeeOther)
}

// ---- configuración de compras ----

func (s *Server) comprasConfig(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	cfg, err := s.cmp.Config(r.Context(), sess(r).EmpresaID)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.renderComprasConfig(w, r, cfg, nil)
}

func (s *Server) renderComprasConfig(w http.ResponseWriter, r *http.Request, cfg compras.Config, errs []string) {
	cuentas, err := s.cmp.CuentasEmpresa(r.Context(), sess(r).EmpresaID)
	if err != nil {
		s.serverError(w, err)
		return
	}
	bancos, err := s.cmp.Bancos(r.Context())
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "compras_config", page{Title: "Configuración de compras", S: sess(r), Active: "compras-config", Errors: errs,
		Data: map[string]any{"Cfg": cfg, "Subdiarios": s.tabla(r, contab.TablaSubdiarios), "Cuentas": cuentas, "Bancos": bancos}})
}

// comprasCuenta sets the bank and number of one of the company's accounts 10.
func (s *Server) comprasCuenta(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	c := compras.CuentaEmpresa{Cuenta: r.FormValue("cuenta"), Banco: r.FormValue("banco"), Numero: r.FormValue("numero"), CCI: r.FormValue("cci")}
	if err := s.cmp.GuardarCuentaEmpresa(r.Context(), sess(r).EmpresaID, c); err != nil {
		if s.flashError(w, err) {
			return
		}
	} else {
		setFlash(w, "Cuenta bancaria guardada.")
	}
	http.Redirect(w, r, "/compras/config#cuentas", http.StatusSeeOther)
}

func (s *Server) comprasCuentaEliminar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	if err := s.cmp.EliminarCuentaEmpresa(r.Context(), sess(r).EmpresaID, r.FormValue("cuenta")); err != nil {
		s.serverError(w, err)
		return
	}
	setFlash(w, "Cuenta bancaria eliminada.")
	http.Redirect(w, r, "/compras/config#cuentas", http.StatusSeeOther)
}

func (s *Server) comprasConfigGuardar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	cfg := compras.Config{Inventario: r.FormValue("inventario") == "on", Subdiario: r.FormValue("subdiario"), CtaPagarMN: r.FormValue("cta_pagar_mn"),
		CtaPagarME: r.FormValue("cta_pagar_me"), CtaIGV: r.FormValue("cta_igv"), CtaCompras: r.FormValue("cta_compras"),
		CondicionPago: r.FormValue("condicion_pago"), ExigirRecepcion: r.FormValue("exigir_recepcion") == "on",
		SubdiarioPagos: r.FormValue("subdiario_pagos"), CtaDetracciones: r.FormValue("cta_detracciones"),
		AgenteRetencion: r.FormValue("agente_retencion") == "on", CtaRetenciones: r.FormValue("cta_retenciones")}
	var errs []string
	if v := strings.ReplaceAll(strings.TrimSpace(r.FormValue("aprobacion_monto")), ",", ""); v != "" {
		a, err := money.ParseAmount(v)
		if err != nil {
			errs = append(errs, "el monto que requiere aprobación no es un importe válido")
		}
		cfg.AprobacionMonto = a
	}
	if len(errs) > 0 {
		s.renderComprasConfig(w, r, cfg, errs)
		return
	}
	if err := s.cmp.GuardarConfig(r.Context(), sess(r).EmpresaID, cfg); err != nil {
		msg, ok := msgError(err)
		if !ok {
			s.serverError(w, err)
			return
		}
		s.renderComprasConfig(w, r, cfg, strings.Split(msg, "; "))
		return
	}
	setFlash(w, "Configuración de compras guardada.")
	http.Redirect(w, r, "/compras/config", http.StatusSeeOther)
}

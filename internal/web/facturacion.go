package web

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"html/template"
	"io"
	"net/http"
	"fmt"
	"strconv"
	"strings"
	"time"

	"contabb/internal/contab"
	"contabb/internal/correo"
	"contabb/internal/facturacion"
	"contabb/internal/localization/pe/cpe"
	"contabb/internal/localization/pe/see"
	"contabb/internal/planilla"
	"contabb/internal/secreto"
	"contabb/internal/series"

	"rsc.io/qr"
)

// UsarClaveMaestra enables storing invoicing credentials.
func (s *Server) UsarClaveMaestra(caja *secreto.Caja) {
	s.fac = facturacion.New(s.pool, s.svc, caja)
	s.pln = planilla.New(s.pool, s.svc, caja)
	s.cajaLista = caja != nil
	s.prepararFacturacion()
}

// UsarCorreo sets the server's mail account, for companies without their own.
func (s *Server) UsarCorreo(c correo.Config) {
	s.correoGlobal = c
	s.fac.CorreoGlobal = c
}

func (s *Server) prepararFacturacion() {
	s.fac.CorreoGlobal = s.correoGlobal
	s.fac.Representar = s.impresionHTML
}

// soloPeru answers 404 for companies outside Peru: electronic vouchers
// follow SUNAT rules.
func soloPeru(w http.ResponseWriter, r *http.Request) bool {
	if !sess(r).EsPeru() {
		http.NotFound(w, r)
		return false
	}
	return true
}

func msgError(err error) (string, bool) {
	var ve contab.ValidationError
	var ce cpe.Errores
	switch {
	case errors.As(err, &ve):
		return ve.Error(), true
	case errors.As(err, &ce):
		return ce.Error(), true
	case errors.Is(err, secreto.ErrSinClave):
		return err.Error(), true
	}
	return "", false
}

// ---- configuración ----

func (s *Server) facturacionConfig(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	cfg, err := s.fac.Config(r.Context(), se.EmpresaID)
	if err != nil {
		s.serverError(w, err)
		return
	}
	series, err := s.fac.Series(r.Context(), se.EmpresaID)
	if err != nil {
		s.serverError(w, err)
		return
	}
	tramos, err := s.fac.TramosIGV(r.Context(), se.EmpresaID)
	if err != nil {
		s.serverError(w, err)
		return
	}
	var tramo facturacion.TramoIGV
	if id, _ := strconv.ParseInt(r.URL.Query().Get("tasa"), 10, 64); id != 0 {
		for _, t := range tramos {
			if t.ID == id {
				tramo = t
			}
		}
	}
	s.render(w, r, "facturacion_config", page{Title: "Facturación electrónica", S: se, Active: "fac-config", Data: map[string]any{
		"C": cfg, "Series": series, "Tipos": facturacion.TiposSerie, "Subdiarios": s.tabla(r, contab.TablaSubdiarios), "Caja": s.cajaLista,
		"Tramos": tramos, "Tramo": tramo, "TasaHoy": s.fac.TasaHoy(r.Context(), se.EmpresaID),
	}})
}

// facturacionTasa saves a period of the IGV rate.
func (s *Server) facturacionTasa(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	t := facturacion.TramoIGV{Desde: fechaDe(r, "desde"), Porcentaje: r.FormValue("porcentaje"), BaseLegal: r.FormValue("base_legal")}
	t.ID, _ = strconv.ParseInt(r.FormValue("id"), 10, 64)
	if h := fechaDe(r, "hasta"); !h.IsZero() {
		t.Hasta = &h
	}
	if err := s.fac.GuardarTramoIGV(r.Context(), sess(r).EmpresaID, t); err != nil {
		msg, ok := msgError(err)
		if !ok {
			s.serverError(w, err)
			return
		}
		setFlash(w, msg)
		http.Redirect(w, r, "/facturacion/config?tasa="+r.FormValue("id")+"#tasa-igv", http.StatusSeeOther)
		return
	}
	setFlash(w, "Tasa del IGV guardada.")
	http.Redirect(w, r, "/facturacion/config#tasa-igv", http.StatusSeeOther)
}

func (s *Server) facturacionTasaEliminar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err := s.fac.EliminarTramoIGV(r.Context(), sess(r).EmpresaID, id); err != nil {
		msg, ok := msgError(err)
		if !ok {
			s.serverError(w, err)
			return
		}
		setFlash(w, msg)
	} else {
		setFlash(w, "Tasa del IGV eliminada.")
	}
	http.Redirect(w, r, "/facturacion/config#tasa-igv", http.StatusSeeOther)
}

// facturacionRecalcular lists (GET) or applies (POST) the change of the
// catalogue's values so their prices with IGV survive a change of rate.
func (s *Server) facturacionRecalcular(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	anterior, nueva := r.FormValue("anterior"), r.FormValue("nueva")
	if anterior == "" && nueva == "" {
		anterior, nueva = facturacion.TasaGeneral, s.fac.TasaHoy(r.Context(), se.EmpresaID)
	}
	aplicar := r.Method == http.MethodPost
	var errs []string
	var cambios []facturacion.CambioValor
	var err error
	consultado := aplicar || r.URL.Query().Has("anterior") || anterior != nueva
	if consultado {
		cambios, err = s.fac.RecalcularValores(r.Context(), se.EmpresaID, anterior, nueva, aplicar)
	}
	if err != nil {
		msg, ok := msgError(err)
		if !ok {
			s.serverError(w, err)
			return
		}
		errs = append(errs, msg)
	} else if aplicar {
		setFlash(w, fmt.Sprintf("Se recalcularon %d valores del catálogo y de las listas de precios.", len(cambios)))
		http.Redirect(w, r, "/facturacion/config#tasa-igv", http.StatusSeeOther)
		return
	}
	s.render(w, r, "fac_recalcular", page{Title: "Recalcular valores", S: se, Active: "fac-config", Errors: errs, Data: map[string]any{
		"Anterior": anterior, "Nueva": nueva, "Cambios": cambios, "Consultado": consultado,
	}})
}

func (s *Server) facturacionConfigGuardar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := r.ParseMultipartForm(1 << 20); err != nil && !errors.Is(err, http.ErrNotMultipart) {
		setFlash(w, "Formulario o certificado demasiado grande.")
		http.Redirect(w, r, "/facturacion/config", http.StatusSeeOther)
		return
	}
	f := r.FormValue
	c := facturacion.Config{EmpresaID: se.EmpresaID, Canal: f("canal"), Ambiente: f("ambiente"), NubefactRuta: f("nubefact_ruta"),
		SolUsuario: strings.ToUpper(f("sol_usuario")), EnviarCliente: f("enviar_cliente") == "on", FormatoPDF: f("formato_pdf"),
		Subdiario: f("subdiario"), CtaCobrarMN: f("cta_cobrar_mn"), CtaCobrarME: f("cta_cobrar_me"), CtaIGV: f("cta_igv"),
		CtaVentas: f("cta_ventas"), CtaISC: f("cta_isc"), CtaICBPER: f("cta_icbper"), CtaOtrosCargos: f("cta_otros_cargos"),
		CtaAnticipos: f("cta_anticipos"), CtaPercepcion: f("cta_percepcion"), NombreComercial: f("nombre_comercial"),
		Ubigeo: strings.TrimSpace(f("ubigeo")), Direccion: f("direccion"), Urbanizacion: f("urbanizacion"), Distrito: f("distrito"),
		Provincia: f("provincia"), Departamento: f("departamento"), Establecimiento: strings.TrimSpace(f("establecimiento")),
		CuentaDetracciones: f("cuenta_detracciones")}
	c.APIClientID, c.SMTPServidor, c.SMTPPuerto = f("api_client_id"), f("smtp_servidor"), atoi(f("smtp_puerto"), 587)
	c.SMTPUsuario, c.SMTPRemitente = f("smtp_usuario"), f("smtp_remitente")
	cred := facturacion.Credenciales{NubefactToken: f("nubefact_token"), ClaveSOL: f("sol_clave"), CertificadoClave: f("certificado_clave"),
		APISecreto: f("api_client_secret"), SMTPClave: f("smtp_clave")}
	if file, _, err := r.FormFile("certificado"); err == nil {
		cred.Certificado, _ = io.ReadAll(io.LimitReader(file, 512<<10))
		file.Close()
	}
	if err := s.fac.GuardarConfig(r.Context(), c, cred); err != nil {
		if msg, ok := msgError(err); ok {
			setFlash(w, msg)
		} else {
			s.serverError(w, err)
			return
		}
	} else {
		setFlash(w, "Configuración de facturación guardada.")
	}
	http.Redirect(w, r, "/facturacion/config", http.StatusSeeOther)
}

func (s *Server) facturacionSerie(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	x := facturacion.Serie{Serie: r.FormValue("serie"), Tipo: r.FormValue("tipo"), Ultimo: atoi(r.FormValue("ultimo"), 0),
		Activo: r.FormValue("activo") == "on"}
	if err := s.fac.GuardarSerie(r.Context(), sess(r).EmpresaID, x); err != nil {
		if msg, ok := msgError(err); ok {
			setFlash(w, msg)
		} else {
			s.serverError(w, err)
			return
		}
	} else {
		setFlash(w, "Serie "+strings.ToUpper(x.Serie)+" guardada.")
	}
	http.Redirect(w, r, "/facturacion/config", http.StatusSeeOther)
}

// ---- comprobantes ----

func (s *Server) cpeLista(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	list, err := s.fac.Lista(r.Context(), se.EmpresaID, se.Anio, se.Mes)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "cpe_lista", page{Title: "Comprobantes electrónicos", S: se, Active: "cpe", Data: map[string]any{
		"Lista": list, "Tipos": cpe.NombreTipo}})
}

func (s *Server) cpeVer(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	d, err := s.fac.Documento(r.Context(), sess(r).EmpresaID, id)
	if err != nil {
		if _, ok := msgError(err); ok {
			http.NotFound(w, r)
			return
		}
		s.serverError(w, err)
		return
	}
	var ctaVentas, canal string
	if cfg, err := s.fac.Config(r.Context(), sess(r).EmpresaID); err == nil {
		ctaVentas, canal = cfg.CtaVentas, cfg.Canal
	}
	guias, err := s.fac.GuiasDeCPE(r.Context(), sess(r).EmpresaID, id)
	if err != nil {
		s.serverError(w, err)
		return
	}
	ordenes, err := s.fac.OrdenesDeCPE(r.Context(), sess(r).EmpresaID, id)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "cpe_ver", page{Title: "Comprobante electrónico", S: sess(r), Active: "cpe", Data: map[string]any{
		"D": d, "Tipos": cpe.NombreTipo, "CtaVentas": ctaVentas, "Guias": guias, "Ordenes": ordenes, "Canal": canal}})
}

// cpeForm shows a new voucher (optionally copying another one) or a draft.
func (s *Server) cpeForm(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	v := cpe.Comprobante{Tipo: cpe.Factura, FechaEmision: time.Now().Format("2006-01-02"), Moneda: "PEN", Operacion: 1,
		PorcentajeIGV: s.fac.TasaHoy(r.Context(), se.EmpresaID), ClienteTipoDoc: "6", Items: []cpe.Item{{Unidad: "NIU", Cantidad: "1", TipoIGV: 1}}}
	var id int64
	origen := r.PathValue("id")
	if origen == "" {
		origen = r.URL.Query().Get("copiar")
	}
	if pid, _ := strconv.ParseInt(r.URL.Query().Get("plantilla"), 10, 64); pid != 0 && origen == "" {
		p, err := s.fac.Plantilla(r.Context(), se.EmpresaID, pid)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		v.Items, v.Observaciones = p.Items, p.Observaciones
	}
	if origen != "" {
		oid, _ := strconv.ParseInt(origen, 10, 64)
		d, err := s.fac.Documento(r.Context(), se.EmpresaID, oid)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		v = d.Datos
		if r.PathValue("id") != "" {
			if !d.Editable() {
				http.Redirect(w, r, "/cpe/"+origen, http.StatusSeeOther)
				return
			}
			id = oid
		} else {
			v.Numero, v.FechaEmision = 0, time.Now().Format("2006-01-02")
		}
		if nota := r.URL.Query().Get("nota"); r.PathValue("id") == "" && nota != cpe.NotaCredito && nota != cpe.NotaDebito {
			v.PorcentajeIGV = s.fac.TasaHoy(r.Context(), se.EmpresaID) // a copy is a new sale
		}
		if nota := r.URL.Query().Get("nota"); nota == cpe.NotaCredito || nota == cpe.NotaDebito {
			v.RefTipo, v.RefSerie, v.RefNumero = d.Datos.Tipo, d.Datos.Serie, d.Datos.Numero
			v.Tipo, v.Serie, v.Cuotas = nota, "", nil
		}
	}
	s.renderCPEForm(w, r, id, v, nil)
}

func (s *Server) renderCPEForm(w http.ResponseWriter, r *http.Request, id int64, v cpe.Comprobante, errs []string) {
	se := sess(r)
	series, _ := s.fac.Series(r.Context(), se.EmpresaID)
	extra := ""
	if len(v.Extra) > 0 {
		b, _ := json.MarshalIndent(v.Extra, "", "  ")
		extra = string(b)
	}
	plantillas, _ := s.fac.Plantillas(r.Context(), se.EmpresaID)
	var canal string
	if cfg, err := s.fac.Config(r.Context(), se.EmpresaID); err == nil {
		canal = cfg.Canal
	}
	s.render(w, r, "cpe_form", page{Title: "Comprobante electrónico", S: se, Active: "cpe", Errors: errs, Data: map[string]any{
		"ID": id, "V": v, "Series": series, "Tipos": cpe.NombreTipo, "TiposIGV": cpe.TiposIGV, "Extra": extra, "Plantillas": plantillas, "Canal": canal,
	}})
}

// leerCPE reads the voucher form.
func leerCPE(r *http.Request) (cpe.Comprobante, error) {
	if err := r.ParseForm(); err != nil {
		return cpe.Comprobante{}, err
	}
	f := r.FormValue
	n := func(k string) int { return atoi(f(k), 0) }
	v := cpe.Comprobante{
		Tipo: f("tipo"), Serie: strings.ToUpper(f("serie")), FechaEmision: f("fecha_emision"), FechaVencimiento: f("fecha_vencimiento"),
		ClienteTipoDoc: f("cliente_tipo_doc"), ClienteDoc: strings.TrimSpace(f("cliente_doc")), ClienteNombre: f("cliente_nombre"),
		ClienteDireccion: strings.TrimSpace(f("cliente_direccion")), ClienteEmail: strings.TrimSpace(f("cliente_email")),
		Moneda: f("moneda"), TipoCambio: strings.TrimSpace(f("tipo_cambio")), Operacion: n("operacion"), PorcentajeIGV: f("porcentaje_igv"),
		DescuentoGlobal: strings.TrimSpace(f("descuento_global")), TotalOtrosCargos: strings.TrimSpace(f("otros_cargos")),
		PercepcionTipo: n("percepcion_tipo"), RetencionTipo: n("retencion_tipo"),
		Detraccion: f("detraccion") == "on", DetraccionTipo: n("detraccion_tipo"), DetraccionPorcentaje: strings.TrimSpace(f("detraccion_porcentaje")),
		DetraccionTotal: strings.TrimSpace(f("detraccion_total")), DetraccionMedioPago: n("detraccion_medio_pago"),
		RefTipo: f("ref_tipo"), RefSerie: strings.ToUpper(f("ref_serie")), RefNumero: n("ref_numero"),
		TipoNotaCredito: n("tipo_nota_credito"), TipoNotaDebito: n("tipo_nota_debito"),
		Observaciones: f("observaciones"), CondicionesPago: f("condiciones_pago"), MedioPago: f("medio_pago"),
		OrdenCompra: f("orden_compra"), Placa: strings.ToUpper(f("placa")), FormatoPDF: f("formato_pdf"),
		Contingencia: f("contingencia") == "on", BienesSelva: f("bienes_selva") == "on", ServiciosSelva: f("servicios_selva") == "on",
		CodigoPais: strings.ToUpper(f("codigo_pais")), EnviarCliente: f("enviar_cliente") == "on",
	}
	if v.Moneda == "PEN" {
		v.TipoCambio = ""
	}
	if extra := strings.TrimSpace(f("extra")); extra != "" {
		if err := json.Unmarshal([]byte(extra), &v.Extra); err != nil {
			return v, cpe.Errores{"los campos adicionales deben ser un objeto JSON válido"}
		}
	}
	col := func(k string, i int) string {
		if vals := r.Form[k]; i < len(vals) {
			return strings.TrimSpace(vals[i])
		}
		return ""
	}
	for i := range r.Form["item_descripcion"] {
		it := cpe.Item{Producto: strings.ToUpper(col("item_producto", i)), Unidad: strings.ToUpper(col("item_unidad", i)),
			CodigoSunat: col("item_codigo_sunat", i), Descripcion: col("item_descripcion", i), Cantidad: col("item_cantidad", i),
			ValorUnitario: col("item_valor", i), Descuento: col("item_descuento", i), TipoIGV: atoi(col("item_tipo_igv", i), 1),
			TipoISC: atoi(col("item_tipo_isc", i), 0), ISC: col("item_isc", i), ImpuestoBolsas: col("item_bolsas", i),
			AnticipoRegularizacion: col("item_anticipo", i) == "si", AnticipoSerie: strings.ToUpper(col("item_anticipo_serie", i)),
			AnticipoNumero: atoi(col("item_anticipo_numero", i), 0), CuentaVentas: col("item_cuenta", i), Series: series.Parse(col("item_series", i))}
		if t := col("item_tipo_igv", i); strings.HasPrefix(t, "ivap") { // IVAP replaces the IGV kind
			it.TipoIVAP, it.TipoIGV = atoi(strings.TrimPrefix(t, "ivap"), 0), 0
		}
		if it.Descripcion == "" && it.ValorUnitario == "" && it.Producto == "" {
			continue // empty row
		}
		v.Items = append(v.Items, it)
	}
	for i := range r.Form["cuota_fecha"] {
		if col("cuota_fecha", i) != "" || col("cuota_importe", i) != "" {
			v.Cuotas = append(v.Cuotas, cpe.Cuota{Fecha: col("cuota_fecha", i), Importe: col("cuota_importe", i)})
		}
	}
	for i := range r.Form["guia_numero"] {
		if col("guia_numero", i) != "" {
			v.Guias = append(v.Guias, cpe.Guia{Tipo: atoi(col("guia_tipo", i), 1), SerieNumero: strings.ToUpper(col("guia_numero", i))})
		}
	}
	return v, nil
}

func (s *Server) cpeGuardar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	id, _ := strconv.ParseInt(r.FormValue("id"), 10, 64)
	v, err := leerCPE(r)
	if err == nil {
		var nuevo int64
		if nuevo, err = s.fac.Guardar(r.Context(), se.EmpresaID, se.UsuarioID, id, v); err == nil {
			id = nuevo
		}
	}
	if err != nil { // the draft keeps its id, so correcting it does not create another
		if msg, ok := msgError(err); ok {
			s.renderCPEForm(w, r, id, v, strings.Split(msg, "; "))
			return
		}
		s.serverError(w, err)
		return
	}
	if a := r.FormValue("accion"); a == "emitir" || a == "firmar" {
		s.cpeAccion(w, r, id, a)
		return
	}
	setFlash(w, "Borrador guardado.")
	http.Redirect(w, r, "/cpe/"+strconv.FormatInt(id, 10), http.StatusSeeOther)
}

func (s *Server) cpeOperacion(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	s.cpeAccion(w, r, id, r.PathValue("accion"))
}

func (s *Server) cpeAccion(w http.ResponseWriter, r *http.Request, id int64, accion string) {
	se := sess(r)
	if accion == "anular" && !se.Puede("anular") {
		http.Error(w, "No tiene permiso para anular.", http.StatusForbidden)
		return
	}
	var msg string
	var err error
	destino := "/cpe/" + strconv.FormatInt(id, 10)
	switch accion {
	case "emitir":
		msg, err = s.fac.Emitir(r.Context(), se.EmpresaID, se.UsuarioID, id)
		if err == nil && msg == "" {
			msg = "Comprobante emitido."
		}
	case "firmar":
		if err = s.fac.Firmar(r.Context(), se.EmpresaID, id); err == nil {
			msg = "Comprobante firmado: puede imprimirlo y entregarlo. Envíelo a SUNAT dentro del plazo desde Pendientes de envío."
		}
	case "enviar":
		msg, err = s.fac.Enviar(r.Context(), se.EmpresaID, se.UsuarioID, id)
		if err == nil && msg == "" {
			msg = "Comprobante enviado."
		}
	case "consultar":
		msg, err = s.fac.Consultar(r.Context(), se.EmpresaID, se.UsuarioID, id)
	case "anular":
		msg, err = s.fac.Anular(r.Context(), se.EmpresaID, id, r.FormValue("motivo"))
	case "asiento":
		if !se.Puede("comprobantes") {
			http.Error(w, "No tiene permiso para registrar asientos.", http.StatusForbidden)
			return
		}
		msg, err = s.fac.GenerarAsiento(r.Context(), se.EmpresaID, se.UsuarioID, id, r.Form["item_cuenta"])
	case "programar":
		var cuando time.Time
		if cuando, err = facturacion.LeerHora(r.FormValue("cuando")); err == nil {
			err = s.fac.Programar(r.Context(), se.EmpresaID, se.UsuarioID, id, cuando)
		}
		msg = "Envío programado para el " + cuando.Format("02/01/2006 a las 15:04") + "."
	case "correo":
		err = s.fac.EnviarCorreo(r.Context(), se.EmpresaID, id, r.FormValue("para"))
		msg = "Comprobante enviado a " + r.FormValue("para") + "."
	case "copiar":
		var nuevo int64
		nuevo, err = s.fac.Copiar(r.Context(), se.EmpresaID, se.UsuarioID, id, fechaConsulta(r).Format("2006-01-02"))
		if m, ok := msgError(err); ok {
			// a copy that is no longer valid (an inactive series…) is corrected in the form
			setFlash(w, "No se pudo guardar la copia: "+m+". Corríjala y guárdela.")
			http.Redirect(w, r, "/cpe/nuevo?copiar="+strconv.FormatInt(id, 10), http.StatusSeeOther)
			return
		}
		if err == nil {
			msg, destino = "Copia guardada como borrador.", "/cpe/"+strconv.FormatInt(nuevo, 10)+"/editar"
		}
	case "plantilla":
		var pid int64
		if pid, err = s.fac.PlantillaDeCPE(r.Context(), se.EmpresaID, id); err == nil {
			msg, destino = "Plantilla creada; revise su nombre y sus ítems.", "/plantillas/"+strconv.FormatInt(pid, 10)
		}
	case "desprogramar":
		err = s.fac.Desprogramar(r.Context(), se.EmpresaID, id)
		msg = "Se canceló el envío programado."
	case "eliminar":
		if d, e := s.fac.Documento(r.Context(), se.EmpresaID, id); e == nil && d.ComprobanteID != 0 && !se.Puede("comprobantes") {
			http.Error(w, "No tiene permiso para eliminar el asiento del comprobante.", http.StatusForbidden)
			return
		}
		err = s.fac.Eliminar(r.Context(), se.EmpresaID, id)
		msg, destino = "Comprobante eliminado.", "/cpe"
	default:
		http.NotFound(w, r)
		return
	}
	if err != nil {
		if m, ok := msgError(err); ok {
			msg = m
		} else {
			msg = err.Error() // channel errors (NUBEFACT, network) are shown to the user
		}
	}
	setFlash(w, msg)
	http.Redirect(w, r, destino, http.StatusSeeOther)
}

// apiCPECalcular computes the totals of the form, for the live preview.
func (s *Server) apiCPECalcular(w http.ResponseWriter, r *http.Request) {
	v, err := leerCPE(r)
	if err == nil {
		err = cpe.Calcular(&v)
	}
	if err != nil {
		writeJSON(w, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, map[string]any{"totales": v.Totales, "items": v.Items, "detraccion_total": v.DetraccionTotal})
}

// cpeImpresion is the printed representation for vouchers sent directly
// to SUNAT (an OSE provides its own PDF): issuer, customer, items, totals,
// amount in words, hash and the QR code SUNAT requires.
func (s *Server) cpeImpresion(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	data, err := s.impresionDatos(r.Context(), se.EmpresaID, id)
	if errors.Is(err, errSinNumero) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "cpe_impresion", page{Title: "Representación impresa", S: se, Active: "cpe", Data: data})
}

var errSinNumero = errors.New("comprobante sin número")

func (s *Server) impresionDatos(ctx context.Context, empresa int, id int64) (map[string]any, error) {
	d, err := s.fac.Documento(ctx, empresa, id)
	if err != nil || d.Datos.Numero == 0 {
		return nil, errSinNumero
	}
	cfg, err := s.fac.Config(ctx, empresa)
	if err != nil {
		return nil, err
	}
	v := d.Datos
	tipoDoc := v.ClienteTipoDoc
	if tipoDoc == "-" {
		tipoDoc = "0"
	}
	texto := strings.Join([]string{cfg.RUC(), v.Tipo, v.Serie, strconv.Itoa(v.Numero), v.Totales.IGV, v.Totales.Total, v.FechaEmision,
		tipoDoc, v.ClienteDoc, d.Hash}, "|") + "|"
	qrPNG := ""
	if code, err := qr.Encode(texto, qr.Q); err == nil {
		qrPNG = "data:image/png;base64," + base64.StdEncoding.EncodeToString(code.PNG())
	}
	return map[string]any{
		"D": d, "C": cfg, "Tipos": cpe.NombreTipo, "QR": template.URL(qrPNG), "Letras": see.Letras(v.Totales.Total, v.Moneda),
	}, nil
}

// impresionHTML is the printed representation as a standalone page, for mail.
func (s *Server) impresionHTML(ctx context.Context, empresa int, id int64) ([]byte, error) {
	data, err := s.impresionDatos(ctx, empresa, id)
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	if err := s.pages["cpe_impresion"].ExecuteTemplate(&b, "correo_impresion", page{Data: data}); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

func (s *Server) cpeArchivo(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	data, nombre, err := s.fac.Archivo(r.Context(), sess(r).EmpresaID, id, r.PathValue("cual"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	ct := "application/xml"
	if strings.HasSuffix(nombre, ".zip") {
		ct = "application/zip"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Content-Disposition", `attachment; filename="`+nombre+`"`)
	w.Write(data)
}

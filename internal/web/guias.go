package web

import (
	"encoding/base64"
	"html/template"
	"net/http"
	"strconv"
	"strings"

	"contabb/internal/facturacion"
	"contabb/internal/localization/pe/gre"
	"contabb/internal/series"

	"rsc.io/qr"
)

// ---- guías de remisión ----

func (s *Server) guiasLista(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	list, err := s.fac.Guias(r.Context(), se.EmpresaID, se.Anio, se.Mes)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "guias", page{Title: "Guías de remisión", S: se, Active: "guias", Data: map[string]any{
		"Lista": list, "Motivos": gre.Motivos}})
}

func (s *Server) guiaVer(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	d, err := s.fac.Guia(r.Context(), sess(r).EmpresaID, id)
	if err != nil {
		if _, ok := msgError(err); ok {
			http.NotFound(w, r)
			return
		}
		s.serverError(w, err)
		return
	}
	s.render(w, r, "guia_ver", page{Title: "Guía de remisión", S: sess(r), Active: "guias", Data: map[string]any{
		"D": d, "Motivos": gre.Motivos, "Relacionados": gre.Relacionados}})
}

// guiaForm shows a new guía (empty, copied from another or made from a
// voucher) or a draft.
func (s *Server) guiaForm(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	g := s.fac.GuiaNueva(r.Context(), se.EmpresaID)
	var id, cpeID, ordenID int64
	q := r.URL.Query()
	switch {
	case r.PathValue("id") != "" || q.Get("copiar") != "":
		origen := r.PathValue("id")
		if origen == "" {
			origen = q.Get("copiar")
		}
		oid, _ := strconv.ParseInt(origen, 10, 64)
		d, err := s.fac.Guia(r.Context(), se.EmpresaID, oid)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		fechas := g
		g = d.Datos
		if r.PathValue("id") != "" {
			if !d.Editable() {
				http.Redirect(w, r, "/guias/"+origen, http.StatusSeeOther)
				return
			}
			id, cpeID, ordenID = oid, d.CPEID, d.OrdenID
		} else {
			g.Numero, g.FechaEmision, g.FechaTraslado = 0, fechas.FechaEmision, fechas.FechaTraslado
		}
	case q.Get("orden") != "":
		ordenID, _ = strconv.ParseInt(q.Get("orden"), 10, 64)
		var err error
		if g, err = s.fac.GuiaDesdeOrden(r.Context(), se.EmpresaID, ordenID); err != nil {
			if msg, ok := msgError(err); ok {
				setFlash(w, msg)
				http.Redirect(w, r, "/ordenes/"+q.Get("orden"), http.StatusSeeOther)
				return
			}
			s.serverError(w, err)
			return
		}
	case q.Get("cpe") != "":
		cpeID, _ = strconv.ParseInt(q.Get("cpe"), 10, 64)
		var err error
		if g, err = s.fac.GuiaDesdeCPE(r.Context(), se.EmpresaID, cpeID); err != nil {
			if msg, ok := msgError(err); ok {
				setFlash(w, msg)
				http.Redirect(w, r, "/cpe/"+q.Get("cpe"), http.StatusSeeOther)
				return
			}
			s.serverError(w, err)
			return
		}
	}
	s.renderGuiaForm(w, r, id, cpeID, ordenID, g, nil)
}

func (s *Server) renderGuiaForm(w http.ResponseWriter, r *http.Request, id, cpeID, ordenID int64, g gre.Guia, errs []string) {
	se := sess(r)
	todas, _ := s.fac.Series(r.Context(), se.EmpresaID)
	var series []facturacion.Serie
	for _, x := range todas {
		if x.Tipo == gre.Remitente && x.Activo {
			series = append(series, x)
		}
	}
	s.render(w, r, "guia_form", page{Title: "Guía de remisión", S: se, Active: "guias", Errors: errs, Data: map[string]any{
		"ID": id, "CPE": cpeID, "Orden": ordenID, "G": g, "Series": series, "Motivos": gre.Motivos, "Relacionados": gre.Relacionados,
	}})
}

// leerGuia reads the guía form.
func leerGuia(r *http.Request) (gre.Guia, error) {
	if err := r.ParseForm(); err != nil {
		return gre.Guia{}, err
	}
	f := func(k string) string { return strings.TrimSpace(r.FormValue(k)) }
	g := gre.Guia{
		Serie: f("serie"), FechaEmision: f("fecha_emision"), FechaTraslado: f("fecha_traslado"), Observaciones: f("observaciones"),
		DestinatarioTipoDoc: f("destinatario_tipo_doc"), DestinatarioDoc: f("destinatario_doc"),
		DestinatarioNombre: f("destinatario_nombre"), DestinatarioEmail: f("destinatario_email"),
		Motivo: f("motivo"), MotivoDescripcion: f("motivo_descripcion"), Modalidad: f("modalidad"),
		Peso: f("peso"), UnidadPeso: f("unidad_peso"), Bultos: atoi(f("bultos"), 0), VehiculoM1L: f("vehiculo_m1l") == "on",
		TransportistaRUC: f("transportista_ruc"), TransportistaNombre: f("transportista_nombre"), TransportistaMTC: f("transportista_mtc"),
		Placa: f("placa"),
		Conductor: gre.Conductor{TipoDoc: f("conductor_tipo_doc"), Doc: f("conductor_doc"), Nombres: f("conductor_nombres"),
			Apellidos: f("conductor_apellidos"), Licencia: f("conductor_licencia")},
		Partida: gre.Punto{Ubigeo: f("partida_ubigeo"), Direccion: f("partida_direccion"), Establecimiento: f("partida_establecimiento")},
		Llegada: gre.Punto{Ubigeo: f("llegada_ubigeo"), Direccion: f("llegada_direccion"), Establecimiento: f("llegada_establecimiento")},
	}
	col := func(k string, i int) string {
		if vals := r.Form[k]; i < len(vals) {
			return strings.TrimSpace(vals[i])
		}
		return ""
	}
	for i := range r.Form["doc_numero"] {
		if col("doc_numero", i) != "" {
			g.Documentos = append(g.Documentos, gre.Documento{Tipo: col("doc_tipo", i), Numero: col("doc_numero", i), RUC: col("doc_ruc", i)})
		}
	}
	for i := range r.Form["item_descripcion"] {
		it := gre.Item{Codigo: col("item_codigo", i), CodigoSunat: col("item_codigo_sunat", i), Descripcion: col("item_descripcion", i),
			Unidad: col("item_unidad", i), Cantidad: col("item_cantidad", i), LineaOrden: atoi(col("item_linea_orden", i), 0),
			Series: series.Parse(col("item_series", i))}
		if it.Descripcion == "" && it.Codigo == "" {
			continue // empty row
		}
		g.Items = append(g.Items, it)
	}
	return g, nil
}

func (s *Server) guiaGuardar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	id, _ := strconv.ParseInt(r.FormValue("id"), 10, 64)
	cpeID, _ := strconv.ParseInt(r.FormValue("cpe_id"), 10, 64)
	ordenID, _ := strconv.ParseInt(r.FormValue("orden_id"), 10, 64)
	g, err := leerGuia(r)
	if err == nil {
		var nuevo int64
		if nuevo, err = s.fac.GuardarGuiaOrden(r.Context(), se.EmpresaID, se.UsuarioID, id, cpeID, ordenID, g); err == nil {
			id = nuevo
		}
	}
	if err != nil { // the draft keeps its id, so correcting it does not create another
		if msg, ok := msgError(err); ok {
			s.renderGuiaForm(w, r, id, cpeID, ordenID, g, strings.Split(msg, "; "))
			return
		}
		s.serverError(w, err)
		return
	}
	if r.FormValue("accion") == "emitir" {
		s.guiaAccion(w, r, id, "emitir")
		return
	}
	setFlash(w, "Borrador de la guía guardado.")
	http.Redirect(w, r, "/guias/"+strconv.FormatInt(id, 10), http.StatusSeeOther)
}

func (s *Server) guiaOperacion(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	s.guiaAccion(w, r, id, r.PathValue("accion"))
}

func (s *Server) guiaAccion(w http.ResponseWriter, r *http.Request, id int64, accion string) {
	se := sess(r)
	var msg string
	var err error
	destino := "/guias/" + strconv.FormatInt(id, 10)
	switch accion {
	case "emitir":
		msg, err = s.fac.EmitirGuia(r.Context(), se.EmpresaID, id)
	case "consultar":
		msg, err = s.fac.ConsultarGuia(r.Context(), se.EmpresaID, id)
	case "anular":
		if !se.Puede("anular") {
			http.Error(w, "No tiene permiso para anular.", http.StatusForbidden)
			return
		}
		err = s.fac.AnularGuia(r.Context(), se.EmpresaID, id, r.FormValue("motivo"))
		msg = "Guía registrada como anulada."
	case "eliminar":
		err = s.fac.EliminarGuia(r.Context(), se.EmpresaID, id)
		msg, destino = "Guía eliminada.", "/guias"
	default:
		http.NotFound(w, r)
		return
	}
	if err != nil {
		if m, ok := msgError(err); ok {
			msg = m
		} else {
			msg = err.Error() // channel errors (NUBEFACT, SUNAT, network) are shown to the user
		}
	}
	setFlash(w, msg)
	http.Redirect(w, r, destino, http.StatusSeeOther)
}

// guiaImpresion is the printed representation of a guía sent directly to
// SUNAT (an OSE gives its own PDF), with the QR code of SUNAT's address.
func (s *Server) guiaImpresion(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	d, err := s.fac.Guia(r.Context(), se.EmpresaID, id)
	if err != nil || d.Datos.Numero == 0 {
		http.NotFound(w, r)
		return
	}
	cfg, err := s.fac.Config(r.Context(), se.EmpresaID)
	if err != nil {
		s.serverError(w, err)
		return
	}
	qrPNG := ""
	if d.QR != "" {
		if code, err := qr.Encode(d.QR, qr.Q); err == nil {
			qrPNG = "data:image/png;base64," + base64.StdEncoding.EncodeToString(code.PNG())
		}
	}
	s.render(w, r, "guia_impresion", page{Title: "Guía de remisión", S: se, Active: "guias", Data: map[string]any{
		"D": d, "C": cfg, "QR": template.URL(qrPNG), "Motivos": gre.Motivos, "Relacionados": gre.Relacionados,
	}})
}

func (s *Server) guiaArchivo(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	data, nombre, err := s.fac.ArchivoGuia(r.Context(), sess(r).EmpresaID, id, r.PathValue("cual"))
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

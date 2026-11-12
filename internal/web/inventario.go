package web

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"contabb/internal/contab"
	"contabb/internal/inventario"
	"contabb/internal/localization/pe"
	"contabb/internal/money"
	"contabb/internal/series"
)

// ---- existencias y kardex ----

// fechaPeriodo is the last day of the session's period, or today when sooner.
func fechaPeriodo(se *session) time.Time {
	mes := se.Mes
	if mes == 0 {
		mes = 12
	}
	fin := time.Date(se.Anio, time.Month(mes)+1, 0, 0, 0, 0, 0, time.UTC)
	if h := hoy(); h.Before(fin) {
		return h
	}
	return fin
}

func (s *Server) inventarioStock(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	fecha := fechaDe(r, "fecha")
	if fecha.IsZero() {
		fecha = fechaPeriodo(se)
	}
	almacen := r.URL.Query().Get("almacen")
	bajo := r.URL.Query().Get("bajo") == "1"
	list, err := s.inv.Stock(r.Context(), se.EmpresaID, fecha, almacen)
	if err != nil {
		s.serverError(w, err)
		return
	}
	if bajo {
		var f []inventario.FilaStock
		for _, x := range list {
			if x.BajoMinimo() {
				f = append(f, x)
			}
		}
		list = f
	}
	var total money.Amount
	for _, x := range list {
		total += x.Total
	}
	alms, _ := s.inv.Almacenes(r.Context(), se.EmpresaID, false)
	s.render(w, r, "inventario", page{Title: "Existencias", S: se, Active: "inv-stock", Data: map[string]any{
		"Lista": list, "Fecha": fecha, "Almacen": almacen, "Bajo": bajo, "Almacenes": alms, "Total": total,
		"Activo": s.inv.Activo(r.Context(), se.EmpresaID)}})
}

func (s *Server) inventarioKardex(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	desde, hasta := fechaDe(r, "desde"), fechaDe(r, "hasta")
	if hasta.IsZero() {
		hasta = fechaPeriodo(se)
	}
	if desde.IsZero() {
		desde = time.Date(hasta.Year(), hasta.Month(), 1, 0, 0, 0, 0, time.UTC)
	}
	producto := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("producto")))
	data := map[string]any{"Producto": producto, "Desde": desde, "Hasta": hasta}
	if producto != "" {
		k, err := s.inv.KardexDe(r.Context(), se.EmpresaID, producto, desde, hasta)
		if err != nil {
			data["Error"] = err.Error()
		} else {
			data["K"] = k
		}
	}
	s.render(w, r, "inventario_kardex", page{Title: "Kardex", S: se, Active: "inv-kardex", Data: data})
}

// inventarioSeries finds serial numbers: where each came in and its
// latest movement.
func (s *Server) inventarioSeries(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	q := r.URL.Query()
	producto, texto, estado := strings.ToUpper(strings.TrimSpace(q.Get("producto"))), strings.TrimSpace(q.Get("q")), q.Get("estado")
	data := map[string]any{"Producto": producto, "Q": texto, "Estado": estado}
	evs, err := series.Historial(r.Context(), s.pool, se.EmpresaID, producto, texto)
	if err != nil {
		s.serverError(w, err)
		return
	}
	var lista []series.Serie
	for _, x := range series.Resumir(evs) {
		if estado == "" || (estado == "stock") == x.EnStock {
			lista = append(lista, x)
		}
	}
	data["Lista"] = lista
	if texto != "" && len(lista) <= 5 {
		data["Historial"] = evs // the movements of the few serials found
	}
	s.render(w, r, "inventario_series", page{Title: "Números de serie", S: se, Active: "inv-series", Data: data})
}

// inventarioPLE downloads the inventory books 12.1 or 13.1 of the session's month.
func (s *Server) inventarioPLE(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	if se.Mes == 0 {
		setFlash(w, "Elija un mes para generar el libro electrónico.")
		http.Redirect(w, r, "/inventario", http.StatusSeeOther)
		return
	}
	ruc := s.empresaRUC(r)
	if !pe.ValidRUC(ruc) {
		setFlash(w, "Registre un RUC válido para la empresa antes de generar el PLE.")
		http.Redirect(w, r, "/empresa", http.StatusSeeOther)
		return
	}
	lineas, err := s.inv.LineasPLE(r.Context(), se.EmpresaID, se.Anio, se.Mes)
	if err != nil {
		s.serverError(w, err)
		return
	}
	libro, content := pe.LibroKardexValorizado, pe.Kardex131(se.Anio, se.Mes, lineas)
	if r.PathValue("libro") == "121" {
		libro, content = pe.LibroKardexFisico, pe.Kardex121(se.Anio, se.Mes, lineas)
	}
	name := pe.FileName(ruc, se.Anio, se.Mes, libro, content != "")
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	io.WriteString(w, content)
}

// ---- movimientos ----

func (s *Server) inventarioMovimientos(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	list, err := s.inv.Movimientos(r.Context(), se.EmpresaID, se.Anio, se.Mes)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "inventario_movimientos", page{Title: "Movimientos de inventario", S: se, Active: "inv-mov", Data: map[string]any{"Lista": list}})
}

func (s *Server) inventarioMovimientoVer(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	m, err := s.inv.Movimiento(r.Context(), se.EmpresaID, idDe(r, "id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	s.render(w, r, "inventario_movimiento", page{Title: "Movimiento de inventario", S: se, Active: "inv-mov", Data: map[string]any{"M": m}})
}

func (s *Server) inventarioMovimientoForm(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	tipo := r.URL.Query().Get("tipo")
	if tipo != "S" && tipo != "T" {
		tipo = "E"
	}
	cfg, _ := s.inv.Config(r.Context(), sess(r).EmpresaID)
	m := inventario.Movimiento{Fecha: hoy(), Tipo: tipo, Almacen: cfg.Almacen, DocTipo: "00"}
	if tipo == "T" {
		m.Operacion = "11"
	}
	s.renderMovimientoForm(w, r, m, nil)
}

func (s *Server) renderMovimientoForm(w http.ResponseWriter, r *http.Request, m inventario.Movimiento, errs []string) {
	se := sess(r)
	for len(m.Lineas) < 4 {
		m.Lineas = append(m.Lineas, inventario.LineaMovimiento{})
	}
	var ops []inventario.Operacion
	for _, o := range inventario.Operaciones {
		if o.Tipo == m.Tipo {
			ops = append(ops, o)
		}
	}
	alms, _ := s.inv.Almacenes(r.Context(), se.EmpresaID, true)
	s.render(w, r, "inventario_movimiento_form", page{Title: "Movimiento de inventario", S: se, Active: "inv-mov", Errors: errs,
		Data: map[string]any{"M": m, "Operaciones": ops, "Almacenes": alms, "Activo": s.inv.Activo(r.Context(), se.EmpresaID)}})
}

func (s *Server) inventarioMovimientoGuardar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	r.ParseForm()
	m := inventario.Movimiento{Fecha: fechaDe(r, "fecha"), Tipo: r.FormValue("tipo"), Operacion: r.FormValue("operacion"),
		Almacen: r.FormValue("almacen"), Destino: r.FormValue("destino"), DocTipo: r.FormValue("doc_tipo"), DocSerie: r.FormValue("doc_serie"),
		DocNumero: r.FormValue("doc_numero"), Glosa: r.FormValue("glosa")}
	for i := range r.Form["l_producto"] {
		venc, _ := time.Parse("2006-01-02", formCol(r, "l_vencimiento", i))
		m.Lineas = append(m.Lineas, inventario.LineaMovimiento{Producto: formCol(r, "l_producto", i), Lote: formCol(r, "l_lote", i),
			Vencimiento: venc, Cantidad: formCol(r, "l_cantidad", i), CostoUnitario: formCol(r, "l_costo", i),
			Series: series.Parse(formCol(r, "l_series", i))})
	}
	id, err := s.inv.GuardarMovimiento(r.Context(), se.EmpresaID, se.UsuarioID, m)
	if err != nil {
		msg, ok := msgError(err)
		if !ok {
			s.serverError(w, err)
			return
		}
		s.renderMovimientoForm(w, r, m, strings.Split(msg, "; "))
		return
	}
	setFlash(w, "Movimiento registrado.")
	http.Redirect(w, r, fmt.Sprintf("/inventario/movimientos/%d", id), http.StatusSeeOther)
}

func (s *Server) inventarioMovimientoAnular(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	id := idDe(r, "id")
	if err := s.inv.AnularMovimiento(r.Context(), sess(r).EmpresaID, id); err != nil {
		if s.flashError(w, err) {
			return
		}
	} else {
		setFlash(w, "Movimiento anulado.")
	}
	http.Redirect(w, r, fmt.Sprintf("/inventario/movimientos/%d", id), http.StatusSeeOther)
}

// ---- tomas de inventario ----

func (s *Server) inventarioTomas(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	list, err := s.inv.Tomas(r.Context(), se.EmpresaID)
	if err != nil {
		s.serverError(w, err)
		return
	}
	alms, _ := s.inv.Almacenes(r.Context(), se.EmpresaID, true)
	s.render(w, r, "inventario_tomas", page{Title: "Tomas de inventario", S: se, Active: "inv-tomas", Data: map[string]any{
		"Lista": list, "Almacenes": alms, "Hoy": hoy()}})
}

func (s *Server) inventarioTomaNueva(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	id, err := s.inv.NuevaToma(r.Context(), se.EmpresaID, se.UsuarioID, fechaDe(r, "fecha"), r.FormValue("almacen"), r.FormValue("observaciones"))
	if err != nil {
		if s.flashError(w, err) {
			return
		}
		http.Redirect(w, r, "/inventario/tomas", http.StatusSeeOther)
		return
	}
	setFlash(w, "Toma abierta con el stock del sistema. Registre lo contado.")
	http.Redirect(w, r, fmt.Sprintf("/inventario/tomas/%d", id), http.StatusSeeOther)
}

func (s *Server) inventarioToma(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	t, err := s.inv.Toma(r.Context(), se.EmpresaID, idDe(r, "id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	s.render(w, r, "inventario_toma", page{Title: "Toma de inventario", S: se, Active: "inv-tomas", Data: map[string]any{"T": t}})
}

func (s *Server) inventarioTomaConteo(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	id := idDe(r, "id")
	r.ParseForm()
	var cs []inventario.Conteo
	for i := range r.Form["c_producto"] {
		cs = append(cs, inventario.Conteo{Producto: formCol(r, "c_producto", i), Lote: formCol(r, "c_lote", i), Cantidad: formCol(r, "c_contado", i)})
	}
	if p := strings.TrimSpace(r.FormValue("nuevo_producto")); p != "" {
		cs = append(cs, inventario.Conteo{Producto: p, Lote: r.FormValue("nuevo_lote"), Cantidad: r.FormValue("nuevo_contado")})
	}
	err := s.inv.GuardarConteo(r.Context(), se.EmpresaID, id, cs)
	if err == nil && r.FormValue("cerrar") == "1" {
		err = s.inv.CerrarToma(r.Context(), se.EmpresaID, se.UsuarioID, id)
		if err == nil {
			setFlash(w, "Toma cerrada: las diferencias se registraron como ajustes de inventario.")
		}
	} else if err == nil {
		setFlash(w, "Conteo guardado.")
	}
	if err != nil && s.flashError(w, err) {
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/inventario/tomas/%d", id), http.StatusSeeOther)
}

func (s *Server) inventarioTomaAnular(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	id := idDe(r, "id")
	if err := s.inv.AnularToma(r.Context(), sess(r).EmpresaID, id); err != nil {
		if s.flashError(w, err) {
			return
		}
	} else {
		setFlash(w, "Toma anulada, con sus ajustes.")
	}
	http.Redirect(w, r, fmt.Sprintf("/inventario/tomas/%d", id), http.StatusSeeOther)
}

// ---- costeo mensual ----

func (s *Server) inventarioCosteo(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	if se.Mes == 0 {
		s.render(w, r, "inventario_costeo", page{Title: "Costeo del mes", S: se, Active: "inv-costeo", Data: map[string]any{}})
		return
	}
	co, err := s.inv.Costear(r.Context(), se.EmpresaID, se.Anio, se.Mes)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "inventario_costeo", page{Title: "Costeo del mes", S: se, Active: "inv-costeo", Data: map[string]any{"C": co}})
}

func (s *Server) inventarioContabilizar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	vid, aviso, err := s.inv.Contabilizar(r.Context(), se.EmpresaID, se.UsuarioID, se.Anio, se.Mes)
	if err != nil {
		if s.flashError(w, err) {
			return
		}
		http.Redirect(w, r, "/inventario/costeo", http.StatusSeeOther)
		return
	}
	setFlash(w, strings.TrimSpace("Costeo contabilizado. "+aviso))
	http.Redirect(w, r, fmt.Sprintf("/comprobantes/%d", vid), http.StatusSeeOther)
}

// ---- almacenes y configuración ----

func (s *Server) inventarioAlmacenes(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	alms, err := s.inv.Almacenes(r.Context(), se.EmpresaID, false)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "inventario_almacenes", page{Title: "Almacenes", S: se, Active: "inv-alm", Data: map[string]any{"Lista": alms}})
}

func (s *Server) inventarioAlmacenGuardar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	a := inventario.Almacen{Codigo: r.FormValue("codigo"), Descripcion: r.FormValue("descripcion"), Direccion: r.FormValue("direccion"),
		Establecimiento: r.FormValue("establecimiento"), Activo: r.FormValue("activo") == "on"}
	if err := s.inv.GuardarAlmacen(r.Context(), sess(r).EmpresaID, a); err != nil {
		if s.flashError(w, err) {
			return
		}
	} else {
		setFlash(w, "Almacén guardado.")
	}
	http.Redirect(w, r, "/inventario/almacenes", http.StatusSeeOther)
}

func (s *Server) inventarioConfig(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	cfg, err := s.inv.Config(r.Context(), sess(r).EmpresaID)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.renderInventarioConfig(w, r, cfg, nil)
}

func (s *Server) renderInventarioConfig(w http.ResponseWriter, r *http.Request, cfg inventario.Config, errs []string) {
	se := sess(r)
	alms, _ := s.inv.Almacenes(r.Context(), se.EmpresaID, true)
	s.render(w, r, "inventario_config", page{Title: "Configuración de inventarios", S: se, Active: "inv-config", Errors: errs,
		Data: map[string]any{"Cfg": cfg, "Almacenes": alms, "Subdiarios": s.tabla(r, contab.TablaSubdiarios),
			"Activo": s.inv.Activo(r.Context(), se.EmpresaID)}})
}

func (s *Server) inventarioConfigGuardar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	cfg := inventario.Config{Metodo: r.FormValue("metodo"), Desde: fechaDe(r, "desde"), Almacen: r.FormValue("almacen"),
		Subdiario: r.FormValue("subdiario"), CtaFaltantes: r.FormValue("cta_faltantes"), CtaSobrantes: r.FormValue("cta_sobrantes"),
		CtaOtrasSalidas: r.FormValue("cta_otras_salidas"), CtaConsumo: r.FormValue("cta_consumo"), CtaProduccion: r.FormValue("cta_produccion")}
	if err := s.inv.GuardarConfig(r.Context(), sess(r).EmpresaID, cfg); err != nil {
		msg, ok := msgError(err)
		if !ok {
			s.serverError(w, err)
			return
		}
		s.renderInventarioConfig(w, r, cfg, strings.Split(msg, "; "))
		return
	}
	setFlash(w, "Configuración de inventarios guardada.")
	http.Redirect(w, r, "/inventario/config", http.StatusSeeOther)
}

package web

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"contabb/internal/activos"
	"contabb/internal/alquileres"
	"contabb/internal/contab"
	"contabb/internal/cumplimiento"
	"contabb/internal/etiquetas"
	"contabb/internal/localization/pe"
	"contabb/internal/money"
)

// ---- activos fijos ----

var naturalezas = []string{pe.Tangible + ":Propiedad, planta y equipo (33)", pe.Inversion + ":Propiedad de inversión (31)",
	pe.Intangible + ":Intangible (34)"}

var estadosActivo = []string{"9:En uso", "1:En desuso", "2:Obsoleto"}

func (s *Server) activosLista(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	q := r.URL.Query()
	f := activos.Filtro{Texto: q.Get("q"), CategoriaID: atoi(q.Get("categoria"), 0), ConBajas: q.Get("bajas") == "1"}
	list, err := s.act.Activos(r.Context(), se.EmpresaID, se.Anio, se.Mes, f)
	if err != nil {
		s.serverError(w, err)
		return
	}
	cats, err := s.act.Categorias(r.Context(), se.EmpresaID)
	if err != nil {
		s.serverError(w, err)
		return
	}
	var costo, acum money.Precise
	for _, a := range list {
		if a.Baja == nil {
			costo += a.CostoVigente()
			acum += a.AcumNIIF
		}
	}
	s.render(w, r, "activos", page{Title: "Activos fijos", S: se, Active: "activos", Data: map[string]any{
		"Lista": list, "Categorias": cats, "F": f, "Costo": costo, "Acum": acum, "Neto": costo - acum}})
}

func (s *Server) activoForm(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	var a activos.Activo
	if id := r.PathValue("id"); id != "" {
		n, _ := strconv.ParseInt(id, 10, 64)
		var err error
		if a, err = s.act.Activo(r.Context(), se.EmpresaID, n); err != nil {
			if _, ok := msgError(err); ok {
				http.NotFound(w, r)
				return
			}
			s.serverError(w, err)
			return
		}
	} else {
		q := r.URL.Query()
		a = s.act.Nuevo(r.Context(), se.EmpresaID, atoi(q.Get("categoria"), 0))
		a.UnidadID, _ = strconv.ParseInt(q.Get("unidad"), 10, 64)
		a.Componente = q.Get("componente")
		if a.Componente == activos.Terreno {
			a.VidaUtilMeses, a.TasaTributaria = 0, 0
		}
	}
	s.renderActivoForm(w, r, a, nil)
}

func (s *Server) renderActivoForm(w http.ResponseWriter, r *http.Request, a activos.Activo, errs []string) {
	se := sess(r)
	cats, _ := s.act.Categorias(r.Context(), se.EmpresaID)
	var hist []activos.Mes
	var retiros []activos.Retiro
	var hermanos []activos.Activo
	if a.ID != 0 {
		hist, _ = s.act.Historial(r.Context(), se.EmpresaID, a.ID)
		retiros, _ = s.act.Retiros(r.Context(), se.EmpresaID, a.ID)
		hermanos, _ = s.act.Hermanos(r.Context(), a)
	}
	title := "Nuevo activo fijo"
	if a.ID != 0 {
		title = a.Codigo + " · " + a.Descripcion
	}
	s.render(w, r, "activo_form", page{Title: title, S: se, Active: "activos", Errors: errs, Data: map[string]any{
		"A": a, "Categorias": cats, "Historial": hist, "Retiros": retiros, "Estados": estadosActivo, "Centros": s.tabla(r, contab.TablaCentrosCosto),
		"Clases": pe.ClasesTributarias, "Unidades": s.opcionesUnidades(r), "Componentes": componentesUnidad, "Reparto": filasDeReparto(a),
		"Etq": s.bloqueEtiquetas(r, etiquetas.Activo, a.ID, se.Puede("activos")), "Hermanos": hermanos, "Empresas": s.nombresEmpresas(r),
		"Cumplimientos": s.cuVinculos(r, cumplimiento.Vinculo{ActivoID: a.ID})}})
}

// filasReparto is how many cost centers the asset form offers for a split.
var filasReparto = make([]struct{}, 6)

// filaReparto is one row of the split in the asset form.
type filaReparto struct {
	N          int
	Centro     string
	Porcentaje money.Rate
}

func filasDeReparto(a activos.Activo) []filaReparto {
	out := make([]filaReparto, len(filasReparto))
	for i := range out {
		out[i].N = i
		if i < len(a.Centros) {
			out[i].Centro, out[i].Porcentaje = a.Centros[i].Centro, a.Centros[i].Porcentaje
		}
	}
	return out
}

func leerPrecise(errs *[]string, campo, v string) money.Precise {
	p, err := money.ParsePrecise(v)
	if err != nil {
		*errs = append(*errs, campo+": "+err.Error())
	}
	return p
}

func leerTasa(errs *[]string, v string) money.Amount {
	a, err := money.ParseAmount(v)
	if err != nil {
		*errs = append(*errs, "tasa tributaria: "+err.Error())
	}
	return a
}

func (s *Server) activoGuardar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	f := func(k string) string { return strings.TrimSpace(r.FormValue(k)) }
	var errs []string
	a := activos.Activo{ID: int64(atoi(f("id"), 0)), CategoriaID: atoi(f("categoria"), 0), Codigo: f("codigo"),
		Descripcion: f("descripcion"), Marca: f("marca"), Modelo: f("modelo"), Serie: f("serie"), Ubicacion: f("ubicacion"),
		CentroCosto: f("centro_costo"), Estado: f("estado"), Catalogo: f("catalogo"), CodigoExistencia: f("codigo_existencia"),
		CtaActivo: f("cta_activo"), CtaDepreciacion: f("cta_depreciacion"), CtaGasto: f("cta_gasto"),
		FechaAdquisicion: parseDate(f("fecha_adquisicion")), FechaInicioUso: parseDate(f("fecha_inicio_uso")),
		VidaIndefinida: f("vida_indefinida") == "on", VidaUtilMeses: atoi(f("vida_util_meses"), 0),
		OpcionTributaria: f("opcion_tributaria"), Comprobante: f("comprobante"), Componente: f("componente")}
	a.UnidadID, _ = strconv.ParseInt(f("unidad"), 10, 64)
	for i := range filasReparto {
		k := strconv.Itoa(i)
		if f("rep_cc_"+k) == "" && f("rep_pct_"+k) == "" {
			continue
		}
		a.Centros = append(a.Centros, activos.Reparto{Centro: f("rep_cc_" + k), Porcentaje: leerRate(&errs, "porcentaje del reparto", f("rep_pct_"+k))})
	}
	a.Costo = leerPrecise(&errs, "costo", f("costo"))
	a.ValorResidual = leerPrecise(&errs, "valor residual", f("valor_residual"))
	a.DepInicialNIIF = leerPrecise(&errs, "depreciación inicial NIIF", f("dep_inicial_niif"))
	a.DepInicialTrib = leerPrecise(&errs, "depreciación inicial tributaria", f("dep_inicial_trib"))
	a.TasaTributaria = leerTasa(&errs, f("tasa_tributaria"))
	if a.Comprobante != "" && !a.FechaAdquisicion.IsZero() {
		id, err := s.act.BuscarComprobante(r.Context(), se.EmpresaID, a.FechaAdquisicion.Year(), a.Comprobante)
		if msg, ok := msgError(err); ok {
			errs = append(errs, msg)
		}
		a.ComprobanteID = id
	}
	if len(errs) == 0 && a.ID == 0 && a.UnidadID != 0 {
		// a component of a co-owned unit is created in every owner
		if u, err := s.act.Unidad(r.Context(), se.EmpresaID, a.UnidadID); err == nil && u.Copropiedad() && u.Rol == activos.Propietaria &&
			!s.accedeA(r, empresasDeUnidad(u, se.EmpresaID)) {
			errs = append(errs, "la unidad es copropiedad: el componente se registra en todas las propietarias y necesita acceso a cada una")
		}
	}
	if len(errs) == 0 {
		id, err := s.act.RegistrarComponente(r.Context(), se.EmpresaID, a)
		if err == nil {
			setFlash(w, "Activo "+strings.ToUpper(a.Codigo)+" guardado.")
			http.Redirect(w, r, fmt.Sprintf("/activos/%d", id), http.StatusSeeOther)
			return
		}
		msg, ok := msgError(err)
		if !ok {
			s.serverError(w, err)
			return
		}
		errs = append(errs, strings.Split(msg, "; ")...)
	}
	if a.ID != 0 { // keep what the form cannot send back
		if prev, err := s.act.Activo(r.Context(), se.EmpresaID, a.ID); err == nil {
			a.Baja, a.Calculado, a.AcumNIIF, a.AcumTrib, a.Retirado = prev.Baja, prev.Calculado, prev.AcumNIIF, prev.AcumTrib, prev.Retirado
		}
	}
	s.renderActivoForm(w, r, a, errs)
}

// activoOperacion runs baja, anular-baja and eliminar on an asset.
func (s *Server) activoOperacion(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	volver := fmt.Sprintf("/activos/%d", id)
	var msg string
	var err error
	switch r.PathValue("accion") {
	case "baja":
		precio, perr := money.ParseAmount(r.FormValue("precio_venta"))
		if perr != nil {
			setFlash(w, "Precio de venta: "+perr.Error())
			http.Redirect(w, r, volver, http.StatusSeeOther)
			return
		}
		var b activos.Baja
		b, err = s.act.DarDeBaja(r.Context(), se.EmpresaID, se.UsuarioID, id, activos.Baja{Fecha: parseDate(r.FormValue("fecha")),
			Tipo: r.FormValue("tipo"), PrecioVenta: precio, Glosa: r.FormValue("glosa")})
		msg = fmt.Sprintf("Baja registrada: costo neto %s, resultado %s.", b.CostoNeto().Display(), b.Resultado().Display())
	case "anular-baja":
		err, msg = s.act.AnularBaja(r.Context(), se.EmpresaID, id), "Baja anulada y su asiento anulado."
	case "retiro":
		var errs []string
		pct := leerRate(&errs, "porcentaje", r.FormValue("porcentaje"))
		if len(errs) > 0 {
			err = errorsDe(errs)
			break
		}
		var rt activos.Retiro
		rt, err = s.act.RetirarParcial(r.Context(), se.EmpresaID, se.UsuarioID, id, activos.Retiro{Fecha: parseDate(r.FormValue("fecha")),
			Tipo: r.FormValue("tipo"), Porcentaje: pct, Glosa: r.FormValue("glosa")})
		msg = fmt.Sprintf("Retiro parcial registrado: costo %s, depreciación %s.", rt.Parte.Costo.Display(), rt.Parte.DepNIIF.Display())
	case "anular-retiro":
		n, _ := strconv.ParseInt(r.FormValue("retiro_id"), 10, 64)
		err, msg = s.act.AnularRetiro(r.Context(), se.EmpresaID, n), "Retiro anulado y su asiento anulado."
	case "eliminar":
		err, msg, volver = s.act.Eliminar(r.Context(), se.EmpresaID, id), "Activo eliminado.", "/activos"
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
		msg, volver = m, fmt.Sprintf("/activos/%d", id)
	}
	setFlash(w, msg)
	http.Redirect(w, r, volver, http.StatusSeeOther)
}

func (s *Server) activosCategorias(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	cats, err := s.act.Categorias(r.Context(), se.EmpresaID)
	if err != nil {
		s.serverError(w, err)
		return
	}
	cfg, err := s.act.Config(r.Context(), se.EmpresaID)
	if err != nil {
		s.serverError(w, err)
		return
	}
	c := activos.Categoria{Naturaleza: pe.Tangible, Activo: true}
	if id := atoi(r.URL.Query().Get("id"), 0); id != 0 {
		c, _ = s.act.Categoria(r.Context(), se.EmpresaID, id)
	}
	s.renderCategorias(w, r, cats, cfg, c, nil)
}

func (s *Server) renderCategorias(w http.ResponseWriter, r *http.Request, cats []activos.Categoria, cfg activos.Config, c activos.Categoria, errs []string) {
	se := sess(r)
	s.render(w, r, "activos_categorias", page{Title: "Categorías de activos fijos", S: se, Active: "activos-cat", Errors: errs,
		Data: map[string]any{"Lista": cats, "Cfg": cfg, "C": c, "Naturalezas": naturalezas, "Clases": pe.ClasesTributarias,
			"Subdiarios": s.tabla(r, contab.TablaSubdiarios)}})
}

func (s *Server) activosCategoriaGuardar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	f := func(k string) string { return strings.TrimSpace(r.FormValue(k)) }
	var errs []string
	c := activos.Categoria{ID: atoi(f("id"), 0), Codigo: f("codigo"), Descripcion: f("descripcion"), Naturaleza: f("naturaleza"),
		CtaActivo: f("cta_activo"), CtaDepreciacion: f("cta_depreciacion"), CtaGasto: f("cta_gasto"),
		VidaUtilMeses: atoi(f("vida_util_meses"), 0), ClaseTributaria: f("clase_tributaria"), Activo: f("activo") == "on",
		CtaBajaVenta: f("cta_baja_venta"), CtaBajaCastigo: f("cta_baja_castigo")}
	c.TasaTributaria = leerTasa(&errs, f("tasa_tributaria"))
	if len(errs) == 0 {
		_, err := s.act.GuardarCategoria(r.Context(), se.EmpresaID, c)
		if err == nil {
			setFlash(w, "Categoría "+strings.ToUpper(c.Codigo)+" guardada.")
			http.Redirect(w, r, "/activos/categorias", http.StatusSeeOther)
			return
		}
		msg, ok := msgError(err)
		if !ok {
			s.serverError(w, err)
			return
		}
		errs = strings.Split(msg, "; ")
	}
	cats, _ := s.act.Categorias(r.Context(), se.EmpresaID)
	cfg, _ := s.act.Config(r.Context(), se.EmpresaID)
	s.renderCategorias(w, r, cats, cfg, c, errs)
}

func (s *Server) activosConfigGuardar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	cfg := activos.Config{Subdiario: r.FormValue("subdiario"), CtaBajaVenta: r.FormValue("cta_baja_venta"),
		CtaBajaCastigo: r.FormValue("cta_baja_castigo"), CtaExistencias: r.FormValue("cta_existencias")}
	if err := s.act.GuardarConfig(r.Context(), se.EmpresaID, cfg); err != nil {
		msg, ok := msgError(err)
		if !ok {
			s.serverError(w, err)
			return
		}
		cats, _ := s.act.Categorias(r.Context(), se.EmpresaID)
		s.renderCategorias(w, r, cats, cfg, activos.Categoria{Naturaleza: pe.Tangible, Activo: true}, strings.Split(msg, "; "))
		return
	}
	setFlash(w, "Configuración guardada.")
	http.Redirect(w, r, "/activos/categorias", http.StatusSeeOther)
}

func (s *Server) activosDepreciacion(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	calcs, err := s.act.Calculos(r.Context(), se.EmpresaID, se.Anio)
	if err != nil {
		s.serverError(w, err)
		return
	}
	var lineas []activos.Linea
	var niif, trib money.Precise
	var posteo money.Amount
	if se.Mes >= 1 {
		if lineas, err = s.act.Previsualizar(r.Context(), se.EmpresaID, se.Anio, se.Mes); err != nil {
			s.serverError(w, err)
			return
		}
		for _, l := range lineas {
			niif += l.CargoNIIF
			trib += l.CargoTrib
			posteo += l.Posteo()
		}
	}
	calculado := false
	for _, c := range calcs {
		calculado = calculado || c.Mes == se.Mes
	}
	cfg, _ := s.act.Config(r.Context(), se.EmpresaID)
	s.render(w, r, "activos_depreciacion", page{Title: "Depreciación mensual", S: se, Active: "activos-dep", Data: map[string]any{
		"Calculos": calcs, "Lineas": lineas, "SinPrevios": activos.SinMesesPrevios(lineas, se.Anio, se.Mes), "Causalidad": s.avisosCausalidad(r), "NIIF": niif, "Trib": trib, "Posteo": posteo, "Calculado": calculado, "Cfg": cfg}})
}

func (s *Server) activosCalcular(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	var msg string
	if r.FormValue("accion") == "eliminar" {
		err := s.act.EliminarCalculo(r.Context(), se.EmpresaID, se.Anio, se.Mes)
		msg = "Cálculo eliminado y su asiento anulado."
		if err != nil {
			m, ok := msgError(err)
			if !ok {
				s.serverError(w, err)
				return
			}
			msg = m
		}
	} else {
		c, err := s.act.Calcular(r.Context(), se.EmpresaID, se.UsuarioID, se.Anio, se.Mes)
		switch {
		case err != nil:
			m, ok := msgError(err)
			if !ok {
				s.serverError(w, err)
				return
			}
			msg = "No se calculó: " + m
		case c.ComprobanteID == 0:
			msg = fmt.Sprintf("Mes calculado: %d activos, sin cargo financiero que contabilizar.", c.Activos)
		default:
			msg = fmt.Sprintf("Mes calculado: %d activos, depreciación NIIF %s, tributaria %s. Asiento generado.",
				c.Activos, c.NIIF.Display(), c.Trib.Display())
		}
	}
	setFlash(w, msg)
	http.Redirect(w, r, "/activos/depreciacion", http.StatusSeeOther)
}

// activosRango reads the months of a report: desde/hasta, by default the
// year up to the session month.
func activosRango(r *http.Request) (int, int) {
	se := sess(r)
	hasta := atoi(r.URL.Query().Get("hasta"), se.Mes)
	if hasta < 1 || hasta > 12 {
		hasta = 12
	}
	desde := atoi(r.URL.Query().Get("desde"), 1)
	if desde < 1 || desde > hasta {
		desde = 1
	}
	return desde, hasta
}

func (s *Server) activosReporte(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	cual := r.PathValue("cual")
	titulos := map[string]string{"movimiento": "Registro de activos fijos", "rollforward": "Cuadro de movimiento (roll-forward)",
		"nic12": "Diferencias NIIF y tributarias (NIC 12)", "gastos": "Estado de gastos de depreciación"}
	if titulos[cual] == "" {
		http.NotFound(w, r)
		return
	}
	desde, hasta := activosRango(r)
	filtro := s.filtroEtiquetas(r)
	etiqueta, dimension := filtro["Etiqueta"].(int), filtro["Dimension"].(int)
	if cual == "gastos" {
		g, err := s.act.GastosDepreciacion(r.Context(), se.EmpresaID, se.Anio, desde, hasta,
			activos.FiltroGastos{Etiqueta: etiqueta, Grupos: s.gruposDimension(r, dimension)})
		if err != nil {
			s.serverError(w, err)
			return
		}
		if r.URL.Query().Get("formato") == "csv" {
			gastosCSV(w, g)
			return
		}
		s.render(w, r, "activos_gastos", page{Title: titulos[cual], S: se, Active: "activos-gastos",
			Data: map[string]any{"G": g, "Filtro": filtro}})
		return
	}
	movs, err := s.act.MovimientosEtiqueta(r.Context(), se.EmpresaID, se.Anio, desde, hasta, etiqueta)
	if err != nil {
		s.serverError(w, err)
		return
	}
	filas := activos.RollForward(movs)
	if g := s.gruposDimension(r, dimension); g != nil && cual == "rollforward" {
		filas = activos.RollForwardEtiquetas(movs, g)
	}
	if r.URL.Query().Get("formato") == "csv" {
		s.activosCSV(w, cual, se.Anio, desde, hasta, movs, filas)
		return
	}
	data := map[string]any{"Cual": cual, "Desde": desde, "Hasta": hasta, "Movs": movs, "Total": totalMovs(movs),
		"Filas": filas, "Filtro": filtro}
	difs, total := activos.Diferencias(movs)
	data["Difs"], data["TotalDif"] = difs, total
	s.render(w, r, "activos_reportes", page{Title: titulos[cual], S: se, Active: "activos-" + cual, Data: data})
}

func totalMovs(movs []activos.Movimiento) activos.Movimiento {
	var t activos.Movimiento
	for _, m := range movs {
		t.Costo.Inicial += m.Costo.Inicial
		t.Costo.Cargos += m.Costo.Cargos
		t.Costo.Retiros += m.Costo.Retiros
		t.NIIF.Inicial += m.NIIF.Inicial
		t.NIIF.Cargos += m.NIIF.Cargos
		t.NIIF.Retiros += m.NIIF.Retiros
		t.Trib.Inicial += m.Trib.Inicial
		t.Trib.Cargos += m.Trib.Cargos
		t.Trib.Retiros += m.Trib.Retiros
		t.Costo.Transferencias += m.Costo.Transferencias
		t.NIIF.Transferencias += m.NIIF.Transferencias
		t.Trib.Transferencias += m.Trib.Transferencias
	}
	return t
}

// activosCSV exports a report for spreadsheets, like the registers: UTF-8
// with BOM and semicolons, amounts in cents.
func (s *Server) activosCSV(w http.ResponseWriter, cual string, anio, desde, hasta int, movs []activos.Movimiento, filas []activos.Fila) {
	var buf bytes.Buffer
	buf.WriteString("\ufeff")
	cw := csv.NewWriter(&buf)
	cw.Comma = ';'
	c := func(p money.Precise) string { return p.Cents().String() }
	switch cual {
	case "movimiento":
		cw.Write([]string{"Código", "Descripción", "Categoría", "Cuenta", "Serie", "Ubicación", "Centro de costo", "Adquisición",
			"Inicio de uso", "Costo inicial", "Adquisiciones", "Retiros", "Transferencias", "Costo final", "Dep. inicial", "Dep. del periodo",
			"Retiro dep.", "Transferencias dep.", "Dep. final", "Valor neto", "Dep. trib. inicial", "Dep. trib. del periodo",
			"Retiro dep. trib.", "Transferencias dep. trib.", "Dep. trib. final", "Baja", "Unidad"})
		for _, m := range movs {
			a := m.Activo
			baja := ""
			if a.Baja != nil {
				baja = a.Baja.Tipo + " " + fmtDate(a.Baja.Fecha)
			}
			cw.Write([]string{a.Codigo, a.Descripcion, a.Categoria, a.CtaActivo, a.Serie, a.Ubicacion, a.CentroCosto,
				fmtDate(a.FechaAdquisicion), fmtDate(a.FechaInicioUso), c(m.Costo.Inicial), c(m.Costo.Cargos), c(m.Costo.Retiros),
				c(m.Costo.Transferencias), c(m.Costo.Final()), c(m.NIIF.Inicial), c(m.NIIF.Cargos), c(m.NIIF.Retiros),
				c(m.NIIF.Transferencias), c(m.NIIF.Final()), c(m.Neto()), c(m.Trib.Inicial), c(m.Trib.Cargos), c(m.Trib.Retiros),
				c(m.Trib.Transferencias), c(m.Trib.Final()), baja, a.Unidad})
		}
	case "rollforward":
		cw.Write([]string{"Categoría", "Activos", "Costo inicial", "Adiciones", "Retiros", "Transferencias", "Costo final", "Dep. inicial",
			"Dep. del periodo", "Retiros dep.", "Transferencias dep.", "Dep. final", "Valor neto"})
		for _, f := range filas {
			cw.Write([]string{f.Descripcion, strconv.Itoa(f.Activos), c(f.Costo.Inicial), c(f.Costo.Cargos), c(f.Costo.Retiros),
				c(f.Costo.Transferencias), c(f.Costo.Final()), c(f.NIIF.Inicial), c(f.NIIF.Cargos), c(f.NIIF.Retiros),
				c(f.NIIF.Transferencias), c(f.NIIF.Final()), c(f.Neto())})
		}
	case "nic12":
		cw.Write([]string{"Código", "Descripción", "Dep. NIIF del periodo", "Dep. tributaria del periodo", "Valor en libros",
			"Base tributaria", "Diferencia temporaria", "Adición", "Deducción", "Impuesto diferido"})
		difs, _ := activos.Diferencias(movs)
		for _, d := range difs {
			cw.Write([]string{d.Activo.Codigo, d.Activo.Descripcion, c(d.NIIF.Cargos), c(d.Trib.Cargos), c(d.LibrosNIIF),
				c(d.BaseTributaria), c(d.Temporaria), c(d.Adicion), c(d.Deduccion), c(d.ImpuestoDiferido)})
		}
	}
	cw.Flush()
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="activos-%s-%d-%02d-%02d.csv"`, cual, anio, desde, hasta))
	w.Write(buf.Bytes())
}

// activosPLE downloads format 7.1 for the session year.
func (s *Server) activosPLE(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	ruc := s.empresaRUC(r)
	if !pe.ValidRUC(ruc) {
		setFlash(w, "Registre un RUC válido para la empresa antes de generar el PLE.")
		http.Redirect(w, r, "/empresa", http.StatusSeeOther)
		return
	}
	content, err := s.act.PLE(r.Context(), se.EmpresaID, se.Anio)
	if err != nil {
		s.serverError(w, err)
		return
	}
	name := pe.FileName(ruc, se.Anio, 0, pe.LibroActivosFijos, content != "")
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	io.WriteString(w, content)
}

// gastosCSV exports the expense statement: cost centers with their direct
// amounts by account, then the totals by account.
func gastosCSV(w http.ResponseWriter, g activos.EstadoGastos) {
	var buf bytes.Buffer
	buf.WriteString("\ufeff")
	cw := csv.NewWriter(&buf)
	cw.Comma = ';'
	cw.Write([]string{"Centro de costo", "Descripción", "Nivel", "Cuenta", "Descripción de la cuenta", "Importe", "Total del centro"})
	for _, f := range g.Centros {
		cw.Write([]string{f.Centro, f.Descripcion, strconv.Itoa(f.Nivel), "", "", "", f.Total.String()})
		for _, c := range f.Cuentas {
			cw.Write([]string{f.Centro, f.Descripcion, strconv.Itoa(f.Nivel), c.Cuenta, c.Descripcion, c.Importe.String(), ""})
		}
	}
	for _, c := range g.Cuentas {
		cw.Write([]string{"TOTAL", "", "", c.Cuenta, c.Descripcion, c.Importe.String(), ""})
	}
	cw.Write([]string{"TOTAL", "", "", "", "", g.Total.String(), ""})
	cw.Flush()
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="gastos-depreciacion-%d-%02d-%02d.csv"`, g.Anio, g.Desde, g.Hasta))
	w.Write(buf.Bytes())
}

// nombresEmpresas maps the licence's companies to "code · name".
func (s *Server) nombresEmpresas(r *http.Request) map[int]string {
	list, _ := s.act.EmpresasLicencia(r.Context())
	out := map[int]string{}
	for _, e := range list {
		out[e.ID] = e.Codigo + " · " + e.Nombre
	}
	return out
}

// avisosCausalidad warns about the co-owned units the company depreciates
// in the session's month without taking part in a contract over them.
func (s *Server) avisosCausalidad(r *http.Request) []alquileres.AvisoCausalidad {
	se := sess(r)
	if se.Mes < 1 {
		return nil
	}
	av, _ := s.alq.AvisosCausalidad(r.Context(), se.EmpresaID, se.Anio, se.Mes)
	return av
}

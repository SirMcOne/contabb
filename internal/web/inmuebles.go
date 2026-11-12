package web

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"contabb/internal/activos"
	"contabb/internal/contab"
	"contabb/internal/cumplimiento"
	"contabb/internal/etiquetas"
	"contabb/internal/money"
)

// ---- inmuebles y unidades inmobiliarias ----

var seccionesUnidad = []string{activos.Exclusiva + ":Propiedad exclusiva", activos.Comun + ":Bien o servicio común",
	activos.Reservada + ":Zona reservada o aires"}

var clasificacionesUnidad = []string{activos.Inversion + ":Propiedad de inversión (31)", activos.UsoPropio + ":Uso propio (33)",
	activos.Existencia + ":Existencia (20/21)"}

var componentesUnidad = []string{activos.Terreno + ":Terreno", activos.Edificacion + ":Edificación", activos.Equipos + ":Equipos",
	activos.Otros + ":Otros"}

var usosUnidad = []string{"Tienda", "Stand", "Oficina", "Depósito", "Estacionamiento", "Terraza", "Habitación", "Pasaje", "Escalera",
	"Ascensor", "Montacargas", "Servicios higiénicos", "Cisterna", "Tanque elevado", "Subestación", "Cuarto de máquinas", "Aires"}

func leerRate(errs *[]string, campo, v string) money.Rate {
	if strings.TrimSpace(v) == "" {
		return 0
	}
	r, err := money.ParseRate(v)
	if err != nil {
		*errs = append(*errs, campo+": "+err.Error())
	}
	return r
}

func (s *Server) inmueblesLista(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	s.renderInmuebles(w, r, activos.Inmueble{Activo: true}, nil)
}

func (s *Server) renderInmuebles(w http.ResponseWriter, r *http.Request, nuevo activos.Inmueble, errs []string) {
	se := sess(r)
	list, err := s.act.Inmuebles(r.Context(), se.EmpresaID)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "activos_inmuebles", page{Title: "Inmuebles y unidades", S: se, Active: "activos-inm", Errors: errs,
		Data: map[string]any{"Lista": list, "I": nuevo}})
}

func (s *Server) inmuebleGuardar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	f := func(k string) string { return strings.TrimSpace(r.FormValue(k)) }
	i := activos.Inmueble{ID: atoi(f("id"), 0), Codigo: f("codigo"), Nombre: f("nombre"), Direccion: f("direccion"), Ubigeo: f("ubigeo"),
		PartidaRegistral: f("partida_registral"), Activo: f("activo") == "on"}
	id, err := s.act.GuardarInmueble(r.Context(), se.EmpresaID, i)
	if err != nil {
		msg, ok := msgError(err)
		if !ok {
			s.serverError(w, err)
			return
		}
		if i.ID != 0 {
			setFlash(w, msg)
			http.Redirect(w, r, fmt.Sprintf("/activos/inmuebles/%d", i.ID), http.StatusSeeOther)
			return
		}
		s.renderInmuebles(w, r, i, strings.Split(msg, "; "))
		return
	}
	setFlash(w, "Inmueble "+strings.ToUpper(i.Codigo)+" guardado.")
	http.Redirect(w, r, fmt.Sprintf("/activos/inmuebles/%d", id), http.StatusSeeOther)
}

func (s *Server) inmuebleVer(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	id := atoi(r.PathValue("id"), 0)
	i, err := s.act.Inmueble(r.Context(), se.EmpresaID, id)
	if err != nil {
		if _, ok := msgError(err); ok {
			http.NotFound(w, r)
			return
		}
		s.serverError(w, err)
		return
	}
	niveles, err := s.act.Niveles(r.Context(), se.EmpresaID, id)
	if err != nil {
		s.serverError(w, err)
		return
	}
	unidades, err := s.act.Unidades(r.Context(), se.EmpresaID, id, activos.FinDeMes(se.Anio, se.Mes))
	if err != nil {
		s.serverError(w, err)
		return
	}
	estados, _ := s.alq.EstadosComerciales(r.Context(), se.EmpresaID, id, fechaConsulta(r))
	var alicuotas, area money.Rate
	for _, u := range unidades {
		if u.Seccion == activos.Exclusiva {
			alicuotas += u.Alicuota
		}
		area += u.SaldoArea()
	}
	cuotas, _ := s.act.CuotasInmueble(r.Context(), id)
	empresas, _ := s.act.EmpresasLicencia(r.Context())
	s.render(w, r, "activos_inmueble", page{Title: i.Codigo + " · " + i.Nombre, S: se, Active: "activos-inm", Data: map[string]any{
		"I": i, "Niveles": niveles, "Unidades": unidades, "Alicuotas": alicuotas, "Area": area, "Estados": estados,
		"SinCien": alicuotas != 100*1_000_000 && alicuotas != 0, "Cuotas": cuotas,
		"FormCuotas": map[string]any{"Accion": fmt.Sprintf("/activos/inmuebles/%d/cuotas", id), "Filas": filasDeCuotas(cuotas),
			"Empresas": empresas, "CSRF": se.CSRF}}})
}

func (s *Server) nivelGuardar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	inm := atoi(r.PathValue("id"), 0)
	volver := fmt.Sprintf("/activos/inmuebles/%d", inm)
	var err error
	msg := "Nivel guardado."
	if nivel := atoi(r.PathValue("nivel"), 0); nivel != 0 && r.PathValue("accion") == "eliminar" {
		err, msg = s.act.EliminarNivel(r.Context(), se.EmpresaID, nivel), "Nivel eliminado."
	} else {
		err = s.act.GuardarNivel(r.Context(), se.EmpresaID, activos.Nivel{ID: atoi(r.FormValue("nivel_id"), 0), InmuebleID: inm,
			Orden: atoi(r.FormValue("orden"), 0), Codigo: r.FormValue("codigo"), Nombre: r.FormValue("nombre")})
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

func (s *Server) unidadForm(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	var u activos.Unidad
	if id := r.PathValue("id"); id != "" {
		n, _ := strconv.ParseInt(id, 10, 64)
		var err error
		if u, err = s.act.Unidad(r.Context(), se.EmpresaID, n); err != nil {
			if _, ok := msgError(err); ok {
				http.NotFound(w, r)
				return
			}
			s.serverError(w, err)
			return
		}
	} else {
		u = activos.Unidad{InmuebleID: atoi(r.URL.Query().Get("inmueble"), 0), NivelID: atoi(r.URL.Query().Get("nivel"), 0),
			Seccion: activos.Exclusiva, Clasificacion: activos.Inversion}
	}
	s.renderUnidad(w, r, u, nil, nil)
}

// renderUnidad shows a unit with its components and movements; extra
// carries the sale plan under review.
func (s *Server) renderUnidad(w http.ResponseWriter, r *http.Request, u activos.Unidad, errs []string, extra map[string]any) {
	se := sess(r)
	ctx := r.Context()
	inm, err := s.act.Inmueble(ctx, se.EmpresaID, u.InmuebleID)
	if err != nil {
		if _, ok := msgError(err); ok {
			http.NotFound(w, r)
			return
		}
		s.serverError(w, err)
		return
	}
	niveles, _ := s.act.Niveles(ctx, se.EmpresaID, u.InmuebleID)
	data := map[string]any{"U": u, "Inmueble": inm, "Niveles": niveles, "Secciones": seccionesUnidad,
		"Clasificaciones": clasificacionesUnidad, "Componentes": componentesUnidad, "Usos": usosUnidad}
	if u.ID != 0 {
		comps, _ := s.act.Activos(ctx, se.EmpresaID, se.Anio, se.Mes, activos.Filtro{UnidadID: u.ID, ConBajas: true})
		var costo, acum money.Precise
		for _, a := range comps {
			if a.Baja == nil {
				costo += a.CostoVigente()
				acum += a.AcumNIIF
			}
		}
		areas, _ := s.act.Areas(ctx, se.EmpresaID, u.ID)
		ventas, _ := s.act.Ventas(ctx, se.EmpresaID, u.ID)
		reclas, _ := s.act.Reclasificaciones(ctx, se.EmpresaID, u.ID)
		cats, _ := s.act.Categorias(ctx, se.EmpresaID)
		data["Comps"], data["Costo"], data["Acum"], data["Neto"] = comps, costo, acum, costo-acum
		data["Areas"], data["Ventas"], data["Reclas"], data["Categorias"] = areas, ventas, reclas, cats
		data["Etq"] = s.bloqueEtiquetas(r, etiquetas.Unidad, u.ID, se.Puede("activos"))
		transf, _ := s.act.Transferencias(ctx, u.ID)
		empresas, _ := s.act.EmpresasLicencia(ctx)
		data["Transferencias"], data["Empresas"] = transf, empresas
		data["FormCuotas"] = map[string]any{"Accion": fmt.Sprintf("/activos/unidades/%d/cuotas", u.ID), "Filas": filasDeCuotas(u.Cuotas),
			"Empresas": empresas, "CSRF": se.CSRF}
		data["AccedeTodas"] = s.accedeA(r, empresasDeUnidad(u, se.EmpresaID))
		contratos, _ := s.alq.ContratosDeUnidad(ctx, u.ID)
		estados, _ := s.alq.EstadosComerciales(ctx, se.EmpresaID, u.InmuebleID, fechaConsulta(r))
		data["Contratos"], data["EstadoComercial"] = contratos, estados[u.ID]
		data["Cumplimientos"] = s.cuVinculos(r, cumplimiento.Vinculo{UnidadID: u.ID})
		if u.SaldoArea() > 0 {
			data["CostoM2"] = costo.MulDiv(1_000_000, int64(u.SaldoArea()))
		}
	}
	for k, v := range extra {
		data[k] = v
	}
	title := "Nueva unidad inmobiliaria"
	if u.ID != 0 {
		title = "Unidad " + u.Numero + " · " + inm.Nombre
	}
	s.render(w, r, "activos_unidad", page{Title: title, S: se, Active: "activos-inm", Errors: errs, Data: data})
}

func (s *Server) unidadGuardar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	f := func(k string) string { return strings.TrimSpace(r.FormValue(k)) }
	var errs []string
	id, _ := strconv.ParseInt(f("id"), 10, 64)
	u := activos.Unidad{ID: id, InmuebleID: atoi(f("inmueble"), 0), NivelID: atoi(f("nivel"), 0), Numero: f("numero"),
		NumeroAnterior: f("numero_anterior"), Descripcion: f("descripcion"), Seccion: f("seccion"), Uso: f("uso"),
		PartidaRegistral: f("partida_registral"), Clasificacion: f("clasificacion")}
	u.AreaInicial = leerRate(&errs, "área inicial", f("area_inicial"))
	u.Alicuota = leerRate(&errs, "alícuota", f("alicuota"))
	if id != 0 { // the classification changes only by reclassification
		if prev, err := s.act.Unidad(r.Context(), se.EmpresaID, id); err == nil {
			u.Clasificacion = prev.Clasificacion
		}
	}
	if len(errs) == 0 {
		nid, err := s.act.GuardarUnidad(r.Context(), se.EmpresaID, u)
		if err == nil {
			setFlash(w, "Unidad "+strings.ToUpper(u.Numero)+" guardada.")
			http.Redirect(w, r, fmt.Sprintf("/activos/unidades/%d", nid), http.StatusSeeOther)
			return
		}
		msg, ok := msgError(err)
		if !ok {
			s.serverError(w, err)
			return
		}
		errs = strings.Split(msg, "; ")
	}
	if id != 0 { // keep the movements the form cannot send back
		if prev, err := s.act.Unidad(r.Context(), se.EmpresaID, id); err == nil {
			u.Ampliado, u.Retirado, u.Vendido, u.VentaID, u.Componentes = prev.Ampliado, prev.Retirado, prev.Vendido, prev.VentaID, prev.Componentes
		}
	}
	s.renderUnidad(w, r, u, errs, nil)
}

// unidadOperacion runs the operations of a unit: area movements, the sale
// (reviewed first, then confirmed), reclassification, their annulments and
// deletion.
func (s *Server) unidadOperacion(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	ctx := r.Context()
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	volver := fmt.Sprintf("/activos/unidades/%d", id)
	f := func(k string) string { return strings.TrimSpace(r.FormValue(k)) }
	var msg string
	var err error
	accion := r.PathValue("accion")
	// physical operations post into every co-owner's books
	if accion == "area" || accion == "anular-area" || accion == "cuotas" || accion == "transferir" || accion == "anular-transferencia" {
		u, uerr := s.act.Unidad(ctx, se.EmpresaID, id)
		if uerr == nil && !s.accedeA(r, empresasDeUnidad(u, se.EmpresaID)) {
			setFlash(w, "La operación afecta los libros de todas las copropietarias: necesita acceso a cada una.")
			http.Redirect(w, r, volver, http.StatusSeeOther)
			return
		}
	}
	switch accion {
	case "cuotas":
		var errs []string
		cuotas := leerCuotas(r, &errs)
		if len(errs) > 0 {
			err = errorsDe(errs)
			break
		}
		err, msg = s.act.GuardarCuotasUnidad(ctx, id, cuotas), "Cuotas guardadas."
	case "transferir":
		var errs []string
		pct := leerRate(&errs, "cuota", f("porcentaje"))
		precio, perr := money.ParseAmount(f("precio"))
		if perr != nil {
			errs = append(errs, "precio: "+perr.Error())
		}
		if len(errs) > 0 {
			err = errorsDe(errs)
			break
		}
		_, err = s.act.TransferirCuota(ctx, se.UsuarioID, activos.TransferenciaCuota{UnidadID: id, Desde: se.EmpresaID, Hacia: atoi(f("hacia"), 0),
			Porcentaje: pct, Fecha: parseDate(f("fecha")), Precio: precio})
		msg = "Cuota transferida."
	case "anular-transferencia":
		n, _ := strconv.ParseInt(f("transferencia_id"), 10, 64)
		err, msg = s.act.AnularTransferencia(ctx, n), "Transferencia anulada."
	case "area":
		var errs []string
		m := activos.Area{Fecha: parseDate(f("fecha")), Tipo: f("tipo"), Glosa: f("glosa")}
		m.Area = leerRate(&errs, "área", f("area"))
		if len(errs) > 0 {
			err = errorsDe(errs)
			break
		}
		m, err = s.act.MoverArea(ctx, se.EmpresaID, se.UsuarioID, id, m)
		msg = "Movimiento de área registrado."
		if m.ComprobanteID != 0 {
			msg = "Movimiento de área registrado con el retiro proporcional de los componentes."
		}
	case "anular-area":
		n, _ := strconv.ParseInt(f("area_id"), 10, 64)
		err, msg = s.act.AnularArea(ctx, se.EmpresaID, n), "Movimiento de área anulado."
	case "vender":
		precio, perr := money.ParseAmount(f("precio_venta"))
		if perr != nil {
			err = errorsDe([]string{"precio de venta: " + perr.Error()})
			break
		}
		fecha, absorbe := parseDate(f("fecha")), f("absorbe") == "on"
		if f("confirmar") != "1" {
			plan, perr := s.act.PlanificarVenta(ctx, se.EmpresaID, id, fecha, precio, absorbe)
			if perr != nil {
				err = perr
				break
			}
			s.renderUnidad(w, r, plan.Unidad, nil, map[string]any{"Plan": plan, "Glosa": f("glosa")})
			return
		}
		var plan activos.PlanVenta
		plan, _, err = s.act.VenderUnidad(ctx, se.EmpresaID, se.UsuarioID, id, fecha, precio, absorbe, f("glosa"))
		msg = fmt.Sprintf("Venta registrada: costo neto %s, resultado %s.", plan.CostoNeto().Display(), plan.Resultado().Display())
	case "anular-venta":
		n, _ := strconv.ParseInt(f("venta_id"), 10, 64)
		err, msg = s.act.AnularVenta(ctx, se.EmpresaID, n), "Venta anulada y su asiento anulado."
	case "reclasificar":
		rc := activos.Reclasificacion{Fecha: parseDate(f("fecha")), Hacia: f("hacia"), Categorias: map[int64]int{}}
		for k, v := range r.Form {
			if after, ok := strings.CutPrefix(k, "cat_"); ok && len(v) > 0 {
				n, _ := strconv.ParseInt(after, 10, 64)
				rc.Categorias[n] = atoi(v[0], 0)
			}
		}
		var errs []string
		for i := 1; i <= 4; i++ {
			k := strconv.Itoa(i)
			if f("nuevo_costo_"+k) == "" {
				continue
			}
			n := activos.Activo{CategoriaID: atoi(f("nuevo_cat_"+k), 0), Componente: f("nuevo_comp_" + k), Codigo: f("nuevo_codigo_" + k)}
			n.Costo = leerPrecise(&errs, "costo del componente "+k, f("nuevo_costo_"+k))
			rc.Nuevos = append(rc.Nuevos, n)
		}
		if len(errs) > 0 {
			err = errorsDe(errs)
			break
		}
		_, err = s.act.Reclasificar(ctx, se.EmpresaID, se.UsuarioID, id, rc)
		msg = "Unidad reclasificada."
	case "anular-reclasificacion":
		n, _ := strconv.ParseInt(f("reclasificacion_id"), 10, 64)
		err, msg = s.act.AnularReclasificacion(ctx, se.EmpresaID, n), "Reclasificación anulada y su asiento anulado."
	case "eliminar":
		u, uerr := s.act.Unidad(ctx, se.EmpresaID, id)
		if uerr == nil {
			volver = fmt.Sprintf("/activos/inmuebles/%d", u.InmuebleID)
		}
		err, msg = s.act.EliminarUnidad(ctx, se.EmpresaID, id), "Unidad eliminada."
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
		msg, volver = m, fmt.Sprintf("/activos/unidades/%d", id)
	}
	setFlash(w, msg)
	http.Redirect(w, r, volver, http.StatusSeeOther)
}

func (s *Server) inmuebleMatriz(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	desde, hasta := activosRango(r)
	filtro := s.filtroEtiquetas(r)
	inm := atoi(r.PathValue("id"), 0)
	empresas, _ := s.act.EmpresasDelInmueble(r.Context(), inm)
	puedeConsolidar := len(empresas) > 1 && s.accedeA(r, empresas)
	consolidado := puedeConsolidar && r.URL.Query().Get("consolidado") == "1"
	m, err := s.act.MatrizInmobiliaria(r.Context(), se.EmpresaID, inm, se.Anio, desde, hasta, r.URL.Query().Get("libro"),
		filtro["Etiqueta"].(int), consolidado)
	if err != nil {
		if _, ok := msgError(err); ok {
			http.NotFound(w, r)
			return
		}
		s.serverError(w, err)
		return
	}
	if r.URL.Query().Get("formato") == "csv" {
		matrizCSV(w, m)
		return
	}
	s.render(w, r, "activos_matriz", page{Title: "Matriz inmobiliaria · " + m.Inmueble.Nombre, S: se, Active: "activos-inm",
		Data: map[string]any{"M": m, "Filtro": filtro, "PuedeConsolidar": puedeConsolidar}})
}

// matrizCSV exports the matrix like the other reports: UTF-8 with BOM and
// semicolons, amounts in cents, areas in m² with up to six decimals.
func matrizCSV(w http.ResponseWriter, m activos.Matriz) {
	var buf bytes.Buffer
	buf.WriteString("\ufeff")
	cw := csv.NewWriter(&buf)
	cw.Comma = ';'
	c := func(p money.Precise) string { return p.Cents().String() }
	cw.Write([]string{"Nivel", "Sección", "Numeración", "Numeración anterior", "Unidad", "Uso", "Área ampliación (m2)",
		"Área ventas y retiros (m2)", "Saldo área (m2)", "Valor histórico inicial", "Adiciones y transferencias", "Retiro por ventas",
		"Valor histórico final", "Dep. acumulada inicial", "Dep. del ejercicio", "Ajustes de dep. por transferencias",
		"Retiro de dep. por venta o castigo", "Dep. acumulada final", "Valor neto"})
	for _, f := range m.Filas {
		u := f.Unidad
		nivel, seccion, numero, anterior, desc, uso := u.Nivel, u.Seccion, u.Numero, u.NumeroAnterior, u.Descripcion, u.Uso
		if f.Nivel > 0 {
			nivel, seccion, numero, anterior, desc, uso = "", "", "", "", f.Titulo, ""
		}
		cw.Write([]string{nivel, seccion, numero, anterior, desc, uso, f.Ampliacion.String(), f.AreaVentas.String(), f.SaldoArea.String(),
			c(f.Costo.Inicial), c(f.Adiciones()), c(f.Costo.Retiros), c(f.Costo.Final()), c(f.Dep.Inicial), c(f.Dep.Cargos),
			c(f.Dep.Transferencias), c(f.Dep.Retiros), c(f.Dep.Final()), c(f.Neto())})
	}
	t := m.Total
	cw.Write([]string{"", "", "", "", t.Titulo, "", t.Ampliacion.String(), t.AreaVentas.String(), t.SaldoArea.String(),
		c(t.Costo.Inicial), c(t.Adiciones()), c(t.Costo.Retiros), c(t.Costo.Final()), c(t.Dep.Inicial), c(t.Dep.Cargos),
		c(t.Dep.Transferencias), c(t.Dep.Retiros), c(t.Dep.Final()), c(t.Neto())})
	cw.Flush()
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="matriz-%s-%d-%02d-%02d-%s.csv"`,
		strings.ToLower(m.Inmueble.Codigo), m.Anio, m.Desde, m.Hasta, m.Libro))
	w.Write(buf.Bytes())
}

// opcionesUnidades lists every unit of the company for the asset form.
func (s *Server) opcionesUnidades(r *http.Request) []activos.Unidad {
	se := sess(r)
	inms, _ := s.act.Inmuebles(r.Context(), se.EmpresaID)
	var out []activos.Unidad
	for _, i := range inms {
		us, _ := s.act.Unidades(r.Context(), se.EmpresaID, i.ID, activos.FinDeMes(9999, 12))
		out = append(out, us...)
	}
	return out
}

func errorsDe(errs []string) error { return contab.ValidationError(errs) }

// ---- copropiedad ----

// filasCuotas is how many companies the share forms offer.
const filasCuotas = 6

// leerCuotas reads the share rows of a form (cuota_emp_N, cuota_pct_N,
// cuota_rol_N).
func leerCuotas(r *http.Request, errs *[]string) []activos.Cuota {
	var out []activos.Cuota
	for i := range filasCuotas {
		k := strconv.Itoa(i)
		emp := atoi(r.FormValue("cuota_emp_"+k), 0)
		if emp == 0 {
			continue
		}
		out = append(out, activos.Cuota{EmpresaID: emp, Rol: r.FormValue("cuota_rol_" + k),
			Porcentaje: leerRate(errs, "cuota", r.FormValue("cuota_pct_"+k))})
	}
	return out
}

// filaCuota is a row of a share form.
type filaCuota struct {
	N int
	activos.Cuota
}

func filasDeCuotas(cuotas []activos.Cuota) []filaCuota {
	out := make([]filaCuota, filasCuotas)
	for i := range out {
		out[i].N = i
		if i < len(cuotas) {
			out[i].Cuota = cuotas[i]
		}
	}
	return out
}

// accedeA tells whether the user can act on every company given: the
// licence's administrator, or a user allowed in each of them. Operations
// that post into the books of other co-owners require it.
func (s *Server) accedeA(r *http.Request, empresas []int) bool {
	se := sess(r)
	if se.IsAdmin() {
		return true
	}
	var n int
	s.pool.QueryRow(r.Context(), `SELECT count(DISTINCT empresa_id) FROM usuario_empresas WHERE usuario_id=$1 AND empresa_id = ANY($2)`,
		se.UsuarioID, empresas).Scan(&n)
	distintas := map[int]bool{}
	for _, e := range empresas {
		distintas[e] = true
	}
	return n == len(distintas)
}

// empresasDeUnidad are the companies a physical operation on a unit posts
// into: its owners and the acting company.
func empresasDeUnidad(u activos.Unidad, empresa int) []int {
	out := []int{empresa}
	for _, c := range u.Cuotas {
		if c.Rol == activos.Propietaria {
			out = append(out, c.EmpresaID)
		}
	}
	return out
}

func (s *Server) inmuebleCuotas(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	id := atoi(r.PathValue("id"), 0)
	var errs []string
	cuotas := leerCuotas(r, &errs)
	msg := "Cuotas por defecto guardadas."
	var err error
	if len(errs) > 0 {
		err = errorsDe(errs)
	} else {
		err = s.act.GuardarCuotasInmueble(r.Context(), id, cuotas)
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
	http.Redirect(w, r, fmt.Sprintf("/activos/inmuebles/%d", id), http.StatusSeeOther)
}

package web

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"contabb/internal/cumplimiento"
	"contabb/internal/localization/pe"
	"contabb/internal/money"
	"contabb/internal/planilla"
)

// ---- trabajadores y planilla ----

// Viewing workers shows their pay, so it takes planilla_ver (or planilla).
const (
	permPlanilla    = "planilla"
	permPlanillaVer = "planilla_ver"
)

// catalogosPlanilla are the SUNAT tables the worker form offers.
var catalogosPlanilla = []string{planilla.TablaTipoDocumento, planilla.TablaNacionalidad, planilla.TablaVia, planilla.TablaZona,
	planilla.TablaTipoTrabajador, planilla.TablaSituacionEducativa, planilla.TablaRegimenPensionario, planilla.TablaTipoContrato,
	planilla.TablaPeriodicidad, planilla.TablaEPS, planilla.TablaTipoPago, planilla.TablaMotivoBaja, planilla.TablaVinculoFamiliar,
	planilla.TablaMotivoBajaDH, planilla.TablaCategoria, planilla.TablaConvenio, planilla.TablaPaisEmisor, planilla.TablaAcreditaVinculo,
	planilla.TablaRegimenSalud, planilla.TablaSituacionEspecial, planilla.TablaEntidadFinanciera}

// Private employers only see the codes SUNAT enables for them.
var soloPrivado = map[string]bool{planilla.TablaTipoTrabajador: true, planilla.TablaRegimenPensionario: true, planilla.TablaCategoria: true}

func (s *Server) catalogos(r *http.Request) (map[string][]planilla.Opcion, error) {
	pais := sess(r).Localizacion().Codigo()
	out := map[string][]planilla.Opcion{}
	for _, t := range catalogosPlanilla {
		list, err := s.pln.Tabla(r.Context(), pais, t, false)
		if err != nil {
			return nil, err
		}
		if t == planilla.TablaTipoDocumento {
			var docs []planilla.Opcion
			for _, o := range list {
				if slices.Contains(planilla.DocsTrabajador, o.Clave) {
					docs = append(docs, o)
				}
			}
			list = docs
		}
		if soloPrivado[t] {
			var priv []planilla.Opcion
			for _, o := range list {
				if o.Extra["privado"] == true {
					priv = append(priv, o)
				}
			}
			list = priv
		}
		out[t] = list
	}
	return out, nil
}

func (s *Server) trabajadoresLista(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	q := r.URL.Query()
	f := planilla.Filtro{Estado: q.Get("estado"), Texto: q.Get("q")}
	if f.Estado == "" {
		f.Estado = "activos"
	}
	list, err := s.pln.Trabajadores(r.Context(), sess(r).EmpresaID, f)
	if err != nil {
		s.serverError(w, err)
		return
	}
	var total money.Amount
	for _, t := range list {
		if t.Activo() {
			total += t.Remuneracion
		}
	}
	s.render(w, r, "trabajadores", page{Title: "Trabajadores", S: sess(r), Active: "trabajadores", Data: map[string]any{
		"Lista": list, "F": f, "Total": total}})
}

func (s *Server) trabajadorForm(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	t := planilla.Trabajador{TipoDoc: "01", Nacionalidad: "9589", JornadaMaxima: true, SituacionEspecial: "0", Convenio: "0",
		Periodicidad: "1", RegimenPensionario: "02", RegimenSalud: "00", SCTRPension: "0", TipoPago: "2", TipoTrabajador: "21",
		TipoContrato: "01", FechaIngreso: fechaConsulta(r)}
	if id := r.PathValue("id"); id != "" {
		var err error
		t, err = s.pln.Trabajador(r.Context(), se.EmpresaID, int64(atoi(id, 0)))
		if errors.Is(err, planilla.ErrNoEncontrado) {
			http.NotFound(w, r)
			return
		} else if err != nil {
			s.serverError(w, err)
			return
		}
	} else if cfg, err := s.pln.Config(r.Context(), se.EmpresaID); err == nil {
		t.RegimenLaboral, t.Periodicidad = cfg.Regimen, cfg.Periodicidad
	}
	s.renderTrabajador(w, r, t, nil)
}

func (s *Server) renderTrabajador(w http.ResponseWriter, r *http.Request, t planilla.Trabajador, errs []string) {
	se := sess(r)
	ctx := r.Context()
	cat, err := s.catalogos(r)
	if err != nil {
		s.serverError(w, err)
		return
	}
	pais := se.Localizacion().Codigo()
	regimenes, err := s.pln.Regimenes(ctx, pais, false)
	if err != nil {
		s.serverError(w, err)
		return
	}
	data := map[string]any{"T": t, "Cat": cat, "Regimenes": regimenes, "Centros": s.tabla(r, "centros_costo"), "Caja": s.pln.CajaLista(),
		"Hoy": fechaConsulta(r), "EsAFP": planilla.EsAFP(t.RegimenPensionario)}
	if o, ok, _ := s.pln.Opcion(ctx, pais, planilla.TablaOcupacion, t.Ocupacion); ok {
		data["Ocupacion"] = o.Descripcion
	}
	if t.ID != 0 {
		pers, err := s.pln.Periodos(ctx, se.EmpresaID, t.ID)
		if err != nil {
			s.serverError(w, err)
			return
		}
		dhs, err := s.pln.Derechohabientes(ctx, se.EmpresaID, t.ID)
		if err != nil {
			s.serverError(w, err)
			return
		}
		data["Periodos"], data["DHs"] = pers, dhs
		data["Cumplimientos"] = s.cuVinculos(r, cumplimiento.Vinculo{TrabajadorID: t.ID})
	}
	titulo := "Nuevo trabajador"
	if t.ID != 0 {
		titulo = t.NombreCompleto()
	}
	s.render(w, r, "trabajador_form", page{Title: titulo, S: se, Active: "trabajadores", Errors: errs, Data: data, Consulta: s.dec != nil})
}

func leerTrabajador(r *http.Request, errs *[]string) planilla.Trabajador {
	f := func(k string) string { return strings.TrimSpace(r.FormValue(k)) }
	b := func(k string) bool { return r.FormValue(k) != "" }
	t := planilla.Trabajador{ID: int64(atoi(f("id"), 0)), TipoDoc: f("tipo_doc"), NumeroDoc: f("numero_doc"), PaisEmisor: f("pais_emisor"),
		FechaNac: parseDate(f("fecha_nac")), ApPaterno: f("ap_paterno"), ApMaterno: f("ap_materno"), Nombres: f("nombres"), Sexo: f("sexo"),
		Nacionalidad: f("nacionalidad"), Telefono: f("telefono"), Correo: f("correo"), ViaTipo: f("via_tipo"), ViaNombre: f("via_nombre"),
		ViaNumero: f("via_numero"), Departamento: f("departamento"), Interior: f("interior"), Manzana: f("manzana"), Lote: f("lote"),
		Kilometro: f("kilometro"), Block: f("block"), Etapa: f("etapa"), ZonaTipo: f("zona_tipo"), ZonaNombre: f("zona_nombre"),
		Referencia: f("referencia"), Ubigeo: f("ubigeo"), FechaIngreso: parseDate(f("fecha_ingreso")), RegimenLaboral: f("regimen_laboral"),
		TipoTrabajador: f("tipo_trabajador"), Categoria: f("categoria"), Ocupacion: f("ocupacion"), Cargo: f("cargo"),
		SituacionEducativa: f("situacion_educativa"), TipoContrato: f("tipo_contrato"), ContratoFin: parseDate(f("contrato_fin")),
		JornadaMaxima: b("jornada_maxima"), JornadaAtipica: b("jornada_atipica"), HorarioNocturno: b("horario_nocturno"),
		SituacionEspecial: f("situacion_especial"), Discapacidad: b("discapacidad"), Sindicalizado: b("sindicalizado"),
		QuintaExonerada: b("quinta_exonerada"), Convenio: f("convenio"), Periodicidad: f("periodicidad"),
		AsignacionFamiliar: b("asignacion_familiar"), CentroCosto: f("centro_costo"), RegimenPensionario: f("regimen_pensionario"),
		CUSPP: f("cuspp"), ComisionAFP: f("comision_afp"), RegimenSalud: f("regimen_salud"), EPS: f("eps"), SCTRSalud: f("sctr_salud"),
		SCTRPension: f("sctr_pension"), TipoPago: f("tipo_pago"), Banco: f("banco"), Cuenta: f("cuenta"), BancoCTS: f("banco_cts"),
		CuentaCTS: f("cuenta_cts"), VacacionesPrevias: atoi(f("vacaciones_previas"), 0)}
	if v := f("remuneracion"); v != "" {
		a, err := money.ParseAmount(strings.ReplaceAll(v, ",", ""))
		if err != nil {
			*errs = append(*errs, "remuneración: "+err.Error())
		}
		t.Remuneracion = a
	}
	return t
}

func (s *Server) trabajadorGuardar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	var errs []string
	t := leerTrabajador(r, &errs)
	if len(errs) == 0 {
		err := s.pln.GuardarTrabajador(r.Context(), se.EmpresaID, se.Localizacion().Codigo(), &t, parseDate(r.FormValue("cambio")))
		if msg, ok := msgError(err); ok {
			errs = strings.Split(msg, "; ")
		} else if errors.Is(err, planilla.ErrNoEncontrado) {
			http.NotFound(w, r)
			return
		} else if err != nil {
			s.serverError(w, err)
			return
		}
	}
	if len(errs) > 0 {
		if t.ID != 0 {
			// the stored document and bank digits stay on screen
			if prev, err := s.pln.Trabajador(r.Context(), se.EmpresaID, t.ID); err == nil {
				t.TipoDoc, t.NumeroDoc, t.CuentaFin, t.CuentaCTSFin = prev.TipoDoc, prev.NumeroDoc, prev.CuentaFin, prev.CuentaCTSFin
				t.FechaCese, t.MotivoCese = prev.FechaCese, prev.MotivoCese
			}
		}
		t.Cuenta, t.CuentaCTS = "", ""
		s.renderTrabajador(w, r, t, errs)
		return
	}
	setFlash(w, "Trabajador "+t.NombreCompleto()+" guardado.")
	http.Redirect(w, r, "/trabajadores/"+strconv.FormatInt(t.ID, 10), http.StatusSeeOther)
}

// trabajadorAccion runs a change on a worker and returns to their page.
func (s *Server) trabajadorAccion(w http.ResponseWriter, r *http.Request, ok string, f func(empresa int, pais string, id int64) error) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	id := int64(atoi(r.PathValue("id"), 0))
	err := f(se.EmpresaID, se.Localizacion().Codigo(), id)
	if msg, valid := msgError(err); valid {
		setFlash(w, "No se pudo: "+msg)
	} else if errors.Is(err, planilla.ErrNoEncontrado) {
		http.NotFound(w, r)
		return
	} else if err != nil {
		s.serverError(w, err)
		return
	} else {
		setFlash(w, ok)
	}
	http.Redirect(w, r, fmt.Sprintf("/trabajadores/%d", id), http.StatusSeeOther)
}

func (s *Server) trabajadorCese(w http.ResponseWriter, r *http.Request) {
	s.trabajadorAccion(w, r, "Cese registrado. Infórmelo al T-Registro.", func(empresa int, pais string, id int64) error {
		return s.pln.Cesar(r.Context(), empresa, pais, id, parseDate(r.FormValue("fecha")), r.FormValue("motivo"))
	})
}

func (s *Server) trabajadorCeseAnular(w http.ResponseWriter, r *http.Request) {
	s.trabajadorAccion(w, r, "Cese anulado.", func(empresa int, _ string, id int64) error {
		return s.pln.AnularCese(r.Context(), empresa, id)
	})
}

func (s *Server) derechohabienteAgregar(w http.ResponseWriter, r *http.Request) {
	s.trabajadorAccion(w, r, "Derechohabiente registrado.", func(empresa int, pais string, id int64) error {
		f := func(k string) string { return strings.TrimSpace(r.FormValue(k)) }
		return s.pln.AgregarDerechohabiente(r.Context(), empresa, pais, planilla.Derechohabiente{TrabajadorID: id, TipoDoc: f("dh_tipo_doc"),
			NumeroDoc: f("dh_numero_doc"), PaisEmisor: f("dh_pais_emisor"), FechaNac: parseDate(f("dh_fecha_nac")), ApPaterno: f("dh_ap_paterno"),
			ApMaterno: f("dh_ap_materno"), Nombres: f("dh_nombres"), Sexo: f("dh_sexo"), Vinculo: f("dh_vinculo"),
			DocVinculoTipo: f("dh_doc_vinculo_tipo"), DocVinculoNum: f("dh_doc_vinculo_numero"), MesConcepcion: f("dh_mes_concepcion"),
			Alta: parseDate(f("dh_alta"))})
	})
}

func (s *Server) derechohabienteBaja(w http.ResponseWriter, r *http.Request) {
	s.trabajadorAccion(w, r, "Baja del derechohabiente registrada.", func(empresa int, pais string, id int64) error {
		return s.pln.BajaDerechohabiente(r.Context(), empresa, pais, id, int64(atoi(r.PathValue("dh"), 0)), parseDate(r.FormValue("fecha")),
			r.FormValue("motivo"))
	})
}

func (s *Server) apiOcupaciones(w http.ResponseWriter, r *http.Request) {
	list, err := s.pln.BuscarOcupaciones(r.Context(), sess(r).Localizacion().Codigo(), r.URL.Query().Get("q"))
	if err != nil {
		s.serverError(w, err)
		return
	}
	type item struct {
		Codigo   string `json:"codigo"`
		Nombre   string `json:"nombre"`
		Empleado bool   `json:"empleado"`
		Obrero   bool   `json:"obrero"`
	}
	out := []item{}
	for _, o := range list {
		out = append(out, item{o.Clave, o.Descripcion, o.Extra["empleado"] == true, o.Extra["obrero"] == true})
	}
	writeJSON(w, out)
}

// ---- configuración y legislación ----

func (s *Server) planillaConfig(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	cfg, err := s.pln.Config(r.Context(), sess(r).EmpresaID)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.renderPlanillaConfig(w, r, cfg, nil)
}

func (s *Server) renderPlanillaConfig(w http.ResponseWriter, r *http.Request, cfg planilla.Config, errs []string) {
	se := sess(r)
	pais := se.Localizacion().Codigo()
	regimenes, err := s.pln.Regimenes(r.Context(), pais, false)
	if err != nil {
		s.serverError(w, err)
		return
	}
	per, err := s.pln.Tabla(r.Context(), pais, planilla.TablaPeriodicidad, false)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "planilla_config", page{Title: "Configuración de planillas", S: se, Active: "planilla-config", Errors: errs,
		Data: map[string]any{"Cfg": cfg, "Cuentas": cfg.Cuentas(), "Regimenes": regimenes, "Periodicidades": per,
			"Subdiarios": s.tabla(r, "subdiarios")}})
}

func (s *Server) planillaConfigGuardar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	f := func(k string) string { return strings.TrimSpace(r.FormValue(k)) }
	cfg := planilla.Config{Regimen: f("regimen"), Periodicidad: f("periodicidad"), Establecimiento: f("establecimiento"), Subdiario: f("subdiario")}
	for _, c := range cfg.Cuentas() {
		*c.Valor = f(c.Campo)
	}
	var errs []string
	cfg.SCTRSaludTasa = leerRate(&errs, "tasa del SCTR salud", f("sctr_salud_tasa"))
	cfg.SCTRPensionTasa = leerRate(&errs, "tasa del SCTR pensión", f("sctr_pension_tasa"))
	cfg.VidaLeyTasa = leerRate(&errs, "tasa del seguro Vida Ley", f("vida_ley_tasa"))
	cfg.Senati = r.FormValue("senati") != ""
	if len(errs) > 0 {
		s.renderPlanillaConfig(w, r, cfg, errs)
		return
	}
	err := s.pln.GuardarConfig(r.Context(), se.EmpresaID, se.Localizacion().Codigo(), cfg)
	if msg, ok := msgError(err); ok {
		s.renderPlanillaConfig(w, r, cfg, strings.Split(msg, "; "))
		return
	} else if err != nil {
		s.serverError(w, err)
		return
	}
	setFlash(w, "Configuración guardada.")
	http.Redirect(w, r, "/planilla/config", http.StatusSeeOther)
}

func (s *Server) planillaLegislacion(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	l, err := s.pln.Legislacion(r.Context(), sess(r).Localizacion().Codigo(), fechaConsulta(r))
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "planilla_legislacion", page{Title: "Legislación laboral", S: sess(r), Active: "planilla-legislacion",
		Data: map[string]any{"L": l}})
}

// ---- T-Registro ----

func (s *Server) tregistro(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	pend, err := s.pln.PendientesTRegistro(r.Context(), sess(r).EmpresaID)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "planilla_tregistro", page{Title: "T-Registro", S: sess(r), Active: "planilla-tregistro",
		Data: map[string]any{"Lista": pend, "Hasta": time.Now().UTC().Format(time.RFC3339Nano)}})
}

func (s *Server) tregistroArchivo(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	ctx := r.Context()
	var ruc string
	if err := s.pool.QueryRow(ctx, `SELECT ruc FROM empresas WHERE id=$1`, se.EmpresaID).Scan(&ruc); err != nil {
		s.serverError(w, err)
		return
	}
	if !pe.ValidRUC(ruc) {
		setFlash(w, "Registre el RUC de la empresa antes de generar los archivos del T-Registro.")
		http.Redirect(w, r, "/planilla/t-registro", http.StatusSeeOther)
		return
	}
	cfg, err := s.pln.Config(ctx, se.EmpresaID)
	if err != nil {
		s.serverError(w, err)
		return
	}
	pend, err := s.pln.PendientesTRegistro(ctx, se.EmpresaID)
	if err != nil {
		s.serverError(w, err)
		return
	}
	hoy := fechaConsulta(r)
	files, err := s.pln.ArchivosTRegistro(ctx, ruc, cfg.Establecimiento, hoy, pend)
	if err != nil {
		s.serverError(w, err)
		return
	}
	if len(files) == 0 {
		setFlash(w, "No hay novedades que informar al T-Registro.")
		http.Redirect(w, r, "/planilla/t-registro", http.StatusSeeOther)
		return
	}
	z, err := pe.Zip(files)
	if err != nil {
		s.serverError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="TREGISTRO_%s_%s.zip"`, ruc, hoy.Format("20060102")))
	w.Write(z)
}

func (s *Server) tregistroInformado(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	hasta, err := time.Parse(time.RFC3339Nano, r.FormValue("hasta"))
	if err != nil {
		http.Error(w, "fecha inválida", http.StatusBadRequest)
		return
	}
	r.ParseForm()
	ids := func(k string) []int64 {
		var out []int64
		for _, v := range r.Form[k] {
			if n, err := strconv.ParseInt(v, 10, 64); err == nil {
				out = append(out, n)
			}
		}
		return out
	}
	if err := s.pln.MarcarInformado(r.Context(), sess(r).EmpresaID, hasta, ids("trabajador"), ids("periodo"), ids("dh")); err != nil {
		s.serverError(w, err)
		return
	}
	setFlash(w, "Novedades marcadas como informadas al T-Registro.")
	http.Redirect(w, r, "/planilla/t-registro", http.StatusSeeOther)
}

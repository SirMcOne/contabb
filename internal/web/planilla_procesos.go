package web

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"contabb/internal/correo"
	"contabb/internal/localization/pe"
	"contabb/internal/money"
	"contabb/internal/planilla"
)

// ---- cuadro de horas, procesos de planilla, boletas, declaraciones y reportes ----

// periodoPlanilla is the year and month asked for, else the session's.
func periodoPlanilla(r *http.Request) (int, int) {
	se := sess(r)
	anio, mes := atoi(r.FormValue("anio"), se.Anio), atoi(r.FormValue("mes"), se.Mes)
	if mes < 1 || mes > 12 {
		mes = 1
	}
	return anio, mes
}

func (s *Server) planillaError(w http.ResponseWriter, err error, volver string, r *http.Request) bool {
	if err == nil {
		return false
	}
	if msg, ok := msgError(err); ok {
		setFlash(w, "No se pudo: "+msg)
		http.Redirect(w, r, volver, http.StatusSeeOther)
		return true
	}
	if errors.Is(err, planilla.ErrProcesoNoEncontrado) || errors.Is(err, planilla.ErrNoEncontrado) {
		http.NotFound(w, r)
		return true
	}
	s.serverError(w, err)
	return true
}

func (s *Server) tareo(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	anio, mes := periodoPlanilla(r)
	filas, err := s.pln.Tareos(r.Context(), sess(r).EmpresaID, anio, mes)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "planilla_tareo", page{Title: "Cuadro de horas", S: sess(r), Active: "planilla-tareo",
		Data: map[string]any{"Filas": filas, "Anio": anio, "Mes": mes}})
}

func (s *Server) tareoGuardar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	anio, mes := periodoPlanilla(r)
	r.ParseForm()
	var filas []planilla.Tareo
	var errs []string
	n := func(k string, i int) int {
		v := r.Form[k]
		if i < len(v) {
			return atoi(v[i], 0)
		}
		return 0
	}
	m := func(k string, i int) money.Amount {
		v := r.Form[k]
		if i >= len(v) || strings.TrimSpace(v[i]) == "" {
			return 0
		}
		a, err := money.ParseAmount(strings.ReplaceAll(strings.TrimSpace(v[i]), ",", ""))
		if err != nil {
			errs = append(errs, fmt.Sprintf("%s: %s", k, err))
		}
		return a
	}
	for i, id := range r.Form["trabajador"] {
		tid, _ := strconv.ParseInt(id, 10, 64)
		filas = append(filas, planilla.Tareo{TrabajadorID: tid, Faltas: n("faltas", i), Vacaciones: n("vacaciones", i),
			DescansoMedico: n("descanso_medico", i), Incapacidad: n("incapacidad", i), Maternidad: n("maternidad", i),
			SinGoce: n("sin_goce", i), ConGoce: n("con_goce", i), Extra25: m("extra25", i), Extra35: m("extra35", i),
			TardanzaMinutos: n("tardanza", i), Feriados: n("feriados", i), Bonificacion: m("bonificacion", i), Movilidad: m("movilidad", i),
			Subsidio: m("subsidio", i), Adelanto: m("adelanto", i), OtrosD: m("otros", i)})
	}
	volver := fmt.Sprintf("/planilla/tareo?anio=%d&mes=%d", anio, mes)
	if len(errs) > 0 {
		setFlash(w, "No se guardó: "+strings.Join(errs, "; "))
		http.Redirect(w, r, volver, http.StatusSeeOther)
		return
	}
	if s.planillaError(w, s.pln.GuardarTareos(r.Context(), sess(r).EmpresaID, anio, mes, filas), volver, r) {
		return
	}
	setFlash(w, "Cuadro de horas guardado.")
	http.Redirect(w, r, volver, http.StatusSeeOther)
}

func (s *Server) procesos(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	anio, mes := periodoPlanilla(r)
	list, err := s.pln.Procesos(r.Context(), sess(r).EmpresaID, anio)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "planilla_procesos", page{Title: "Planillas", S: sess(r), Active: "planilla-procesos",
		Data: map[string]any{"Lista": list, "Anio": anio, "Mes": mes}})
}

func (s *Server) procesoCalcular(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	anio, mes := periodoPlanilla(r)
	id, err := s.pln.Calcular(r.Context(), se.EmpresaID, se.Localizacion().Codigo(), se.UsuarioID, r.FormValue("tipo"), anio, mes)
	if s.planillaError(w, err, fmt.Sprintf("/planilla/procesos?anio=%d", anio), r) {
		return
	}
	setFlash(w, "Planilla calculada. Revise las boletas y contabilícela.")
	http.Redirect(w, r, fmt.Sprintf("/planilla/procesos/%d", id), http.StatusSeeOther)
}

func (s *Server) liquidacionCalcular(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	tid := int64(atoi(r.PathValue("id"), 0))
	id, err := s.pln.Liquidar(r.Context(), se.EmpresaID, se.Localizacion().Codigo(), se.UsuarioID, tid)
	if s.planillaError(w, err, fmt.Sprintf("/trabajadores/%d", tid), r) {
		return
	}
	setFlash(w, "Liquidación calculada.")
	http.Redirect(w, r, fmt.Sprintf("/planilla/procesos/%d", id), http.StatusSeeOther)
}

// resumenAFP totals a run's private pension withholdings by fund.
type resumenAFP struct {
	Nombre                        string
	Afiliados                     int
	Base, Aporte, Prima, Comision money.Amount
}

func (s *Server) proceso(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	id := int64(atoi(r.PathValue("id"), 0))
	p, err := s.pln.Proceso(r.Context(), se.EmpresaID, id)
	if s.planillaError(w, err, "/planilla/procesos", r) {
		return
	}
	bs, err := s.pln.Boletas(r.Context(), se.EmpresaID, id, 0)
	if err != nil {
		s.serverError(w, err)
		return
	}
	afps := map[string]*resumenAFP{}
	var orden []string
	tot := map[string]money.Amount{}
	for _, b := range bs {
		tot["ingresos"] += b.Ingresos
		tot["descuentos"] += b.Descuentos
		tot["neto"] += b.Neto
		tot["aportes"] += b.Aportes
		tot["onp"] += b.Monto(planilla.CONP)
		tot["quinta"] += b.Monto(planilla.CQuinta)
		tot["afp"] += b.Monto(planilla.CAFPAporte) + b.Monto(planilla.CAFPPrima) + b.Monto(planilla.CAFPComision)
		if c := b.Trabajador.RegimenPensionario; planilla.EsAFP(c) {
			if afps[c] == nil {
				afps[c] = &resumenAFP{Nombre: c}
				orden = append(orden, c)
			}
			x := afps[c]
			x.Afiliados++
			x.Base += b.BasePension
			x.Aporte += b.Monto(planilla.CAFPAporte)
			x.Prima += b.Monto(planilla.CAFPPrima)
			x.Comision += b.Monto(planilla.CAFPComision)
		}
	}
	nombres := map[string]string{"21": "Integra", "22": "Horizonte", "23": "Profuturo", "24": "Prima", "25": "Habitat"}
	var resumen []resumenAFP
	for _, c := range orden {
		x := *afps[c]
		x.Nombre = nombres[c]
		resumen = append(resumen, x)
	}
	s.render(w, r, "planilla_proceso", page{Title: p.Nombre(), S: se, Active: "planilla-procesos",
		Data: map[string]any{"P": p, "Boletas": bs, "Tot": tot, "AFP": resumen}})
}

func (s *Server) procesoAccion(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	ctx := r.Context()
	id := int64(atoi(r.PathValue("id"), 0))
	volver := fmt.Sprintf("/planilla/procesos/%d", id)
	var err error
	msg := ""
	switch r.PathValue("accion") {
	case "contabilizar":
		err, msg = s.pln.Contabilizar(ctx, se.EmpresaID, se.Localizacion().Codigo(), se.UsuarioID, id), "Planilla contabilizada."
	case "anular":
		err, msg = s.pln.Anular(ctx, se.EmpresaID, id), "Asiento anulado; la planilla puede recalcularse."
	case "recalcular":
		var p planilla.Proceso
		if p, err = s.pln.Proceso(ctx, se.EmpresaID, id); err == nil {
			if p.Tipo == planilla.TipoLiquidacion {
				_, err = s.pln.Liquidar(ctx, se.EmpresaID, se.Localizacion().Codigo(), se.UsuarioID, p.TrabajadorID)
			} else {
				_, err = s.pln.Calcular(ctx, se.EmpresaID, se.Localizacion().Codigo(), se.UsuarioID, p.Tipo, p.Anio, p.Mes)
			}
		}
		msg = "Planilla recalculada."
	case "eliminar":
		var p planilla.Proceso
		if p, err = s.pln.Proceso(ctx, se.EmpresaID, id); err == nil {
			err, msg, volver = s.pln.Eliminar(ctx, se.EmpresaID, id), "Proceso eliminado.", fmt.Sprintf("/planilla/procesos?anio=%d", p.Anio)
		}
	case "enviar":
		n, e := s.enviarBoletas(r, id)
		err, msg = e, fmt.Sprintf("%d boletas enviadas por correo.", n)
	default:
		http.NotFound(w, r)
		return
	}
	if s.planillaError(w, err, volver, r) {
		return
	}
	setFlash(w, msg)
	http.Redirect(w, r, volver, http.StatusSeeOther)
}

// datosBoletas is what the printed pay slips need.
func (s *Server) datosBoletas(r *http.Request, id, trabajador int64) (map[string]any, error) {
	se := sess(r)
	p, err := s.pln.Proceso(r.Context(), se.EmpresaID, id)
	if err != nil {
		return nil, err
	}
	bs, err := s.pln.Boletas(r.Context(), se.EmpresaID, id, trabajador)
	if err != nil {
		return nil, err
	}
	var nombre, ruc string
	if err := s.pool.QueryRow(r.Context(), `SELECT nombre, ruc FROM empresas WHERE id=$1`, se.EmpresaID).Scan(&nombre, &ruc); err != nil {
		return nil, err
	}
	cat, err := s.catalogos(r)
	if err != nil {
		return nil, err
	}
	return map[string]any{"P": p, "Boletas": bs, "Empresa": nombre, "RUC": ruc, "Cat": cat}, nil
}

func (s *Server) boletasImpresion(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	id := int64(atoi(r.PathValue("id"), 0))
	data, err := s.datosBoletas(r, id, int64(atoi(r.URL.Query().Get("trabajador"), 0)))
	if s.planillaError(w, err, "/planilla/procesos", r) {
		return
	}
	s.render(w, r, "planilla_boletas", page{Title: "Boletas de pago", S: sess(r), Active: "planilla-procesos", Data: data})
}

// enviarBoletas mails each worker their pay slip from the company's mail
// account (D.S. 009-2011-TR allows delivering it electronically).
func (s *Server) enviarBoletas(r *http.Request, id int64) (int, error) {
	se := sess(r)
	cuenta, err := s.fac.CuentaCorreo(r.Context(), se.EmpresaID)
	if err != nil {
		return 0, err
	}
	data, err := s.datosBoletas(r, id, 0)
	if err != nil {
		return 0, err
	}
	p := data["P"].(planilla.Proceso)
	n := 0
	for _, b := range data["Boletas"].([]planilla.Boleta) {
		if b.Trabajador.Correo == "" {
			continue
		}
		uno := map[string]any{"P": p, "Boletas": []planilla.Boleta{b}, "Empresa": data["Empresa"], "RUC": data["RUC"], "Cat": data["Cat"]}
		var html bytes.Buffer
		if err := s.pages["planilla_boletas"].ExecuteTemplate(&html, "correo_boleta", page{Data: uno}); err != nil {
			return n, err
		}
		if err := correo.Enviar(r.Context(), cuenta, correo.Mensaje{Para: []string{b.Trabajador.Correo},
			Asunto: fmt.Sprintf("Boleta de pago · %s · %s", p.Nombre(), data["Empresa"]), HTML: html.String()}); err != nil {
			return n, fmt.Errorf("al enviar a %s: %w", b.Trabajador.Correo, err)
		}
		if err := s.pln.MarcarEnviada(r.Context(), se.EmpresaID, b.ID, b.Trabajador.Correo); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

func descargar(w http.ResponseWriter, tipo, nombre string, b []byte) {
	w.Header().Set("Content-Type", tipo)
	w.Header().Set("Content-Disposition", `attachment; filename="`+nombre+`"`)
	w.Write(b)
}

func (s *Server) procesoAbono(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	id := int64(atoi(r.PathValue("id"), 0))
	b, err := s.pln.Abono(r.Context(), sess(r).EmpresaID, id)
	if s.planillaError(w, err, fmt.Sprintf("/planilla/procesos/%d", id), r) {
		return
	}
	descargar(w, "text/csv; charset=utf-8", fmt.Sprintf("abono_%d.csv", id), b)
}

func (s *Server) rucEmpresa(r *http.Request) (string, error) {
	var ruc string
	if err := s.pool.QueryRow(r.Context(), `SELECT ruc FROM empresas WHERE id=$1`, sess(r).EmpresaID).Scan(&ruc); err != nil {
		return "", err
	}
	if !pe.ValidRUC(ruc) {
		return "", errors.New("registre el RUC de la empresa")
	}
	return ruc, nil
}

func (s *Server) declaraciones(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	anio, mes := periodoPlanilla(r)
	list, err := s.pln.Procesos(r.Context(), sess(r).EmpresaID, anio)
	if err != nil {
		s.serverError(w, err)
		return
	}
	var delMes []planilla.Proceso
	for _, p := range list {
		if p.Mes == mes {
			delMes = append(delMes, p)
		}
	}
	s.render(w, r, "planilla_declaraciones", page{Title: "Declaraciones", S: sess(r), Active: "planilla-declaraciones",
		Data: map[string]any{"Anio": anio, "Mes": mes, "Procesos": delMes}})
}

func (s *Server) declaracionArchivo(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	anio, mes := periodoPlanilla(r)
	volver := fmt.Sprintf("/planilla/declaraciones?anio=%d&mes=%d", anio, mes)
	ruc, err := s.rucEmpresa(r)
	if err != nil {
		setFlash(w, err.Error())
		http.Redirect(w, r, volver, http.StatusSeeOther)
		return
	}
	ctx, empresa := r.Context(), sess(r).EmpresaID
	switch r.PathValue("cual") {
	case "plame":
		files, err := s.pln.Plame(ctx, empresa, ruc, anio, mes)
		if err != nil {
			s.serverError(w, err)
			return
		}
		if len(files) == 0 {
			setFlash(w, "No hay planillas calculadas en el mes.")
			http.Redirect(w, r, volver, http.StatusSeeOther)
			return
		}
		z, err := pe.Zip(files)
		if err != nil {
			s.serverError(w, err)
			return
		}
		descargar(w, "application/zip", fmt.Sprintf("PLAME_%s_%04d%02d.zip", ruc, anio, mes), z)
	case "afpnet":
		txt, fuera, err := s.pln.AFPnet(ctx, empresa, anio, mes)
		if err != nil {
			s.serverError(w, err)
			return
		}
		if len(txt) == 0 {
			msg := "No hay afiliados a una AFP en las planillas del mes."
			if len(fuera) > 0 {
				msg += " Quedaron fuera por su tipo de documento: " + strings.Join(fuera, ", ")
			}
			setFlash(w, msg)
			http.Redirect(w, r, volver, http.StatusSeeOther)
			return
		}
		descargar(w, "text/plain; charset=windows-1252", fmt.Sprintf("AFPNET_%s_%04d%02d.txt", ruc, anio, mes), txt)
	default:
		http.NotFound(w, r)
	}
}

func (s *Server) planillaReportes(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	ctx := r.Context()
	cual := r.PathValue("cual")
	al := fechaConsulta(r)
	data := map[string]any{"Cual": cual, "Al": al, "Anio": atoi(r.URL.Query().Get("anio"), se.Anio)}
	var err error
	switch cual {
	case "provisiones":
		data["Lista"], err = s.pln.SaldosProvision(ctx, se.EmpresaID)
	case "vacaciones":
		data["Lista"], err = s.pln.Records(ctx, se.EmpresaID, se.Localizacion().Codigo(), al)
	case "contratos":
		data["Lista"], err = s.pln.PorVencer(ctx, se.EmpresaID, al, 30)
	case "quinta":
		data["Lista"], err = s.pln.RetencionesQuinta(ctx, se.EmpresaID, data["Anio"].(int))
	default:
		http.NotFound(w, r)
		return
	}
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "planilla_reportes", page{Title: "Reportes de planillas", S: se, Active: "planilla-reportes", Data: data})
}

// certificado prints a worker's certificate: of work (trabajo) or of
// income tax withheld in a year (quinta).
func (s *Server) certificado(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	ctx := r.Context()
	t, err := s.pln.Trabajador(ctx, se.EmpresaID, int64(atoi(r.PathValue("id"), 0)))
	if s.planillaError(w, err, "/trabajadores", r) {
		return
	}
	var nombre, ruc string
	if err := s.pool.QueryRow(ctx, `SELECT nombre, ruc FROM empresas WHERE id=$1`, se.EmpresaID).Scan(&nombre, &ruc); err != nil {
		s.serverError(w, err)
		return
	}
	data := map[string]any{"T": t, "Empresa": nombre, "RUC": ruc, "Hoy": time.Now(), "Cual": r.PathValue("cual")}
	switch r.PathValue("cual") {
	case "trabajo":
		data["Ocupacion"] = t.Cargo
		if t.Cargo == "" {
			if o, ok, _ := s.pln.Opcion(ctx, se.Localizacion().Codigo(), planilla.TablaOcupacion, t.Ocupacion); ok {
				data["Ocupacion"] = o.Descripcion
			}
		}
	case "quinta":
		anio := atoi(r.URL.Query().Get("anio"), se.Anio)
		list, err := s.pln.RetencionesQuinta(ctx, se.EmpresaID, anio)
		if err != nil {
			s.serverError(w, err)
			return
		}
		for _, x := range list {
			if x.Trabajador.ID == t.ID {
				data["R"] = x
			}
		}
		data["Anio"] = anio
	default:
		http.NotFound(w, r)
		return
	}
	s.render(w, r, "planilla_certificado", page{Title: "Certificado", S: se, Active: "trabajadores", Data: data})
}

package web

import (
	"net/http"
	"strings"
	"time"

	"contabb/internal/money"
	"contabb/internal/planilla"
)

// The labour legislation is common to every company of a country: the
// owner keeps it up to date from the console (UIT, RMV, AFP rates each
// quarter, regimes and holidays).

const paisLegislacion = "PE"

func (s *Server) plaLegislacion(w http.ResponseWriter, r *http.Request) {
	s.renderLegislacion(w, r)
}

func (s *Server) renderLegislacion(w http.ResponseWriter, r *http.Request, errs ...string) {
	l, err := s.leg.Legislacion(r.Context(), paisLegislacion, fechaConsulta(r))
	if err != nil {
		s.serverError(w, err)
		return
	}
	afps, err := s.leg.Tabla(r.Context(), paisLegislacion, planilla.TablaRegimenPensionario, false)
	if err != nil {
		s.serverError(w, err)
		return
	}
	var opciones []planilla.Opcion
	for _, o := range afps {
		if planilla.EsAFP(o.Clave) {
			opciones = append(opciones, o)
		}
	}
	regs, err := s.leg.Tabla(r.Context(), paisLegislacion, planilla.TablaRegimenLaboral, false)
	if err != nil {
		s.serverError(w, err)
		return
	}
	bitacora, err := s.leg.Bitacora(r.Context(), paisLegislacion, 200)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.plaRender(w, r, "plataforma_legislacion", "Legislación laboral", "legislacion", map[string]any{"L": l, "Defs": planilla.Parametros,
		"AFPs": opciones, "TablaRegimenes": regs, "Bitacora": bitacora}, errs...)
}

func (s *Server) plaLegislacionGuardar(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	se := psess(r)
	autor := planilla.Autor{ID: se.UsuarioID, Nombre: se.Nombre + " <" + se.Correo + ">"}
	f := func(k string) string { return strings.TrimSpace(r.FormValue(k)) }
	var errs []string
	tasa := func(k, nombre string) money.Rate { return leerRate(&errs, nombre, f(k)) }
	var err error
	msg := "Legislación actualizada."
	switch r.PathValue("que") {
	case "parametro":
		v := tasa("valor", "valor")
		if len(errs) == 0 {
			err = s.leg.GuardarParametro(ctx, autor, paisLegislacion, f("clave"), parseDate(f("desde")), v)
		}
	case "parametro-eliminar":
		err = s.leg.EliminarParametro(ctx, autor, paisLegislacion, f("clave"), parseDate(f("desde")))
	case "afp":
		a := planilla.AFP{Codigo: f("codigo"), Aporte: tasa("aporte", "aporte"), Prima: tasa("prima", "prima de seguro"),
			ComisionFlujo: tasa("comision_flujo", "comisión sobre el flujo"), ComisionMixta: tasa("comision_mixta", "comisión mixta"),
			ComisionSaldo: tasa("comision_saldo", "comisión sobre el saldo")}
		if d, perr := time.Parse("2006-01", f("desde")); perr == nil {
			a.Desde = d
		}
		if t, perr := money.ParseAmount(strings.ReplaceAll(f("tope"), ",", "")); perr == nil {
			a.Tope = t
		} else {
			errs = append(errs, "remuneración máxima asegurable: "+perr.Error())
		}
		if len(errs) == 0 {
			err = s.leg.GuardarAFP(ctx, autor, paisLegislacion, a)
		}
	case "afp-eliminar":
		err = s.leg.EliminarAFP(ctx, autor, paisLegislacion, f("codigo"), parseDate(f("desde")))
	case "regimen":
		g := planilla.Regimen{Codigo: f("codigo"), Nombre: f("nombre"), Gratificacion: tasa("gratificacion", "gratificación"),
			CTSDias: atoi(f("cts_dias"), -1), VacacionesDias: atoi(f("vacaciones_dias"), -1), AsignacionFamiliar: f("asignacion_familiar") != "",
			IndemnizacionDias: atoi(f("indemnizacion_dias"), -1), IndemnizacionTope: atoi(f("indemnizacion_tope"), -1),
			Utilidades: f("utilidades") != "", CalculoEspecial: f("calculo_especial") != "", Activo: f("activo") != "", Notas: f("notas")}
		if len(errs) == 0 {
			err = s.leg.GuardarRegimen(ctx, autor, paisLegislacion, g)
		}
	case "feriado":
		err = s.leg.GuardarFeriado(ctx, autor, paisLegislacion, planilla.Feriado{Fecha: parseDate(f("fecha")), Descripcion: f("descripcion")})
	case "feriado-eliminar":
		err = s.leg.EliminarFeriado(ctx, autor, paisLegislacion, parseDate(f("fecha")))
	default:
		http.NotFound(w, r)
		return
	}
	if m, ok := msgError(err); ok {
		errs = append(errs, strings.Split(m, "; ")...)
	} else if err != nil {
		s.serverError(w, err)
		return
	}
	if len(errs) > 0 {
		s.renderLegislacion(w, r, errs...)
		return
	}
	setFlash(w, msg)
	http.Redirect(w, r, "/plataforma/legislacion", http.StatusSeeOther)
}

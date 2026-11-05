package web

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"contabb/internal/facturacion"
	"contabb/internal/localization/pe/cpe"
)

// diaPorEnviar groups the signed vouchers of one date of issue.
type diaPorEnviar struct {
	Fecha     time.Time
	Limite    time.Time
	Restantes int
	Lista     []facturacion.PorEnviar
}

// cpePorEnviar lists the signed vouchers still to be sent, by day of
// issue, with the days left of SUNAT's term.
func (s *Server) cpePorEnviar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	list, err := s.fac.PorEnviarLista(r.Context(), se.EmpresaID)
	if err != nil {
		s.serverError(w, err)
		return
	}
	hoy := time.Now()
	var dias []*diaPorEnviar
	for _, p := range list {
		if len(dias) == 0 || !dias[len(dias)-1].Fecha.Equal(p.Fecha) {
			dias = append(dias, &diaPorEnviar{Fecha: p.Fecha, Limite: p.Limite(), Restantes: p.DiasRestantes(hoy)})
		}
		d := dias[len(dias)-1]
		d.Lista = append(d.Lista, p)
	}
	s.render(w, r, "cpe_por_enviar", page{Title: "Pendientes de envío", S: se, Active: "cpe-por-enviar", Data: map[string]any{
		"Dias": dias, "Total": len(list), "Tipos": cpe.NombreTipo, "Plazo": facturacion.PlazoEnvio}})
}

func (s *Server) cpeEnviarLote(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	var ids []int64
	for _, v := range r.Form["cpe"] {
		if n, _ := strconv.ParseInt(v, 10, 64); n != 0 {
			ids = append(ids, n)
		}
	}
	res, err := s.fac.EnviarLote(r.Context(), se.EmpresaID, se.UsuarioID, ids)
	var msg string
	if err != nil {
		m, ok := msgError(err)
		if !ok {
			s.serverError(w, err)
			return
		}
		msg = m
	} else {
		msg = fmt.Sprintf("Enviados: %d (aceptados %d, rechazados %d).", res.Enviados, res.Aceptados, res.Rechazados)
		if len(res.Avisos) > 0 {
			msg += " " + strings.Join(res.Avisos, " · ")
		}
	}
	setFlash(w, msg)
	http.Redirect(w, r, "/cpe/por-enviar", http.StatusSeeOther)
}

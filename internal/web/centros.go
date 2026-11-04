package web

import (
	"net/http"
	"strings"

	"contabb/internal/contab"
)

// ---- centros de costo: jerarquía por código y destino a la clase 9 ----

func (s *Server) centrosCosto(w http.ResponseWriter, r *http.Request) {
	var c contab.CentroCosto
	if clave := r.URL.Query().Get("clave"); clave != "" {
		list, _ := s.svc.CentrosCosto(r.Context(), sess(r).EmpresaID)
		for _, x := range list {
			if x.Clave == clave {
				c = x
			}
		}
	}
	s.renderCentros(w, r, c, nil)
}

func (s *Server) renderCentros(w http.ResponseWriter, r *http.Request, nuevo contab.CentroCosto, errs []string) {
	se := sess(r)
	list, err := s.svc.CentrosCosto(r.Context(), se.EmpresaID)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "centros_costo", page{Title: "Centros de costo", S: se, Active: "centros", Errors: errs,
		Data: map[string]any{"Lista": list, "N": nuevo}})
}

// centroGuardar creates a cost center or changes its description and
// class 9 destination.
func (s *Server) centroGuardar(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	f := func(k string) string { return strings.TrimSpace(r.FormValue(k)) }
	c := contab.CentroCosto{Clave: f("clave"), Descripcion: strings.ToUpper(f("descripcion")), CtaCargo: f("cta_cargo"), CtaAbono: f("cta_abono")}
	var errs []string
	if c.Clave == "" || strings.Trim(c.Clave, "0123456789") != "" || len(c.Clave) > 10 {
		errs = append(errs, "el código del centro de costo tiene solo dígitos (hasta 10); su jerarquía sale del código: 1, 101, 10101")
	}
	if c.Descripcion == "" {
		errs = append(errs, "indique la descripción")
	}
	if len(errs) == 0 {
		if err := s.svc.ValidarDestino(r.Context(), se.EmpresaID, c.CtaCargo, c.CtaAbono); err != nil {
			msg, ok := msgError(err)
			if !ok {
				s.serverError(w, err)
				return
			}
			errs = strings.Split(msg, "; ")
		}
	}
	if len(errs) == 0 {
		if _, err := s.pool.Exec(r.Context(), `INSERT INTO tablas_generales (empresa_id, tabla, clave, descripcion, codigo_fiscal)
			VALUES ($1,$2,$3,$4,'') ON CONFLICT (empresa_id, tabla, clave) DO UPDATE SET descripcion=EXCLUDED.descripcion`,
			se.EmpresaID, contab.TablaCentrosCosto, c.Clave, c.Descripcion); err != nil {
			s.serverError(w, err)
			return
		}
		if err := s.svc.GuardarDestino(r.Context(), se.EmpresaID, c.Clave, c.CtaCargo, c.CtaAbono); err != nil {
			msg, ok := msgError(err)
			if !ok {
				s.serverError(w, err)
				return
			}
			errs = strings.Split(msg, "; ")
		}
	}
	if len(errs) > 0 {
		s.renderCentros(w, r, c, errs)
		return
	}
	setFlash(w, "Centro de costo "+c.Clave+" guardado.")
	http.Redirect(w, r, "/centros-costo", http.StatusSeeOther)
}

package web

import (
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"contabb/internal/db"
	"contabb/internal/facturacion"
	"contabb/internal/localization/pe/see"
)

// ---- facturación y entrega parcial de las órdenes ----

func (s *Server) ordenFacturarParcial(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	cant := map[int]string{}
	for k, vals := range r.PostForm {
		if linea, ok := strings.CutPrefix(k, "cantidad_"); ok && len(vals) > 0 {
			if n, err := strconv.Atoi(linea); err == nil && strings.TrimSpace(vals[0]) != "" {
				cant[n] = strings.TrimSpace(vals[0])
			}
		}
	}
	cid, err := s.fac.CanjearParcial(r.Context(), se.EmpresaID, se.UsuarioID, id, cant, r.FormValue("fecha"))
	if err != nil {
		m, ok := msgError(err)
		if !ok {
			s.serverError(w, err)
			return
		}
		setFlash(w, m)
		http.Redirect(w, r, "/ordenes/"+strconv.FormatInt(id, 10), http.StatusSeeOther)
		return
	}
	setFlash(w, "Se creó el borrador del comprobante por las cantidades indicadas; revíselo y emítalo.")
	http.Redirect(w, r, "/cpe/"+strconv.FormatInt(cid, 10)+"/editar", http.StatusSeeOther)
}

// ordenAccion closes or reopens an order and shares or revokes its link.
func (s *Server) ordenAccion(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var err error
	msg := ""
	switch r.PathValue("accion") {
	case "cerrar":
		err, msg = s.fac.CerrarOrden(r.Context(), se.EmpresaID, id, true), "Orden cerrada: el saldo ya no se facturará."
	case "reabrir":
		err, msg = s.fac.CerrarOrden(r.Context(), se.EmpresaID, id, false), "Orden reabierta."
	case "compartir":
		_, err = s.fac.CompartirOrden(r.Context(), se.EmpresaID, id)
		msg = "Enlace creado: cópielo y envíelo al cliente."
	case "revocar":
		err, msg = s.fac.RevocarEnlace(r.Context(), se.EmpresaID, id), "Enlace desactivado: el cliente ya no puede abrirlo."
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
		msg = m
	}
	setFlash(w, msg)
	http.Redirect(w, r, "/ordenes/"+strconv.FormatInt(id, 10), http.StatusSeeOther)
}

// enlaceOrden is the absolute address of an order's customer link.
func enlaceOrden(r *http.Request, licencia int, token string) string {
	return enlacePublico(r, licencia, "ov", token)
}

// enlacePublico is the absolute address of a public link of kind ov (sales
// order) or cu (compliance order).
func enlacePublico(r *http.Request, licencia int, tipo, token string) string {
	esquema := "https"
	if h := r.Host; r.TLS == nil && (strings.HasPrefix(h, "localhost") || strings.HasPrefix(h, "127.0.0.1")) {
		esquema = "http"
	}
	return fmt.Sprintf("%s://%s/p/%s/%d/%s", esquema, r.Host, tipo, licencia, token)
}

func (s *Server) ordenPagoArchivo(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	pid, _ := strconv.ParseInt(r.PathValue("pago"), 10, 64)
	b, nombre, tipo, err := s.fac.ArchivoPago(r.Context(), sess(r).EmpresaID, id, pid)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", tipo)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("inline", map[string]string{"filename": nombre}))
	w.Header().Set("Content-Security-Policy", "default-src 'none'; img-src 'self'; style-src 'unsafe-inline'; sandbox")
	w.Write(b)
}

func (s *Server) ordenPagoRevisar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	pid, _ := strconv.ParseInt(r.PathValue("pago"), 10, 64)
	aceptar := r.FormValue("decision") == "aceptar"
	msg := "Evidencia rechazada; el cliente verá el motivo."
	if aceptar {
		msg = "Evidencia aceptada. Emita el comprobante si aún no lo hizo y registre la cobranza."
	}
	if err := s.fac.RevisarPago(r.Context(), se.EmpresaID, se.UsuarioID, id, pid, aceptar, r.FormValue("nota")); err != nil {
		m, ok := msgError(err)
		if !ok {
			s.serverError(w, err)
			return
		}
		msg = m
	}
	setFlash(w, msg)
	http.Redirect(w, r, "/ordenes/"+strconv.FormatInt(id, 10)+"#pagos", http.StatusSeeOther)
}

// ---- página pública de la orden ----

// ordenPublica shows an order to the customer through its link and takes
// payment evidence. The licence in the address scopes the database work;
// the token selects the order.
func (s *Server) ordenPublica(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	w.Header().Set("Referrer-Policy", "no-referrer")
	licencia, err := strconv.Atoi(r.PathValue("lic"))
	if err != nil || licencia <= 0 {
		http.NotFound(w, r)
		return
	}
	ctx := db.ConLicencia(r.Context(), licencia)
	token := r.PathValue("token")
	o, empresa, err := s.fac.OrdenPorEnlace(ctx, token)
	if errors.Is(err, pgx.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		s.serverError(w, err)
		return
	}
	var errs []string
	p := facturacion.PagoOrden{Fecha: time.Now().In(time.FixedZone("PET", -5*3600)), Medio: "Transferencia"}
	if r.Method == http.MethodPost {
		r.Body = http.MaxBytesReader(w, r.Body, facturacion.MaxEvidencia+(1<<20))
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			errs = []string{fmt.Sprintf("el archivo supera los %d MB", facturacion.MaxEvidencia>>20)}
		} else {
			p.Fecha, _ = time.Parse("2006-01-02", r.FormValue("fecha"))
			p.Importe = parseMonto(r.FormValue("importe"))
			p.Medio, p.Operacion, p.Comentario = r.FormValue("medio"), r.FormValue("operacion"), r.FormValue("comentario")
			var archivo []byte
			if f, h, err := r.FormFile("archivo"); err == nil {
				archivo, _ = io.ReadAll(io.LimitReader(f, facturacion.MaxEvidencia+1))
				f.Close()
				p.ArchivoNombre = h.Filename
			}
			err := s.fac.RegistrarPago(ctx, empresa, o.ID, p, archivo)
			if err == nil {
				http.Redirect(w, r, r.URL.Path+"?enviado=1", http.StatusSeeOther)
				return
			}
			m, ok := msgError(err)
			if !ok {
				s.serverError(w, err)
				return
			}
			errs = strings.Split(m, "; ")
		}
	}
	cfg, err := s.fac.Config(ctx, empresa)
	if err != nil {
		s.serverError(w, err)
		return
	}
	lineas, _ := s.fac.LineasOrden(ctx, empresa, o.ID)
	docs, _ := s.fac.DocumentosOrden(ctx, empresa, o.ID)
	pagos, _ := s.fac.PagosOrden(ctx, empresa, o.ID)
	flash := ""
	if r.URL.Query().Get("enviado") == "1" && len(errs) == 0 {
		flash = "Recibimos su comprobante de pago. Lo revisaremos y verá aquí el resultado."
	}
	s.render(w, r, "orden_publica", page{Title: "Orden de venta " + o.Codigo(), Flash: flash, Errors: errs, Data: map[string]any{
		"O": o, "C": cfg, "Lineas": lineas, "Docs": docs, "Pagos": pagos, "P": p, "Medios": facturacion.MediosPago,
		"Letras": see.Letras(o.Datos.Totales.Total, o.Datos.Moneda), "MaxMB": facturacion.MaxEvidencia >> 20,
	}})
}

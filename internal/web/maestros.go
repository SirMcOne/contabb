package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"contabb/internal/contab"
	"contabb/internal/decolecta"
	L "contabb/internal/localization"
	"contabb/internal/localization/pe"
	"contabb/internal/money"
	"contabb/internal/password"
)

func (s *Server) inicio(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	type resumen struct {
		Comprobantes, Anulados, Cuentas, Anexos int
		UltimoTC                                string
		Debe, Haber                             money.Amount
	}
	var res resumen
	ctx := r.Context()
	if se.EmpresaID != 0 {
		s.pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE estado='V'), count(*) FILTER (WHERE estado='A')
			FROM comprobantes WHERE empresa_id=$1 AND anio=$2 AND mes=$3`, se.EmpresaID, se.Anio, se.Mes).Scan(&res.Comprobantes, &res.Anulados)
		s.pool.QueryRow(ctx, `SELECT count(*) FROM cuentas WHERE empresa_id=$1 AND imputable`, se.EmpresaID).Scan(&res.Cuentas)
		s.pool.QueryRow(ctx, `SELECT count(*) FROM anexos WHERE empresa_id=$1`, se.EmpresaID).Scan(&res.Anexos)
		s.pool.QueryRow(ctx, `SELECT COALESCE(SUM(l.importe_mn) FILTER (WHERE l.dh='D'),0)::text, COALESCE(SUM(l.importe_mn) FILTER (WHERE l.dh='H'),0)::text
			FROM comprobantes c JOIN comprobante_lineas l ON l.comprobante_id=c.id
			WHERE c.empresa_id=$1 AND c.anio=$2 AND c.mes=$3 AND c.estado='V'`, se.EmpresaID, se.Anio, se.Mes).Scan(&res.Debe, &res.Haber)
	}
	var f time.Time
	var v money.Rate
	if err := s.pool.QueryRow(ctx, `SELECT fecha, venta::text FROM tipos_cambio WHERE moneda='US' ORDER BY fecha DESC LIMIT 1`).Scan(&f, &v); err == nil {
		res.UltimoTC = fmtDate(f) + " · venta " + v.Display()
	}
	s.render(w, r, "inicio", page{Title: "Inicio", S: se, Data: res, Active: "inicio"})
}

// ---- Plan de cuentas ----

type cuentaRow struct {
	Codigo, Descripcion, TipoCuenta, NivelSaldo, TipoAnexo, MonedaRef, CtaCargo, CtaAbono string
	Imputable, RequiereCC, RequiereVenc, Activo                                           bool
	DestinoCC                                                                             bool
	Nivel                                                                                 int
}

func (s *Server) cuentas(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	q := searchTerm(r)
	soloImp := r.URL.Query().Get("imputables") == "1"
	rows, err := s.pool.Query(r.Context(), `SELECT codigo, descripcion, tipo_cuenta, nivel_saldo, tipo_anexo, moneda_ref, cta_cargo,
			cta_abono, imputable, requiere_cc, requiere_venc, activo
		FROM cuentas WHERE empresa_id=$1 AND ($2 = '' OR codigo LIKE $2 || '%' OR descripcion ILIKE '%' || $2 || '%')
			AND (NOT $3 OR imputable)
		ORDER BY codigo LIMIT 3000`, se.EmpresaID, q, soloImp)
	if err != nil {
		s.serverError(w, err)
		return
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (cuentaRow, error) {
		var c cuentaRow
		err := row.Scan(&c.Codigo, &c.Descripcion, &c.TipoCuenta, &c.NivelSaldo, &c.TipoAnexo, &c.MonedaRef, &c.CtaCargo, &c.CtaAbono,
			&c.Imputable, &c.RequiereCC, &c.RequiereVenc, &c.Activo)
		c.Nivel = len(c.Codigo)
		return c, err
	})
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "cuentas", page{Title: "Plan de cuentas", S: se, Active: "cuentas",
		Data: map[string]any{"Cuentas": list, "Q": q, "Imputables": soloImp}})
}

type opcion struct{ Clave, Descripcion, CodigoFiscal string }

func (s *Server) tabla(r *http.Request, tabla string) []opcion {
	rows, err := s.pool.Query(r.Context(), `SELECT clave, descripcion, codigo_fiscal FROM tablas_generales WHERE empresa_id=$1 AND tabla=$2 ORDER BY clave`,
		sess(r).EmpresaID, tabla)
	if err != nil {
		return nil
	}
	list, _ := pgx.CollectRows(rows, func(row pgx.CollectableRow) (opcion, error) {
		var o opcion
		err := row.Scan(&o.Clave, &o.Descripcion, &o.CodigoFiscal)
		o.Descripcion = strings.TrimSpace(o.Descripcion)
		return o, err
	})
	return list
}

func (s *Server) cuentaForm(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	c := cuentaRow{NivelSaldo: "1", Imputable: true, Activo: true}
	nueva := true
	if code := r.PathValue("codigo"); code != "" {
		err := s.pool.QueryRow(r.Context(), `SELECT codigo, descripcion, tipo_cuenta, nivel_saldo, tipo_anexo, moneda_ref, cta_cargo,
				cta_abono, imputable, requiere_cc, requiere_venc, activo, destino_cc FROM cuentas WHERE empresa_id=$1 AND codigo=$2`, se.EmpresaID, code).
			Scan(&c.Codigo, &c.Descripcion, &c.TipoCuenta, &c.NivelSaldo, &c.TipoAnexo, &c.MonedaRef, &c.CtaCargo, &c.CtaAbono,
				&c.Imputable, &c.RequiereCC, &c.RequiereVenc, &c.Activo, &c.DestinoCC)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		nueva = false
	}
	s.renderCuentaForm(w, r, c, nueva, nil)
}

func (s *Server) renderCuentaForm(w http.ResponseWriter, r *http.Request, c cuentaRow, nueva bool, errs []string) {
	s.render(w, r, "cuenta_form", page{Title: "Cuenta", S: sess(r), Active: "cuentas", Errors: errs, Data: map[string]any{
		"C": c, "Nueva": nueva, "TiposAnexo": s.tabla(r, contab.TablaTiposAnexo), "TiposCuenta": s.tabla(r, contab.TablaTiposCuenta), "Niveles": s.tabla(r, contab.TablaNivelesSaldo),
	}})
}

func (s *Server) cuentaGuardar(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	c := cuentaRow{
		Codigo:       strings.TrimSpace(r.FormValue("codigo")),
		Descripcion:  strings.ToUpper(strings.TrimSpace(r.FormValue("descripcion"))),
		TipoCuenta:   r.FormValue("tipo_cuenta"),
		NivelSaldo:   r.FormValue("nivel_saldo"),
		TipoAnexo:    r.FormValue("tipo_anexo"),
		MonedaRef:    r.FormValue("moneda_ref"),
		CtaCargo:     strings.TrimSpace(r.FormValue("cta_cargo")),
		CtaAbono:     strings.TrimSpace(r.FormValue("cta_abono")),
		RequiereCC:   r.FormValue("requiere_cc") == "on",
		RequiereVenc: r.FormValue("requiere_venc") == "on",
		Activo:       r.FormValue("activo") == "on",
		DestinoCC:    r.FormValue("destino_cc") == "on",
	}
	nueva := r.FormValue("nueva") == "1"
	c.Imputable = c.TipoCuenta != "X"
	var errs []string
	if c.Codigo == "" || strings.Trim(c.Codigo, "0123456789") != "" || len(c.Codigo) > 8 {
		errs = append(errs, "el código debe tener solo dígitos (máximo 8)")
	}
	if c.Descripcion == "" {
		errs = append(errs, "descripción requerida")
	}
	if (c.CtaCargo == "") != (c.CtaAbono == "") {
		errs = append(errs, "las cuentas automáticas van en pareja: cargo y abono")
	}
	if nueva && len(c.Codigo) > 1 {
		var parent bool
		s.pool.QueryRow(r.Context(), `SELECT EXISTS (SELECT 1 FROM cuentas WHERE empresa_id=$1 AND $2 LIKE codigo || '%' AND codigo <> $2)`,
			se.EmpresaID, c.Codigo).Scan(&parent)
		if !parent {
			errs = append(errs, "no existe una cuenta superior para "+c.Codigo)
		}
	}
	if len(errs) > 0 {
		s.renderCuentaForm(w, r, c, nueva, errs)
		return
	}
	sql := `UPDATE cuentas SET descripcion=$3, tipo_cuenta=$4, nivel_saldo=$5, tipo_anexo=$6, moneda_ref=$7, cta_cargo=$8, cta_abono=$9,
		imputable=$10, requiere_cc=$11, requiere_venc=$12, activo=$13, destino_cc=$14 WHERE empresa_id=$1 AND codigo=$2`
	if nueva {
		sql = `INSERT INTO cuentas (empresa_id, codigo, descripcion, tipo_cuenta, nivel_saldo, tipo_anexo, moneda_ref, cta_cargo, cta_abono,
			imputable, requiere_cc, requiere_venc, activo, destino_cc) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`
	}
	if _, err := s.pool.Exec(r.Context(), sql, se.EmpresaID, c.Codigo, c.Descripcion, c.TipoCuenta, c.NivelSaldo, c.TipoAnexo, c.MonedaRef,
		c.CtaCargo, c.CtaAbono, c.Imputable, c.RequiereCC, c.RequiereVenc, c.Activo, c.DestinoCC); err != nil {
		if strings.Contains(err.Error(), "duplicate key") {
			s.renderCuentaForm(w, r, c, nueva, []string{"la cuenta " + c.Codigo + " ya existe"})
			return
		}
		s.serverError(w, err)
		return
	}
	setFlash(w, "Cuenta "+c.Codigo+" guardada.")
	http.Redirect(w, r, "/cuentas?q="+c.Codigo, http.StatusSeeOther)
}

// ---- Anexos ----

type anexoRow struct {
	Tipo, Codigo, Descripcion, RUC, Moneda string
	Direccion, Ubigeo, UbigeoNombre, Email string
	Activo                                 bool
	PersonaID                              int // migration 072
}

func (s *Server) anexos(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	q := searchTerm(r)
	tipo := r.URL.Query().Get("tipo")
	rows, err := s.pool.Query(r.Context(), `SELECT tipo, codigo, descripcion, ruc, moneda, activo FROM anexos
		WHERE empresa_id=$1 AND ($2='' OR tipo=$2) AND ($3='' OR codigo ILIKE $3 || '%' OR descripcion ILIKE '%' || $3 || '%' OR ruc LIKE $3 || '%')
		ORDER BY tipo, codigo LIMIT 2000`, se.EmpresaID, tipo, q)
	if err != nil {
		s.serverError(w, err)
		return
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (anexoRow, error) {
		var a anexoRow
		return a, row.Scan(&a.Tipo, &a.Codigo, &a.Descripcion, &a.RUC, &a.Moneda, &a.Activo)
	})
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "anexos", page{Title: "Anexos", S: se, Active: "anexos",
		Data: map[string]any{"Anexos": list, "Q": q, "Tipo": tipo, "Tipos": s.tabla(r, contab.TablaTiposAnexo)}})
}

func (s *Server) anexoForm(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	a := anexoRow{Activo: true, Moneda: "MN", Tipo: r.URL.Query().Get("tipo")}
	nuevo := true
	if code := r.PathValue("codigo"); code != "" {
		err := s.pool.QueryRow(r.Context(), `SELECT a.tipo, a.codigo, a.descripcion, a.ruc, a.moneda, a.direccion, a.ubigeo,
				COALESCE(u.distrito || ' - ' || u.provincia || ' - ' || u.departamento, ''), a.email, a.activo, COALESCE(a.persona_id, 0)
			FROM anexos a LEFT JOIN ubigeos u ON u.pais=$4 AND u.codigo=a.ubigeo
			WHERE a.empresa_id=$1 AND a.tipo=$2 AND a.codigo=$3`, se.EmpresaID, r.PathValue("tipo"), code, se.Localizacion().Codigo()).
			Scan(&a.Tipo, &a.Codigo, &a.Descripcion, &a.RUC, &a.Moneda, &a.Direccion, &a.Ubigeo, &a.UbigeoNombre, &a.Email, &a.Activo, &a.PersonaID)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		nuevo = false
	}
	s.render(w, r, "anexo_form", page{Title: "Anexo", S: se, Active: "anexos",
		Data: map[string]any{"A": a, "Nuevo": nuevo, "Tipos": s.tabla(r, contab.TablaTiposAnexo)}})
}

func leerAnexo(r *http.Request) anexoRow {
	return anexoRow{
		Tipo:        r.FormValue("tipo"),
		Codigo:      strings.ToUpper(strings.TrimSpace(r.FormValue("codigo"))),
		Descripcion: strings.ToUpper(strings.TrimSpace(r.FormValue("descripcion"))),
		RUC:         strings.TrimSpace(r.FormValue("ruc")),
		Moneda:      r.FormValue("moneda"),
		Direccion:   strings.ToUpper(strings.TrimSpace(r.FormValue("direccion"))),
		Ubigeo:      strings.TrimSpace(r.FormValue("ubigeo")),
		Email:       strings.TrimSpace(r.FormValue("email")),
		Activo:      r.FormValue("activo") == "on",
	}
}

var errAnexoDuplicado = errors.New("el anexo ya existe")

// grabarAnexo validates and stores an annex; validation problems come back
// as a list, database failures as the error.
func (s *Server) grabarAnexo(r *http.Request, a *anexoRow, nuevo bool) ([]string, error) {
	se := sess(r)
	var errs []string
	if a.Tipo == "" {
		errs = append(errs, "tipo de anexo requerido")
	}
	if a.Codigo == "" || len(a.Codigo) > 18 {
		errs = append(errs, "código requerido (máximo 18 caracteres)")
	}
	if a.Descripcion == "" {
		errs = append(errs, "descripción requerida")
	}
	if a.RUC != "" && !se.Localizacion().DocIdentidadValido(a.RUC) {
		errs = append(errs, "el número de identificación no es válido (en Perú: RUC con dígito verificador o DNI)")
	}
	if a.Email != "" && !strings.Contains(a.Email, "@") {
		errs = append(errs, "el correo electrónico no es válido")
	}
	a.UbigeoNombre = ""
	if a.Ubigeo != "" {
		if err := s.pool.QueryRow(r.Context(), `SELECT distrito || ' - ' || provincia || ' - ' || departamento FROM ubigeos WHERE pais=$1 AND codigo=$2`,
			se.Localizacion().Codigo(), a.Ubigeo).Scan(&a.UbigeoNombre); errors.Is(err, pgx.ErrNoRows) {
			errs = append(errs, "el ubigeo "+a.Ubigeo+" no existe")
		} else if err != nil {
			return nil, err
		}
	}
	if len(errs) > 0 {
		return errs, nil
	}
	sql := `UPDATE anexos SET descripcion=$4, ruc=$5, moneda=$6, activo=$7, direccion=$8, ubigeo=$9, email=$10
		WHERE empresa_id=$1 AND tipo=$2 AND codigo=$3`
	if nuevo {
		sql = `INSERT INTO anexos (empresa_id, tipo, codigo, descripcion, ruc, moneda, activo, direccion, ubigeo, email)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`
	}
	_, err := s.pool.Exec(r.Context(), sql, se.EmpresaID, a.Tipo, a.Codigo, a.Descripcion, a.RUC, a.Moneda, a.Activo,
		a.Direccion, a.Ubigeo, a.Email)
	if err != nil && strings.Contains(err.Error(), "duplicate key") {
		return []string{errAnexoDuplicado.Error()}, nil
	}
	return nil, err
}

func (s *Server) anexoGuardar(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	a := leerAnexo(r)
	nuevo := r.FormValue("nuevo") == "1"
	errs, err := s.grabarAnexo(r, &a, nuevo)
	if err != nil {
		s.serverError(w, err)
		return
	}
	if len(errs) > 0 {
		s.render(w, r, "anexo_form", page{Title: "Anexo", S: se, Active: "anexos", Errors: errs,
			Data: map[string]any{"A": a, "Nuevo": nuevo, "Tipos": s.tabla(r, contab.TablaTiposAnexo)}})
		return
	}
	setFlash(w, "Anexo "+a.Codigo+" guardado.")
	http.Redirect(w, r, "/anexos?tipo="+a.Tipo, http.StatusSeeOther)
}

// apiAnexoCrear registers an annex from the dialog of the voucher form.
func (s *Server) apiAnexoCrear(w http.ResponseWriter, r *http.Request) {
	a := leerAnexo(r)
	a.Activo = true
	errs, err := s.grabarAnexo(r, &a, true)
	if err != nil {
		s.serverError(w, err)
		return
	}
	if len(errs) > 0 {
		writeJSON(w, map[string]any{"errores": errs})
		return
	}
	writeJSON(w, map[string]string{"tipo": a.Tipo, "codigo": a.Codigo, "descripcion": a.Descripcion})
}

// apiUbigeos searches districts by name or code.
func (s *Server) apiUbigeos(w http.ResponseWriter, r *http.Request) {
	q := searchTerm(r)
	if q == "" {
		writeJSON(w, []any{})
		return
	}
	rows, err := s.pool.Query(r.Context(), `SELECT codigo, distrito || ' - ' || provincia || ' - ' || departamento FROM ubigeos
		WHERE pais=$1 AND (codigo LIKE $2 || '%' OR distrito LIKE $2 || '%' OR provincia LIKE $2 || '%')
		ORDER BY distrito <> $2, provincia <> $2, departamento, provincia, distrito LIMIT 25`, sess(r).Localizacion().Codigo(), q)
	if err != nil {
		s.serverError(w, err)
		return
	}
	type item struct {
		Codigo string `json:"codigo"`
		Nombre string `json:"nombre"`
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (item, error) {
		var i item
		return i, row.Scan(&i.Codigo, &i.Nombre)
	})
	if err != nil {
		s.serverError(w, err)
		return
	}
	writeJSON(w, list)
}

// ---- Tablas generales ----

func (s *Server) tablas(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	tabla := r.URL.Query().Get("t")
	if tabla == "" {
		tabla = contab.TablaSubdiarios
	}
	s.render(w, r, "tablas", page{Title: "Tablas generales", S: se, Active: "tablas", Data: map[string]any{
		"Indice": s.indiceTablas(r), "Tabla": tabla, "Items": s.tabla(r, tabla),
		"Fiscal": tabla == contab.TablaTiposDocumento,
	}})
}

// indiceTablas lists the known tables plus any other the company has, named
// after the "tablas" index when it describes them.
func (s *Server) indiceTablas(r *http.Request) []opcion {
	desc := map[string]string{}
	for _, o := range s.tabla(r, contab.TablaIndice) {
		desc[o.Clave] = o.Descripcion
	}
	var list []opcion
	seen := map[string]bool{contab.TablaIndice: true}
	for _, c := range contab.Catalogo {
		d := desc[c.Clave]
		if d == "" {
			d = c.Descripcion
		}
		list = append(list, opcion{Clave: c.Clave, Descripcion: d})
		seen[c.Clave] = true
	}
	rows, err := s.pool.Query(r.Context(), `SELECT DISTINCT tabla FROM tablas_generales WHERE empresa_id=$1 ORDER BY tabla`, sess(r).EmpresaID)
	if err != nil {
		return list
	}
	otras, _ := pgx.CollectRows(rows, pgx.RowTo[string])
	for _, t := range otras {
		if !seen[t] {
			list = append(list, opcion{Clave: t, Descripcion: desc[t]})
		}
	}
	return list
}

func (s *Server) tablaGuardar(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	tabla := r.FormValue("tabla")
	clave := strings.ToUpper(strings.TrimSpace(r.FormValue("clave")))
	desc := strings.ToUpper(strings.TrimSpace(r.FormValue("descripcion")))
	fiscal := strings.TrimSpace(r.FormValue("codigo_fiscal"))
	if tabla == "" || clave == "" || desc == "" {
		setFlash(w, "Clave y descripción son obligatorias.")
	} else if _, err := s.pool.Exec(r.Context(), `INSERT INTO tablas_generales (empresa_id, tabla, clave, descripcion, codigo_fiscal) VALUES ($1,$2,$3,$4,$5)
		ON CONFLICT (empresa_id, tabla, clave) DO UPDATE SET descripcion=EXCLUDED.descripcion, codigo_fiscal=EXCLUDED.codigo_fiscal`,
		se.EmpresaID, tabla, clave, desc, fiscal); err != nil {
		s.serverError(w, err)
		return
	} else {
		setFlash(w, "Registro "+clave+" guardado.")
	}
	http.Redirect(w, r, "/tablas?t="+tabla, http.StatusSeeOther)
}

// ---- Tipo de cambio ----

type tcRow struct {
	Fecha         time.Time
	Compra, Venta money.Rate
}

func (s *Server) tiposCambio(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	anio := atoi(r.URL.Query().Get("anio"), se.Anio)
	mes := atoi(r.URL.Query().Get("mes"), se.Mes)
	if mes < 1 {
		mes = 1
	}
	rows, err := s.pool.Query(r.Context(), `SELECT fecha, compra::text, venta::text FROM tipos_cambio
		WHERE moneda='US' AND extract(year FROM fecha)=$1 AND extract(month FROM fecha)=$2 ORDER BY fecha DESC`, anio, mes)
	if err != nil {
		s.serverError(w, err)
		return
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (tcRow, error) {
		var t tcRow
		return t, row.Scan(&t.Fecha, &t.Compra, &t.Venta)
	})
	if err != nil {
		s.serverError(w, err)
		return
	}
	var ultimo time.Time
	s.pool.QueryRow(r.Context(), `SELECT COALESCE(MAX(fecha), '0001-01-01') FROM tipos_cambio WHERE moneda='US'`).Scan(&ultimo)
	s.render(w, r, "tipos_cambio", page{Title: "Tipo de cambio", S: se, Active: "tc", Data: map[string]any{
		"Lista": list, "Anio": anio, "Mes": mes, "Hoy": time.Now().Format("2006-01-02"), "Ultimo": ultimo,
	}})
}

func (s *Server) tipoCambioGuardar(w http.ResponseWriter, r *http.Request) {
	fecha := parseDate(r.FormValue("fecha"))
	compra, err1 := money.ParseRate(r.FormValue("compra"))
	venta, err2 := money.ParseRate(r.FormValue("venta"))
	if fecha.IsZero() || err1 != nil || err2 != nil || compra <= 0 || venta <= 0 {
		setFlash(w, "Fecha, compra y venta son obligatorias y deben ser mayores que cero.")
	} else if venta < compra {
		setFlash(w, "El tipo de cambio de venta no puede ser menor que el de compra.")
	} else if err := s.svc.GuardarTipoCambio(r.Context(), fecha, compra, venta); err != nil {
		s.serverError(w, err)
		return
	} else {
		setFlash(w, "Tipo de cambio del "+fmtDate(fecha)+" guardado.")
	}
	http.Redirect(w, r, "/tipos-cambio?anio="+fecha.Format("2006")+"&mes="+fecha.Format("1"), http.StatusSeeOther)
}

// tipoCambioSunat loads every SUNAT rate of a month.
func (s *Server) tipoCambioSunat(w http.ResponseWriter, r *http.Request) {
	anio, mes := atoi(r.FormValue("anio"), 0), atoi(r.FormValue("mes"), 0)
	volver := "/tipos-cambio?anio=" + strconv.Itoa(anio) + "&mes=" + strconv.Itoa(mes)
	if s.dec == nil || anio < 2000 || mes < 1 || mes > 12 {
		setFlash(w, "La consulta a SUNAT no está disponible.")
		http.Redirect(w, r, volver, http.StatusSeeOther)
		return
	}
	list, err := s.dec.TipoCambioMes(r.Context(), anio, mes)
	if err != nil {
		setFlash(w, "No se pudo traer el tipo de cambio: "+err.Error())
		http.Redirect(w, r, volver, http.StatusSeeOther)
		return
	}
	n := 0
	for _, t := range list {
		if t.Venta < t.Compra {
			continue
		}
		if err := s.svc.GuardarTipoCambio(r.Context(), t.Fecha, t.Compra, t.Venta); err != nil {
			s.serverError(w, err)
			return
		}
		n++
	}
	setFlash(w, fmt.Sprintf("Se guardaron %d tipos de cambio de SUNAT.", n))
	http.Redirect(w, r, volver, http.StatusSeeOther)
}

// ---- Periodos (cierre mensual) ----

func (s *Server) periodos(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	cerrados := map[int]bool{}
	rows, err := s.pool.Query(r.Context(), `SELECT mes FROM periodos WHERE empresa_id=$1 AND anio=$2 AND cerrado`, se.EmpresaID, se.Anio)
	if err != nil {
		s.serverError(w, err)
		return
	}
	for rows.Next() {
		var m int
		rows.Scan(&m)
		cerrados[m] = true
	}
	rows.Close()
	type mesRow struct {
		Mes          int
		Cerrado      bool
		Comprobantes int
	}
	var list []mesRow
	for m := 0; m <= 12; m++ {
		row := mesRow{Mes: m, Cerrado: cerrados[m]}
		s.pool.QueryRow(r.Context(), `SELECT count(*) FROM comprobantes WHERE empresa_id=$1 AND anio=$2 AND mes=$3 AND estado='V'`,
			se.EmpresaID, se.Anio, m).Scan(&row.Comprobantes)
		list = append(list, row)
	}
	s.render(w, r, "periodos", page{Title: "Periodos", S: se, Active: "periodos", Data: list})
}

func (s *Server) periodoCambiar(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	mes := atoi(r.FormValue("mes"), -1)
	if mes < 0 || mes > 12 {
		http.Error(w, "mes inválido", http.StatusBadRequest)
		return
	}
	cerrar := r.FormValue("accion") == "cerrar"
	if _, err := s.pool.Exec(r.Context(), `INSERT INTO periodos (empresa_id, anio, mes, cerrado) VALUES ($1,$2,$3,$4)
		ON CONFLICT (empresa_id, anio, mes) DO UPDATE SET cerrado=EXCLUDED.cerrado`, se.EmpresaID, se.Anio, mes, cerrar); err != nil {
		s.serverError(w, err)
		return
	}
	http.Redirect(w, r, "/periodos", http.StatusSeeOther)
}

// ---- Importar y exportar el plan de cuentas ----

func (s *Server) planExportar(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	plan, err := s.svc.ExportarPlan(r.Context(), se.EmpresaID)
	if err != nil {
		s.serverError(w, err)
		return
	}
	nombre := "plan-de-cuentas-" + strings.Fields(se.Empresa + " x")[0]
	if r.URL.Query().Get("formato") == "json" {
		w.Header().Set("Content-Disposition", `attachment; filename="`+nombre+`.json"`)
		w.Header().Set("Content-Type", "application/json")
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		enc.Encode(plan)
		return
	}
	w.Header().Set("Content-Disposition", `attachment; filename="`+nombre+`.csv"`)
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	io.WriteString(w, string(rune(0xFEFF))) // so spreadsheets detect UTF-8
	contab.EscribirPlanCSV(w, plan)
}

func (s *Server) planImportar(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 10<<20)
	f, hdr, err := r.FormFile("archivo")
	if err != nil {
		setFlash(w, "Seleccione un archivo CSV, JSON o Excel de hasta 10 MB.")
		http.Redirect(w, r, "/cuentas", http.StatusSeeOther)
		return
	}
	defer f.Close()
	var plan []contab.CuentaPlan
	switch nombre := strings.ToLower(hdr.Filename); {
	case strings.HasSuffix(nombre, ".json"):
		plan, err = contab.LeerPlanJSON(f)
	case strings.HasSuffix(nombre, ".xlsx"):
		plan, err = contab.LeerPlanXLSX(f)
	case strings.HasSuffix(nombre, ".xls"):
		err = contab.ValidationError{"el formato .xls antiguo no se lee; guarde el archivo como .xlsx"}
	default:
		plan, err = contab.LeerPlanCSV(f)
	}
	nuevas, actualizadas := 0, 0
	if err == nil {
		nuevas, actualizadas, err = s.svc.ImportarPlan(r.Context(), sess(r).EmpresaID, plan)
	}
	var verr contab.ValidationError
	switch {
	case errors.As(err, &verr):
		setFlash(w, "No se importó nada: "+verr.Error())
	case err != nil && strings.Contains(err.Error(), "inválido"):
		setFlash(w, err.Error())
	case err != nil:
		s.serverError(w, err)
		return
	default:
		setFlash(w, fmt.Sprintf("Plan importado: %d cuentas nuevas y %d actualizadas.", nuevas, actualizadas))
	}
	http.Redirect(w, r, "/cuentas", http.StatusSeeOther)
}

// ---- Usuarios y empresas de la licencia ----

type usuarioRow struct {
	ID              int
	Alias, Nombre   string
	EsAdmin, Activo bool
	Permisos        []string
	Empresas        []int
}

func (u usuarioRow) Tiene(p string) bool   { return slices.Contains(u.Permisos, p) }
func (u usuarioRow) VeEmpresa(id int) bool { return slices.Contains(u.Empresas, id) }

func (s *Server) usuarios(w http.ResponseWriter, r *http.Request) {
	rows, err := s.pool.Query(r.Context(), `SELECT u.id, u.alias, u.nombre, u.es_admin, u.activo, u.permisos,
			COALESCE(array_agg(ue.empresa_id ORDER BY ue.empresa_id) FILTER (WHERE ue.empresa_id IS NOT NULL), '{}')
		FROM usuarios u LEFT JOIN usuario_empresas ue ON ue.usuario_id = u.id
		GROUP BY u.id ORDER BY u.alias`)
	if err != nil {
		s.serverError(w, err)
		return
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (usuarioRow, error) {
		var x usuarioRow
		return x, row.Scan(&x.ID, &x.Alias, &x.Nombre, &x.EsAdmin, &x.Activo, &x.Permisos, &x.Empresas)
	})
	if err != nil {
		s.serverError(w, err)
		return
	}
	edit := usuarioRow{Activo: true}
	if alias := r.URL.Query().Get("alias"); alias != "" {
		for _, u := range list {
			if u.Alias == alias {
				edit = u
			}
		}
	}
	empresas, err := s.empresas(r.Context(), &session{EsAdmin: true})
	if err != nil {
		s.serverError(w, err)
		return
	}
	nombres := map[int]string{}
	for _, e := range empresas {
		nombres[e.ID] = e.Codigo
	}
	s.render(w, r, "usuarios", page{Title: "Usuarios", S: sess(r), Active: "usuarios", Data: map[string]any{
		"Lista": list, "Edit": edit, "Empresas": empresas, "Permisos": Permisos, "Nombres": nombres,
	}})
}

func (s *Server) usuarioGuardar(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "formulario inválido", http.StatusBadRequest)
		return
	}
	alias := strings.ToUpper(strings.TrimSpace(r.FormValue("alias")))
	nombre := strings.TrimSpace(r.FormValue("nombre"))
	clave := r.FormValue("clave")
	activo := r.FormValue("activo") == "on"
	admin := r.FormValue("es_admin") == "on"
	permisos := []string{}
	for _, p := range r.Form["permisos"] {
		if permisoValido(p) {
			permisos = append(permisos, p)
		}
	}
	var empresas []int
	for _, e := range r.Form["empresas"] {
		if id := atoi(e, 0); id > 0 {
			empresas = append(empresas, id)
		}
	}
	volver := "/usuarios?alias=" + alias
	if alias == "" || nombre == "" || len(alias) > 10 {
		setFlash(w, "Alias (hasta 10 caracteres) y nombre son obligatorios.")
		http.Redirect(w, r, "/usuarios", http.StatusSeeOther)
		return
	}
	if alias == sess(r).Alias && (!activo || !admin) {
		setFlash(w, "No puede quitarse a sí mismo la administración ni desactivarse.")
		http.Redirect(w, r, volver, http.StatusSeeOther)
		return
	}
	ctx := r.Context()
	var id int
	err := s.pool.QueryRow(ctx, `SELECT id FROM usuarios WHERE alias=$1`, alias).Scan(&id)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		s.serverError(w, err)
		return
	}
	if (id == 0 || clave != "") && len(clave) < 8 {
		setFlash(w, "La clave debe tener al menos 8 caracteres.")
		http.Redirect(w, r, volver, http.StatusSeeOther)
		return
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		s.serverError(w, err)
		return
	}
	defer tx.Rollback(ctx)
	if id == 0 {
		hash, herr := password.Hash(clave)
		if herr != nil {
			s.serverError(w, herr)
			return
		}
		err = tx.QueryRow(ctx, `INSERT INTO usuarios (alias, nombre, es_admin, permisos, activo, password_hash) VALUES ($1,$2,$3,$4,$5,$6) RETURNING id`,
			alias, nombre, admin, permisos, activo, hash).Scan(&id)
	} else {
		_, err = tx.Exec(ctx, `UPDATE usuarios SET nombre=$2, es_admin=$3, permisos=$4, activo=$5 WHERE id=$1`, id, nombre, admin, permisos, activo)
		if err == nil && clave != "" {
			hash, herr := password.Hash(clave)
			if herr != nil {
				s.serverError(w, herr)
				return
			}
			_, err = tx.Exec(ctx, `UPDATE usuarios SET password_hash=$2 WHERE id=$1`, id, hash)
		}
	}
	if err == nil {
		_, err = tx.Exec(ctx, `DELETE FROM usuario_empresas WHERE usuario_id=$1`, id)
	}
	if err == nil && !admin && len(empresas) > 0 {
		// only companies of this licence: RLS hides the others from the SELECT
		_, err = tx.Exec(ctx, `INSERT INTO usuario_empresas (usuario_id, empresa_id) SELECT $1, e.id FROM empresas e WHERE e.id = ANY($2)`, id, empresas)
	}
	if err == nil && !activo {
		_, err = tx.Exec(ctx, `DELETE FROM sesiones WHERE usuario_id=$1`, id)
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		s.serverError(w, err)
		return
	}
	setFlash(w, "Usuario "+alias+" guardado.")
	http.Redirect(w, r, volver, http.StatusSeeOther)
}

func (s *Server) empresasLista(w http.ResponseWriter, r *http.Request) {
	list, err := s.empresas(r.Context(), &session{EsAdmin: true})
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "empresas", page{Title: "Empresas", S: sess(r), Active: "empresas", Data: map[string]any{
		"Lista": list, "Paises": L.Disponibles(), "Defecto": L.Defecto, "Planes": contab.PlanesDe(L.Defecto),
	}})
}

// empresaCrear adds a company to the licence, with the starting tables
// and chart of accounts.
func (s *Server) empresaCrear(w http.ResponseWriter, r *http.Request) {
	codigo := strings.TrimSpace(r.FormValue("codigo"))
	nombre := r.FormValue("nombre")
	ruc := strings.TrimSpace(r.FormValue("ruc"))
	plan := r.FormValue("plan")
	if _, err := s.svc.CrearEmpresaConPlan(r.Context(), codigo, nombre, ruc, r.FormValue("pais"), plan); err != nil {
		var ve contab.ValidationError
		if !errors.As(err, &ve) && !strings.Contains(err.Error(), "ya existe") {
			s.serverError(w, err)
			return
		}
		setFlash(w, err.Error())
	} else {
		if plan == "" || plan == "basico" {
			plan = "básico"
		}
		setFlash(w, "Empresa "+codigo+" creada con las tablas y el plan de cuentas "+plan+".")
	}
	http.Redirect(w, r, "/empresas", http.StatusSeeOther)
}

// ---- API para el formulario de comprobantes ----

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

func (s *Server) apiCuentas(w http.ResponseWriter, r *http.Request) {
	q := searchTerm(r)
	rows, err := s.pool.Query(r.Context(), `SELECT codigo, descripcion, tipo_anexo, requiere_cc, nivel_saldo = '3', requiere_venc,
			cta_cargo <> ''
		FROM cuentas WHERE empresa_id=$1 AND imputable AND activo AND (codigo LIKE $2 || '%' OR descripcion ILIKE '%' || $2 || '%')
		ORDER BY codigo LIMIT 25`, sess(r).EmpresaID, q)
	if err != nil {
		s.serverError(w, err)
		return
	}
	type item struct {
		Codigo      string `json:"codigo"`
		Descripcion string `json:"descripcion"`
		TipoAnexo   string `json:"tipo_anexo"`
		CC          bool   `json:"cc"`
		Doc         bool   `json:"doc"`
		Venc        bool   `json:"venc"`
		Automatica  bool   `json:"automatica"`
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (item, error) {
		var i item
		return i, row.Scan(&i.Codigo, &i.Descripcion, &i.TipoAnexo, &i.CC, &i.Doc, &i.Venc, &i.Automatica)
	})
	if err != nil {
		s.serverError(w, err)
		return
	}
	writeJSON(w, list)
}

func (s *Server) apiAnexos(w http.ResponseWriter, r *http.Request) {
	q := searchTerm(r)
	rows, err := s.pool.Query(r.Context(), `SELECT codigo, descripcion, ruc FROM anexos
		WHERE empresa_id=$1 AND tipo=$2 AND activo AND (codigo ILIKE $3 || '%' OR descripcion ILIKE '%' || $3 || '%' OR ruc LIKE $3 || '%')
		ORDER BY codigo LIMIT 25`, sess(r).EmpresaID, r.URL.Query().Get("tipo"), q)
	if err != nil {
		s.serverError(w, err)
		return
	}
	type item struct {
		Codigo      string `json:"codigo"`
		Descripcion string `json:"descripcion"`
		RUC         string `json:"ruc"`
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (item, error) {
		var i item
		return i, row.Scan(&i.Codigo, &i.Descripcion, &i.RUC)
	})
	if err != nil {
		s.serverError(w, err)
		return
	}
	writeJSON(w, list)
}

func (s *Server) apiTipoCambio(w http.ResponseWriter, r *http.Request) {
	fecha := parseDate(r.URL.Query().Get("fecha"))
	conv := r.URL.Query().Get("conv")
	if fecha.IsZero() {
		http.Error(w, "fecha inválida", http.StatusBadRequest)
		return
	}
	rate, used, err := s.svc.RateFor(r.Context(), fecha, conv)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		writeJSON(w, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, map[string]string{"tipo_cambio": rate.String(), "fecha": fmtDate(used)})
}

// apiDocumento looks up a RUC in SUNAT or a DNI in RENIEC.
func (s *Server) apiDocumento(w http.ResponseWriter, r *http.Request) {
	if s.dec == nil {
		writeJSON(w, map[string]string{"error": "la consulta de documentos no está configurada"})
		return
	}
	num := strings.TrimSpace(r.URL.Query().Get("numero"))
	var p decolecta.Persona
	var err error
	switch {
	case len(num) == 11 && pe.ValidRUC(num):
		p, err = s.dec.RUC(r.Context(), num)
	case len(num) == 8 && strings.Trim(num, "0123456789") == "":
		p, err = s.dec.DNI(r.Context(), num)
	default:
		writeJSON(w, map[string]string{"error": "ingrese un RUC válido (11 dígitos) o un DNI (8 dígitos)"})
		return
	}
	if errors.Is(err, decolecta.ErrNoEncontrado) {
		writeJSON(w, map[string]string{"error": "no se encontró el documento " + num})
		return
	} else if err != nil {
		writeJSON(w, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, p)
}

// searchTerm upper-cases the query in Go: master data is stored in capitals
// and PostgreSQL's C collation does not fold accented letters such as Ñ/ñ.
func searchTerm(r *http.Request) string {
	return strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("q")))
}

package web

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
)

// The licence's people (migration 072): one per document, shared by its
// companies; annexes, workers, guests and prospects point to them.

type personaRow struct {
	ID                                     int
	Nombre, Direccion, Email, Ubigeo, Docs string
	UbigeoNombre                           string
	Anexos                                 int
}

// personaVisible keeps the people of the companies the user works in
// ($2 is whether the user is the licence's administrator, $3 the user).
const personaVisible = `($2 OR EXISTS (SELECT 1 FROM (SELECT empresa_id FROM anexos WHERE persona_id = p.id
	UNION ALL SELECT empresa_id FROM trabajadores WHERE persona_id = p.id UNION ALL SELECT empresa_id FROM hot_huespedes WHERE persona_id = p.id
	UNION ALL SELECT empresa_id FROM prospectos WHERE persona_id = p.id) v
	JOIN usuario_empresas ue ON ue.empresa_id = v.empresa_id AND ue.usuario_id = $3))`

// personaVinculo is something of a company that points to the person.
type personaVinculo struct {
	Empresa, Clase, Codigo, Detalle, Enlace string
}

func (s *Server) personas(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	q := searchTerm(r)
	rows, err := s.pool.Query(r.Context(), `SELECT p.id, p.nombre, p.direccion, p.email, p.ubigeo,
			COALESCE((SELECT string_agg(d.numero, ' · ' ORDER BY d.tipo DESC, d.numero) FROM persona_documentos d WHERE d.persona_id = p.id), ''), '',
			(SELECT count(*) FROM anexos a WHERE a.persona_id = p.id)::int
		FROM personas p
		WHERE ($1 = '' OR p.nombre ILIKE '%' || $1 || '%' OR EXISTS (SELECT 1 FROM persona_documentos d WHERE d.persona_id = p.id AND d.numero LIKE $1 || '%'))
			AND `+personaVisible+`
		ORDER BY p.nombre LIMIT 500`, q, se.EsAdmin, se.UsuarioID)
	if err != nil {
		s.serverError(w, err)
		return
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[personaRow])
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "personas", page{Title: "Personas", S: se, Active: "personas", Data: map[string]any{"Personas": list, "Q": q}})
}

func (s *Server) persona(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.Atoi(r.PathValue("id"))
	p, err := s.leerPersona(r, id)
	if errors.Is(err, pgx.ErrNoRows) {
		http.NotFound(w, r)
		return
	} else if err != nil {
		s.serverError(w, err)
		return
	}
	s.mostrarPersona(w, r, p, nil)
}

func (s *Server) leerPersona(r *http.Request, id int) (personaRow, error) {
	var p personaRow
	se := sess(r)
	err := s.pool.QueryRow(r.Context(), `SELECT p.id, p.nombre, p.direccion, p.email, p.ubigeo, '',
			COALESCE(u.distrito || ' - ' || u.provincia || ' - ' || u.departamento, ''), 0
		FROM personas p LEFT JOIN ubigeos u ON u.pais = $4 AND u.codigo = p.ubigeo WHERE p.id = $1 AND `+personaVisible,
		id, se.EsAdmin, se.UsuarioID, se.Localizacion().Codigo()).
		Scan(&p.ID, &p.Nombre, &p.Direccion, &p.Email, &p.Ubigeo, &p.Docs, &p.UbigeoNombre, &p.Anexos)
	return p, err
}

func (s *Server) mostrarPersona(w http.ResponseWriter, r *http.Request, p personaRow, errs []string) {
	se := sess(r)
	ctx := r.Context()
	rows, err := s.pool.Query(ctx, `SELECT CASE d.tipo WHEN '1' THEN 'DNI' WHEN '4' THEN 'Carné de extranjería' WHEN '6' THEN 'RUC'
			WHEN '7' THEN 'Pasaporte' ELSE 'Otro documento' END, d.numero
		FROM persona_documentos d WHERE d.persona_id = $1 ORDER BY d.tipo, d.numero`, p.ID)
	if err != nil {
		s.serverError(w, err)
		return
	}
	docs, err := pgx.CollectRows(rows, pgx.RowToStructByPos[struct{ Tipo, Numero string }])
	if err != nil {
		s.serverError(w, err)
		return
	}
	// only what belongs to the companies the user works in
	rows, err = s.pool.Query(ctx, `WITH e AS (SELECT id, codigo || ' ' || nombre AS nombre FROM empresas
			WHERE $2 OR EXISTS (SELECT 1 FROM usuario_empresas ue WHERE ue.usuario_id = $3 AND ue.empresa_id = empresas.id))
		SELECT e.nombre, 'Anexo ' || a.tipo, a.codigo, CASE WHEN a.activo THEN '' ELSE 'anulado' END,
			CASE WHEN e.id = $4 THEN '/anexos/' || a.tipo || '/' || a.codigo ELSE '' END
			FROM anexos a JOIN e ON e.id = a.empresa_id WHERE a.persona_id = $1
		UNION ALL SELECT e.nombre, 'Trabajador', t.numero_doc, CASE WHEN t.fecha_cese IS NULL THEN '' ELSE 'cesado' END,
			CASE WHEN e.id = $4 THEN '/trabajadores/' || t.id ELSE '' END
			FROM trabajadores t JOIN e ON e.id = t.empresa_id WHERE t.persona_id = $1
		UNION ALL SELECT e.nombre, 'Huésped', h.numero_doc, h.nacionalidad, '' FROM hot_huespedes h JOIN e ON e.id = h.empresa_id WHERE h.persona_id = $1
		UNION ALL SELECT e.nombre, 'Prospecto', x.doc, x.estado, CASE WHEN e.id = $4 THEN '/crm/prospectos/' || x.id ELSE '' END
			FROM prospectos x JOIN e ON e.id = x.empresa_id WHERE x.persona_id = $1
		ORDER BY 1, 2, 3`, p.ID, se.EsAdmin, se.UsuarioID, se.EmpresaID)
	if err != nil {
		s.serverError(w, err)
		return
	}
	vinculos, err := pgx.CollectRows(rows, pgx.RowToStructByPos[personaVinculo])
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "persona", page{Title: "Persona", S: se, Active: "personas", Errors: errs,
		Data: map[string]any{"P": p, "Docs": docs, "Vinculos": vinculos}})
}

// personaGuardar edits the person's data; migration 072 copies it to its annexes.
func (s *Server) personaGuardar(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	id, _ := strconv.Atoi(r.PathValue("id"))
	p, err := s.leerPersona(r, id)
	if errors.Is(err, pgx.ErrNoRows) {
		http.NotFound(w, r)
		return
	} else if err != nil {
		s.serverError(w, err)
		return
	}
	p.Nombre = strings.ToUpper(strings.TrimSpace(r.FormValue("nombre")))
	p.Direccion = strings.ToUpper(strings.TrimSpace(r.FormValue("direccion")))
	p.Email = strings.TrimSpace(r.FormValue("email"))
	p.Ubigeo = strings.TrimSpace(r.FormValue("ubigeo"))
	var errs []string
	if p.Nombre == "" || len(p.Nombre) > 80 {
		errs = append(errs, "nombre o razón social requerido (máximo 80 caracteres)")
	}
	if p.Email != "" && !strings.Contains(p.Email, "@") {
		errs = append(errs, "el correo electrónico no es válido")
	}
	p.UbigeoNombre = ""
	if p.Ubigeo != "" {
		if err := s.pool.QueryRow(r.Context(), `SELECT distrito || ' - ' || provincia || ' - ' || departamento FROM ubigeos WHERE pais=$1 AND codigo=$2`,
			se.Localizacion().Codigo(), p.Ubigeo).Scan(&p.UbigeoNombre); errors.Is(err, pgx.ErrNoRows) {
			errs = append(errs, "el ubigeo "+p.Ubigeo+" no existe")
		} else if err != nil {
			s.serverError(w, err)
			return
		}
	}
	if len(errs) > 0 {
		s.mostrarPersona(w, r, p, errs)
		return
	}
	if _, err := s.pool.Exec(r.Context(), `UPDATE personas SET nombre=$2, direccion=$3, email=$4, ubigeo=$5, modificado=now() WHERE id=$1`,
		id, p.Nombre, p.Direccion, p.Email, p.Ubigeo); err != nil {
		s.serverError(w, err)
		return
	}
	setFlash(w, "Persona guardada: sus datos se actualizaron en los anexos de todas las empresas.")
	http.Redirect(w, r, "/personas/"+strconv.Itoa(id), http.StatusSeeOther)
}

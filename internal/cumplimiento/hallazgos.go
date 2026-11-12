package cumplimiento

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"contabb/internal/contab"
)

// A finding (hallazgo) is a nonconformity, observation or improvement
// found in an order, an audit or an inspection. It is treated with its
// root cause and actions (correction, corrective, preventive); when they
// are done, someone other than its owner checks that they worked. A closed
// finding is frozen like a closed order.

// States of a finding.
const (
	HAbierto      = "abierto"        // registered, without actions yet
	HTratamiento  = "en_tratamiento" // with actions to do
	HPorVerificar = "por_verificar"  // every action done
	HCerrado      = "cerrado"        // effective
	HAnulado      = "anulado"
)

var EstadosHallazgo = []Opcion{{HAbierto, "Abierto"}, {HTratamiento, "En tratamiento"}, {HPorVerificar, "Por verificar"},
	{HCerrado, "Cerrado"}, {HAnulado, "Anulado"}}

var OrigenesHallazgo = []Opcion{{"orden", "Orden de cumplimiento"}, {"auditoria_interna", "Auditoría interna"},
	{"auditoria_externa", "Auditoría externa"}, {"inspeccion", "Inspección de la autoridad"}, {"reclamo", "Reclamo o queja"}, {"otro", "Otro"}}

var TiposHallazgo = []Opcion{{"no_conformidad", "No conformidad"}, {"observacion", "Observación"}, {"mejora", "Oportunidad de mejora"}}

var Severidades = []Opcion{{"menor", "Menor"}, {"mayor", "Mayor"}, {"critica", "Crítica"}}

var TiposAccion = []Opcion{{"correccion", "Corrección inmediata"}, {"correctiva", "Acción correctiva (elimina la causa)"},
	{"preventiva", "Acción preventiva"}}

func NombreEstadoHallazgo(c string) string { return nombre(EstadosHallazgo, c) }
func NombreOrigen(c string) string         { return nombre(OrigenesHallazgo, c) }
func NombreTipoHallazgo(c string) string   { return nombre(TiposHallazgo, c) }
func NombreTipoAccion(c string) string     { return nombre(TiposAccion, c) }

// Hallazgo is a finding with its counts of actions.
type Hallazgo struct {
	ID                         int64
	Numero                     int
	Fecha                      time.Time
	Origen, Tipo, Severidad    string
	OrdenID, ObligacionID      int64
	Orden, Obligacion          string // the order's number and the obligation's name
	Area                       string
	Descripcion, Causa         string
	ResponsableID              int
	Responsable                string
	Limite                     time.Time
	Estado                     string
	Verificacion               string
	VerificadoPor              string
	Verificado                 time.Time
	CreadoPor                  string
	Acciones, Hechas, Vencidas int
}

// Folio is the finding's printed number.
func (h Hallazgo) Folio() string { return fmt.Sprintf("HA-%06d", h.Numero) }

// Abierto tells a finding still being treated.
func (h Hallazgo) Abierto() bool { return h.Estado != HCerrado && h.Estado != HAnulado }

// Vencido tells an open finding past its limit.
func (h Hallazgo) Vencido() bool { return h.Abierto() && h.Limite.Before(hoy()) }

const hallazgoSelect = `SELECT h.id, h.numero, h.fecha, h.origen, h.tipo, h.severidad, COALESCE(h.orden_id, 0), COALESCE(h.obligacion_id, 0),
		COALESCE('CU-' || lpad(o.numero::text, 6, '0'), ''), COALESCE(b.nombre, ''), h.area, h.descripcion, h.causa,
		COALESCE(h.responsable_id, 0), COALESCE(ur.nombre, ''), h.limite, h.estado, h.verificacion, COALESCE(uv.nombre, ''), h.verificado,
		COALESCE(uc.nombre, ''),
		(SELECT count(*) FROM cumplimiento_acciones a WHERE a.hallazgo_id = h.id),
		(SELECT count(*) FROM cumplimiento_acciones a WHERE a.hallazgo_id = h.id AND a.hecha IS NOT NULL),
		(SELECT count(*) FROM cumplimiento_acciones a WHERE a.hallazgo_id = h.id AND a.hecha IS NULL AND a.limite < CURRENT_DATE)
	FROM cumplimiento_hallazgos h LEFT JOIN cumplimiento_ordenes o ON o.id = h.orden_id
	LEFT JOIN cumplimiento_obligaciones b ON b.id = h.obligacion_id
	LEFT JOIN usuarios ur ON ur.id = h.responsable_id LEFT JOIN usuarios uv ON uv.id = h.verificado_por
	LEFT JOIN usuarios uc ON uc.id = h.creado_por`

func scanHallazgo(r pgx.CollectableRow) (Hallazgo, error) {
	var h Hallazgo
	var verificado *time.Time
	err := r.Scan(&h.ID, &h.Numero, &h.Fecha, &h.Origen, &h.Tipo, &h.Severidad, &h.OrdenID, &h.ObligacionID, &h.Orden, &h.Obligacion,
		&h.Area, &h.Descripcion, &h.Causa, &h.ResponsableID, &h.Responsable, &h.Limite, &h.Estado, &h.Verificacion, &h.VerificadoPor,
		&verificado, &h.CreadoPor, &h.Acciones, &h.Hechas, &h.Vencidas)
	if verificado != nil {
		h.Verificado = *verificado
	}
	return h, err
}

// FiltroHallazgos narrows the list.
type FiltroHallazgos struct {
	Estado, Area string
	Abiertos     bool
	Orden        int64
}

func (s *Service) Hallazgos(ctx context.Context, empresa int, f FiltroHallazgos) ([]Hallazgo, error) {
	rows, err := s.pool.Query(ctx, hallazgoSelect+` WHERE h.empresa_id=$1 AND ($2 = '' OR h.estado = $2) AND ($3 = '' OR h.area = $3)
			AND (NOT $4 OR h.estado NOT IN ('cerrado', 'anulado')) AND ($5 = 0 OR h.orden_id = $5)
		ORDER BY h.estado IN ('cerrado', 'anulado'), h.limite, h.numero`, empresa, f.Estado, f.Area, f.Abiertos, f.Orden)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanHallazgo)
}

func (s *Service) Hallazgo(ctx context.Context, empresa int, id int64) (Hallazgo, error) {
	rows, err := s.pool.Query(ctx, hallazgoSelect+` WHERE h.empresa_id=$1 AND h.id=$2`, empresa, id)
	if err != nil {
		return Hallazgo{}, err
	}
	h, err := pgx.CollectExactlyOneRow(rows, scanHallazgo)
	if errors.Is(err, pgx.ErrNoRows) {
		return h, contab.ValidationError{"el hallazgo no existe"}
	}
	return h, err
}

// NuevoHallazgo registers a finding; one found in an order takes its
// obligation and area.
func (s *Service) NuevoHallazgo(ctx context.Context, empresa, usuario int, h Hallazgo) (int64, error) {
	h.Descripcion, h.Area = strings.TrimSpace(h.Descripcion), strings.TrimSpace(h.Area)
	var errs contab.ValidationError
	if h.OrdenID != 0 {
		o, err := s.Orden(ctx, empresa, h.OrdenID)
		if err != nil {
			return 0, err
		}
		h.Origen, h.ObligacionID = "orden", o.ObligacionID
		if h.Area == "" {
			h.Area = o.Area
		}
	}
	if !valido(OrigenesHallazgo, h.Origen) {
		errs = append(errs, "elija el origen del hallazgo")
	}
	if !valido(TiposHallazgo, h.Tipo) {
		errs = append(errs, "elija el tipo de hallazgo")
	}
	if !valido(Severidades, h.Severidad) {
		errs = append(errs, "elija la severidad")
	}
	if h.Descripcion == "" {
		errs = append(errs, "describa el hallazgo")
	}
	if h.Fecha.IsZero() {
		h.Fecha = hoy()
	}
	if h.Limite.IsZero() || h.Limite.Before(h.Fecha) {
		errs = append(errs, "indique la fecha límite para resolverlo, desde la fecha del hallazgo")
	}
	if len(errs) > 0 {
		return 0, errs
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(7131, $1)`, empresa); err != nil {
		return 0, err
	}
	var id int64
	err = tx.QueryRow(ctx, `INSERT INTO cumplimiento_hallazgos (empresa_id, numero, fecha, origen, tipo, severidad, orden_id, obligacion_id, area,
			descripcion, responsable_id, limite, creado_por)
		SELECT $1, COALESCE(max(numero), 0) + 1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12 FROM cumplimiento_hallazgos WHERE empresa_id=$1
		RETURNING id`, empresa, h.Fecha, h.Origen, h.Tipo, h.Severidad, nullID(h.OrdenID), nullID(h.ObligacionID), h.Area, h.Descripcion,
		nullUsuario(h.ResponsableID), h.Limite, nullUsuario(usuario)).Scan(&id)
	if err != nil {
		return 0, err
	}
	if h.OrdenID != 0 {
		var folio int
		tx.QueryRow(ctx, `SELECT numero FROM cumplimiento_hallazgos WHERE id=$1`, id).Scan(&folio)
		if err := historial(ctx, tx, empresa, h.OrdenID, usuario, "hallazgo registrado", fmt.Sprintf("HA-%06d", folio)); err != nil {
			return 0, err
		}
	}
	return id, tx.Commit(ctx)
}

// conHallazgo runs f on a finding locked in a transaction, when it is in
// one of the given states.
func (s *Service) conHallazgo(ctx context.Context, empresa int, id int64, estados []string, f func(tx pgx.Tx, h Hallazgo) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT 1 FROM cumplimiento_hallazgos WHERE id=$1 AND empresa_id=$2 FOR UPDATE`, id, empresa); err != nil {
		return err
	}
	rows, err := tx.Query(ctx, hallazgoSelect+` WHERE h.empresa_id=$1 AND h.id=$2`, empresa, id)
	if err != nil {
		return err
	}
	h, err := pgx.CollectExactlyOneRow(rows, scanHallazgo)
	if errors.Is(err, pgx.ErrNoRows) {
		return contab.ValidationError{"el hallazgo no existe"}
	}
	if err != nil {
		return err
	}
	ok := false
	for _, e := range estados {
		ok = ok || h.Estado == e
	}
	if !ok {
		return contab.ValidationError{fmt.Sprintf("el hallazgo %s está %s", h.Folio(), strings.ToLower(NombreEstadoHallazgo(h.Estado)))}
	}
	if err := f(tx, h); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// estadoPorAcciones moves an open finding to treatment while actions are
// pending, and to verification once every action is done.
func estadoPorAcciones(ctx context.Context, tx pgx.Tx, id int64) error {
	_, err := tx.Exec(ctx, `UPDATE cumplimiento_hallazgos h SET estado = CASE
			WHEN NOT EXISTS (SELECT 1 FROM cumplimiento_acciones a WHERE a.hallazgo_id = h.id) THEN 'abierto'
			WHEN EXISTS (SELECT 1 FROM cumplimiento_acciones a WHERE a.hallazgo_id = h.id AND a.hecha IS NULL) THEN 'en_tratamiento'
			ELSE 'por_verificar' END
		WHERE h.id=$1 AND h.estado IN ('abierto', 'en_tratamiento', 'por_verificar')`, id)
	return err
}

// GuardarCausa records the root cause analysis (the five whys, a fishbone…).
func (s *Service) GuardarCausa(ctx context.Context, empresa int, id int64, causa string, responsable int, limite time.Time) error {
	return s.conHallazgo(ctx, empresa, id, []string{HAbierto, HTratamiento, HPorVerificar}, func(tx pgx.Tx, h Hallazgo) error {
		if limite.IsZero() {
			limite = h.Limite
		}
		_, err := tx.Exec(ctx, `UPDATE cumplimiento_hallazgos SET causa=$2, responsable_id=$3, limite=$4 WHERE id=$1`,
			id, strings.TrimSpace(causa), nullUsuario(responsable), limite)
		return err
	})
}

// Accion is an action of a finding.
type Accion struct {
	ID            int64
	Tipo          string
	Descripcion   string
	ResponsableID int
	Responsable   string
	Limite        time.Time
	Hecha         time.Time
	HechaPor      string
	Resultado     string
}

// Vencida tells an action not done past its limit.
func (a Accion) Vencida() bool { return a.Hecha.IsZero() && a.Limite.Before(hoy()) }

func (s *Service) Acciones(ctx context.Context, empresa int, id int64) ([]Accion, error) {
	rows, err := s.pool.Query(ctx, `SELECT a.id, a.tipo, a.descripcion, COALESCE(a.responsable_id, 0), COALESCE(ur.nombre, ''), a.limite,
			a.hecha, COALESCE(uh.nombre, ''), a.resultado
		FROM cumplimiento_acciones a JOIN cumplimiento_hallazgos h ON h.id = a.hallazgo_id
		LEFT JOIN usuarios ur ON ur.id = a.responsable_id LEFT JOIN usuarios uh ON uh.id = a.hecha_por
		WHERE a.hallazgo_id=$1 AND h.empresa_id=$2 ORDER BY a.id`, id, empresa)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Accion, error) {
		var a Accion
		var hecha *time.Time
		err := r.Scan(&a.ID, &a.Tipo, &a.Descripcion, &a.ResponsableID, &a.Responsable, &a.Limite, &hecha, &a.HechaPor, &a.Resultado)
		if hecha != nil {
			a.Hecha = *hecha
		}
		return a, err
	})
}

// AgregarAccion plans an action. A nonconformity needs its root cause
// before its corrective actions.
func (s *Service) AgregarAccion(ctx context.Context, empresa int, id int64, a Accion) error {
	a.Descripcion = strings.TrimSpace(a.Descripcion)
	var errs contab.ValidationError
	if !valido(TiposAccion, a.Tipo) {
		errs = append(errs, "elija el tipo de acción")
	}
	if a.Descripcion == "" {
		errs = append(errs, "describa la acción")
	}
	if a.Limite.IsZero() {
		errs = append(errs, "indique la fecha límite de la acción")
	}
	if len(errs) > 0 {
		return errs
	}
	return s.conHallazgo(ctx, empresa, id, []string{HAbierto, HTratamiento, HPorVerificar}, func(tx pgx.Tx, h Hallazgo) error {
		if a.Tipo == "correctiva" && h.Tipo == "no_conformidad" && strings.TrimSpace(h.Causa) == "" {
			return contab.ValidationError{"registre primero la causa raíz: la acción correctiva debe eliminarla"}
		}
		if _, err := tx.Exec(ctx, `INSERT INTO cumplimiento_acciones (hallazgo_id, tipo, descripcion, responsable_id, limite) VALUES ($1,$2,$3,$4,$5)`,
			id, a.Tipo, a.Descripcion, nullUsuario(a.ResponsableID), a.Limite); err != nil {
			return err
		}
		return estadoPorAcciones(ctx, tx, id)
	})
}

// CumplirAccion marks an action done, with what was done.
func (s *Service) CumplirAccion(ctx context.Context, empresa, usuario int, id, accion int64, resultado string) error {
	resultado = strings.TrimSpace(resultado)
	if resultado == "" {
		return contab.ValidationError{"indique qué se hizo"}
	}
	return s.conHallazgo(ctx, empresa, id, []string{HTratamiento, HPorVerificar}, func(tx pgx.Tx, h Hallazgo) error {
		t, err := tx.Exec(ctx, `UPDATE cumplimiento_acciones SET hecha=now(), hecha_por=$3, resultado=$4 WHERE id=$1 AND hallazgo_id=$2 AND hecha IS NULL`,
			accion, id, nullUsuario(usuario), resultado)
		if err != nil {
			return err
		}
		if t.RowsAffected() == 0 {
			return contab.ValidationError{"la acción no existe o ya está hecha"}
		}
		return estadoPorAcciones(ctx, tx, id)
	})
}

// Verificar closes a finding whose actions worked, or reopens it with the
// reason when they did not (new actions are then planned). Whoever checks
// is not its owner and confirms with their password.
func (s *Service) Verificar(ctx context.Context, empresa, usuario int, id int64, eficaz bool, verificacion, clave string) error {
	verificacion = strings.TrimSpace(verificacion)
	if verificacion == "" {
		return contab.ValidationError{"indique cómo verificó la eficacia (inspección, muestreo, indicador…)"}
	}
	if err := s.verificarClave(ctx, usuario, clave); err != nil {
		return err
	}
	return s.conHallazgo(ctx, empresa, id, []string{HPorVerificar}, func(tx pgx.Tx, h Hallazgo) error {
		if h.ResponsableID == usuario {
			return contab.ValidationError{"la eficacia la verifica alguien distinto del responsable del hallazgo"}
		}
		if !eficaz {
			_, err := tx.Exec(ctx, `UPDATE cumplimiento_hallazgos SET estado='en_tratamiento',
				verificacion = verificacion || CASE WHEN verificacion = '' THEN '' ELSE E'\n' END || $2 WHERE id=$1`,
				id, "No eficaz ("+hoy().Format("02/01/2006")+"): "+verificacion)
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE cumplimiento_hallazgos SET estado='cerrado', verificado=now(), verificado_por=$2,
			verificacion = verificacion || CASE WHEN verificacion = '' THEN '' ELSE E'\n' END || $3 WHERE id=$1`,
			id, nullUsuario(usuario), "Eficaz: "+verificacion)
		return err
	})
}

// AnularHallazgo voids a finding registered by mistake, with the reason.
func (s *Service) AnularHallazgo(ctx context.Context, empresa, usuario int, id int64, motivo string) error {
	motivo = strings.TrimSpace(motivo)
	if motivo == "" {
		return contab.ValidationError{"indique por qué se anula"}
	}
	return s.conHallazgo(ctx, empresa, id, []string{HAbierto, HTratamiento, HPorVerificar}, func(tx pgx.Tx, h Hallazgo) error {
		_, err := tx.Exec(ctx, `UPDATE cumplimiento_hallazgos SET estado='anulado', verificado=now(), verificado_por=$2,
			verificacion = 'Anulado: ' || $3 WHERE id=$1`, id, nullUsuario(usuario), motivo)
		return err
	})
}

// SubirEvidenciaHallazgo attaches a file to an open finding.
func (s *Service) SubirEvidenciaHallazgo(ctx context.Context, empresa, usuario int, id int64, nombre string, data []byte) error {
	tipo, err := validarArchivo(data)
	if err != nil {
		return err
	}
	return s.conHallazgo(ctx, empresa, id, []string{HAbierto, HTratamiento, HPorVerificar}, func(tx pgx.Tx, h Hallazgo) error {
		_, err := tx.Exec(ctx, `INSERT INTO cumplimiento_archivos (empresa_id, hallazgo_id, nombre, tipo, tamano, sha256, contenido, subido_por)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`, empresa, id, nombreArchivo(nombre), tipo, len(data), huella(data), data, nullUsuario(usuario))
		return err
	})
}

// ArchivosHallazgo lists the files of a finding.
func (s *Service) ArchivosHallazgo(ctx context.Context, empresa int, id int64) ([]Archivo, error) {
	rows, err := s.pool.Query(ctx, `SELECT a.id, a.nombre, a.tipo, a.tamano, a.sha256, COALESCE(u.nombre, ''), a.creado
		FROM cumplimiento_archivos a LEFT JOIN usuarios u ON u.id = a.subido_por
		WHERE a.empresa_id=$1 AND a.hallazgo_id=$2 ORDER BY a.id`, empresa, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Archivo])
}

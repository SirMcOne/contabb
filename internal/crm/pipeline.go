package crm

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"contabb/internal/contab"
	"contabb/internal/money"
)

// ---- prospectos ----

// States of a lead.
const (
	ProspectoNuevo      = "nuevo"
	ProspectoContactado = "contactado"
	ProspectoCalificado = "calificado"
	ProspectoDescartado = "descartado"
	ProspectoConvertido = "convertido" // turned into an opportunity
)

// EstadosProspecto are the states a lead can be set to by hand, in order.
var EstadosProspecto = []string{ProspectoNuevo, ProspectoContactado, ProspectoCalificado, ProspectoDescartado}

// Origenes are the usual sources of leads.
var Origenes = []string{"Web", "Referido", "Llamada", "Correo", "Redes sociales", "Feria o evento", "Visita", "Otro"}

// Prospecto is a lead: a possible customer not yet in a sale.
type Prospecto struct {
	ID                       int64
	Contacto, RazonSocial    string
	DocTipo, Doc             string
	Email, Telefono          string
	Origen, Estado, Vendedor string
	Notas                    string
	OportunidadID            int64
	Creado                   time.Time
}

// Nombre is the lead's company, or its contact when it has none.
func (p Prospecto) Nombre() string {
	if p.RazonSocial != "" {
		return p.RazonSocial
	}
	return p.Contacto
}

const prospectoSelect = `SELECT id, contacto, razon_social, doc_tipo, doc, email, telefono, origen, estado, vendedor, notas,
	COALESCE(oportunidad_id, 0), creado FROM prospectos`

// FiltroCRM narrows leads, opportunities and activities.
type FiltroCRM struct {
	Texto, Estado, Vendedor string
}

// Prospectos lists the leads, newest first.
func (s *Service) Prospectos(ctx context.Context, empresa int, f FiltroCRM) ([]Prospecto, error) {
	rows, err := s.pool.Query(ctx, prospectoSelect+` WHERE empresa_id=$1 AND ($2 = '' OR estado = $2) AND ($3 = '' OR vendedor = $3)
		AND ($4 = '' OR upper(contacto || ' ' || razon_social || ' ' || doc || ' ' || email) LIKE '%' || $4 || '%')
		ORDER BY creado DESC LIMIT 500`, empresa, f.Estado, f.Vendedor, strings.ToUpper(strings.TrimSpace(f.Texto)))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Prospecto])
}

func (s *Service) Prospecto(ctx context.Context, empresa int, id int64) (Prospecto, error) {
	rows, err := s.pool.Query(ctx, prospectoSelect+` WHERE id=$1 AND empresa_id=$2`, id, empresa)
	if err != nil {
		return Prospecto{}, err
	}
	p, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[Prospecto])
	if errors.Is(err, pgx.ErrNoRows) {
		return p, contab.ValidationError{"el prospecto no existe"}
	}
	return p, err
}

// GuardarProspecto creates (ID 0) or changes a lead.
func (s *Service) GuardarProspecto(ctx context.Context, empresa, usuario int, p Prospecto) (int64, error) {
	p.Contacto, p.RazonSocial = strings.TrimSpace(p.Contacto), strings.TrimSpace(p.RazonSocial)
	p.Doc, p.Email, p.Telefono = strings.TrimSpace(p.Doc), strings.TrimSpace(p.Email), strings.TrimSpace(p.Telefono)
	p.Vendedor, p.Notas, p.Origen = strings.ToUpper(strings.TrimSpace(p.Vendedor)), strings.TrimSpace(p.Notas), strings.TrimSpace(p.Origen)
	if p.Estado == "" {
		p.Estado = ProspectoNuevo
	}
	var errs contab.ValidationError
	if p.Contacto == "" && p.RazonSocial == "" {
		errs = append(errs, "indique el contacto o la empresa del prospecto")
	}
	if p.Contacto == "" {
		p.Contacto = p.RazonSocial
	}
	valido := false
	for _, e := range EstadosProspecto {
		valido = valido || e == p.Estado
	}
	if !valido {
		errs = append(errs, "estado del prospecto inválido")
	}
	if m := s.vendedorValido(ctx, empresa, p.Vendedor); m != "" {
		errs = append(errs, m)
	}
	if len(errs) > 0 {
		return 0, errs
	}
	if p.ID == 0 {
		err := s.pool.QueryRow(ctx, `INSERT INTO prospectos (empresa_id, contacto, razon_social, doc_tipo, doc, email, telefono, origen, estado,
				vendedor, notas, usuario_id) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,NULLIF($12, 0)) RETURNING id`,
			empresa, p.Contacto, p.RazonSocial, p.DocTipo, p.Doc, p.Email, p.Telefono, p.Origen, p.Estado, p.Vendedor, p.Notas, usuario).Scan(&p.ID)
		return p.ID, err
	}
	t, err := s.pool.Exec(ctx, `UPDATE prospectos SET contacto=$3, razon_social=$4, doc_tipo=$5, doc=$6, email=$7, telefono=$8, origen=$9,
			estado=$10, vendedor=$11, notas=$12, modificado=now() WHERE id=$1 AND empresa_id=$2 AND estado <> 'convertido'`,
		p.ID, empresa, p.Contacto, p.RazonSocial, p.DocTipo, p.Doc, p.Email, p.Telefono, p.Origen, p.Estado, p.Vendedor, p.Notas)
	if err == nil && t.RowsAffected() == 0 {
		err = contab.ValidationError{"el prospecto ya se convirtió en oportunidad"}
	}
	return p.ID, err
}

// Convertir turns a lead into an opportunity in its first stage.
func (s *Service) Convertir(ctx context.Context, empresa, usuario int, id int64, titulo string, monto money.Amount, moneda string) (int64, error) {
	p, err := s.Prospecto(ctx, empresa, id)
	if err != nil {
		return 0, err
	}
	if p.Estado == ProspectoConvertido || p.Estado == ProspectoDescartado {
		return 0, contab.ValidationError{"el prospecto está " + p.Estado}
	}
	if strings.TrimSpace(titulo) == "" {
		titulo = "Venta a " + p.Nombre()
	}
	op, err := s.GuardarOportunidad(ctx, empresa, usuario, Oportunidad{Titulo: titulo, ProspectoID: p.ID, ClienteDoc: p.Doc,
		ClienteNombre: p.Nombre(), Vendedor: p.Vendedor, Etapa: EtapaCalificacion, Monto: monto, Moneda: moneda, Notas: p.Notas})
	if err != nil {
		return 0, err
	}
	_, err = s.pool.Exec(ctx, `UPDATE prospectos SET estado='convertido', oportunidad_id=$3, modificado=now() WHERE id=$1 AND empresa_id=$2`,
		id, empresa, op)
	return op, err
}

// ---- oportunidades ----

// Stages of an opportunity.
const (
	EtapaProspeccion  = "prospeccion"
	EtapaCalificacion = "calificacion"
	EtapaPropuesta    = "propuesta"
	EtapaNegociacion  = "negociacion"
	EtapaGanada       = "ganada"
	EtapaPerdida      = "perdida"
)

// Etapa describes a stage of the pipeline with its default probability.
type Etapa struct {
	Clave, Nombre string
	Probabilidad  int
}

// Etapas is the pipeline, in order.
var Etapas = []Etapa{
	{EtapaProspeccion, "Prospección", 10},
	{EtapaCalificacion, "Calificación", 25},
	{EtapaPropuesta, "Propuesta", 50},
	{EtapaNegociacion, "Negociación", 75},
	{EtapaGanada, "Ganada", 100},
	{EtapaPerdida, "Perdida", 0},
}

// NombreEtapa names a stage.
func NombreEtapa(clave string) string {
	for _, e := range Etapas {
		if e.Clave == clave {
			return e.Nombre
		}
	}
	return clave
}

func etapaValida(clave string) (Etapa, bool) {
	for _, e := range Etapas {
		if e.Clave == clave {
			return e, true
		}
	}
	return Etapa{}, false
}

// Oportunidad is a possible sale followed through the pipeline.
type Oportunidad struct {
	ID                        int64
	Numero                    int
	Titulo                    string
	ProspectoID               int64
	ClienteDoc, ClienteNombre string
	Vendedor, Etapa           string
	Monto                     money.Amount
	Moneda                    string
	Probabilidad              int
	Cierre, Cerrada           time.Time
	MotivoPerdida, Notas      string
	Modificado                time.Time
	Pendientes                int // activities not done
}

// Codigo is the opportunity's number.
func (o Oportunidad) Codigo() string { return fmt.Sprintf("OP-%05d", o.Numero) }

// Abierta tells whether it is still in the pipeline.
func (o Oportunidad) Abierta() bool { return o.Etapa != EtapaGanada && o.Etapa != EtapaPerdida }

// Ponderado is the amount weighed by its probability.
func (o Oportunidad) Ponderado() money.Amount { return o.Monto * money.Amount(o.Probabilidad) / 100 }

// Atrasada tells whether an open opportunity is past its expected closing.
func (o Oportunidad) Atrasada() bool {
	return o.Abierta() && !o.Cierre.IsZero() && o.Cierre.Before(hoy())
}

const oportunidadSelect = `SELECT o.id, o.numero, o.titulo, COALESCE(o.prospecto_id, 0), o.cliente_doc, o.cliente_nombre, o.vendedor, o.etapa,
	o.monto, o.moneda, o.probabilidad, o.cierre, o.cerrada, o.motivo_perdida, o.notas, o.modificado,
	(SELECT count(*) FROM actividades a WHERE a.oportunidad_id = o.id AND a.hecha IS NULL)::integer
	FROM oportunidades o`

func scanOportunidad(r pgx.CollectableRow) (Oportunidad, error) {
	var o Oportunidad
	var cierre, cerrada *time.Time
	err := r.Scan(&o.ID, &o.Numero, &o.Titulo, &o.ProspectoID, &o.ClienteDoc, &o.ClienteNombre, &o.Vendedor, &o.Etapa, &o.Monto, &o.Moneda,
		&o.Probabilidad, &cierre, &cerrada, &o.MotivoPerdida, &o.Notas, &o.Modificado, &o.Pendientes)
	o.Cierre, o.Cerrada = fechaDe(cierre), fechaDe(cerrada)
	return o, err
}

// Oportunidades lists the open opportunities and those closed in the
// last 90 days, by expected closing.
func (s *Service) Oportunidades(ctx context.Context, empresa int, f FiltroCRM) ([]Oportunidad, error) {
	rows, err := s.pool.Query(ctx, oportunidadSelect+` WHERE o.empresa_id=$1 AND (o.cerrada IS NULL OR o.cerrada >= $5::date - 90)
		AND ($2 = '' OR o.etapa = $2) AND ($3 = '' OR o.vendedor = $3)
		AND ($4 = '' OR upper(o.titulo || ' ' || o.cliente_nombre || ' ' || o.cliente_doc) LIKE '%' || $4 || '%')
		ORDER BY o.cierre NULLS LAST, o.numero`, empresa, f.Estado, f.Vendedor, strings.ToUpper(strings.TrimSpace(f.Texto)), hoy())
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanOportunidad)
}

func (s *Service) Oportunidad(ctx context.Context, empresa int, id int64) (Oportunidad, error) {
	rows, err := s.pool.Query(ctx, oportunidadSelect+` WHERE o.id=$1 AND o.empresa_id=$2`, id, empresa)
	if err != nil {
		return Oportunidad{}, err
	}
	o, err := pgx.CollectExactlyOneRow(rows, scanOportunidad)
	if errors.Is(err, pgx.ErrNoRows) {
		return o, contab.ValidationError{"la oportunidad no existe"}
	}
	return o, err
}

// GuardarOportunidad creates (ID 0) or changes an opportunity. A zero
// probability takes its stage's.
func (s *Service) GuardarOportunidad(ctx context.Context, empresa, usuario int, o Oportunidad) (int64, error) {
	o.Titulo, o.ClienteNombre, o.ClienteDoc = strings.TrimSpace(o.Titulo), strings.TrimSpace(o.ClienteNombre), strings.TrimSpace(o.ClienteDoc)
	o.Vendedor, o.Notas = strings.ToUpper(strings.TrimSpace(o.Vendedor)), strings.TrimSpace(o.Notas)
	if o.Etapa == "" {
		o.Etapa = EtapaProspeccion
	}
	if o.Moneda == "" {
		o.Moneda = "PEN"
	}
	var errs contab.ValidationError
	if o.Titulo == "" {
		errs = append(errs, "indique el título de la oportunidad")
	}
	if o.ClienteNombre == "" {
		errs = append(errs, "indique el cliente")
	}
	e, ok := etapaValida(o.Etapa)
	if !ok {
		errs = append(errs, "etapa inválida")
	}
	if o.Monto < 0 {
		errs = append(errs, "el monto no puede ser negativo")
	}
	if o.Probabilidad < 0 || o.Probabilidad > 100 {
		errs = append(errs, "la probabilidad es de 0 a 100 %")
	}
	if o.Etapa == EtapaPerdida && strings.TrimSpace(o.MotivoPerdida) == "" {
		errs = append(errs, "indique por qué se perdió")
	}
	if m := s.vendedorValido(ctx, empresa, o.Vendedor); m != "" {
		errs = append(errs, m)
	}
	if len(errs) > 0 {
		return 0, errs
	}
	if o.Probabilidad == 0 || o.Etapa == EtapaGanada || o.Etapa == EtapaPerdida {
		o.Probabilidad = e.Probabilidad
	}
	var cerrada *time.Time
	if !o.Abierta() {
		h := hoy()
		cerrada = &h
	}
	if o.ID == 0 {
		tx, err := s.pool.Begin(ctx)
		if err != nil {
			return 0, err
		}
		defer tx.Rollback(ctx)
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(7121, $1)`, empresa); err != nil {
			return 0, err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO oportunidades (empresa_id, numero, titulo, prospecto_id, cliente_doc, cliente_nombre, vendedor,
				etapa, monto, moneda, probabilidad, cierre, cerrada, motivo_perdida, notas, usuario_id)
			SELECT $1, COALESCE(max(numero), 0) + 1, $2, NULLIF($3, 0), $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, NULLIF($15, 0)
			FROM oportunidades WHERE empresa_id=$1 RETURNING id`,
			empresa, o.Titulo, o.ProspectoID, o.ClienteDoc, o.ClienteNombre, o.Vendedor, o.Etapa, o.Monto, o.Moneda, o.Probabilidad,
			nullFecha(o.Cierre), cerrada, o.MotivoPerdida, o.Notas, usuario).Scan(&o.ID); err != nil {
			return 0, err
		}
		return o.ID, tx.Commit(ctx)
	}
	_, err := s.pool.Exec(ctx, `UPDATE oportunidades SET titulo=$3, cliente_doc=$4, cliente_nombre=$5, vendedor=$6, etapa=$7, monto=$8, moneda=$9,
			probabilidad=$10, cierre=$11, cerrada=CASE WHEN $12::date IS NULL THEN NULL ELSE COALESCE(cerrada, $12) END, motivo_perdida=$13,
			notas=$14, modificado=now()
		WHERE id=$1 AND empresa_id=$2`, o.ID, empresa, o.Titulo, o.ClienteDoc, o.ClienteNombre, o.Vendedor, o.Etapa, o.Monto, o.Moneda,
		o.Probabilidad, nullFecha(o.Cierre), cerrada, o.MotivoPerdida, o.Notas)
	return o.ID, err
}

// MoverOportunidad moves an opportunity to a stage, taking the stage's
// probability. Losing it needs a reason.
func (s *Service) MoverOportunidad(ctx context.Context, empresa int, id int64, etapa, motivo string) error {
	e, ok := etapaValida(etapa)
	if !ok {
		return contab.ValidationError{"etapa inválida"}
	}
	if etapa == EtapaPerdida && strings.TrimSpace(motivo) == "" {
		return contab.ValidationError{"indique por qué se perdió"}
	}
	var cerrada *time.Time
	if etapa == EtapaGanada || etapa == EtapaPerdida {
		h := hoy()
		cerrada = &h
	}
	t, err := s.pool.Exec(ctx, `UPDATE oportunidades SET etapa=$3, probabilidad=$4,
			cerrada=CASE WHEN $5::date IS NULL THEN NULL ELSE COALESCE(cerrada, $5) END,
			motivo_perdida=CASE WHEN $3 = 'perdida' THEN $6 ELSE motivo_perdida END, modificado=now()
		WHERE id=$1 AND empresa_id=$2`, id, empresa, etapa, e.Probabilidad, cerrada, strings.TrimSpace(motivo))
	if err == nil && t.RowsAffected() == 0 {
		err = contab.ValidationError{"la oportunidad no existe"}
	}
	return err
}

// Columna is a stage of the pipeline with its opportunities and totals in soles.
type Columna struct {
	Etapa
	Oportunidades []Oportunidad
	Total         money.Amount
	Ponderado     money.Amount
}

// Embudo groups opportunities by stage, with totals converted to soles.
func (s *Service) Embudo(ctx context.Context, ops []Oportunidad) []Columna {
	cols := make([]Columna, len(Etapas))
	for i, e := range Etapas {
		cols[i].Etapa = e
	}
	for _, o := range ops {
		for i := range cols {
			if cols[i].Clave == o.Etapa {
				cols[i].Oportunidades = append(cols[i].Oportunidades, o)
				m := s.EnSoles(ctx, o.Monto, o.Moneda)
				cols[i].Total += m
				cols[i].Ponderado += m * money.Amount(o.Probabilidad) / 100
			}
		}
	}
	return cols
}

// ---- actividades ----

// Tipos de actividad.
var TiposActividad = []struct{ Clave, Nombre string }{
	{"llamada", "Llamada"}, {"reunion", "Reunión"}, {"correo", "Correo"}, {"visita", "Visita"}, {"tarea", "Tarea"},
}

// NombreActividad names an activity type.
func NombreActividad(clave string) string {
	for _, t := range TiposActividad {
		if t.Clave == clave {
			return t.Nombre
		}
	}
	return clave
}

// Actividad is a call, meeting, e-mail, visit or task, on a lead, an
// opportunity or a customer.
type Actividad struct {
	ID                        int64
	Tipo                      string
	Fecha                     time.Time
	Hora, Asunto, Notas       string
	Vendedor                  string
	ProspectoID               int64
	OportunidadID             int64
	ClienteDoc, ClienteNombre string
	Hecha                     time.Time
	Resultado                 string
	Referencia                string // the lead or opportunity it is about
}

// Vencida tells whether a pending activity is past its date.
func (a Actividad) Vencida() bool { return a.Hecha.IsZero() && a.Fecha.Before(hoy()) }

const actividadSelect = `SELECT a.id, a.tipo, a.fecha, a.hora, a.asunto, a.notas, a.vendedor, COALESCE(a.prospecto_id, 0), COALESCE(a.oportunidad_id, 0),
	a.cliente_doc, a.cliente_nombre, a.hecha, a.resultado,
	COALESCE('OP-' || lpad(o.numero::text, 5, '0') || ' ' || o.titulo, p.contacto, '')
	FROM actividades a LEFT JOIN oportunidades o ON o.id = a.oportunidad_id LEFT JOIN prospectos p ON p.id = a.prospecto_id`

func scanActividad(r pgx.CollectableRow) (Actividad, error) {
	var a Actividad
	var hecha *time.Time
	err := r.Scan(&a.ID, &a.Tipo, &a.Fecha, &a.Hora, &a.Asunto, &a.Notas, &a.Vendedor, &a.ProspectoID, &a.OportunidadID, &a.ClienteDoc,
		&a.ClienteNombre, &hecha, &a.Resultado, &a.Referencia)
	a.Hecha = fechaDe(hecha)
	return a, err
}

// FiltroActividades narrows the activities: the pending ones (all of them
// up to Hasta) or those of a lead or opportunity.
type FiltroActividades struct {
	Pendientes    bool
	Hasta         time.Time
	Vendedor      string
	ProspectoID   int64
	OportunidadID int64
}

// Actividades lists activities by date.
func (s *Service) Actividades(ctx context.Context, empresa int, f FiltroActividades) ([]Actividad, error) {
	rows, err := s.pool.Query(ctx, actividadSelect+` WHERE a.empresa_id=$1 AND (NOT $2 OR a.hecha IS NULL) AND ($3::date IS NULL OR a.fecha <= $3)
		AND ($4 = '' OR a.vendedor = $4) AND ($5 = 0 OR a.prospecto_id = $5) AND ($6 = 0 OR a.oportunidad_id = $6)
		ORDER BY a.fecha, a.hora, a.id LIMIT 500`, empresa, f.Pendientes, nullFecha(f.Hasta), f.Vendedor, f.ProspectoID, f.OportunidadID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanActividad)
}

// GuardarActividad schedules (or records, when done) an activity.
func (s *Service) GuardarActividad(ctx context.Context, empresa, usuario int, a Actividad) (int64, error) {
	a.Asunto, a.Notas, a.Hora = strings.TrimSpace(a.Asunto), strings.TrimSpace(a.Notas), strings.TrimSpace(a.Hora)
	a.Vendedor = strings.ToUpper(strings.TrimSpace(a.Vendedor))
	var errs contab.ValidationError
	if NombreActividad(a.Tipo) == a.Tipo {
		errs = append(errs, "tipo de actividad inválido")
	}
	if a.Fecha.IsZero() {
		errs = append(errs, "indique la fecha")
	}
	if a.Asunto == "" {
		errs = append(errs, "indique el asunto")
	}
	if a.Hora != "" {
		if _, err := time.Parse("15:04", a.Hora); err != nil {
			errs = append(errs, "la hora es HH:MM")
		}
	}
	if m := s.vendedorValido(ctx, empresa, a.Vendedor); m != "" {
		errs = append(errs, m)
	}
	if len(errs) > 0 {
		return 0, errs
	}
	// the customer comes from the opportunity or lead
	if a.OportunidadID != 0 {
		o, err := s.Oportunidad(ctx, empresa, a.OportunidadID)
		if err != nil {
			return 0, err
		}
		a.ClienteDoc, a.ClienteNombre = o.ClienteDoc, o.ClienteNombre
		if a.Vendedor == "" {
			a.Vendedor = o.Vendedor
		}
	} else if a.ProspectoID != 0 {
		p, err := s.Prospecto(ctx, empresa, a.ProspectoID)
		if err != nil {
			return 0, err
		}
		a.ClienteDoc, a.ClienteNombre = p.Doc, p.Nombre()
		if a.Vendedor == "" {
			a.Vendedor = p.Vendedor
		}
	}
	var hecha *time.Time
	if !a.Hecha.IsZero() {
		hecha = &a.Hecha
	}
	var id int64
	err := s.pool.QueryRow(ctx, `INSERT INTO actividades (empresa_id, tipo, fecha, hora, asunto, notas, vendedor, prospecto_id, oportunidad_id,
			cliente_doc, cliente_nombre, hecha, resultado, usuario_id)
		VALUES ($1,$2,$3,$4,$5,$6,$7,NULLIF($8, 0),NULLIF($9, 0),$10,$11,$12,$13,NULLIF($14, 0)) RETURNING id`,
		empresa, a.Tipo, a.Fecha, a.Hora, a.Asunto, a.Notas, a.Vendedor, a.ProspectoID, a.OportunidadID, a.ClienteDoc, a.ClienteNombre, hecha,
		strings.TrimSpace(a.Resultado), usuario).Scan(&id)
	if err == nil && a.ProspectoID != 0 {
		// contacting a new lead moves it on
		s.pool.Exec(ctx, `UPDATE prospectos SET estado='contactado', modificado=now() WHERE id=$1 AND empresa_id=$2 AND estado='nuevo'`,
			a.ProspectoID, empresa)
	}
	return id, err
}

// CompletarActividad marks an activity done with its result.
func (s *Service) CompletarActividad(ctx context.Context, empresa int, id int64, resultado string) error {
	t, err := s.pool.Exec(ctx, `UPDATE actividades SET hecha=now(), resultado=$3 WHERE id=$1 AND empresa_id=$2 AND hecha IS NULL`,
		id, empresa, strings.TrimSpace(resultado))
	if err == nil && t.RowsAffected() == 0 {
		err = contab.ValidationError{"la actividad ya está hecha"}
	}
	return err
}

// EliminarActividad deletes a pending activity.
func (s *Service) EliminarActividad(ctx context.Context, empresa int, id int64) error {
	t, err := s.pool.Exec(ctx, `DELETE FROM actividades WHERE id=$1 AND empresa_id=$2 AND hecha IS NULL`, id, empresa)
	if err == nil && t.RowsAffected() == 0 {
		err = contab.ValidationError{"solo se eliminan las actividades pendientes"}
	}
	return err
}

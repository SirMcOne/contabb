// Package cumplimiento keeps the company's compliance: the register of its
// obligations (legal rules, contracts, maintenance and administrative work
// of each area) with their risk and recurrence, and the orders that carry
// them out with a checklist, evidence and the approval of another user.
// A daily process opens the orders as they come due and sends notices. A
// closed order is frozen by the database; mistakes are fixed with a new
// order that corrects it.
package cumplimiento

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"contabb/internal/compras"
	"contabb/internal/contab"
	"contabb/internal/correo"
	"contabb/internal/facturacion"
	"contabb/internal/money"
)

type Service struct {
	pool   *pgxpool.Pool
	contab *contab.Service
	fac    *facturacion.Service // the company's mail account
	cmp    *compras.Service     // purchase orders and the conformity of services
	// enviar delivers mail; tests replace it.
	enviar func(context.Context, correo.Config, correo.Mensaje) error
}

func New(pool *pgxpool.Pool, c *contab.Service, f *facturacion.Service, cmp *compras.Service) *Service {
	return &Service{pool: pool, contab: c, fac: f, cmp: cmp, enviar: correo.Enviar}
}

// hoy is today's date in Peru, as a calendar date comparable with date columns.
var hoy = func() time.Time { // a variable so tests can fix the date
	t := time.Now().In(time.FixedZone("PET", -5*3600))
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

// Opcion is a code with its name.
type Opcion struct{ Codigo, Nombre string }

func nombre(l []Opcion, c string) string {
	for _, o := range l {
		if o.Codigo == c {
			return o.Nombre
		}
	}
	return c
}

func valido(l []Opcion, c string) bool {
	for _, o := range l {
		if o.Codigo == c {
			return true
		}
	}
	return false
}

var Tipos = []Opcion{{"legal", "Norma legal"}, {"contrato", "Contrato"}, {"mantenimiento", "Mantenimiento"}, {"interna", "Procedimiento interno"}}

var Frecuencias = []Opcion{{"unica", "Una sola vez"}, {"diaria", "Diaria"}, {"semanal", "Semanal"}, {"mensual", "Mensual"},
	{"trimestral", "Trimestral"}, {"semestral", "Semestral"}, {"anual", "Anual"}, {"dias", "Cada N días"}}

var Modos = []Opcion{{"calendario", "En fechas fijas"}, {"ultima", "Desde la última ejecución"}, {"vencimiento", "Al vencer un documento"},
	{"sunat", "Según el cronograma de SUNAT"}}

// Categorias suggest how to group the obligations; any other may be typed.
var Categorias = []string{"Seguridad y salud en el trabajo", "Laboral", "Tributario", "Municipal y Defensa Civil", "Sanitario",
	"Ambiental", "Infraestructura", "Maquinaria y equipos", "Licencias y certificaciones", "Seguros", "Prevención de lavado de activos",
	"Calidad", "Administrativo"}

func NombreTipo(c string) string       { return nombre(Tipos, c) }
func NombreFrecuencia(c string) string { return nombre(Frecuencias, c) }
func NombreModo(c string) string       { return nombre(Modos, c) }

// siguiente is the due date one period after f; zero for a single one.
func siguiente(f time.Time, frecuencia string, cadaDias int) time.Time {
	switch frecuencia {
	case "diaria":
		return f.AddDate(0, 0, 1)
	case "semanal":
		return f.AddDate(0, 0, 7)
	case "mensual":
		return f.AddDate(0, 1, 0)
	case "trimestral":
		return f.AddDate(0, 3, 0)
	case "semestral":
		return f.AddDate(0, 6, 0)
	case "anual":
		return f.AddDate(1, 0, 0)
	case "dias":
		return f.AddDate(0, 0, cadaDias)
	}
	return time.Time{}
}

// ---- configuración ----

type Config struct {
	DiasAviso int    // an obligation is "por vencer" this many days before
	Correos   string // who gets the notices
}

func (s *Service) Config(ctx context.Context, empresa int) (Config, error) {
	c := Config{DiasAviso: 7}
	err := s.pool.QueryRow(ctx, `SELECT dias_aviso, correos FROM cumplimiento_config WHERE empresa_id=$1`, empresa).Scan(&c.DiasAviso, &c.Correos)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, nil
	}
	return c, err
}

func (s *Service) GuardarConfig(ctx context.Context, empresa int, c Config) error {
	var errs contab.ValidationError
	if c.DiasAviso < 0 || c.DiasAviso > 90 {
		errs = append(errs, "los días de aviso van de 0 a 90")
	}
	c.Correos = strings.TrimSpace(c.Correos)
	if c.Correos != "" {
		if _, err := correo.Direcciones(c.Correos); err != nil {
			errs = append(errs, err.Error())
		}
	}
	if len(errs) > 0 {
		return errs
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO cumplimiento_config (empresa_id, dias_aviso, correos) VALUES ($1,$2,$3)
		ON CONFLICT (empresa_id) DO UPDATE SET dias_aviso=EXCLUDED.dias_aviso, correos=EXCLUDED.correos`, empresa, c.DiasAviso, c.Correos)
	return err
}

// ---- matriz de obligaciones ----

// Obligacion is something the company must do, once or again and again.
type Obligacion struct {
	ID                                int64
	Codigo, Nombre, Descripcion       string
	Tipo, Categoria, Norma, Autoridad string
	Elemento                          string // the asset, place or service it applies to
	Area                              string // a cost centre
	ResponsableID, AprobadorID        int
	Responsable, Aprobador            string
	Ejecucion                         string // interno or tercero
	ProveedorDoc, Proveedor, Contrato string // the contractor's RUC and name
	SLADias                           int
	Costo                             money.Amount
	MultaUIT                          string
	Impacto, Probabilidad             int // 1 to 5
	Frecuencia                        string
	CadaDias                          int
	Modo                              string
	Anticipacion                      int // days before it is due that its order opens
	Proxima                           time.Time
	Checklist                         []string
	Evidencia, Aprobacion             bool
	Correos                           string
	Activa                            bool
	ActivoID, UnidadID                int64     // the fixed asset or property unit it applies to
	Activo, Unidad                    string    // their code and description
	PorTrabajador                     bool      // its orders list the area's workers
	Cronograma                        string    // the SUNAT schedule it follows (modo sunat)
	Plantilla                         string    // the Peruvian template it came from
	Abiertas                          int       // open orders
	PrimeraAbierta                    time.Time // the earliest due date of an open order
	UltimoCierre                      time.Time
}

// Riesgo is impact by probability, 1 to 25.
func (o Obligacion) Riesgo() int { return o.Impacto * o.Probabilidad }

// Prioridad of the orders, from the risk.
func (o Obligacion) Prioridad() string {
	switch r := o.Riesgo(); {
	case r >= 20:
		return "critica"
	case r >= 12:
		return "alta"
	case r >= 6:
		return "media"
	}
	return "baja"
}

// Semáforo states.
const (
	Vigente      = "vigente"
	PorVencer    = "por_vencer"
	Vencido      = "vencido"
	SinProgramar = "sin_programar"
	Inactiva     = "inactiva"
)

// Semaforo tells how the obligation stands on hoy: by its earliest open
// order, or else by its next due date.
func (o Obligacion) Semaforo(hoy time.Time, diasAviso int) string {
	if !o.Activa {
		return Inactiva
	}
	ref := o.Proxima
	if o.Abiertas > 0 {
		ref = o.PrimeraAbierta
	}
	switch {
	case ref.IsZero():
		return SinProgramar
	case ref.Before(hoy):
		return Vencido
	case !ref.After(hoy.AddDate(0, 0, diasAviso)):
		return PorVencer
	}
	return Vigente
}

const obligacionSelect = `SELECT o.id, o.codigo, o.nombre, o.descripcion, o.tipo, o.categoria, o.norma, o.autoridad, o.elemento, o.area,
		COALESCE(o.responsable_id, 0), COALESCE(o.aprobador_id, 0), COALESCE(ur.nombre, ''), COALESCE(ua.nombre, ''),
		o.ejecucion, o.proveedor, o.contrato, o.sla_dias, o.costo, trim_scale(o.multa_uit)::text, o.impacto, o.probabilidad,
		o.frecuencia, o.cada_dias, o.modo, o.anticipacion, o.proxima, o.checklist, o.evidencia, o.aprobacion, o.correos, o.activa,
		o.proveedor_doc, COALESCE(o.activo_id, 0), COALESCE(o.unidad_id, 0), COALESCE(a.codigo || ' · ' || a.descripcion, ''),
		COALESCE(i.codigo || ' ' || u.numero || ' · ' || u.descripcion, ''), o.por_trabajador, o.cronograma, o.plantilla,
		(SELECT count(*) FROM cumplimiento_ordenes x WHERE x.obligacion_id = o.id AND x.estado NOT IN ('finalizada', 'no_aplica')),
		(SELECT min(x.vence) FROM cumplimiento_ordenes x WHERE x.obligacion_id = o.id AND x.estado NOT IN ('finalizada', 'no_aplica')),
		(SELECT max(x.cerrada) FROM cumplimiento_ordenes x WHERE x.obligacion_id = o.id AND x.estado = 'finalizada')
	FROM cumplimiento_obligaciones o
	LEFT JOIN usuarios ur ON ur.id = o.responsable_id LEFT JOIN usuarios ua ON ua.id = o.aprobador_id
	LEFT JOIN activos a ON a.id = o.activo_id LEFT JOIN unidades u ON u.id = o.unidad_id LEFT JOIN inmuebles i ON i.id = u.inmueble_id`

func scanObligacion(r pgx.CollectableRow) (Obligacion, error) {
	var o Obligacion
	var proxima, primera, ultimo *time.Time
	var checklist []byte
	err := r.Scan(&o.ID, &o.Codigo, &o.Nombre, &o.Descripcion, &o.Tipo, &o.Categoria, &o.Norma, &o.Autoridad, &o.Elemento, &o.Area,
		&o.ResponsableID, &o.AprobadorID, &o.Responsable, &o.Aprobador, &o.Ejecucion, &o.Proveedor, &o.Contrato, &o.SLADias, &o.Costo,
		&o.MultaUIT, &o.Impacto, &o.Probabilidad, &o.Frecuencia, &o.CadaDias, &o.Modo, &o.Anticipacion, &proxima, &checklist,
		&o.Evidencia, &o.Aprobacion, &o.Correos, &o.Activa, &o.ProveedorDoc, &o.ActivoID, &o.UnidadID, &o.Activo, &o.Unidad, &o.PorTrabajador, &o.Cronograma, &o.Plantilla,
		&o.Abiertas, &primera, &ultimo)
	if err != nil {
		return o, err
	}
	for _, p := range []struct {
		d **time.Time
		t *time.Time
	}{{&proxima, &o.Proxima}, {&primera, &o.PrimeraAbierta}, {&ultimo, &o.UltimoCierre}} {
		if *p.d != nil {
			*p.t = **p.d
		}
	}
	return o, json.Unmarshal(checklist, &o.Checklist)
}

// FiltroObligaciones narrows the register.
type FiltroObligaciones struct {
	Texto, Area, Categoria string
	SoloActivas            bool
}

func (s *Service) Obligaciones(ctx context.Context, empresa int, f FiltroObligaciones) ([]Obligacion, error) {
	rows, err := s.pool.Query(ctx, obligacionSelect+` WHERE o.empresa_id=$1
			AND ($2 = '' OR o.codigo ILIKE $2 || '%' OR o.nombre ILIKE '%' || $2 || '%' OR o.norma ILIKE '%' || $2 || '%')
			AND ($3 = '' OR o.area = $3) AND ($4 = '' OR o.categoria = $4) AND (NOT $5 OR o.activa)
		ORDER BY o.codigo`, empresa, strings.TrimSpace(f.Texto), f.Area, f.Categoria, f.SoloActivas)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanObligacion)
}

func (s *Service) Obligacion(ctx context.Context, empresa int, id int64) (Obligacion, error) {
	rows, err := s.pool.Query(ctx, obligacionSelect+` WHERE o.empresa_id=$1 AND o.id=$2`, empresa, id)
	if err != nil {
		return Obligacion{}, err
	}
	o, err := pgx.CollectExactlyOneRow(rows, scanObligacion)
	if errors.Is(err, pgx.ErrNoRows) {
		return o, contab.ValidationError{"la obligación no existe"}
	}
	return o, err
}

func nullUsuario(id int) *int {
	if id == 0 {
		return nil
	}
	return &id
}

func nullID(id int64) *int64 {
	if id == 0 {
		return nil
	}
	return &id
}

func nullFecha(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

// GuardarObligacion creates (ID 0) or changes an obligation.
func (s *Service) GuardarObligacion(ctx context.Context, empresa int, o Obligacion) (int64, error) {
	o.Codigo = strings.ToUpper(strings.TrimSpace(o.Codigo))
	o.Nombre, o.Descripcion = strings.TrimSpace(o.Nombre), strings.TrimSpace(o.Descripcion)
	o.Categoria, o.Norma, o.Autoridad = strings.TrimSpace(o.Categoria), strings.TrimSpace(o.Norma), strings.TrimSpace(o.Autoridad)
	o.Elemento, o.Area = strings.TrimSpace(o.Elemento), strings.TrimSpace(o.Area)
	o.Proveedor, o.Contrato, o.Correos = strings.TrimSpace(o.Proveedor), strings.TrimSpace(o.Contrato), strings.TrimSpace(o.Correos)
	var errs contab.ValidationError
	if o.Codigo == "" || len(o.Codigo) > 20 {
		errs = append(errs, "indique un código de hasta 20 caracteres")
	}
	if o.Nombre == "" {
		errs = append(errs, "indique el nombre de la obligación")
	}
	if !valido(Tipos, o.Tipo) {
		errs = append(errs, "elija el tipo de obligación")
	}
	if !valido(Frecuencias, o.Frecuencia) {
		errs = append(errs, "elija la frecuencia")
	}
	if o.Frecuencia == "dias" && (o.CadaDias < 1 || o.CadaDias > 3650) {
		errs = append(errs, "indique cada cuántos días se repite (1 a 3650)")
	}
	if o.Frecuencia != "dias" {
		o.CadaDias = 0
	}
	if !valido(Modos, o.Modo) {
		errs = append(errs, "elija cómo se programa")
	}
	if o.Frecuencia == "unica" {
		o.Modo = "calendario"
	}
	if o.Modo == "sunat" {
		// monthly, on SUNAT's dates for the company's RUC
		o.Frecuencia, o.CadaDias = "mensual", 0
		if !valido(Cronogramas, o.Cronograma) {
			errs = append(errs, "elija el cronograma de SUNAT que sigue")
		} else if o.Proxima.IsZero() {
			if d, err := s.digitoRUC(ctx, s.pool, empresa); err == nil {
				if v, ok := siguienteSunat(ctx, s.pool, o.Cronograma, d, hoy(), true); ok {
					o.Proxima = v.Fecha
				}
			}
		}
	} else {
		o.Cronograma = ""
	}
	if o.Ejecucion != "interno" && o.Ejecucion != "tercero" {
		errs = append(errs, "elija quién la ejecuta")
	}
	o.ProveedorDoc = strings.TrimSpace(o.ProveedorDoc)
	if o.Ejecucion == "interno" {
		o.ProveedorDoc, o.Proveedor, o.Contrato, o.SLADias = "", "", "", 0
	}
	if o.ProveedorDoc != "" && (len(o.ProveedorDoc) != 11 && len(o.ProveedorDoc) != 8 || strings.Trim(o.ProveedorDoc, "0123456789") != "") {
		errs = append(errs, "el RUC del contratista tiene 11 dígitos (o 8 si es un DNI)")
	}
	if o.ProveedorDoc != "" && o.Proveedor == "" {
		errs = append(errs, "indique el nombre del contratista")
	}
	if o.ActivoID != 0 {
		var ok bool
		s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM activos WHERE id=$1 AND empresa_id=$2)`, o.ActivoID, empresa).Scan(&ok)
		if !ok {
			errs = append(errs, "el activo no existe")
		}
	}
	if o.UnidadID != 0 {
		var ok bool
		s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM unidades WHERE id=$1)`, o.UnidadID).Scan(&ok)
		if !ok {
			errs = append(errs, "la unidad inmobiliaria no existe")
		}
	}
	if o.SLADias < 0 || o.Anticipacion < 0 || o.Anticipacion > 365 {
		errs = append(errs, "los días del plazo y de anticipación no pueden ser negativos (anticipación hasta 365)")
	}
	if o.Impacto < 1 || o.Impacto > 5 || o.Probabilidad < 1 || o.Probabilidad > 5 {
		errs = append(errs, "el impacto y la probabilidad van de 1 a 5")
	}
	o.MultaUIT = strings.TrimSpace(strings.ReplaceAll(o.MultaUIT, ",", ""))
	if o.MultaUIT == "" {
		o.MultaUIT = "0"
	}
	var multaOK bool
	if err := s.pool.QueryRow(ctx, `SELECT $1::numeric >= 0`, o.MultaUIT).Scan(&multaOK); err != nil || !multaOK {
		errs = append(errs, "la multa en UIT no es un número válido")
	}
	if o.Costo < 0 {
		errs = append(errs, "el costo no puede ser negativo")
	}
	if o.Aprobacion && o.ResponsableID != 0 && o.ResponsableID == o.AprobadorID {
		errs = append(errs, "quien aprueba debe ser distinto del responsable")
	}
	if o.Area != "" {
		var ok bool
		s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM tablas_generales WHERE empresa_id=$1 AND tabla=$2 AND clave=$3)`,
			empresa, contab.TablaCentrosCosto, o.Area).Scan(&ok)
		if !ok {
			errs = append(errs, fmt.Sprintf("el área %s no es un centro de costo de la empresa", o.Area))
		}
	}
	if o.Correos != "" {
		if _, err := correo.Direcciones(o.Correos); err != nil {
			errs = append(errs, err.Error())
		}
	}
	var pasos []string
	for _, p := range o.Checklist {
		if p = strings.TrimSpace(p); p != "" {
			pasos = append(pasos, p)
		}
	}
	if len(pasos) > 50 {
		errs = append(errs, "el checklist admite hasta 50 pasos")
	}
	if pasos == nil {
		pasos = []string{}
	}
	if len(errs) > 0 {
		return 0, errs
	}
	checklist, _ := json.Marshal(pasos)
	args := []any{empresa, o.Codigo, o.Nombre, o.Descripcion, o.Tipo, o.Categoria, o.Norma, o.Autoridad, o.Elemento, o.Area,
		nullUsuario(o.ResponsableID), nullUsuario(o.AprobadorID), o.Ejecucion, o.Proveedor, o.Contrato, o.SLADias, o.Costo, o.MultaUIT,
		o.Impacto, o.Probabilidad, o.Frecuencia, o.CadaDias, o.Modo, o.Anticipacion, nullFecha(o.Proxima), checklist, o.Evidencia,
		o.Aprobacion, o.Correos, o.Activa, o.ProveedorDoc, nullID(o.ActivoID), nullID(o.UnidadID), o.PorTrabajador, o.Cronograma, o.Plantilla}
	var err error
	if o.ID == 0 {
		err = s.pool.QueryRow(ctx, `INSERT INTO cumplimiento_obligaciones (empresa_id, codigo, nombre, descripcion, tipo, categoria, norma,
				autoridad, elemento, area, responsable_id, aprobador_id, ejecucion, proveedor, contrato, sla_dias, costo, multa_uit, impacto,
				probabilidad, frecuencia, cada_dias, modo, anticipacion, proxima, checklist, evidencia, aprobacion, correos, activa,
				proveedor_doc, activo_id, unidad_id, por_trabajador, cronograma, plantilla)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,$26,$27,$28,$29,$30,
				$31,$32,$33,$34,$35,$36)
			RETURNING id`, args...).Scan(&o.ID)
	} else {
		var t interface{ RowsAffected() int64 }
		t, err = s.pool.Exec(ctx, `UPDATE cumplimiento_obligaciones SET codigo=$2, nombre=$3, descripcion=$4, tipo=$5, categoria=$6, norma=$7,
				autoridad=$8, elemento=$9, area=$10, responsable_id=$11, aprobador_id=$12, ejecucion=$13, proveedor=$14, contrato=$15,
				sla_dias=$16, costo=$17, multa_uit=$18, impacto=$19, probabilidad=$20, frecuencia=$21, cada_dias=$22, modo=$23,
				anticipacion=$24, proxima=$25, checklist=$26, evidencia=$27, aprobacion=$28, correos=$29, activa=$30, proveedor_doc=$31,
				activo_id=$32, unidad_id=$33, por_trabajador=$34, cronograma=$35, plantilla=$36, modificado=now()
			WHERE empresa_id=$1 AND id=$37`, append(args, o.ID)...)
		if err == nil && t.RowsAffected() == 0 {
			return 0, contab.ValidationError{"la obligación no existe"}
		}
	}
	if err != nil && strings.Contains(err.Error(), "cumplimiento_obligaciones_empresa_id_codigo_key") {
		return 0, contab.ValidationError{fmt.Sprintf("ya existe una obligación con el código %s", o.Codigo)}
	}
	return o.ID, err
}

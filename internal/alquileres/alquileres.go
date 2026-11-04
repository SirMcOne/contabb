// Package alquileres keeps the rental contracts of a licence (the
// economic group) over its real-estate units: each agreed concept is
// invoiced by one company of the group (the rent by the owner or the
// co-owners, maintenance by the managing company), the schedule has a
// monthly instalment per concept, and guarantees and rent advances are
// received and accounted for by a holding company.
package alquileres

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"contabb/internal/contab"
	"contabb/internal/money"
)

type Service struct {
	pool   *pgxpool.Pool
	contab *contab.Service
}

func New(pool *pgxpool.Pool, c *contab.Service) *Service { return &Service{pool: pool, contab: c} }

// States of a contract.
const (
	Borrador   = "borrador"
	Vigente    = "vigente"
	Finalizado = "finalizado" // ended at its term
	Resuelto   = "resuelto"   // terminated early
)

// Kinds of concept.
const (
	Alquiler      = "alquiler"
	Mantenimiento = "mantenimiento"
	Servicios     = "servicios"
	Otro          = "otro"
)

// Config holds a company's subdiario, accounts and document type for the
// entries of guarantees and advances.
type Config struct {
	Subdiario     string
	CtaGarantias  string // 467 deposits received as guarantee
	CtaAdelantos  string // 122 advances from customers
	TipoDocumento string
}

func (s *Service) Config(ctx context.Context, empresa int) (Config, error) {
	c := Config{TipoDocumento: "OT"}
	err := s.pool.QueryRow(ctx, `SELECT subdiario, cta_garantias, cta_adelantos, tipo_documento FROM alquileres_config WHERE empresa_id=$1`,
		empresa).Scan(&c.Subdiario, &c.CtaGarantias, &c.CtaAdelantos, &c.TipoDocumento)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, nil
	}
	return c, err
}

func (s *Service) GuardarConfig(ctx context.Context, empresa int, c Config) error {
	c.Subdiario, c.CtaGarantias, c.CtaAdelantos = strings.TrimSpace(c.Subdiario), strings.TrimSpace(c.CtaGarantias), strings.TrimSpace(c.CtaAdelantos)
	c.TipoDocumento = strings.ToUpper(strings.TrimSpace(c.TipoDocumento))
	var errs contab.ValidationError
	existe := func(tabla, clave, msg string) {
		var ok bool
		s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM tablas_generales WHERE empresa_id=$1 AND tabla=$2 AND clave=$3)`, empresa, tabla, clave).Scan(&ok)
		if !ok {
			errs = append(errs, msg)
		}
	}
	if c.Subdiario != "" {
		existe(contab.TablaSubdiarios, c.Subdiario, fmt.Sprintf("el subdiario %s no existe", c.Subdiario))
	}
	if c.TipoDocumento == "" {
		c.TipoDocumento = "OT"
	}
	existe(contab.TablaTiposDocumento, c.TipoDocumento, fmt.Sprintf("el tipo de documento %s no existe", c.TipoDocumento))
	for _, x := range []struct{ cta, prefijo, nombre string }{{c.CtaGarantias, "46", "depósitos en garantía"},
		{c.CtaAdelantos, "12", "anticipos de clientes"}} {
		if x.cta == "" {
			continue
		}
		if !strings.HasPrefix(x.cta, x.prefijo) {
			errs = append(errs, fmt.Sprintf("la cuenta de %s debe ser de la %s", x.nombre, x.prefijo))
			continue
		}
		var imputable, activo bool
		err := s.pool.QueryRow(ctx, `SELECT imputable, activo FROM cuentas WHERE empresa_id=$1 AND codigo=$2`, empresa, x.cta).Scan(&imputable, &activo)
		if errors.Is(err, pgx.ErrNoRows) {
			errs = append(errs, fmt.Sprintf("la cuenta %s no existe", x.cta))
		} else if !imputable || !activo {
			errs = append(errs, fmt.Sprintf("la cuenta %s no admite movimiento", x.cta))
		}
	}
	if len(errs) > 0 {
		return errs
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO alquileres_config (empresa_id, subdiario, cta_garantias, cta_adelantos, tipo_documento)
		VALUES ($1,$2,$3,$4,$5) ON CONFLICT (empresa_id) DO UPDATE SET subdiario=EXCLUDED.subdiario, cta_garantias=EXCLUDED.cta_garantias,
			cta_adelantos=EXCLUDED.cta_adelantos, tipo_documento=EXCLUDED.tipo_documento, modificado=now()`,
		empresa, c.Subdiario, c.CtaGarantias, c.CtaAdelantos, c.TipoDocumento)
	return err
}

// Contrato is a rental contract.
type Contrato struct {
	ID                 int64
	Codigo             string
	FechaFirma         time.Time
	Inicio, Fin        time.Time
	DiaPago            int
	InquilinoTipoDoc   string
	InquilinoDoc       string
	InquilinoNombre    string
	InquilinoEmail     string
	InquilinoDireccion string
	Estado             string
	FechaTermino       time.Time
	Observaciones      string
	Unidades           []UnidadContrato
	Conceptos          []Concepto
}

// UnidadContrato is a unit a contract covers.
type UnidadContrato struct {
	ID       int64
	Numero   string
	Inmueble string
}

// Concepto is an agreed monthly amount and the company that invoices it.
type Concepto struct {
	ID          int64
	Tipo        string
	Descripcion string
	EmpresaID   int
	Empresa     string
	UnidadID    int64
	Unidad      string
	Importe     money.Amount // monthly, before IGV
	AfectoIGV   bool
}

// Termino is the last day the contract runs: its end, or the day it was
// ended early.
func (c Contrato) Termino() time.Time {
	if !c.FechaTermino.IsZero() {
		return c.FechaTermino
	}
	return c.Fin
}

// Editable tells whether its terms can still change (a draft).
func (c Contrato) Editable() bool { return c.Estado == Borrador }

// Mensual is the contract's monthly total before IGV.
func (c Contrato) Mensual() money.Amount {
	var t money.Amount
	for _, x := range c.Conceptos {
		t += x.Importe
	}
	return t
}

const contratoCols = `c.id, c.codigo, c.fecha_firma, c.inicio, c.fin, c.dia_pago, c.inquilino_tipo_doc, c.inquilino_doc, c.inquilino_nombre,
	c.inquilino_email, c.inquilino_direccion, c.estado, COALESCE(c.fecha_termino, '0001-01-01'::date), c.observaciones FROM contratos c`

func scanContrato(r pgx.Row) (Contrato, error) {
	var c Contrato
	err := r.Scan(&c.ID, &c.Codigo, &c.FechaFirma, &c.Inicio, &c.Fin, &c.DiaPago, &c.InquilinoTipoDoc, &c.InquilinoDoc, &c.InquilinoNombre,
		&c.InquilinoEmail, &c.InquilinoDireccion, &c.Estado, &c.FechaTermino, &c.Observaciones)
	if c.FechaTermino.Year() == 1 {
		c.FechaTermino = time.Time{}
	}
	return c, err
}

// Filtro narrows the contracts listed.
type Filtro struct {
	Texto    string // code, tenant or document
	Estado   string
	UnidadID int64
	Empresa  int // only those with a concept invoiced by this company
}

func (s *Service) Contratos(ctx context.Context, f Filtro) ([]Contrato, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+contratoCols+` WHERE ($1 = '' OR c.codigo ILIKE '%' || $1 || '%' OR c.inquilino_nombre ILIKE '%' || $1 || '%'
			OR c.inquilino_doc = $1) AND ($2 = '' OR c.estado = $2)
			AND ($3 = 0 OR EXISTS (SELECT 1 FROM contrato_unidades x WHERE x.contrato_id = c.id AND x.unidad_id = $3))
			AND ($4 = 0 OR EXISTS (SELECT 1 FROM contrato_conceptos k WHERE k.contrato_id = c.id AND k.empresa_id = $4))
		ORDER BY c.inicio DESC, c.codigo`, strings.TrimSpace(f.Texto), f.Estado, f.UnidadID, f.Empresa)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Contrato, error) { return scanContrato(r) })
	if err != nil {
		return nil, err
	}
	for i := range list {
		if err := s.completar(ctx, &list[i]); err != nil {
			return nil, err
		}
	}
	return list, nil
}

func (s *Service) Contrato(ctx context.Context, id int64) (Contrato, error) {
	c, err := scanContrato(s.pool.QueryRow(ctx, `SELECT `+contratoCols+` WHERE c.id=$1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return c, contab.ValidationError{"el contrato no existe"}
	}
	if err != nil {
		return c, err
	}
	return c, s.completar(ctx, &c)
}

// completar reads a contract's units and concepts.
func (s *Service) completar(ctx context.Context, c *Contrato) error {
	rows, err := s.pool.Query(ctx, `SELECT u.id, u.numero, i.codigo FROM contrato_unidades x JOIN unidades u ON u.id = x.unidad_id
		JOIN inmuebles i ON i.id = u.inmueble_id WHERE x.contrato_id=$1 ORDER BY i.codigo, u.numero`, c.ID)
	if err != nil {
		return err
	}
	if c.Unidades, err = pgx.CollectRows(rows, pgx.RowToStructByPos[UnidadContrato]); err != nil {
		return err
	}
	rows, err = s.pool.Query(ctx, `SELECT k.id, k.tipo, k.descripcion, k.empresa_id, e.codigo || ' · ' || e.nombre, COALESCE(k.unidad_id, 0),
			COALESCE(u.numero, ''), k.importe, k.afecto_igv
		FROM contrato_conceptos k JOIN empresas e ON e.id = k.empresa_id LEFT JOIN unidades u ON u.id = k.unidad_id
		WHERE k.contrato_id=$1 ORDER BY k.id`, c.ID)
	if err != nil {
		return err
	}
	c.Conceptos, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Concepto])
	return err
}

// GuardarContrato creates a draft or changes one. Units must belong to the
// licence; each concept's company must hold a share in (or manage) its
// unit, or one of the contract's units; the rent is invoiced by owners.
func (s *Service) GuardarContrato(ctx context.Context, usuario int, c Contrato) (int64, error) {
	c.Codigo = strings.ToUpper(strings.TrimSpace(c.Codigo))
	c.InquilinoDoc, c.InquilinoNombre = strings.TrimSpace(c.InquilinoDoc), strings.ToUpper(strings.TrimSpace(c.InquilinoNombre))
	c.InquilinoEmail, c.InquilinoDireccion = strings.TrimSpace(c.InquilinoEmail), strings.TrimSpace(c.InquilinoDireccion)
	if c.ID != 0 {
		prev, err := s.Contrato(ctx, c.ID)
		if err != nil {
			return 0, err
		}
		if !prev.Editable() {
			// a running contract only changes its contact data and notes
			_, err := s.pool.Exec(ctx, `UPDATE contratos SET inquilino_email=$2, inquilino_direccion=$3, observaciones=$4 WHERE id=$1`,
				c.ID, c.InquilinoEmail, c.InquilinoDireccion, strings.TrimSpace(c.Observaciones))
			return c.ID, err
		}
	}
	var errs contab.ValidationError
	if c.Codigo == "" {
		errs = append(errs, "indique el número del contrato")
	}
	if c.InquilinoTipoDoc == "" || c.InquilinoDoc == "" || c.InquilinoNombre == "" {
		errs = append(errs, "indique el documento y el nombre del inquilino")
	}
	if c.InquilinoTipoDoc == "6" && len(c.InquilinoDoc) != 11 {
		errs = append(errs, "el RUC del inquilino tiene 11 dígitos")
	}
	if c.FechaFirma.IsZero() || c.Inicio.IsZero() || c.Fin.IsZero() {
		errs = append(errs, "indique la fecha de firma, el inicio y el fin")
	} else if c.Fin.Before(c.Inicio) {
		errs = append(errs, "el fin no puede ser anterior al inicio")
	}
	if c.DiaPago < 1 || c.DiaPago > 28 {
		errs = append(errs, "el día de pago va del 1 al 28")
	}
	if len(c.Unidades) == 0 {
		errs = append(errs, "elija al menos una unidad")
	}
	unidades := map[int64]bool{}
	for _, u := range c.Unidades {
		var existe bool
		s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM unidades WHERE id=$1)`, u.ID).Scan(&existe)
		if !existe {
			errs = append(errs, "una de las unidades no existe")
		}
		unidades[u.ID] = true
	}
	for i := range c.Conceptos {
		k := &c.Conceptos[i]
		k.Descripcion = strings.ToUpper(strings.TrimSpace(k.Descripcion))
		n := i + 1
		switch k.Tipo {
		case Alquiler, Mantenimiento, Servicios, Otro:
		default:
			errs = append(errs, fmt.Sprintf("concepto %d: tipo inválido", n))
		}
		if k.Descripcion == "" {
			k.Descripcion = strings.ToUpper(k.Tipo)
		}
		if k.Importe <= 0 {
			errs = append(errs, fmt.Sprintf("concepto %d: el importe mensual debe ser mayor que cero", n))
		}
		if k.UnidadID != 0 && !unidades[k.UnidadID] {
			errs = append(errs, fmt.Sprintf("concepto %d: la unidad no está en el contrato", n))
		}
		ids := []int64{k.UnidadID}
		if k.UnidadID == 0 {
			ids = ids[:0]
			for id := range unidades {
				ids = append(ids, id)
			}
		}
		var rol string
		s.pool.QueryRow(ctx, `SELECT COALESCE(max(rol), '') FROM unidad_cuotas WHERE empresa_id=$1 AND unidad_id = ANY($2)`, k.EmpresaID, ids).Scan(&rol)
		switch {
		case rol == "":
			errs = append(errs, fmt.Sprintf("concepto %d: la empresa no tiene cuota ni administra la unidad", n))
		case k.Tipo == Alquiler && rol != "propietaria":
			errs = append(errs, fmt.Sprintf("concepto %d: el alquiler lo factura una propietaria de la unidad", n))
		}
	}
	if len(c.Conceptos) == 0 {
		errs = append(errs, "agregue al menos un concepto (por ejemplo, el alquiler)")
	}
	if len(errs) > 0 {
		return 0, errs
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	if c.ID == 0 {
		err = tx.QueryRow(ctx, `INSERT INTO contratos (codigo, fecha_firma, inicio, fin, dia_pago, inquilino_tipo_doc, inquilino_doc, inquilino_nombre,
				inquilino_email, inquilino_direccion, observaciones, usuario_id) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12) RETURNING id`,
			c.Codigo, c.FechaFirma, c.Inicio, c.Fin, c.DiaPago, c.InquilinoTipoDoc, c.InquilinoDoc, c.InquilinoNombre, c.InquilinoEmail,
			c.InquilinoDireccion, strings.TrimSpace(c.Observaciones), nullUsuario(usuario)).Scan(&c.ID)
	} else {
		_, err = tx.Exec(ctx, `UPDATE contratos SET codigo=$2, fecha_firma=$3, inicio=$4, fin=$5, dia_pago=$6, inquilino_tipo_doc=$7, inquilino_doc=$8,
				inquilino_nombre=$9, inquilino_email=$10, inquilino_direccion=$11, observaciones=$12 WHERE id=$1`,
			c.ID, c.Codigo, c.FechaFirma, c.Inicio, c.Fin, c.DiaPago, c.InquilinoTipoDoc, c.InquilinoDoc, c.InquilinoNombre, c.InquilinoEmail,
			c.InquilinoDireccion, strings.TrimSpace(c.Observaciones))
	}
	if err != nil {
		if strings.Contains(err.Error(), "contratos_licencia_id_codigo_key") {
			return 0, contab.ValidationError{fmt.Sprintf("ya existe el contrato %s", c.Codigo)}
		}
		return 0, err
	}
	for _, q := range []string{`DELETE FROM contrato_cuotas WHERE contrato_id=$1`, `DELETE FROM contrato_conceptos WHERE contrato_id=$1`,
		`DELETE FROM contrato_unidades WHERE contrato_id=$1`} {
		if _, err := tx.Exec(ctx, q, c.ID); err != nil {
			return 0, err
		}
	}
	for id := range unidades {
		if _, err := tx.Exec(ctx, `INSERT INTO contrato_unidades (contrato_id, unidad_id) VALUES ($1,$2)`, c.ID, id); err != nil {
			return 0, err
		}
	}
	for _, k := range c.Conceptos {
		if _, err := tx.Exec(ctx, `INSERT INTO contrato_conceptos (contrato_id, tipo, descripcion, empresa_id, unidad_id, importe, afecto_igv)
			VALUES ($1,$2,$3,$4,$5,$6,$7)`, c.ID, k.Tipo, k.Descripcion, k.EmpresaID, nullID(k.UnidadID), k.Importe, k.AfectoIGV); err != nil {
			return 0, err
		}
	}
	return c.ID, tx.Commit(ctx)
}

// RepartirPorCuotas splits a unit's monthly rent among its owners by their
// shares (the last takes the rounding): one concept per owner.
func (s *Service) RepartirPorCuotas(ctx context.Context, unidad int64, importe money.Amount, descripcion string) ([]Concepto, error) {
	rows, err := s.pool.Query(ctx, `SELECT q.empresa_id, e.codigo || ' · ' || e.nombre, q.porcentaje, u.numero
		FROM unidad_cuotas q JOIN empresas e ON e.id = q.empresa_id JOIN unidades u ON u.id = q.unidad_id
		WHERE q.unidad_id=$1 AND q.rol='propietaria' ORDER BY q.porcentaje DESC, e.codigo`, unidad)
	if err != nil {
		return nil, err
	}
	type cuota struct {
		Empresa    int
		Nombre     string
		Porcentaje money.Rate
		Numero     string
	}
	cuotas, err := pgx.CollectRows(rows, pgx.RowToStructByPos[cuota])
	if err != nil {
		return nil, err
	}
	if len(cuotas) == 0 {
		return nil, contab.ValidationError{"la unidad no tiene propietarias"}
	}
	var out []Concepto
	var asignado money.Amount
	for i, q := range cuotas {
		imp := importe - asignado
		if i < len(cuotas)-1 {
			imp = money.PreciseFrom(importe).MulDiv(int64(q.Porcentaje), 100*1_000_000).Cents()
		}
		asignado += imp
		d := strings.ToUpper(strings.TrimSpace(descripcion))
		if d == "" {
			d = "ALQUILER UNIDAD " + q.Numero
		}
		out = append(out, Concepto{Tipo: Alquiler, Descripcion: d, EmpresaID: q.Empresa, Empresa: q.Nombre, UnidadID: unidad, Unidad: q.Numero,
			Importe: imp, AfectoIGV: true})
	}
	return out, nil
}

// EliminarContrato deletes a draft.
func (s *Service) EliminarContrato(ctx context.Context, id int64) error {
	c, err := s.Contrato(ctx, id)
	if err != nil {
		return err
	}
	if !c.Editable() {
		return contab.ValidationError{"solo se elimina un contrato en borrador"}
	}
	_, err = s.pool.Exec(ctx, `DELETE FROM contratos WHERE id=$1`, id)
	return err
}

func nullID(id int64) any {
	if id == 0 {
		return nil
	}
	return id
}

func nullUsuario(id int) any {
	if id == 0 {
		return nil
	}
	return id
}

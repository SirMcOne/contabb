package crm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"contabb/internal/contab"
	"contabb/internal/localization/pe/cpe"
	"contabb/internal/money"
)

// States of a sales quotation.
const (
	CotPendiente = "pendiente" // sent, waiting for the customer
	CotVencida   = "vencida"   // pending past its validity
	CotAceptada  = "aceptada"
	CotRechazada = "rechazada"
	CotOrdenada  = "ordenada" // turned into a sales order
	CotAnulada   = "anulada"
)

// Cotizacion is a sales quotation: priced like a sales order, sent to the
// customer and, once accepted, turned into a sales order.
type Cotizacion struct {
	ID            int64
	Numero        int
	Fecha         time.Time
	Validez       time.Time
	Datos         cpe.Comprobante // customer, items and totals
	Lista         string
	Condiciones   string
	Vendedor      string
	OportunidadID int64
	Respuesta     string
	Motivo        string
	Anulada       bool
	OrdenID       int64 // the sales order it became, if any
	Orden         string
	Modificado    time.Time
}

// Codigo is the quotation's printed number.
func (c Cotizacion) Codigo() string { return fmt.Sprintf("COT-%06d", c.Numero) }

// Estado derives the quotation's state.
func (c Cotizacion) Estado() string {
	switch {
	case c.Anulada:
		return CotAnulada
	case c.OrdenID != 0:
		return CotOrdenada
	case c.Respuesta != "":
		return c.Respuesta
	case c.Validez.Before(hoy()):
		return CotVencida
	}
	return CotPendiente
}

// Editable tells whether it can still be changed.
func (c Cotizacion) Editable() bool { e := c.Estado(); return e == CotPendiente || e == CotVencida }

// Total is the quotation's total.
func (c Cotizacion) Total() money.Amount { t, _ := money.ParseAmount(c.Datos.Totales.Total); return t }

const cotizacionSelect = `SELECT c.id, c.numero, c.fecha, c.validez, c.datos, c.lista_precios, c.condiciones, c.vendedor, COALESCE(c.oportunidad_id, 0),
		c.respuesta, c.motivo, c.anulada, COALESCE(o.id, 0), COALESCE('OV-' || lpad(o.numero::text, 6, '0'), ''), c.modificado
	FROM cotizaciones_venta c LEFT JOIN ordenes_venta o ON o.cotizacion_id = c.id AND NOT o.anulada`

// FiltroCotizaciones narrows the quotations of a year.
type FiltroCotizaciones struct {
	Anio, Mes     int
	Vendedor      string
	OportunidadID int64
}

// Cotizaciones lists the quotations, newest first.
func (s *Service) Cotizaciones(ctx context.Context, empresa int, f FiltroCotizaciones) ([]Cotizacion, error) {
	rows, err := s.pool.Query(ctx, cotizacionSelect+` WHERE c.empresa_id=$1
		AND ($2 = 0 OR extract(year FROM c.fecha) = $2) AND ($3 = 0 OR extract(month FROM c.fecha) = $3)
		AND ($4 = '' OR c.vendedor = $4) AND ($5 = 0 OR c.oportunidad_id = $5)
		ORDER BY c.numero DESC`, empresa, f.Anio, f.Mes, f.Vendedor, f.OportunidadID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Cotizacion])
}

func (s *Service) Cotizacion(ctx context.Context, empresa int, id int64) (Cotizacion, error) {
	rows, err := s.pool.Query(ctx, cotizacionSelect+` WHERE c.id=$1 AND c.empresa_id=$2`, id, empresa)
	if err != nil {
		return Cotizacion{}, err
	}
	c, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[Cotizacion])
	if errors.Is(err, pgx.ErrNoRows) {
		return c, contab.ValidationError{"la cotización no existe"}
	}
	return c, err
}

// GuardarCotizacion creates (ID 0) or changes a quotation still pending.
// A zero validity takes the company's default days from its date.
func (s *Service) GuardarCotizacion(ctx context.Context, empresa, usuario int, c Cotizacion) (int64, error) {
	c.Vendedor, c.Condiciones = strings.ToUpper(strings.TrimSpace(c.Vendedor)), strings.TrimSpace(c.Condiciones)
	if err := s.fac.CalcularOrden(ctx, empresa, &c.Datos); err != nil {
		return 0, err
	}
	c.Fecha, _ = time.Parse("2006-01-02", c.Datos.FechaEmision)
	if c.Validez.IsZero() {
		cfg, err := s.Config(ctx, empresa)
		if err != nil {
			return 0, err
		}
		c.Validez = c.Fecha.AddDate(0, 0, cfg.ValidezCotizacion)
	}
	var errs contab.ValidationError
	if c.Validez.Before(c.Fecha) {
		errs = append(errs, "la validez no puede ser anterior a la fecha")
	}
	if m := s.vendedorValido(ctx, empresa, c.Vendedor); m != "" {
		errs = append(errs, m)
	}
	if c.OportunidadID != 0 {
		if _, err := s.Oportunidad(ctx, empresa, c.OportunidadID); err != nil {
			errs = append(errs, "la oportunidad no existe")
		}
	}
	if len(errs) > 0 {
		return 0, errs
	}
	datos, err := json.Marshal(c.Datos)
	if err != nil {
		return 0, err
	}
	v := c.Datos
	if c.ID == 0 {
		tx, err := s.pool.Begin(ctx)
		if err != nil {
			return 0, err
		}
		defer tx.Rollback(ctx)
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(7122, $1)`, empresa); err != nil {
			return 0, err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO cotizaciones_venta (empresa_id, numero, fecha, validez, cliente_doc, cliente_nombre, moneda, total,
				datos, lista_precios, condiciones, vendedor, oportunidad_id, usuario_id)
			SELECT $1, COALESCE(max(numero), 0) + 1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, NULLIF($12, 0), NULLIF($13, 0)
			FROM cotizaciones_venta WHERE empresa_id=$1 RETURNING id`,
			empresa, c.Fecha, c.Validez, v.ClienteDoc, v.ClienteNombre, v.Moneda, v.Totales.Total, datos, c.Lista, c.Condiciones, c.Vendedor,
			c.OportunidadID, usuario).Scan(&c.ID); err != nil {
			return 0, err
		}
		if err := tx.Commit(ctx); err != nil {
			return 0, err
		}
	} else {
		old, err := s.Cotizacion(ctx, empresa, c.ID)
		if err != nil {
			return 0, err
		}
		if !old.Editable() {
			return 0, contab.ValidationError{"la cotización está " + old.Estado() + "; ya no se modifica"}
		}
		if _, err := s.pool.Exec(ctx, `UPDATE cotizaciones_venta SET fecha=$3, validez=$4, cliente_doc=$5, cliente_nombre=$6, moneda=$7, total=$8,
				datos=$9, lista_precios=$10, condiciones=$11, vendedor=$12, oportunidad_id=NULLIF($13, 0), modificado=now()
			WHERE id=$1 AND empresa_id=$2`, c.ID, empresa, c.Fecha, c.Validez, v.ClienteDoc, v.ClienteNombre, v.Moneda, v.Totales.Total, datos,
			c.Lista, c.Condiciones, c.Vendedor, c.OportunidadID); err != nil {
			return 0, err
		}
	}
	// quoting moves its opportunity to the proposal stage
	if c.OportunidadID != 0 {
		s.pool.Exec(ctx, `UPDATE oportunidades SET etapa='propuesta', probabilidad=GREATEST(probabilidad, 50), modificado=now()
			WHERE id=$1 AND empresa_id=$2 AND etapa IN ('prospeccion', 'calificacion')`, c.OportunidadID, empresa)
	}
	return c.ID, nil
}

// ResponderCotizacion records the customer's answer: accepted, or
// rejected with a reason. Rejecting it does not close its opportunity:
// a new quotation may follow.
func (s *Service) ResponderCotizacion(ctx context.Context, empresa int, id int64, aceptada bool, motivo string) error {
	c, err := s.Cotizacion(ctx, empresa, id)
	if err != nil {
		return err
	}
	if !c.Editable() {
		return contab.ValidationError{"la cotización está " + c.Estado()}
	}
	r := CotAceptada
	if !aceptada {
		r = CotRechazada
		if strings.TrimSpace(motivo) == "" {
			return contab.ValidationError{"indique por qué la rechazó el cliente"}
		}
	}
	_, err = s.pool.Exec(ctx, `UPDATE cotizaciones_venta SET respuesta=$3, motivo=$4, modificado=now() WHERE id=$1 AND empresa_id=$2`,
		id, empresa, r, strings.TrimSpace(motivo))
	if err == nil && aceptada && c.OportunidadID != 0 {
		s.pool.Exec(ctx, `UPDATE oportunidades SET etapa='negociacion', probabilidad=GREATEST(probabilidad, 75), modificado=now()
			WHERE id=$1 AND empresa_id=$2 AND etapa IN ('prospeccion', 'calificacion', 'propuesta')`, c.OportunidadID, empresa)
	}
	return err
}

// AnularCotizacion voids a quotation not turned into an order.
func (s *Service) AnularCotizacion(ctx context.Context, empresa int, id int64) error {
	c, err := s.Cotizacion(ctx, empresa, id)
	if err != nil {
		return err
	}
	if e := c.Estado(); e == CotOrdenada || e == CotAnulada {
		return contab.ValidationError{"la cotización está " + e}
	}
	_, err = s.pool.Exec(ctx, `UPDATE cotizaciones_venta SET anulada=true, modificado=now() WHERE id=$1 AND empresa_id=$2`, id, empresa)
	return err
}

// GenerarOrden turns a pending or accepted quotation into a sales order
// dated fecha, after checking the customer's credit. It wins the
// quotation's opportunity. It returns the order and any credit warning.
func (s *Service) GenerarOrden(ctx context.Context, empresa, usuario int, id int64, fecha string) (int64, string, error) {
	c, err := s.Cotizacion(ctx, empresa, id)
	if err != nil {
		return 0, "", err
	}
	switch c.Estado() {
	case CotPendiente, CotAceptada:
	case CotVencida:
		return 0, "", contab.ValidationError{"la cotización venció; actualice su validez antes de generar la orden"}
	default:
		return 0, "", contab.ValidationError{"la cotización está " + c.Estado()}
	}
	aviso, err := s.VerificarCredito(ctx, empresa, c.Datos.ClienteDoc, s.EnSoles(ctx, c.Total(), c.Datos.Moneda), 0)
	if err != nil {
		return 0, "", err
	}
	v := c.Datos
	if fecha != "" {
		v.FechaEmision = fecha
	}
	ref := "COTIZACIÓN " + c.Codigo()
	v.Observaciones = strings.TrimSpace(ref + " " + v.Observaciones)
	oid, err := s.fac.GuardarOrden(ctx, empresa, usuario, 0, v, c.Lista)
	if err != nil {
		return 0, "", err
	}
	if err := s.VincularOrden(ctx, empresa, oid, c.Vendedor, c.ID); err != nil {
		return oid, "", err
	}
	s.pool.Exec(ctx, `UPDATE cotizaciones_venta SET respuesta='aceptada', modificado=now() WHERE id=$1 AND empresa_id=$2 AND respuesta=''`,
		id, empresa)
	if c.OportunidadID != 0 {
		s.MoverOportunidad(ctx, empresa, c.OportunidadID, EtapaGanada, "")
	}
	return oid, aviso, nil
}

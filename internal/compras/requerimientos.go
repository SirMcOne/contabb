package compras

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"contabb/internal/contab"
	"contabb/internal/localization/pe/cpe"
	"contabb/internal/money"
)

// ---- requerimientos ----

// States of a requisition.
const (
	ReqPendiente = "pendiente" // to be approved or rejected
	ReqAprobado  = "aprobado"  // can take quotes and become an order
	ReqRechazado = "rechazado" // can be corrected, which sends it back for approval
	ReqAnulado   = "anulado"
	ReqAtendido  = "atendido" // an order was made from it
)

// RequerimientoLinea is what a requisition asks for.
type RequerimientoLinea struct {
	Producto, Descripcion, Unidad, Cantidad string
}

// Requerimiento is an internal requisition: what an area needs bought.
type Requerimiento struct {
	ID                  int64
	Numero              int
	Fecha               time.Time
	Solicitante         string
	CentroCosto, Motivo string
	FechaRequerida      time.Time
	Estado              string
	RevisadoPor         string
	Revisado            time.Time
	NotaRevision        string
	OrdenID             int64 // the order made from it, while it lives
	OrdenNumero         int
	Lineas              []RequerimientoLinea
	Cotizaciones        []Cotizacion
}

// Codigo is the requisition's printed number.
func (q Requerimiento) Codigo() string { return fmt.Sprintf("RQ-%06d", q.Numero) }

// OrdenCodigo is the number of the order made from it.
func (q Requerimiento) OrdenCodigo() string { return Orden{Numero: q.OrdenNumero}.Codigo() }

// Editable tells whether the requisition can still be changed.
func (q Requerimiento) Editable() bool { return q.Estado == ReqPendiente || q.Estado == ReqRechazado }

// Cotizable tells whether it takes quotes and can become an order.
func (q Requerimiento) Cotizable() bool { return q.Estado == ReqAprobado }

const reqSelect = `SELECT q.id, q.numero, q.fecha, q.solicitante, q.centro_costo, q.motivo, q.fecha_requerida,
		CASE WHEN q.estado = 'aprobado' AND o.id IS NOT NULL THEN 'atendido' ELSE q.estado END,
		COALESCE(u.nombre, ''), q.revisado, q.nota_revision, COALESCE(o.id, 0), COALESCE(o.numero, 0)
	FROM requerimientos q LEFT JOIN usuarios u ON u.id = q.revisado_por
	LEFT JOIN LATERAL (SELECT id, numero FROM ordenes_compra WHERE requerimiento_id = q.id AND NOT anulada ORDER BY id DESC LIMIT 1) o ON true`

func scanReq(r pgx.CollectableRow) (Requerimiento, error) {
	var q Requerimiento
	var requerida, revisado *time.Time
	err := r.Scan(&q.ID, &q.Numero, &q.Fecha, &q.Solicitante, &q.CentroCosto, &q.Motivo, &requerida, &q.Estado, &q.RevisadoPor, &revisado,
		&q.NotaRevision, &q.OrdenID, &q.OrdenNumero)
	if requerida != nil {
		q.FechaRequerida = *requerida
	}
	if revisado != nil {
		q.Revisado = *revisado
	}
	return q, err
}

// Requerimientos lists requisitions, newest first.
func (s *Service) Requerimientos(ctx context.Context, empresa int, f Filtro) ([]Requerimiento, error) {
	rows, err := s.pool.Query(ctx, `SELECT * FROM (`+reqSelect+` WHERE q.empresa_id=$1 AND extract(year FROM q.fecha)=$2
			AND ($3 = 0 OR extract(month FROM q.fecha)=$3)
			AND ($5 = '' OR upper(q.solicitante) LIKE '%' || $5 || '%' OR upper(q.motivo) LIKE '%' || $5 || '%')) x
		WHERE $4 = '' OR x.estado = $4 ORDER BY x.numero DESC`, empresa, f.Anio, f.Mes, f.Estado, strings.ToUpper(strings.TrimSpace(f.Texto)))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanReq)
}

// Requerimiento reads a requisition with its lines and quotes.
func (s *Service) Requerimiento(ctx context.Context, empresa int, id int64) (Requerimiento, error) {
	rows, err := s.pool.Query(ctx, reqSelect+` WHERE q.id=$1 AND q.empresa_id=$2`, id, empresa)
	if err != nil {
		return Requerimiento{}, err
	}
	q, err := pgx.CollectExactlyOneRow(rows, scanReq)
	if errors.Is(err, pgx.ErrNoRows) {
		return q, contab.ValidationError{"el requerimiento no existe"}
	}
	if err != nil {
		return q, err
	}
	rows, err = s.pool.Query(ctx, `SELECT producto, descripcion, unidad, trim_scale(cantidad)::text FROM requerimientos_lineas
		WHERE requerimiento_id=$1 ORDER BY linea`, id)
	if err != nil {
		return q, err
	}
	if q.Lineas, err = pgx.CollectRows(rows, pgx.RowToStructByPos[RequerimientoLinea]); err != nil {
		return q, err
	}
	q.Cotizaciones, err = s.cotizaciones(ctx, q)
	return q, err
}

// cantidadValida reads a positive quantity.
func cantidadValida(c string) (string, bool) {
	c = strings.TrimSpace(strings.ReplaceAll(c, ",", "."))
	f, err := strconv.ParseFloat(c, 64)
	return c, err == nil && f > 0
}

// GuardarRequerimiento creates (ID 0) or corrects a requisition, which then
// waits for approval.
func (s *Service) GuardarRequerimiento(ctx context.Context, empresa, usuario int, q Requerimiento) (int64, error) {
	q.Solicitante = strings.TrimSpace(q.Solicitante)
	q.Motivo, q.CentroCosto = strings.TrimSpace(q.Motivo), strings.TrimSpace(q.CentroCosto)
	var errs contab.ValidationError
	if q.Fecha.IsZero() {
		errs = append(errs, "indique la fecha")
	}
	if q.Solicitante == "" {
		errs = append(errs, "indique quién lo solicita")
	}
	if !q.FechaRequerida.IsZero() && q.FechaRequerida.Before(q.Fecha) {
		errs = append(errs, "la fecha en que se requiere es anterior a la del requerimiento")
	}
	var lineas []RequerimientoLinea
	for _, l := range q.Lineas {
		l.Producto = strings.ToUpper(strings.TrimSpace(l.Producto))
		l.Descripcion = strings.TrimSpace(l.Descripcion)
		if l.Producto == "" && l.Descripcion == "" && strings.TrimSpace(l.Cantidad) == "" {
			continue
		}
		n := len(lineas) + 1
		if l.Producto != "" {
			var desc, unidad string
			if err := s.pool.QueryRow(ctx, `SELECT descripcion, unidad FROM productos WHERE empresa_id=$1 AND codigo=$2`, empresa, l.Producto).
				Scan(&desc, &unidad); err != nil {
				errs = append(errs, fmt.Sprintf("línea %d: el producto %s no existe", n, l.Producto))
			} else {
				l.Descripcion = firstNonEmpty(l.Descripcion, desc)
				l.Unidad = firstNonEmpty(strings.TrimSpace(l.Unidad), unidad)
			}
		}
		if l.Descripcion == "" {
			errs = append(errs, fmt.Sprintf("línea %d: indique la descripción", n))
		}
		l.Unidad = strings.ToUpper(firstNonEmpty(strings.TrimSpace(l.Unidad), "NIU"))
		var ok bool
		if l.Cantidad, ok = cantidadValida(l.Cantidad); !ok {
			errs = append(errs, fmt.Sprintf("línea %d: la cantidad debe ser mayor que cero", n))
		}
		lineas = append(lineas, l)
	}
	if len(lineas) == 0 {
		errs = append(errs, "el requerimiento necesita al menos una línea")
	}
	if len(errs) > 0 {
		return 0, errs
	}
	q.Lineas = lineas
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	id := q.ID
	if id == 0 {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(7108, $1)`, empresa); err != nil {
			return 0, err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO requerimientos (empresa_id, numero, fecha, solicitante, centro_costo, motivo, fecha_requerida,
				usuario_id)
			SELECT $1, COALESCE(max(numero), 0) + 1, $2, $3, $4, $5, $6, NULLIF($7, 0) FROM requerimientos WHERE empresa_id=$1 RETURNING id`,
			empresa, q.Fecha, q.Solicitante, q.CentroCosto, q.Motivo, nullFecha(q.FechaRequerida), usuario).Scan(&id); err != nil {
			return 0, err
		}
	} else {
		var est string
		if err := tx.QueryRow(ctx, `SELECT estado FROM requerimientos WHERE id=$1 AND empresa_id=$2 FOR UPDATE`, id, empresa).Scan(&est); err != nil {
			return 0, contab.ValidationError{"el requerimiento no existe"}
		}
		if est != ReqPendiente && est != ReqRechazado {
			return 0, contab.ValidationError{"solo se modifican los requerimientos pendientes o rechazados"}
		}
		if _, err := tx.Exec(ctx, `UPDATE requerimientos SET fecha=$3, solicitante=$4, centro_costo=$5, motivo=$6, fecha_requerida=$7,
				estado='pendiente', revisado_por=NULL, revisado=NULL, nota_revision='', modificado=now() WHERE id=$1 AND empresa_id=$2`,
			id, empresa, q.Fecha, q.Solicitante, q.CentroCosto, q.Motivo, nullFecha(q.FechaRequerida)); err != nil {
			return 0, err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM requerimientos_lineas WHERE requerimiento_id=$1`, id); err != nil {
			return 0, err
		}
	}
	for i, l := range q.Lineas {
		if _, err := tx.Exec(ctx, `INSERT INTO requerimientos_lineas (requerimiento_id, linea, producto, descripcion, unidad, cantidad)
			VALUES ($1,$2,$3,$4,$5,$6)`, id, i+1, l.Producto, l.Descripcion, l.Unidad, l.Cantidad); err != nil {
			return 0, err
		}
	}
	return id, tx.Commit(ctx)
}

// RevisarRequerimiento approves or rejects a pending requisition.
func (s *Service) RevisarRequerimiento(ctx context.Context, empresa, usuario int, id int64, aprobar bool, nota string) error {
	nota = strings.TrimSpace(nota)
	if !aprobar && nota == "" {
		return contab.ValidationError{"indique por qué se rechaza"}
	}
	est := map[bool]string{true: ReqAprobado, false: ReqRechazado}[aprobar]
	t, err := s.pool.Exec(ctx, `UPDATE requerimientos SET estado=$3, revisado_por=NULLIF($4, 0), revisado=now(), nota_revision=$5, modificado=now()
		WHERE id=$1 AND empresa_id=$2 AND estado='pendiente'`, id, empresa, est, usuario, nota)
	if err != nil {
		return err
	}
	if t.RowsAffected() == 0 {
		return contab.ValidationError{"el requerimiento no está pendiente"}
	}
	return nil
}

// AnularRequerimiento voids a requisition no live order was made from.
func (s *Service) AnularRequerimiento(ctx context.Context, empresa int, id int64) error {
	q, err := s.Requerimiento(ctx, empresa, id)
	if err != nil {
		return err
	}
	if q.Estado == ReqAtendido || q.Estado == ReqAnulado {
		return contab.ValidationError{"el requerimiento ya está " + q.Estado}
	}
	_, err = s.pool.Exec(ctx, `UPDATE requerimientos SET estado='anulado', modificado=now() WHERE id=$1 AND empresa_id=$2`, id, empresa)
	return err
}

// ---- cotizaciones ----

// CotizacionLinea is a supplier's price for a requisition line; an empty
// value means the line was not quoted.
type CotizacionLinea struct {
	Linea                int
	ValorUnitario        string // before IGV
	TipoIGV              int
	Subtotal, IGV, Total money.Amount
}

// Cotizacion is a supplier's quote for a requisition.
type Cotizacion struct {
	ID, RequerimientoID             int64
	Fecha                           time.Time
	Referencia                      string
	ProveedorTipoDoc, ProveedorDoc  string
	ProveedorNombre, ProveedorEmail string
	Moneda, CondicionPago           string
	PlazoEntrega                    int // days
	Validez                         time.Time
	Observaciones                   string
	Gravada, NoGravada, IGV, Total  money.Amount
	Elegida                         bool              // the requisition's order was made from it
	Precios                         []CotizacionLinea // one per requisition line, in its order
}

// Completa tells whether every line of the requisition was quoted.
func (c Cotizacion) Completa() bool {
	for _, p := range c.Precios {
		if p.ValorUnitario == "" {
			return false
		}
	}
	return true
}

func (s *Service) cotizaciones(ctx context.Context, q Requerimiento) ([]Cotizacion, error) {
	rows, err := s.pool.Query(ctx, `SELECT c.id, c.requerimiento_id, c.fecha, c.referencia, c.proveedor_tipo_doc, c.proveedor_doc,
			c.proveedor_nombre, c.proveedor_email, c.moneda, c.condicion_pago, c.plazo_entrega, c.validez, c.observaciones, c.gravada,
			c.no_gravada, c.igv, c.total,
			EXISTS (SELECT 1 FROM ordenes_compra o WHERE o.cotizacion_id = c.id AND NOT o.anulada)
		FROM cotizaciones c WHERE c.requerimiento_id=$1 ORDER BY c.id`, q.ID)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Cotizacion, error) {
		var c Cotizacion
		var validez *time.Time
		err := r.Scan(&c.ID, &c.RequerimientoID, &c.Fecha, &c.Referencia, &c.ProveedorTipoDoc, &c.ProveedorDoc, &c.ProveedorNombre,
			&c.ProveedorEmail, &c.Moneda, &c.CondicionPago, &c.PlazoEntrega, &validez, &c.Observaciones, &c.Gravada, &c.NoGravada, &c.IGV,
			&c.Total, &c.Elegida)
		if validez != nil {
			c.Validez = *validez
		}
		return c, err
	})
	if err != nil {
		return nil, err
	}
	for i := range list {
		c := &list[i]
		c.Precios = make([]CotizacionLinea, len(q.Lineas))
		for j := range c.Precios {
			c.Precios[j] = CotizacionLinea{Linea: j + 1, TipoIGV: cpe.IGVGravado}
		}
		rows, err := s.pool.Query(ctx, `SELECT linea, trim_scale(valor_unitario)::text, tipo_igv, subtotal, igv, total
			FROM cotizaciones_lineas WHERE cotizacion_id=$1`, c.ID)
		if err != nil {
			return nil, err
		}
		precios, err := pgx.CollectRows(rows, pgx.RowToStructByPos[CotizacionLinea])
		if err != nil {
			return nil, err
		}
		for _, p := range precios {
			if p.Linea >= 1 && p.Linea <= len(c.Precios) {
				c.Precios[p.Linea-1] = p
			}
		}
	}
	return list, nil
}

// Cotizacion reads a quote with its requisition.
func (s *Service) Cotizacion(ctx context.Context, empresa int, id int64) (Cotizacion, Requerimiento, error) {
	var req int64
	if err := s.pool.QueryRow(ctx, `SELECT requerimiento_id FROM cotizaciones WHERE id=$1 AND empresa_id=$2`, id, empresa).Scan(&req); err != nil {
		return Cotizacion{}, Requerimiento{}, contab.ValidationError{"la cotización no existe"}
	}
	q, err := s.Requerimiento(ctx, empresa, req)
	if err != nil {
		return Cotizacion{}, q, err
	}
	for _, c := range q.Cotizaciones {
		if c.ID == id {
			return c, q, nil
		}
	}
	return Cotizacion{}, q, contab.ValidationError{"la cotización no existe"}
}

// GuardarCotizacion records (ID 0) or corrects a supplier's quote for an
// approved requisition, pricing its lines at the requisition's quantities.
func (s *Service) GuardarCotizacion(ctx context.Context, empresa int, c Cotizacion) (int64, error) {
	q, err := s.Requerimiento(ctx, empresa, c.RequerimientoID)
	if err != nil {
		return 0, err
	}
	if !q.Cotizable() {
		return 0, contab.ValidationError{"solo se cotizan los requerimientos aprobados que aún no tienen orden"}
	}
	c.ProveedorNombre = strings.ToUpper(strings.TrimSpace(c.ProveedorNombre))
	c.ProveedorDoc, c.ProveedorEmail = strings.TrimSpace(c.ProveedorDoc), strings.TrimSpace(c.ProveedorEmail)
	c.Referencia, c.CondicionPago = strings.ToUpper(strings.TrimSpace(c.Referencia)), strings.TrimSpace(c.CondicionPago)
	c.Observaciones = strings.TrimSpace(c.Observaciones)
	var errs contab.ValidationError
	if c.ProveedorNombre == "" {
		errs = append(errs, "indique el proveedor")
	}
	if c.ProveedorTipoDoc == "6" && len(c.ProveedorDoc) != 11 {
		errs = append(errs, "el RUC del proveedor tiene 11 dígitos")
	}
	if c.Fecha.IsZero() {
		errs = append(errs, "indique la fecha de la cotización")
	}
	if c.Moneda == "" {
		c.Moneda = "PEN"
	}
	if c.Moneda != "PEN" && c.Moneda != "USD" {
		errs = append(errs, "la moneda es soles o dólares")
	}
	if c.PlazoEntrega < 0 {
		errs = append(errs, "el plazo de entrega no puede ser negativo")
	}
	if !c.Validez.IsZero() && c.Validez.Before(c.Fecha) {
		errs = append(errs, "la validez es anterior a la cotización")
	}
	v := cpe.Comprobante{Tipo: cpe.Factura, Moneda: c.Moneda, PorcentajeIGV: "18.00", Operacion: 1}
	var precios []CotizacionLinea
	for _, p := range c.Precios {
		p.ValorUnitario = strings.TrimSpace(strings.ReplaceAll(p.ValorUnitario, ",", "."))
		if p.ValorUnitario == "" {
			continue
		}
		if p.Linea < 1 || p.Linea > len(q.Lineas) {
			continue
		}
		if p.TipoIGV == 0 {
			p.TipoIGV = cpe.IGVGravado
		}
		l := q.Lineas[p.Linea-1]
		v.Items = append(v.Items, cpe.Item{Descripcion: l.Descripcion, Unidad: l.Unidad, Cantidad: l.Cantidad, ValorUnitario: p.ValorUnitario,
			TipoIGV: p.TipoIGV})
		precios = append(precios, p)
	}
	if len(precios) == 0 {
		errs = append(errs, "indique el precio de al menos una línea")
	}
	if len(errs) > 0 {
		return 0, errs
	}
	if err := cpe.Calcular(&v); err != nil {
		var ce cpe.Errores
		if errors.As(err, &ce) {
			for _, m := range ce {
				errs = append(errs, strings.Replace(m, "ítem", "línea", 1))
			}
			return 0, errs
		}
		return 0, err
	}
	amt := func(s string) money.Amount {
		a, _ := money.ParseAmount(s)
		return a
	}
	for i := range precios {
		it := v.Items[i]
		precios[i].Subtotal, precios[i].IGV, precios[i].Total = amt(it.Subtotal), amt(it.IGV), amt(it.Total)
	}
	t := v.Totales
	c.Gravada, c.NoGravada, c.IGV, c.Total = amt(t.Gravada), amt(t.Exonerada)+amt(t.Inafecta), amt(t.IGV), amt(t.Total)

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	id := c.ID
	if id == 0 {
		err = tx.QueryRow(ctx, `INSERT INTO cotizaciones (empresa_id, requerimiento_id, fecha, referencia, proveedor_tipo_doc, proveedor_doc,
				proveedor_nombre, proveedor_email, moneda, condicion_pago, plazo_entrega, validez, observaciones, gravada, no_gravada, igv, total)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17) RETURNING id`,
			empresa, q.ID, c.Fecha, c.Referencia, c.ProveedorTipoDoc, c.ProveedorDoc, c.ProveedorNombre, c.ProveedorEmail, c.Moneda,
			c.CondicionPago, c.PlazoEntrega, nullFecha(c.Validez), c.Observaciones, c.Gravada, c.NoGravada, c.IGV, c.Total).Scan(&id)
		if err != nil {
			return 0, err
		}
	} else {
		t, err := tx.Exec(ctx, `UPDATE cotizaciones SET fecha=$4, referencia=$5, proveedor_tipo_doc=$6, proveedor_doc=$7, proveedor_nombre=$8,
				proveedor_email=$9, moneda=$10, condicion_pago=$11, plazo_entrega=$12, validez=$13, observaciones=$14, gravada=$15,
				no_gravada=$16, igv=$17, total=$18
			WHERE id=$1 AND empresa_id=$2 AND requerimiento_id=$3`,
			id, empresa, q.ID, c.Fecha, c.Referencia, c.ProveedorTipoDoc, c.ProveedorDoc, c.ProveedorNombre, c.ProveedorEmail, c.Moneda,
			c.CondicionPago, c.PlazoEntrega, nullFecha(c.Validez), c.Observaciones, c.Gravada, c.NoGravada, c.IGV, c.Total)
		if err != nil {
			return 0, err
		}
		if t.RowsAffected() == 0 {
			return 0, contab.ValidationError{"la cotización no existe"}
		}
		if _, err := tx.Exec(ctx, `DELETE FROM cotizaciones_lineas WHERE cotizacion_id=$1`, id); err != nil {
			return 0, err
		}
	}
	for _, p := range precios {
		if _, err := tx.Exec(ctx, `INSERT INTO cotizaciones_lineas (cotizacion_id, linea, valor_unitario, tipo_igv, subtotal, igv, total)
			VALUES ($1,$2,$3,$4,$5,$6,$7)`, id, p.Linea, p.ValorUnitario, p.TipoIGV, p.Subtotal, p.IGV, p.Total); err != nil {
			return 0, err
		}
	}
	return id, tx.Commit(ctx)
}

// EliminarCotizacion deletes a quote no order was made from.
func (s *Service) EliminarCotizacion(ctx context.Context, empresa int, id int64) (int64, error) {
	c, q, err := s.Cotizacion(ctx, empresa, id)
	if err != nil {
		return 0, err
	}
	if c.Elegida {
		return q.ID, contab.ValidationError{"se hizo una orden de compra con esta cotización"}
	}
	_, err = s.pool.Exec(ctx, `DELETE FROM cotizaciones WHERE id=$1 AND empresa_id=$2`, id, empresa)
	return q.ID, err
}

// ---- cuadro comparativo ----

// Celda is a quote's price for a requisition line in the comparison.
type Celda struct {
	ValorUnitario string
	Total         money.Amount
	Cotizada      bool
	Menor         bool // the lowest price for the line
}

// Fila is a requisition line across all quotes.
type Fila struct {
	Linea  RequerimientoLinea
	Celdas []Celda
}

// Comparativo sets the quotes of a requisition side by side.
type Comparativo struct {
	Cotizaciones []Cotizacion
	Filas        []Fila
	MismaMoneda  bool // the lowest prices are marked only when all quotes share a currency
	Mejor        int  // the cheapest quote pricing every line, -1 if none does
}

// Comparar builds the comparison of a requisition's quotes.
func Comparar(q Requerimiento) Comparativo {
	cmp := Comparativo{Cotizaciones: q.Cotizaciones, MismaMoneda: true, Mejor: -1}
	for i, c := range q.Cotizaciones {
		if c.Moneda != q.Cotizaciones[0].Moneda {
			cmp.MismaMoneda = false
		}
		if c.Completa() && (cmp.Mejor < 0 || c.Total < q.Cotizaciones[cmp.Mejor].Total) {
			cmp.Mejor = i
		}
	}
	if !cmp.MismaMoneda {
		cmp.Mejor = -1
	}
	for j, l := range q.Lineas {
		f := Fila{Linea: l}
		menor := -1
		for i, c := range q.Cotizaciones {
			p := c.Precios[j]
			f.Celdas = append(f.Celdas, Celda{ValorUnitario: p.ValorUnitario, Total: p.Total, Cotizada: p.ValorUnitario != ""})
			if p.ValorUnitario != "" && (menor < 0 || p.Subtotal < q.Cotizaciones[menor].Precios[j].Subtotal) {
				menor = i
			}
		}
		if menor >= 0 && cmp.MismaMoneda && len(q.Cotizaciones) > 1 {
			f.Celdas[menor].Menor = true
		}
		cmp.Filas = append(cmp.Filas, f)
	}
	return cmp
}

// GenerarOrden makes the purchase order from the quote chosen for an
// approved requisition: the quoted lines at its prices, the requisition's
// cost center, and delivery after the quote's lead time.
func (s *Service) GenerarOrden(ctx context.Context, empresa, usuario int, cotizacion int64, hoy time.Time) (int64, error) {
	c, q, err := s.Cotizacion(ctx, empresa, cotizacion)
	if err != nil {
		return 0, err
	}
	if !q.Cotizable() {
		return 0, contab.ValidationError{"el requerimiento no está aprobado o ya tiene orden de compra"}
	}
	if !c.Validez.IsZero() && c.Validez.Before(hoy) {
		return 0, contab.ValidationError{"la cotización ya no está vigente: pida una nueva al proveedor"}
	}
	o := Orden{Fecha: hoy, ProveedorTipoDoc: c.ProveedorTipoDoc, ProveedorDoc: c.ProveedorDoc, ProveedorNombre: c.ProveedorNombre,
		ProveedorEmail: c.ProveedorEmail, Moneda: c.Moneda, CondicionPago: c.CondicionPago, RequerimientoID: q.ID, CotizacionID: c.ID,
		Observaciones: "Requerimiento " + q.Codigo() + "."}
	if c.Referencia != "" {
		o.Observaciones += " Su cotización " + c.Referencia + "."
	}
	if c.PlazoEntrega > 0 {
		o.FechaEntrega = hoy.AddDate(0, 0, c.PlazoEntrega)
	}
	if o.CondicionPago == "" {
		cfg, err := s.Config(ctx, empresa)
		if err != nil {
			return 0, err
		}
		o.CondicionPago = cfg.CondicionPago
	}
	for j, l := range q.Lineas {
		p := c.Precios[j]
		if p.ValorUnitario == "" {
			continue
		}
		o.Lineas = append(o.Lineas, Linea{Producto: l.Producto, Descripcion: l.Descripcion, Unidad: l.Unidad, Cantidad: l.Cantidad,
			ValorUnitario: p.ValorUnitario, TipoIGV: p.TipoIGV, CentroCosto: q.CentroCosto})
	}
	return s.Guardar(ctx, empresa, usuario, o)
}

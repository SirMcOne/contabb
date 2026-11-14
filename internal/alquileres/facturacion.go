package alquileres

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"contabb/internal/contab"
	"contabb/internal/facturacion"
	"contabb/internal/localization/pe/cpe"
	"contabb/internal/money"
)

// Facturador saves and issues electronic vouchers (facturacion.Service).
type Facturador interface {
	Guardar(ctx context.Context, empresa, usuario int, id int64, v cpe.Comprobante) (int64, error)
	Emitir(ctx context.Context, empresa, usuario int, id int64) (string, error)
}

// porFacturar is the condition on instalments (q) still to invoice: pending,
// or invoiced by a voucher that was deleted, voided or rejected.
const porFacturar = `(q.estado = 'pendiente' OR (q.estado = 'facturada' AND (q.cpe_id IS NULL OR EXISTS (SELECT 1 FROM cpe v
	WHERE v.id = q.cpe_id AND v.estado IN ('anulado', 'rechazado')))))`

// PorFacturar is what a company invoices to the tenant of a contract for
// a month: its instalments of that month.
type PorFacturar struct {
	Contrato Contrato
	Cuotas   []Cuota
	Subtotal money.Amount // before IGV
}

// Pendientes lists, by contract, the instalments of a month that a
// company still has to invoice, in contracts in force or ended after the
// month began.
func (s *Service) Pendientes(ctx context.Context, empresa int, periodo time.Time) ([]PorFacturar, error) {
	rows, err := s.pool.Query(ctx, `SELECT q.id, q.concepto_id, k.descripcion, k.empresa_id, e.codigo || ' · ' || e.nombre, q.periodo, q.vencimiento,
			q.importe, k.afecto_igv, q.estado, COALESCE(q.cpe_id, 0), q.contrato_id
		FROM contrato_cuotas q JOIN contrato_conceptos k ON k.id = q.concepto_id JOIN empresas e ON e.id = k.empresa_id
		JOIN contratos c ON c.id = q.contrato_id
		WHERE k.empresa_id=$1 AND q.periodo=$2 AND c.estado <> 'borrador' AND `+porFacturar+`
		ORDER BY c.codigo, k.id`, empresa, inicioMes(periodo))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	por := map[int64]*PorFacturar{}
	var orden []int64
	for rows.Next() {
		var q Cuota
		var contrato int64
		if err := rows.Scan(&q.ID, &q.ConceptoID, &q.Concepto, &q.EmpresaID, &q.Empresa, &q.Periodo, &q.Vencimiento, &q.Importe, &q.AfectoIGV,
			&q.Estado, &q.CpeID, &contrato); err != nil {
			return nil, err
		}
		if por[contrato] == nil {
			por[contrato] = &PorFacturar{}
			orden = append(orden, contrato)
		}
		por[contrato].Cuotas = append(por[contrato].Cuotas, q)
		por[contrato].Subtotal += q.Importe
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var out []PorFacturar
	for _, id := range orden {
		c, err := s.Contrato(ctx, id)
		if err != nil {
			return nil, err
		}
		p := *por[id]
		p.Contrato = c
		out = append(out, p)
	}
	return out, nil
}

// ResultadoFacturacion sums up a run of Facturar.
type ResultadoFacturacion struct {
	Creados  int
	Emitidos int
	Avisos   []string
}

// Facturar creates, in a company, one electronic voucher per contract for
// the month's instalments it invoices (only the contracts given, or all
// when none): a factura to a tenant with RUC, a boleta otherwise, under
// the company's first active series of that type, dated fecha, one line
// per concept. The instalments are tied to their voucher; if it is later
// voided or rejected they can be invoiced again. With emitir, each voucher
// is also sent (to the channel configured in Facturación); one that cannot
// be sent stays as a draft and the reason is reported.
func (s *Service) Facturar(ctx context.Context, fac Facturador, empresa, usuario int, periodo, fecha time.Time, contratos []int64,
	emitir bool) (ResultadoFacturacion, error) {
	var res ResultadoFacturacion
	if fecha.IsZero() {
		return res, contab.ValidationError{"indique la fecha de emisión"}
	}
	pend, err := s.Pendientes(ctx, empresa, periodo)
	if err != nil {
		return res, err
	}
	elegidos := map[int64]bool{}
	for _, id := range contratos {
		elegidos[id] = true
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return res, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(7104, $1)`, empresa); err != nil {
		return res, err
	}
	type creado struct {
		id   int64
		desc string
		ids  []int64
	}
	var creados []creado
	for _, p := range pend {
		if len(elegidos) > 0 && !elegidos[p.Contrato.ID] {
			continue
		}
		comp, err := s.comprobante(ctx, tx, empresa, p, periodo, fecha)
		if err != nil {
			res.Avisos = append(res.Avisos, fmt.Sprintf("%s: %s", p.Contrato.Codigo, mensaje(err)))
			continue
		}
		id, err := fac.Guardar(ctx, empresa, usuario, 0, comp)
		if err != nil {
			res.Avisos = append(res.Avisos, fmt.Sprintf("%s: %s", p.Contrato.Codigo, mensaje(err)))
			continue
		}
		var ids []int64
		for _, q := range p.Cuotas {
			ids = append(ids, q.ID)
		}
		if _, err := tx.Exec(ctx, `UPDATE contrato_cuotas SET estado='facturada', cpe_id=$2 WHERE id = ANY($1)`, ids, id); err != nil {
			return res, err
		}
		creados = append(creados, creado{id, p.Contrato.Codigo, ids})
		res.Creados++
	}
	if err := tx.Commit(ctx); err != nil {
		return res, err
	}
	if emitir {
		for _, c := range creados {
			if _, err := fac.Emitir(ctx, empresa, usuario, c.id); err != nil {
				res.Avisos = append(res.Avisos, fmt.Sprintf("%s: el comprobante quedó en borrador: %s", c.desc, mensaje(err)))
				continue
			}
			res.Emitidos++
		}
	}
	return res, nil
}

func mensaje(err error) string {
	if v, ok := err.(contab.ValidationError); ok {
		return v.Error()
	}
	return err.Error()
}

var meses = []string{"", "ENERO", "FEBRERO", "MARZO", "ABRIL", "MAYO", "JUNIO", "JULIO", "AGOSTO", "SETIEMBRE", "OCTUBRE", "NOVIEMBRE", "DICIEMBRE"}

// comprobante builds the voucher of a contract's instalments.
func (s *Service) comprobante(ctx context.Context, tx pgx.Tx, empresa int, p PorFacturar, periodo, fecha time.Time) (cpe.Comprobante, error) {
	c := p.Contrato
	tipo := cpe.Boleta
	if c.InquilinoTipoDoc == "6" {
		tipo = cpe.Factura
		if strings.TrimSpace(c.InquilinoDireccion) == "" {
			return cpe.Comprobante{}, contab.ValidationError{"registre la dirección del inquilino (la factura la exige)"}
		}
	}
	var serie string
	tx.QueryRow(ctx, `SELECT serie FROM series WHERE empresa_id=$1 AND tipo=$2 AND activo ORDER BY serie LIMIT 1`, empresa, tipo).Scan(&serie)
	if serie == "" {
		return cpe.Comprobante{}, contab.ValidationError{fmt.Sprintf("la empresa no tiene una serie activa de %s", strings.ToLower(cpe.NombreTipo[tipo]))}
	}
	vence := fecha
	cuotas := append([]Cuota{}, p.Cuotas...)
	sort.Slice(cuotas, func(i, j int) bool { return cuotas[i].ConceptoID < cuotas[j].ConceptoID })
	var items []cpe.Item
	for _, q := range cuotas {
		if q.Vencimiento.After(vence) {
			vence = q.Vencimiento
		}
		desc := fmt.Sprintf("%s - %s %d", q.Concepto, meses[q.Periodo.Month()], q.Periodo.Year())
		// a partial month says which days it charges
		desde, hasta := q.Periodo, finMes(q.Periodo)
		if c.Inicio.After(desde) {
			desde = c.Inicio
		}
		if c.Termino().Before(hasta) {
			hasta = c.Termino()
		}
		if !desde.Equal(q.Periodo) || !hasta.Equal(finMes(q.Periodo)) {
			desc += fmt.Sprintf(" (DEL %s AL %s)", desde.Format("02/01"), hasta.Format("02/01"))
		}
		igv := cpe.IGVGravado
		if !q.AfectoIGV {
			igv = cpe.IGVInafecto
		}
		items = append(items, cpe.Item{Unidad: "ZZ", Descripcion: desc, Cantidad: "1", ValorUnitario: q.Importe.String(), TipoIGV: igv})
	}
	return cpe.Comprobante{Tipo: tipo, Serie: serie, FechaEmision: fecha.Format("2006-01-02"), FechaVencimiento: vence.Format("2006-01-02"),
		ClienteTipoDoc: c.InquilinoTipoDoc, ClienteDoc: c.InquilinoDoc, ClienteNombre: c.InquilinoNombre, ClienteDireccion: c.InquilinoDireccion,
		ClienteEmail: c.InquilinoEmail, Moneda: "PEN", Operacion: 1, PorcentajeIGV: facturacion.TasaIGVEn(ctx, tx, empresa, fecha),
		Observaciones: fmt.Sprintf("CONTRATO %s - %s %d", c.Codigo, meses[periodo.Month()], periodo.Year()), Items: items}, nil
}

// AvisoCausalidad is a co-owned unit whose depreciation a company carries
// without taking part in a contract in force over it that month.
type AvisoCausalidad struct {
	UnidadID int64
	Numero   string
	Inmueble string
}

// AvisosCausalidad lists the co-owned units where the company is an owner
// of a share it classifies as investment property, holds components still
// in the register, and invoices no concept of any contract covering any
// day of the month: depreciating them without income from its share may
// be questioned as a free transfer between related companies (it is a
// warning, not a block).
func (s *Service) AvisosCausalidad(ctx context.Context, empresa, anio, mes int) ([]AvisoCausalidad, error) {
	ini := time.Date(anio, time.Month(mes), 1, 0, 0, 0, 0, time.UTC)
	rows, err := s.pool.Query(ctx, `SELECT u.id, u.numero, i.codigo FROM unidad_cuotas q JOIN unidades u ON u.id = q.unidad_id
			JOIN inmuebles i ON i.id = u.inmueble_id
		WHERE q.empresa_id = $1 AND q.rol = 'propietaria' AND q.clasificacion = 'inversion'
			AND (SELECT count(*) FROM unidad_cuotas p WHERE p.unidad_id = u.id AND p.rol = 'propietaria') > 1
			AND EXISTS (SELECT 1 FROM activos a WHERE a.unidad_id = u.id AND a.empresa_id = $1 AND a.fecha_inicio_uso <= $3
				AND NOT EXISTS (SELECT 1 FROM activos_bajas b WHERE b.activo_id = a.id AND b.fecha < $2))
			AND NOT EXISTS (SELECT 1 FROM contratos c JOIN contrato_unidades x ON x.contrato_id = c.id
				JOIN contrato_conceptos k ON k.contrato_id = c.id
				WHERE x.unidad_id = u.id AND k.empresa_id = $1 AND (k.unidad_id IS NULL OR k.unidad_id = u.id)
					AND c.estado <> 'borrador' AND c.inicio <= $3 AND COALESCE(c.fecha_termino, c.fin) >= $2)
		ORDER BY i.codigo, u.numero`, empresa, ini, finMes(ini))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[AvisoCausalidad])
}

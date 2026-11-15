package pos

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"contabb/internal/contab"
	"contabb/internal/localization/pe/cpe"
	"contabb/internal/money"
)

// ---- áreas ----

// Area groups what a business sells (kitchen, bar, counter) for reports,
// with the cost centre of its sales and the warehouse its goods leave from.
type Area struct {
	Codigo, Descripcion string
	CentroCosto         string
	Almacen             string // empty: the till's
	Comanda             bool   // its items print a kitchen ticket
	Activo              bool
}

func (s *Service) Areas(ctx context.Context, empresa int, soloActivas bool) ([]Area, error) {
	rows, err := s.pool.Query(ctx, `SELECT codigo, descripcion, centro_costo, almacen, comanda, activo FROM pos_areas
		WHERE empresa_id=$1 AND (activo OR NOT $2) ORDER BY codigo`, empresa, soloActivas)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Area])
}

// areasPorCodigo reads the active areas, by code.
func (s *Service) areasPorCodigo(ctx context.Context, empresa int) (map[string]Area, error) {
	list, err := s.Areas(ctx, empresa, true)
	m := map[string]Area{}
	for _, a := range list {
		m[a.Codigo] = a
	}
	return m, err
}

// GuardarArea creates or changes an area.
func (s *Service) GuardarArea(ctx context.Context, empresa int, a Area) error {
	a.Codigo, a.Descripcion = strings.ToUpper(strings.TrimSpace(a.Codigo)), strings.TrimSpace(a.Descripcion)
	a.CentroCosto, a.Almacen = strings.ToUpper(strings.TrimSpace(a.CentroCosto)), strings.ToUpper(strings.TrimSpace(a.Almacen))
	var errs contab.ValidationError
	if a.Codigo == "" || a.Descripcion == "" {
		errs = append(errs, "indique el código y la descripción del área")
	}
	if a.CentroCosto != "" {
		var ok bool
		s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM tablas_generales WHERE empresa_id=$1 AND tabla=$2 AND clave=$3)`,
			empresa, contab.TablaCentrosCosto, a.CentroCosto).Scan(&ok)
		if !ok {
			errs = append(errs, "el centro de costo "+a.CentroCosto+" no existe")
		}
	}
	if a.Almacen != "" && !s.almacenActivo(ctx, empresa, a.Almacen) {
		errs = append(errs, "el almacén "+a.Almacen+" no existe o no está activo")
	}
	if len(errs) > 0 {
		return errs
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO pos_areas (empresa_id, codigo, descripcion, centro_costo, almacen, comanda, activo)
		VALUES ($1,$2,$3,$4,$5,$6,$7)
		ON CONFLICT (empresa_id, codigo) DO UPDATE SET descripcion=EXCLUDED.descripcion, centro_costo=EXCLUDED.centro_costo,
			almacen=EXCLUDED.almacen, comanda=EXCLUDED.comanda, activo=EXCLUDED.activo`,
		empresa, a.Codigo, a.Descripcion, a.CentroCosto, a.Almacen, a.Comanda, a.Activo)
	return err
}

func (s *Service) almacenActivo(ctx context.Context, empresa int, codigo string) bool {
	var ok bool
	s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM almacenes WHERE empresa_id=$1 AND codigo=$2 AND activo)`, empresa, codigo).Scan(&ok)
	return ok
}

// cuentaImputable checks an account of the chart that takes entries.
func (s *Service) cuentaImputable(ctx context.Context, empresa int, cuenta, nombre string) string {
	if cuenta == "" {
		return ""
	}
	var ok bool
	s.pool.QueryRow(ctx, `SELECT imputable AND activo FROM cuentas WHERE empresa_id=$1 AND codigo=$2`, empresa, cuenta).Scan(&ok)
	if !ok {
		return fmt.Sprintf("%s: la cuenta %s no existe o no admite movimiento", nombre, cuenta)
	}
	return ""
}

// primero is the first value that is not empty.
func primero(v ...string) string {
	for _, x := range v {
		if x != "" {
			return x
		}
	}
	return ""
}

// ---- stock ----

// controlStock checks the stocked goods of a sale against what is left in
// their warehouse, less what earlier sales of the till still hold as
// drafts (they move the kardex only once accepted). It warns or refuses as
// the setup says.
func (s *Service) controlStock(ctx context.Context, empresa int, comp cpe.Comprobante) (string, error) {
	cfg, err := s.Config(ctx, empresa)
	if err != nil || cfg.Stock == StockPermitir || !s.inv.Activo(ctx, empresa) {
		return "", err
	}
	icfg, err := s.inv.Config(ctx, empresa)
	if err != nil {
		return "", err
	}
	type clave struct{ producto, almacen string }
	pedido := map[clave]float64{}
	var orden []clave
	var codigos []string
	for _, it := range comp.Items {
		k := clave{it.Producto, primero(it.Almacen, icfg.Almacen)}
		if _, ok := pedido[k]; !ok {
			orden = append(orden, k)
			codigos = append(codigos, it.Producto)
		}
		var q float64
		fmt.Sscan(it.Cantidad, &q)
		pedido[k] += q
	}
	inventariables := map[string]bool{}
	rows, err := s.pool.Query(ctx, `SELECT codigo FROM productos WHERE empresa_id=$1 AND inventariable AND codigo = ANY($2)`, empresa, codigos)
	if err != nil {
		return "", err
	}
	for rows.Next() {
		var c string
		rows.Scan(&c)
		inventariables[c] = true
	}
	rows.Close()
	var faltan []string
	for _, k := range orden {
		if !inventariables[k.producto] {
			continue
		}
		calc, err := s.inv.Calcular(ctx, empresa, hoy(), k.producto)
		if err != nil {
			return "", err
		}
		var hay float64
		for _, e := range calc.Existencias {
			if e.Producto == k.producto && e.Almacen == k.almacen {
				hay += e.Cantidad
			}
		}
		var borradores float64
		s.pool.QueryRow(ctx, `SELECT COALESCE(sum((it.x->>'cantidad')::numeric), 0)::float8
			FROM pos_ventas v JOIN cpe c ON c.id = v.cpe_id CROSS JOIN LATERAL jsonb_array_elements(c.datos->'items') it(x)
			WHERE v.empresa_id=$1 AND c.estado NOT IN ('aceptado', 'baja_pendiente', 'rechazado', 'anulado')
				AND upper(it.x->>'producto') = $2 AND COALESCE(NULLIF(it.x->>'almacen', ''), $4) = $3`,
			empresa, k.producto, k.almacen, icfg.Almacen).Scan(&borradores)
		if libre := hay - borradores; pedido[k] > libre+1e-9 {
			faltan = append(faltan, fmt.Sprintf("%s (quedan %s en %s)", k.producto, cantidad(libre), primero(k.almacen, "el almacén")))
		}
	}
	switch {
	case len(faltan) == 0:
		return "", nil
	case cfg.Stock == StockBloquear:
		return "", contab.ValidationError{"no hay stock suficiente de " + strings.Join(faltan, ", ")}
	}
	return "Stock insuficiente: " + strings.Join(faltan, ", ") + ".", nil
}

func cantidad(q float64) string {
	return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.4f", q), "0"), ".")
}

// ---- diferencia de caja ----

// ContabilizarDiferencia posts the cash short or over of a closed shift, in
// soles and in dollars: the shortage debits its account against the till's
// cash (the dollar cash, for the dollars), the surplus the other way round.
// Missing setup is a notice, so the shift still closes; the difference can
// be posted later.
func (s *Service) ContabilizarDiferencia(ctx context.Context, empresa, usuario int, turno int64) (string, error) {
	r, err := s.Turno(ctx, empresa, turno)
	if err != nil {
		return "", err
	}
	if r.Cerrado == nil {
		return "", contab.ValidationError{"cierre el turno antes de contabilizar su diferencia"}
	}
	soles, err := s.diferenciaCaja(ctx, empresa, usuario, r, "PEN")
	if err != nil {
		return "", err
	}
	dolares, err := s.diferenciaCaja(ctx, empresa, usuario, r, "USD")
	return strings.TrimSpace(soles + " " + dolares), err
}

// diferenciaCaja posts the short or over of one currency of a closed shift.
func (s *Service) diferenciaCaja(ctx context.Context, empresa, usuario int, r Resumen, moneda string) (string, error) {
	hecho, dif, columna, en, simbolo, voucher := r.AsientoDiferencia, r.Diferencia(), "diferencia_comprobante_id", "", "", "MN"
	if moneda == "USD" {
		hecho, dif, columna, en, simbolo, voucher = r.AsientoDiferenciaUSD, r.DiferenciaUSD(), "diferencia_usd_comprobante_id", " en dólares", "US$ ", "US"
	}
	if hecho != nil || dif == 0 {
		return "", nil
	}
	cfg, err := s.Config(ctx, empresa)
	if err != nil {
		return "", err
	}
	que, cuenta := "faltante", cfg.CtaFaltante
	if dif > 0 {
		que, cuenta = "sobrante", cfg.CtaSobrante
	}
	sin := fmt.Sprintf("El %s de caja%s (%s%s) no se contabilizó: ", que, en, simbolo, abs(dif).Display())
	if cuenta == "" {
		return sin + "indique la cuenta de " + que + "s en la configuración del punto de venta.", nil
	}
	ccfg, err := s.crm.Config(ctx, empresa)
	if err != nil {
		return "", err
	}
	if ccfg.SubdiarioCobros == "" {
		return sin + "indique el subdiario de cobranzas en la configuración de ventas.", nil
	}
	var cajaCta, cajaAnexo string
	q := `SELECT cta_efectivo, anexo_efectivo FROM pos_cajas WHERE id=$1`
	if moneda == "USD" {
		q = `SELECT cta_efectivo_me, anexo_efectivo_me FROM pos_cajas WHERE id=$1`
	}
	s.pool.QueryRow(ctx, q, r.CajaID).Scan(&cajaCta, &cajaAnexo)
	if cajaCta == "" {
		return sin + "indique la cuenta de efectivo en dólares de la caja.", nil
	}
	if cajaAnexo == "" {
		s.pool.QueryRow(ctx, `SELECT anexo_codigo FROM comprobante_lineas WHERE empresa_id=$1 AND cuenta=$2 AND anexo_codigo <> ''
			ORDER BY comprobante_id DESC LIMIT 1`, empresa, cajaCta).Scan(&cajaAnexo)
	}
	glosa := strings.ToUpper(fmt.Sprintf("%s CAJA %s%s TURNO %d", que, r.CajaCodigo, map[string]string{"USD": " US$"}[moneda], r.ID))
	dh := [2]string{"D", "H"} // shortage: debit the shortage, credit the cash
	if dif > 0 {
		dh = [2]string{"H", "D"}
	}
	c := r.Cerrado.In(peru)
	in := contab.VoucherInput{Subdiario: ccfg.SubdiarioCobros, Fecha: time.Date(c.Year(), c.Month(), c.Day(), 0, 0, 0, 0, time.UTC),
		Moneda: voucher, Conversion: contab.ConvVenta, Glosa: glosa, Lines: []contab.LineInput{
			{Cuenta: cuenta, DH: dh[0], Importe: abs(dif), Glosa: glosa},
			{Cuenta: cajaCta, AnexoCodigo: cajaAnexo, DH: dh[1], Importe: abs(dif), Glosa: glosa},
		}}
	if moneda == "USD" {
		in.Conversion = contab.ConvCompra
	}
	id, err := s.contab.Save(ctx, empresa, usuario, in)
	var ve contab.ValidationError
	if errors.As(err, &ve) {
		return sin + ve.Error() + ". Corrija la configuración y contabilícelo desde el turno.", nil
	}
	if err != nil {
		return "", err
	}
	if _, err := s.pool.Exec(ctx, `UPDATE pos_turnos SET `+columna+`=$3 WHERE id=$1 AND empresa_id=$2`, r.ID, empresa, id); err != nil {
		return "", err
	}
	return fmt.Sprintf("Se contabilizó el %s de caja%s de %s%s.", que, en, simbolo, abs(dif).Display()), nil
}

func abs(a money.Amount) money.Amount {
	if a < 0 {
		return -a
	}
	return a
}

// ---- desgloses del turno ----

// Desglose is a line of a shift's breakdown: what was sold under a key.
type Desglose struct {
	Clave, Nombre string
	Ventas        int // vouchers; for warehouses and areas, the lines
	Total         money.Amount
	Moneda        string // of the total: the sales in each currency go apart
}

var nombreDocumento = map[string]string{cpe.Factura: "Facturas", cpe.Boleta: "Boletas", cpe.NotaCredito: "Notas de crédito",
	cpe.NotaDebito: "Notas de débito", "OV": "Notas de venta", "AN": "Adelantos", "HA": "Cargos a habitación"}

// desglosar fills the shift's sales by kind of document, by warehouse and
// by area.
func (s *Service) desglosar(ctx context.Context, empresa int, r *Resumen) error {
	rows, err := s.pool.Query(ctx, `SELECT CASE WHEN v.anticipo_doc <> '' THEN 'AN'
			WHEN EXISTS (SELECT 1 FROM pos_pagos p WHERE p.venta_id = v.id AND p.medio = '`+MedioHabitacion+`') THEN 'HA'
			ELSE COALESCE(c.tipo, 'OV') END, count(*)::int, sum(v.total), v.moneda
		FROM pos_ventas v LEFT JOIN cpe c ON c.id = v.cpe_id
		WHERE v.turno_id=$1 GROUP BY 1, 4 ORDER BY 4 DESC, 1`, r.ID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var d Desglose
		if err := rows.Scan(&d.Clave, &d.Ventas, &d.Total, &d.Moneda); err != nil {
			rows.Close()
			return err
		}
		d.Nombre = primero(nombreDocumento[d.Clave], d.Clave)
		r.PorDocumento = append(r.PorDocumento, d)
	}
	rows.Close()
	// lines of the shift's vouchers, with the warehouse a stocked good left
	// from and the area
	lineas := `SELECT CASE WHEN p.inventariable THEN COALESCE(NULLIF(it.x->>'almacen', ''),
				(SELECT almacen FROM inventario_config WHERE empresa_id=$2), '') ELSE '' END AS almacen,
			COALESCE(it.x->>'area', '') AS area, (it.x->>'total')::numeric AS total, v.moneda
		FROM pos_ventas v LEFT JOIN cpe c ON c.id = v.cpe_id LEFT JOIN ordenes_venta o ON o.id = v.orden_id
			CROSS JOIN LATERAL jsonb_array_elements(COALESCE(c.datos, o.datos)->'items') it(x)
			LEFT JOIN productos p ON p.empresa_id = $2 AND p.codigo = upper(it.x->>'producto')
		WHERE v.turno_id=$1`
	for _, g := range []struct {
		col, tabla, vacio string
		dest              *[]Desglose
	}{{"almacen", "almacenes", "Sin almacén (servicios y no inventariables)", &r.PorAlmacen},
		{"area", "pos_areas", "Sin área", &r.PorArea}} {
		rows, err := s.pool.Query(ctx, `WITH l AS (`+lineas+`)
			SELECT l.`+g.col+`, COALESCE(x.descripcion, ''), count(*)::int, round(sum(l.total), 2)::text, l.moneda
			FROM l LEFT JOIN `+g.tabla+` x ON x.empresa_id = $2 AND x.codigo = l.`+g.col+`
			GROUP BY 1, 2, 5`, r.ID, empresa)
		if err != nil {
			return err
		}
		for rows.Next() {
			var d Desglose
			var total string
			if err := rows.Scan(&d.Clave, &d.Nombre, &d.Ventas, &total, &d.Moneda); err != nil {
				rows.Close()
				return err
			}
			d.Total, _ = money.ParseAmount(total)
			switch {
			case d.Clave == "":
				d.Nombre = g.vacio
			case d.Nombre == "":
				d.Nombre = d.Clave
			}
			*g.dest = append(*g.dest, d)
		}
		rows.Close()
		sort.Slice(*g.dest, func(i, j int) bool {
			a, b := (*g.dest)[i], (*g.dest)[j]
			if a.Moneda != b.Moneda {
				return a.Moneda == "PEN"
			}
			return a.Total > b.Total
		})
	}
	return nil
}

// VentaArea is what the tills sold in an area between two dates.
type VentaArea struct {
	Area, Nombre, CentroCosto string
	Lineas                    int
	Total                     money.Amount // sales value, before taxes
}

// VentasPorArea sums the lines of the till vouchers accepted and the
// sales orders issued at the tills between two dates (their own vouchers
// are left out) by area and cost centre, in soles (a voucher in dollars at
// its own rate, SUNAT's); credit notes subtract.
func (s *Service) VentasPorArea(ctx context.Context, empresa int, desde, hasta time.Time) ([]VentaArea, error) {
	rows, err := s.pool.Query(ctx, `WITH l AS (
			SELECT CASE WHEN c.tipo = '07' THEN -1 ELSE 1 END * CASE WHEN c.datos->>'moneda' = 'USD' THEN (c.datos->>'tipo_cambio')::numeric
				ELSE 1 END AS signo, it.x
			FROM pos_ventas v JOIN cpe c ON c.id = v.cpe_id CROSS JOIN LATERAL jsonb_array_elements(c.datos->'items') it(x)
			WHERE v.empresa_id=$1 AND c.estado IN ('aceptado', 'baja_pendiente') AND c.fecha_emision BETWEEN $2 AND $3
			UNION ALL
			SELECT 1, it.x
			FROM pos_ventas v JOIN ordenes_venta o ON o.id = v.orden_id CROSS JOIN LATERAL jsonb_array_elements(o.datos->'items') it(x)
			WHERE v.empresa_id=$1 AND NOT o.anulada AND o.fecha BETWEEN $2 AND $3
		)
		SELECT COALESCE(l.x->>'area', ''), COALESCE(a.descripcion, ''), COALESCE(l.x->>'centro_costo', ''),
			count(*)::int, round(sum(l.signo * (l.x->>'subtotal')::numeric), 2)::text
		FROM l LEFT JOIN pos_areas a ON a.empresa_id = $1 AND a.codigo = l.x->>'area'
		GROUP BY 1, 2, 3 ORDER BY 1, 3`, empresa, desde, hasta)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (VentaArea, error) {
		var x VentaArea
		var total string
		err := r.Scan(&x.Area, &x.Nombre, &x.CentroCosto, &x.Lineas, &total)
		x.Total, _ = money.ParseAmount(total)
		if x.Area == "" {
			x.Nombre = "Sin área"
		}
		return x, err
	})
}

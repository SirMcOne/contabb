package inventario

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"contabb/internal/contab"
	"contabb/internal/money"
)

// LineaCosteo is a pair of accounts the month's cost entry moves.
type LineaCosteo struct {
	Concepto    string
	CuentaDebe  string
	CuentaHaber string
	Importe     money.Amount
}

// Costeo is the month's cost entry: cost of sales, returns from customers,
// count differences, production and other exits, at the cost the kardex
// gave them.
type Costeo struct {
	Anio, Mes     int
	Lineas        []LineaCosteo
	Total         money.Amount
	Faltan        []string // what is missing to post it
	ComprobanteID int64    // the entry posted, while valid
	Calculado     time.Time
}

func finDeMes(anio, mes int) time.Time {
	return time.Date(anio, time.Month(mes)+1, 0, 0, 0, 0, 0, time.UTC)
}

// Costear computes the month's cost entry from the kardex.
func (s *Service) Costear(ctx context.Context, empresa, anio, mes int) (*Costeo, error) {
	cfg, err := s.Config(ctx, empresa)
	if err != nil {
		return nil, err
	}
	calc, err := s.Calcular(ctx, empresa, finDeMes(anio, mes), "")
	if err != nil {
		return nil, err
	}
	type cuentas struct{ existencias, costo string }
	cat := map[string]cuentas{}
	rows, err := s.pool.Query(ctx, `SELECT p.codigo, COALESCE(c.cuenta_existencias, ''), COALESCE(c.cuenta_costo, '')
		FROM productos p LEFT JOIN catalogo_categorias c ON c.empresa_id = p.empresa_id AND c.codigo = p.categoria
		WHERE p.empresa_id=$1 AND p.inventariable`, empresa)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var p string
		var c cuentas
		if err := rows.Scan(&p, &c.existencias, &c.costo); err != nil {
			rows.Close()
			return nil, err
		}
		cat[p] = c
	}
	rows.Close()

	co := &Costeo{Anio: anio, Mes: mes}
	type clave struct{ concepto, debe, haber string }
	sumas := map[clave]money.Amount{}
	faltan := map[string]bool{}
	falta := func(m string) { faltan[m] = true }
	for _, m := range calc.Movs {
		if m.Transferencia || m.Fecha.Year() != anio || int(m.Fecha.Month()) != mes || m.Total == 0 {
			continue
		}
		c := cat[m.Producto]
		if c.existencias == "" {
			falta(fmt.Sprintf("la cuenta de existencias de la categoría de %s", m.Producto))
		}
		var k clave
		switch {
		case m.Operacion == "01" && m.Tipo == "S":
			if c.costo == "" {
				falta(fmt.Sprintf("la cuenta de costo de ventas de la categoría de %s", m.Producto))
			}
			k = clave{"Costo de ventas", c.costo, c.existencias}
		case m.Operacion == "24" && m.Tipo == "E":
			if c.costo == "" {
				falta(fmt.Sprintf("la cuenta de costo de ventas de la categoría de %s", m.Producto))
			}
			k = clave{"Devoluciones de clientes", c.existencias, c.costo}
		case m.Operacion == "28" && m.Tipo == "S":
			if cfg.CtaFaltantes == "" {
				falta("la cuenta de faltantes de inventario en la configuración")
			}
			k = clave{"Faltantes de inventario", cfg.CtaFaltantes, c.existencias}
		case m.Operacion == "28" && m.Tipo == "E":
			if cfg.CtaSobrantes == "" {
				falta("la cuenta de sobrantes de inventario en la configuración")
			}
			k = clave{"Sobrantes de inventario", c.existencias, cfg.CtaSobrantes}
		case m.Operacion == "10" && m.Tipo == "S":
			if cfg.CtaConsumo == "" {
				falta("la cuenta del consumo en producción en la configuración")
			}
			k = clave{"Consumo en producción", cfg.CtaConsumo, c.existencias}
		case m.Operacion == "19" && m.Tipo == "E":
			if cfg.CtaProduccion == "" {
				falta("la cuenta de la producción terminada en la configuración")
			}
			k = clave{"Producción terminada", c.existencias, cfg.CtaProduccion}
		case m.Tipo == "S" && m.Operacion != "25":
			if cfg.CtaOtrasSalidas == "" {
				falta("la cuenta de otras salidas en la configuración")
			}
			k = clave{"Otras salidas (" + strings.ToLower(NombreOperacion(m.Operacion)) + ")", cfg.CtaOtrasSalidas, c.existencias}
		default:
			// purchases, opening balances and other entries are posted with their own documents
			continue
		}
		sumas[k] += m.Total
	}
	for k, v := range sumas {
		co.Lineas = append(co.Lineas, LineaCosteo{Concepto: k.concepto, CuentaDebe: k.debe, CuentaHaber: k.haber, Importe: v})
		co.Total += v
	}
	sort.Slice(co.Lineas, func(i, j int) bool {
		a, b := co.Lineas[i], co.Lineas[j]
		if a.Concepto != b.Concepto {
			return a.Concepto < b.Concepto
		}
		return a.CuentaDebe+a.CuentaHaber < b.CuentaDebe+b.CuentaHaber
	})
	if cfg.Subdiario == "" {
		falta("el subdiario del costeo en la configuración de inventarios")
	}
	for m := range faltan {
		co.Faltan = append(co.Faltan, m)
	}
	sort.Strings(co.Faltan)
	s.pool.QueryRow(ctx, `SELECT COALESCE(c.id, 0), k.calculado FROM inventario_costeos k LEFT JOIN comprobantes c ON c.id = k.comprobante_id
			AND c.estado = 'V' WHERE k.empresa_id=$1 AND k.anio=$2 AND k.mes=$3`, empresa, anio, mes).Scan(&co.ComprobanteID, &co.Calculado)
	return co, nil
}

// Contabilizar posts (or updates) the month's cost entry, dated the last
// day of the month, in the inventory subdiario. It returns the entry.
func (s *Service) Contabilizar(ctx context.Context, empresa, usuario, anio, mes int) (int64, string, error) {
	co, err := s.Costear(ctx, empresa, anio, mes)
	if err != nil {
		return 0, "", err
	}
	if len(co.Faltan) > 0 {
		return 0, "", contab.ValidationError{"falta " + strings.Join(co.Faltan, "; ")}
	}
	if co.Total == 0 {
		return 0, "", contab.ValidationError{"el mes no tiene salidas ni ajustes que costear"}
	}
	cfg, err := s.Config(ctx, empresa)
	if err != nil {
		return 0, "", err
	}
	fecha := finDeMes(anio, mes)
	var lines []contab.LineInput
	for _, l := range co.Lineas {
		glosa := strings.ToUpper(l.Concepto)
		lines = append(lines, contab.LineInput{Cuenta: l.CuentaDebe, DH: "D", Importe: l.Importe, Glosa: recortar(glosa, 60)},
			contab.LineInput{Cuenta: l.CuentaHaber, DH: "H", Importe: l.Importe, Glosa: recortar(glosa, 60)})
	}
	in := contab.VoucherInput{ID: co.ComprobanteID, Subdiario: cfg.Subdiario, Fecha: fecha, Moneda: "MN", Conversion: contab.ConvVenta,
		Glosa: fmt.Sprintf("COSTO DE VENTAS E INVENTARIOS %02d/%d", mes, anio), Lines: lines}
	// an entry in soles only needs a rate for its dollar columns: take the latest one
	if _, _, err := s.contab.RateFor(ctx, fecha, contab.ConvVenta); err != nil {
		var tc money.Rate
		if err := s.pool.QueryRow(ctx, `SELECT venta FROM tipos_cambio WHERE moneda='US' AND fecha <= $1 ORDER BY fecha DESC LIMIT 1`, fecha).
			Scan(&tc); err != nil || tc <= 0 {
			return 0, "", contab.ValidationError{"registre el tipo de cambio para contabilizar el costeo"}
		}
		in.Conversion, in.TipoCambio = contab.ConvEspecial, tc
	}
	vid, aviso, err := s.contab.SaveWithNotice(ctx, empresa, usuario, in)
	if err != nil {
		return 0, "", err
	}
	_, err = s.pool.Exec(ctx, `INSERT INTO inventario_costeos (empresa_id, anio, mes, comprobante_id, calculado) VALUES ($1,$2,$3,$4,now())
		ON CONFLICT (empresa_id, anio, mes) DO UPDATE SET comprobante_id=EXCLUDED.comprobante_id, calculado=now()`, empresa, anio, mes, vid)
	return vid, aviso, err
}

func recortar(s string, n int) string {
	r := []rune(strings.ToUpper(strings.TrimSpace(s)))
	if len(r) > n {
		r = r[:n]
	}
	return string(r)
}

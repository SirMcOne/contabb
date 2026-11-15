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

// ---- cuentas por cobrar ----

// Documento is a receivable still open: a customer's document with a
// debit balance in a 12 or 13 account.
type Documento struct {
	Cuenta, AnexoTipo, Anexo, Cliente string
	TipoDoc, NumDoc                   string
	Moneda                            string // MN or US: the currency it was registered in
	FechaDoc, FechaVen                time.Time
	Importe                           money.Amount // as registered
	Saldo                             money.Amount
	Dias                              int    // days past due; negative: days to due
	Vendedor                          string // the customer's salesperson
}

// Clave identifies the document in forms.
func (d Documento) Clave() string {
	return strings.Join([]string{d.Cuenta, d.Anexo, d.TipoDoc, d.NumDoc}, "|")
}

// Tramo is the aging bracket of the document.
func (d Documento) Tramo() int {
	switch {
	case d.FechaVen.IsZero() || d.Dias <= 0:
		return 0
	case d.Dias <= 30:
		return 1
	case d.Dias <= 60:
		return 2
	case d.Dias <= 90:
		return 3
	}
	return 4
}

// Tramos name the aging brackets.
var Tramos = []string{"Por vencer", "1 a 30 días", "31 a 60 días", "61 a 90 días", "Más de 90 días"}

// FiltroCxC narrows the open receivables.
type FiltroCxC struct {
	Hasta    time.Time // the balance date; zero: today
	Texto    string    // the customer's name or document
	Cliente  string    // exactly this customer
	Moneda   string    // MN, US or empty
	Vendedor string
	Vencidos bool // only the past due
}

// CuentasPorCobrar lists the open receivables at a date, by due date.
func (s *Service) CuentasPorCobrar(ctx context.Context, empresa int, f FiltroCxC) ([]Documento, error) {
	hasta := hoy()
	if !f.Hasta.IsZero() {
		hasta = time.Date(f.Hasta.Year(), f.Hasta.Month(), f.Hasta.Day(), 0, 0, 0, 0, time.UTC)
	}
	rows, err := s.pool.Query(ctx, `WITH m AS (
			SELECT l.cuenta, l.anexo_tipo, l.anexo_codigo, l.tipo_doc, l.num_doc, c.moneda, c.fecha, c.id, l.dh, l.importe_mn, l.importe_us,
				l.fecha_doc, l.fecha_ven
			FROM comprobante_lineas l JOIN comprobantes c ON c.id = l.comprobante_id
			WHERE l.empresa_id=$1 AND c.estado='V' AND l.num_doc <> '' AND (l.cuenta LIKE '12%' OR l.cuenta LIKE '13%') AND c.fecha <= $2
		), d AS (
			SELECT cuenta, anexo_tipo, anexo_codigo, tipo_doc, num_doc,
				COALESCE((array_agg(moneda ORDER BY fecha, id) FILTER (WHERE dh='D'))[1], (array_agg(moneda ORDER BY fecha, id))[1]) AS moneda,
				min(fecha_doc) FILTER (WHERE dh='D') AS fdoc, min(fecha_ven) FILTER (WHERE dh='D') AS fven,
				sum(CASE WHEN dh='D' THEN importe_mn ELSE 0 END) AS d_mn, sum(CASE WHEN dh='D' THEN importe_us ELSE 0 END) AS d_us,
				sum(CASE WHEN dh='D' THEN importe_mn ELSE -importe_mn END) AS s_mn,
				sum(CASE WHEN dh='D' THEN importe_us ELSE -importe_us END) AS s_us
			FROM m GROUP BY 1, 2, 3, 4, 5
		)
		SELECT d.cuenta, d.anexo_tipo, d.anexo_codigo, COALESCE(a.descripcion, ''), d.tipo_doc, d.num_doc, d.moneda, d.fdoc, d.fven,
			CASE WHEN d.moneda='US' THEN d.d_us ELSE d.d_mn END, CASE WHEN d.moneda='US' THEN d.s_us ELSE d.s_mn END, COALESCE(k.vendedor, '')
		FROM d
		LEFT JOIN anexos a ON a.empresa_id=$1 AND a.tipo = d.anexo_tipo AND a.codigo = d.anexo_codigo
		LEFT JOIN clientes_credito k ON k.empresa_id=$1 AND k.cliente_doc = d.anexo_codigo
		WHERE CASE WHEN d.moneda='US' THEN d.s_us ELSE d.s_mn END > 0
			AND ($3 = '' OR d.anexo_codigo LIKE $3 || '%' OR upper(a.descripcion) LIKE '%' || $3 || '%')
			AND ($4 = '' OR d.moneda = $4) AND ($5 = '' OR d.anexo_codigo = $5) AND ($6 = '' OR k.vendedor = $6)
			AND (NOT $7 OR d.fven < $2)
		ORDER BY d.fven NULLS LAST, 4, d.num_doc`, empresa, hasta, strings.ToUpper(strings.TrimSpace(f.Texto)), f.Moneda, f.Cliente,
		f.Vendedor, f.Vencidos)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Documento, error) {
		var d Documento
		var fdoc, fven *time.Time
		err := r.Scan(&d.Cuenta, &d.AnexoTipo, &d.Anexo, &d.Cliente, &d.TipoDoc, &d.NumDoc, &d.Moneda, &fdoc, &fven, &d.Importe, &d.Saldo,
			&d.Vendedor)
		d.FechaDoc = fechaDe(fdoc)
		if fven != nil {
			d.FechaVen = *fven
			d.Dias = int(hasta.Sub(fven.Truncate(24*time.Hour)).Hours() / 24)
		}
		return d, err
	})
}

// Antiguedad totals open receivables by aging bracket, per currency.
type Antiguedad struct {
	Moneda string
	Tramos [5]money.Amount
	Total  money.Amount
}

// Resumir totals the documents by currency and aging bracket.
func Resumir(docs []Documento) []Antiguedad {
	var out []Antiguedad
	for _, m := range []string{"MN", "US"} {
		a := Antiguedad{Moneda: m}
		for _, d := range docs {
			if d.Moneda == m {
				a.Tramos[d.Tramo()] += d.Saldo
				a.Total += d.Saldo
			}
		}
		if a.Total != 0 {
			out = append(out, a)
		}
	}
	return out
}

// Deudor totals a customer's open receivables, for the collection list.
type Deudor struct {
	Anexo, Cliente, Vendedor string
	Documentos               int
	MN, US                   money.Amount
	VencidoMN, VencidoUS     money.Amount
	MaxDias                  int
	UltimaGestion            time.Time
	Compromiso               time.Time // the latest promised payment date
}

// Deudores groups the receivables by customer, the most overdue first.
func (s *Service) Deudores(ctx context.Context, empresa int, docs []Documento) []Deudor {
	idx := map[string]int{}
	var out []Deudor
	for _, d := range docs {
		i, ok := idx[d.Anexo]
		if !ok {
			i = len(out)
			idx[d.Anexo] = i
			out = append(out, Deudor{Anexo: d.Anexo, Cliente: d.Cliente, Vendedor: d.Vendedor})
		}
		x := &out[i]
		x.Documentos++
		vencido := d.Tramo() > 0
		if d.Moneda == "US" {
			x.US += d.Saldo
			if vencido {
				x.VencidoUS += d.Saldo
			}
		} else {
			x.MN += d.Saldo
			if vencido {
				x.VencidoMN += d.Saldo
			}
		}
		if d.Dias > x.MaxDias {
			x.MaxDias = d.Dias
		}
	}
	rows, err := s.pool.Query(ctx, `SELECT cliente_doc, max(fecha), max(compromiso_fecha) FROM gestiones_cobranza WHERE empresa_id=$1 GROUP BY 1`, empresa)
	if err == nil {
		for rows.Next() {
			var doc string
			var ult, comp *time.Time
			if rows.Scan(&doc, &ult, &comp) == nil {
				if i, ok := idx[doc]; ok {
					out[i].UltimaGestion, out[i].Compromiso = fechaDe(ult), fechaDe(comp)
				}
			}
		}
		rows.Close()
	}
	// the most overdue first
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j].MaxDias > out[j-1].MaxDias; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// ---- gestiones de cobranza ----

// MediosGestion are the ways of reaching a customer.
var MediosGestion = []struct{ Clave, Nombre string }{
	{"llamada", "Llamada"}, {"correo", "Correo"}, {"whatsapp", "WhatsApp"}, {"visita", "Visita"}, {"carta", "Carta notarial o de cobranza"},
}

// Gestion is a collection action on a customer.
type Gestion struct {
	ID                        int64
	Fecha                     time.Time
	ClienteDoc, ClienteNombre string
	Documento, Medio          string
	Resultado                 string
	CompromisoFecha           time.Time
	CompromisoImporte         money.Amount
	Usuario                   string
}

// Gestiones lists a customer's collection actions (all customers' when
// doc is empty), newest first.
func (s *Service) Gestiones(ctx context.Context, empresa int, doc string, limite int) ([]Gestion, error) {
	rows, err := s.pool.Query(ctx, `SELECT g.id, g.fecha, g.cliente_doc, g.cliente_nombre, g.documento, g.medio, g.resultado, g.compromiso_fecha,
			g.compromiso_importe, COALESCE(u.nombre, '')
		FROM gestiones_cobranza g LEFT JOIN usuarios u ON u.id = g.usuario_id
		WHERE g.empresa_id=$1 AND ($2 = '' OR g.cliente_doc = $2) ORDER BY g.fecha DESC, g.id DESC LIMIT $3`, empresa, doc, limite)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Gestion, error) {
		var g Gestion
		var comp *time.Time
		err := r.Scan(&g.ID, &g.Fecha, &g.ClienteDoc, &g.ClienteNombre, &g.Documento, &g.Medio, &g.Resultado, &comp, &g.CompromisoImporte,
			&g.Usuario)
		g.CompromisoFecha = fechaDe(comp)
		return g, err
	})
}

// GuardarGestion records a collection action.
func (s *Service) GuardarGestion(ctx context.Context, empresa, usuario int, g Gestion) error {
	g.ClienteDoc, g.Resultado, g.Documento = strings.TrimSpace(g.ClienteDoc), strings.TrimSpace(g.Resultado), strings.TrimSpace(g.Documento)
	var errs contab.ValidationError
	if g.ClienteDoc == "" {
		errs = append(errs, "indique el cliente")
	}
	if g.Fecha.IsZero() {
		errs = append(errs, "indique la fecha")
	}
	valido := false
	for _, m := range MediosGestion {
		valido = valido || m.Clave == g.Medio
	}
	if !valido {
		errs = append(errs, "medio de contacto inválido")
	}
	if g.Resultado == "" {
		errs = append(errs, "indique el resultado de la gestión")
	}
	if g.CompromisoImporte < 0 {
		errs = append(errs, "el importe comprometido no puede ser negativo")
	}
	if g.CompromisoImporte > 0 && g.CompromisoFecha.IsZero() {
		errs = append(errs, "indique la fecha en que el cliente se comprometió a pagar")
	}
	if len(errs) > 0 {
		return errs
	}
	if g.ClienteNombre == "" {
		s.pool.QueryRow(ctx, `SELECT descripcion FROM anexos WHERE empresa_id=$1 AND codigo=$2 ORDER BY tipo LIMIT 1`, empresa, g.ClienteDoc).
			Scan(&g.ClienteNombre)
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO gestiones_cobranza (empresa_id, fecha, cliente_doc, cliente_nombre, documento, medio, resultado,
			compromiso_fecha, compromiso_importe, usuario_id) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,NULLIF($10, 0))`,
		empresa, g.Fecha, g.ClienteDoc, g.ClienteNombre, g.Documento, g.Medio, g.Resultado, nullFecha(g.CompromisoFecha), g.CompromisoImporte,
		usuario)
	return err
}

// ---- cobranzas ----

// CobroLinea is a document a receipt collects.
type CobroLinea struct {
	Cuenta, Anexo, Cliente, TipoDoc, NumDoc string
	FechaVen                                time.Time
	Importe                                 money.Amount // applied to the document
	Retencion                               money.Amount // of it, withheld by the customer
	Detraccion                              money.Amount // of it, deposited in the Banco de la Nación account
}

// Neto is what reaches the cash or bank account.
func (l CobroLinea) Neto() money.Amount { return l.Importe - l.Retencion - l.Detraccion }

// Cobranza is a customer receipt posted against a cash or bank account.
type Cobranza struct {
	ID                                 int64
	Numero                             int
	Fecha                              time.Time
	Moneda                             string // MN or US
	CuentaCaja, AnexoCaja              string
	Referencia, Observaciones          string
	ComprobanteID                      int64
	Anulada                            bool // its entry was voided
	Total, Retencion, Detraccion, Neto money.Amount
	Lineas                             []CobroLinea
	// the money came in another currency than the documents (dollars at
	// the till for vouchers in soles, soles for vouchers in dollars): so
	// much of it. Money in dollars may have paid change in soles out of
	// another account (Vuelto, in soles): then MonedaCaja is US even for
	// documents in dollars. The rest is exchange difference.
	MonedaCaja                string
	ImporteCaja, Vuelto       money.Amount
	CuentaVuelto, AnexoVuelto string
}

// Codigo is the receipt's printed number.
func (c Cobranza) Codigo() string { return fmt.Sprintf("RC-%06d", c.Numero) }

const cobranzaSelect = `SELECT k.id, k.numero, k.fecha, k.moneda, k.cuenta_caja, k.anexo_caja, k.referencia, k.observaciones,
		COALESCE(k.comprobante_id, 0), COALESCE(c.estado, 'A') <> 'V',
		COALESCE(t.importe, 0), COALESCE(t.retencion, 0), COALESCE(t.detraccion, 0), k.moneda_caja, COALESCE(k.importe_caja, 0), k.vuelto
	FROM cobranzas k LEFT JOIN comprobantes c ON c.id = k.comprobante_id
	LEFT JOIN (SELECT cobranza_id, sum(importe) AS importe, sum(retencion) AS retencion, sum(detraccion) AS detraccion
		FROM cobranzas_lineas GROUP BY 1) t ON t.cobranza_id = k.id`

func scanCobranza(r pgx.CollectableRow) (Cobranza, error) {
	var c Cobranza
	err := r.Scan(&c.ID, &c.Numero, &c.Fecha, &c.Moneda, &c.CuentaCaja, &c.AnexoCaja, &c.Referencia, &c.Observaciones, &c.ComprobanteID,
		&c.Anulada, &c.Total, &c.Retencion, &c.Detraccion, &c.MonedaCaja, &c.ImporteCaja, &c.Vuelto)
	c.Neto = c.Total - c.Retencion - c.Detraccion
	return c, err
}

// Cobranzas lists the receipts of a month (the whole year when mes is 0), newest first.
func (s *Service) Cobranzas(ctx context.Context, empresa, anio, mes int) ([]Cobranza, error) {
	rows, err := s.pool.Query(ctx, cobranzaSelect+` WHERE k.empresa_id=$1 AND extract(year FROM k.fecha)=$2 AND ($3 = 0 OR extract(month FROM k.fecha)=$3)
		ORDER BY k.numero DESC`, empresa, anio, mes)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanCobranza)
}

func (s *Service) Cobranza(ctx context.Context, empresa int, id int64) (Cobranza, error) {
	rows, err := s.pool.Query(ctx, cobranzaSelect+` WHERE k.id=$1 AND k.empresa_id=$2`, id, empresa)
	if err != nil {
		return Cobranza{}, err
	}
	c, err := pgx.CollectExactlyOneRow(rows, scanCobranza)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, contab.ValidationError{"el recibo de cobranza no existe"}
	}
	if err != nil {
		return c, err
	}
	rows, err = s.pool.Query(ctx, `SELECT cuenta, anexo_codigo, cliente, tipo_doc, num_doc, fecha_ven, importe, retencion, detraccion
		FROM cobranzas_lineas WHERE cobranza_id=$1 ORDER BY linea`, id)
	if err != nil {
		return c, err
	}
	c.Lineas, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (CobroLinea, error) {
		var l CobroLinea
		var ven *time.Time
		err := r.Scan(&l.Cuenta, &l.Anexo, &l.Cliente, &l.TipoDoc, &l.NumDoc, &ven, &l.Importe, &l.Retencion, &l.Detraccion)
		l.FechaVen = fechaDe(ven)
		return l, err
	})
	return c, err
}

// Cobrar posts a customer receipt: the cash or bank account debited for
// what was received, the IGV withheld by the customer and the SPOT
// deposits, and each document's receivable credited, all in the receipt's
// currency. It returns the receipt and any notice from posting it.
func (s *Service) Cobrar(ctx context.Context, empresa, usuario int, c Cobranza) (int64, string, error) {
	c.CuentaCaja, c.AnexoCaja = strings.TrimSpace(c.CuentaCaja), strings.ToUpper(strings.TrimSpace(c.AnexoCaja))
	c.Referencia, c.Observaciones = strings.TrimSpace(c.Referencia), strings.TrimSpace(c.Observaciones)
	cfg, err := s.Config(ctx, empresa)
	if err != nil {
		return 0, "", err
	}
	var errs contab.ValidationError
	if cfg.SubdiarioCobros == "" {
		errs = append(errs, "indique el subdiario de cobranzas en la configuración de ventas")
	}
	if c.Fecha.IsZero() {
		errs = append(errs, "indique la fecha del cobro")
	}
	if c.Moneda != "MN" && c.Moneda != "US" {
		errs = append(errs, "la moneda es soles o dólares")
	}
	if !strings.HasPrefix(c.CuentaCaja, "10") {
		errs = append(errs, "el cobro entra a una cuenta de caja o bancos (10)")
	} else if m := s.cuentaImputable(ctx, empresa, c.CuentaCaja); m != "" {
		errs = append(errs, m)
	}
	if c.MonedaCaja == c.Moneda && c.Vuelto == 0 {
		c.MonedaCaja, c.ImporteCaja = "", 0
	}
	switch {
	case c.MonedaCaja == "" && (c.ImporteCaja != 0 || c.Vuelto != 0):
		errs = append(errs, "el importe en otra moneda y el vuelto son para el dinero en otra moneda que los documentos")
	case c.MonedaCaja != "" && c.MonedaCaja != "US" && c.MonedaCaja != "MN":
		errs = append(errs, "el dinero del cobro es en soles o en dólares")
	case c.MonedaCaja != "" && c.ImporteCaja <= 0:
		errs = append(errs, "indique el importe recibido en la moneda del dinero")
	case c.Vuelto < 0:
		errs = append(errs, "el vuelto no puede ser negativo")
	case c.Vuelto > 0 && c.MonedaCaja != "US":
		errs = append(errs, "el vuelto en soles es para el dinero en dólares")
	case c.Vuelto > 0 && !strings.HasPrefix(strings.TrimSpace(c.CuentaVuelto), "10"):
		errs = append(errs, "el vuelto sale de una cuenta de caja (10)")
	}
	docs, err := s.CuentasPorCobrar(ctx, empresa, FiltroCxC{Hasta: c.Fecha})
	if err != nil {
		return 0, "", err
	}
	abiertos := make(map[string]Documento, len(docs))
	for _, d := range docs {
		abiertos[d.Clave()] = d
	}
	var lineas []CobroLinea
	vistos := map[string]bool{}
	for _, l := range c.Lineas {
		k := strings.Join([]string{l.Cuenta, l.Anexo, l.TipoDoc, l.NumDoc}, "|")
		d, ok := abiertos[k]
		switch {
		case !ok:
			errs = append(errs, fmt.Sprintf("el documento %s %s no tiene saldo por cobrar a la fecha del cobro", l.TipoDoc, l.NumDoc))
			continue
		case vistos[k]:
			continue
		}
		vistos[k] = true
		nom := d.TipoDoc + " " + d.NumDoc
		switch {
		case l.Importe <= 0:
			errs = append(errs, nom+": el importe cobrado debe ser mayor que cero")
		case l.Importe > d.Saldo:
			errs = append(errs, fmt.Sprintf("%s: el saldo es %s", nom, d.Saldo.Display()))
		case d.Moneda != c.Moneda:
			errs = append(errs, nom+": está en otra moneda que el cobro")
		case l.Retencion < 0 || l.Detraccion < 0:
			errs = append(errs, nom+": la retención y la detracción no pueden ser negativas")
		case l.Retencion+l.Detraccion > l.Importe:
			errs = append(errs, nom+": la retención y la detracción superan el importe")
		case l.Retencion > 0 && cfg.CtaRetenciones == "":
			errs = append(errs, "indique la cuenta de las retenciones del IGV en la configuración de ventas")
		case l.Detraccion > 0 && cfg.CtaDetracciones == "":
			errs = append(errs, "indique la cuenta de las detracciones en la configuración de ventas")
		case l.Detraccion > 0 && c.Moneda != "MN":
			errs = append(errs, nom+": la detracción se deposita en soles; regístrela aparte para los documentos en dólares")
		}
		lineas = append(lineas, CobroLinea{Cuenta: d.Cuenta, Anexo: d.Anexo, Cliente: d.Cliente, TipoDoc: d.TipoDoc, NumDoc: d.NumDoc,
			FechaVen: d.FechaVen, Importe: l.Importe, Retencion: l.Retencion, Detraccion: l.Detraccion})
	}
	if len(lineas) == 0 && len(errs) == 0 {
		errs = append(errs, "elija al menos un documento por cobrar")
	}
	if len(errs) > 0 {
		return 0, "", errs
	}
	c.Lineas = lineas
	c.Total, c.Retencion, c.Detraccion = 0, 0, 0
	for _, l := range lineas {
		c.Total += l.Importe
		c.Retencion += l.Retencion
		c.Detraccion += l.Detraccion
	}
	c.Neto = c.Total - c.Retencion - c.Detraccion
	if c.Moneda == "US" && c.MonedaCaja == "US" && c.ImporteCaja <= c.Neto {
		return 0, "", contab.ValidationError{"el vuelto en soles sale de los dólares recibidos de más: deben superar lo cobrado"}
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, "", err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(7123, $1)`, empresa); err != nil {
		return 0, "", err
	}
	var importeCaja *money.Amount
	if c.MonedaCaja != "" {
		importeCaja = &c.ImporteCaja
	}
	if err := tx.QueryRow(ctx, `INSERT INTO cobranzas (empresa_id, numero, fecha, moneda, cuenta_caja, anexo_caja, referencia, observaciones, usuario_id,
			moneda_caja, importe_caja, vuelto)
		SELECT $1, COALESCE(max(numero), 0) + 1, $2, $3, $4, $5, $6, $7, NULLIF($8, 0), $9, $10, $11 FROM cobranzas WHERE empresa_id=$1 RETURNING id, numero`,
		empresa, c.Fecha, c.Moneda, c.CuentaCaja, c.AnexoCaja, c.Referencia, c.Observaciones, usuario, c.MonedaCaja, importeCaja, c.Vuelto).
		Scan(&c.ID, &c.Numero); err != nil {
		return 0, "", err
	}
	for i, l := range lineas {
		if _, err := tx.Exec(ctx, `INSERT INTO cobranzas_lineas (cobranza_id, linea, cuenta, anexo_codigo, cliente, tipo_doc, num_doc, fecha_ven,
				importe, retencion, detraccion) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
			c.ID, i+1, l.Cuenta, l.Anexo, l.Cliente, l.TipoDoc, l.NumDoc, nullFecha(l.FechaVen), l.Importe, l.Retencion, l.Detraccion); err != nil {
			return 0, "", err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, "", err
	}

	var lines []contab.LineInput
	caja := contab.LineInput{Cuenta: c.CuentaCaja, AnexoCodigo: c.AnexoCaja, DH: "D", Importe: c.Neto,
		Glosa: recortar(strings.TrimSpace("COBRANZA "+c.Codigo()+" "+c.Referencia), 60)}
	switch {
	case c.MonedaCaja == "US" && c.Moneda == "MN":
		// the dollars at SUNAT's rate of the day; the change in soles out of its account
		if caja, err = s.contab.LineaME(ctx, c.Fecha, caja, c.ImporteCaja); err != nil {
			s.pool.Exec(ctx, `DELETE FROM cobranzas WHERE id=$1 AND empresa_id=$2`, c.ID, empresa)
			return 0, "", err
		}
	case c.MonedaCaja == "US":
		// documents in dollars: the dollars beyond those collected paid the change in soles
		caja.Importe = c.ImporteCaja
	case c.MonedaCaja == "MN":
		// soles for documents in dollars: so many soles, for the dollars collected
		caja.MN = c.ImporteCaja
	}
	if caja.Importe > 0 {
		lines = append(lines, caja)
	}
	if c.Vuelto > 0 {
		v := contab.LineInput{Cuenta: strings.TrimSpace(c.CuentaVuelto), AnexoCodigo: strings.ToUpper(strings.TrimSpace(c.AnexoVuelto)),
			DH: "H", Importe: c.Vuelto, Glosa: recortar("VUELTO "+c.Codigo(), 60)}
		if c.Moneda == "US" {
			v.Importe, v.MN = c.ImporteCaja-c.Neto, c.Vuelto
		}
		lines = append(lines, v)
	}
	if c.Retencion > 0 {
		lines = append(lines, contab.LineInput{Cuenta: cfg.CtaRetenciones, DH: "D", Importe: c.Retencion, Glosa: "RETENCIÓN DEL IGV DE CLIENTES"})
	}
	if c.Detraccion > 0 {
		lines = append(lines, contab.LineInput{Cuenta: cfg.CtaDetracciones, DH: "D", Importe: c.Detraccion, Glosa: "DETRACCIÓN DE CLIENTES"})
	}
	for _, l := range lineas {
		lines = append(lines, contab.LineInput{Cuenta: l.Cuenta, AnexoCodigo: l.Anexo, DH: "H", Importe: l.Importe, TipoDoc: l.TipoDoc,
			NumDoc: l.NumDoc, FechaVen: l.FechaVen, Glosa: recortar("COBRO "+l.Cliente, 60)})
	}
	in := contab.VoucherInput{Subdiario: cfg.SubdiarioCobros, Fecha: c.Fecha, Moneda: c.Moneda, Conversion: contab.ConvCompra,
		Glosa: recortar(strings.TrimSpace(fmt.Sprintf("COBRANZA %s %s", c.Codigo(), c.Referencia)), 40), Lines: lines}
	// a receipt in dollars settles each document at its own soles, and
	// money in dollars for documents in soles comes at SUNAT's rate: the
	// rest is the realized exchange difference
	err = s.contab.CuadrarCambio(ctx, empresa, &in)
	if err == nil && c.MonedaCaja != "" {
		err = s.contab.CuadrarSoles(ctx, empresa, &in)
	}
	var vid int64
	var aviso string
	if err == nil {
		vid, aviso, err = s.contab.SaveWithNotice(ctx, empresa, usuario, in)
	}
	if err != nil {
		// without its entry the receipt does not stand
		s.pool.Exec(ctx, `DELETE FROM cobranzas WHERE id=$1 AND empresa_id=$2`, c.ID, empresa)
		return 0, "", err
	}
	if _, err := s.pool.Exec(ctx, `UPDATE cobranzas SET comprobante_id=$3 WHERE id=$1 AND empresa_id=$2`, c.ID, empresa, vid); err != nil {
		return c.ID, "", err
	}
	return c.ID, aviso, nil
}

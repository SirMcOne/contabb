package letras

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

// Canje swaps a document of a customer or supplier for a schedule of
// bills.
type Canje struct {
	ID             int64
	Tipo           string
	Fecha          time.Time
	AnexoCodigo    string
	AnexoNombre    string
	CtaOrigen      string // 121x / 421x of the document
	DocTipo        string
	DocNumero      string
	DocVencimiento time.Time
	Principal      money.Amount
	Tasa           money.Rate // TEA %
	Metodo         string
	Glosa          string
	ComprobanteID  int64
	Comprobante    string
	UnidadVentaID  int64 // sale of a real-estate unit it finances
	ActivoID       int64 // purchase of a fixed asset it finances
	// the schedule
	Cantidad          int
	PrimerVencimiento time.Time
	Dias              int      // between bills; 0 monthly
	Numeros           []string // optional: the bills' numbers (a supplier's own)
	Cuotas            []Cuota
}

// Interes is the schedule's total interest.
func (c Canje) Interes() money.Amount {
	var t money.Amount
	for _, q := range c.Cuotas {
		t += q.Interes
	}
	return t
}

// Total is what the bills add up to.
func (c Canje) Total() money.Amount { return c.Principal + c.Interes() }

// Planificar validates an exchange and works out its schedule and the
// bills' numbers, without recording anything.
func (s *Service) Planificar(ctx context.Context, empresa int, c Canje) (Canje, error) {
	c.AnexoCodigo = strings.ToUpper(strings.TrimSpace(c.AnexoCodigo))
	c.CtaOrigen, c.DocTipo = strings.TrimSpace(c.CtaOrigen), strings.ToUpper(strings.TrimSpace(c.DocTipo))
	c.DocNumero, c.Glosa = strings.ToUpper(strings.TrimSpace(c.DocNumero)), strings.ToUpper(strings.TrimSpace(c.Glosa))
	if c.Metodo != CuotaFija {
		c.Metodo = Constante
	}
	if c.DocVencimiento.IsZero() {
		c.DocVencimiento = c.Fecha
	}
	cfg, err := s.Config(ctx, empresa)
	if err != nil {
		return c, err
	}
	var errs contab.ValidationError
	prefijo := map[string]string{Cobrar: "12", Pagar: "42"}[c.Tipo]
	switch {
	case prefijo == "":
		errs = append(errs, "indique si las letras son por cobrar o por pagar")
	case !strings.HasPrefix(c.CtaOrigen, prefijo):
		errs = append(errs, fmt.Sprintf("la cuenta del documento canjeado debe ser de la %s", prefijo))
	}
	if cfg.Subdiario == "" || cfg.cuentaDe(c.Tipo, estadoInicial(c.Tipo)) == "" {
		errs = append(errs, "configure el subdiario y las cuentas de letras en Letras → Configuración")
	}
	if c.Fecha.IsZero() {
		errs = append(errs, "indique la fecha del canje")
	}
	if c.AnexoCodigo == "" {
		errs = append(errs, "indique el cliente o proveedor (anexo)")
	}
	if c.DocTipo == "" || c.DocNumero == "" {
		errs = append(errs, "indique el tipo y el número del documento canjeado")
	}
	if c.Principal <= 0 {
		errs = append(errs, "el importe canjeado debe ser mayor que cero")
	}
	if c.Tasa < 0 || c.Tasa > 1000*1_000_000 {
		errs = append(errs, "tasa de interés inválida")
	}
	if c.Cantidad < 1 || c.Cantidad > 120 {
		errs = append(errs, "el número de letras debe estar entre 1 y 120")
	}
	if c.Dias < 0 {
		errs = append(errs, "los días entre letras no pueden ser negativos")
	}
	if c.PrimerVencimiento.IsZero() || !c.PrimerVencimiento.After(c.Fecha) {
		errs = append(errs, "el primer vencimiento debe ser posterior a la fecha del canje")
	}
	if len(c.Numeros) > 0 && len(c.Numeros) != c.Cantidad {
		errs = append(errs, fmt.Sprintf("indique los %d números de letra o ninguno", c.Cantidad))
	}
	if len(errs) > 0 {
		return c, errs
	}
	c.Cuotas = Cronograma(c.Fecha, c.Principal, c.Tasa, c.Metodo, Vencimientos(c.PrimerVencimiento, c.Cantidad, c.Dias))
	if c.Interes() > 0 && map[string]string{Cobrar: cfg.CtaIntDifCobrar, Pagar: cfg.CtaIntDifPagar}[c.Tipo] == "" {
		return c, contab.ValidationError{"las letras llevan intereses: configure la cuenta de intereses diferidos (" +
			map[string]string{Cobrar: "49", Pagar: "37"}[c.Tipo] + ")"}
	}
	var tipoAnexo string
	s.pool.QueryRow(ctx, `SELECT tipo_anexo FROM cuentas WHERE empresa_id=$1 AND codigo=$2`, empresa, c.CtaOrigen).Scan(&tipoAnexo)
	s.pool.QueryRow(ctx, `SELECT descripcion FROM anexos WHERE empresa_id=$1 AND codigo=$2 AND ($3 = '' OR tipo = $3) ORDER BY tipo LIMIT 1`,
		empresa, c.AnexoCodigo, tipoAnexo).Scan(&c.AnexoNombre)
	usados := map[string]bool{}
	for k := range c.Cuotas {
		if len(c.Numeros) > 0 {
			c.Cuotas[k].Numero = strings.ToUpper(strings.TrimSpace(c.Numeros[k]))
		} else {
			c.Cuotas[k].Numero = s.numeroLibre(ctx, empresa, c.Tipo, usados)
		}
		n := c.Cuotas[k].Numero
		var existe bool
		s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM letras WHERE empresa_id=$1 AND tipo=$2 AND numero=$3)`, empresa, c.Tipo, n).Scan(&existe)
		if n == "" || existe || usados[n] {
			return c, contab.ValidationError{fmt.Sprintf("el número de letra %q está vacío o ya se usó", n)}
		}
		usados[n] = true
	}
	return c, nil
}

func estadoInicial(tipo string) string {
	if tipo == Pagar {
		return Aceptada
	}
	return Cartera
}

// numeroLibre is the next bill number of the company: L-000001 for
// receivables, LP-000001 for payables.
func (s *Service) numeroLibre(ctx context.Context, empresa int, tipo string, usados map[string]bool) string {
	prefijo := map[string]string{Cobrar: "L-", Pagar: "LP-"}[tipo]
	var n int
	s.pool.QueryRow(ctx, `SELECT count(*) FROM letras WHERE empresa_id=$1 AND tipo=$2`, empresa, tipo).Scan(&n)
	for {
		n++
		c := fmt.Sprintf("%s%06d", prefijo, n)
		var existe bool
		s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM letras WHERE empresa_id=$1 AND tipo=$2 AND numero=$3)`, empresa, tipo, c).Scan(&existe)
		if !existe && !usados[c] {
			return c
		}
	}
}

// linea is a voucher line on a bill: its customer or supplier, document
// type, number and due date.
func (cfg Config) linea(cuenta, dh string, importe money.Amount, l Letra, glosa string) contab.LineInput {
	return contab.LineInput{Cuenta: cuenta, AnexoCodigo: l.AnexoCodigo, DH: dh, Importe: importe, TipoDoc: cfg.TipoDocumento,
		NumDoc: l.Numero, FechaDoc: l.FechaGiro, FechaVen: l.Vencimiento, Glosa: recortar(glosa, 60)}
}

// Canjear records the exchange: the bills and the voucher that swaps the
// document for them. For payables, debit the document (421) with the
// principal and the deferred interest (37), credit each bill (423): the
// asset bought keeps its cash price, the interest never becomes cost. For
// receivables, debit each bill (123), credit the document (121) and the
// deferred interest (49).
func (s *Service) Canjear(ctx context.Context, empresa, usuario int, c Canje) (Canje, error) {
	c, err := s.Planificar(ctx, empresa, c)
	if err != nil {
		return c, err
	}
	cfg, err := s.Config(ctx, empresa)
	if err != nil {
		return c, err
	}
	if c.Glosa == "" {
		c.Glosa = fmt.Sprintf("CANJE %s %s POR %d LETRAS %s", c.DocTipo, c.DocNumero, len(c.Cuotas), strings.ToUpper(c.AnexoNombre))
	}
	c.Glosa = recortar(c.Glosa, 60)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return c, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(7102, $1)`, empresa); err != nil {
		return c, err
	}
	if err := tx.QueryRow(ctx, `INSERT INTO letras_canjes (empresa_id, tipo, fecha, anexo_codigo, anexo_nombre, cta_origen, doc_tipo, doc_numero,
			doc_vencimiento, principal, tasa, metodo, glosa, unidad_venta_id, activo_id, usuario_id)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16) RETURNING id`, empresa, c.Tipo, c.Fecha, c.AnexoCodigo, c.AnexoNombre,
		c.CtaOrigen, c.DocTipo, c.DocNumero, c.DocVencimiento, c.Principal, c.Tasa, c.Metodo, c.Glosa, nullID(c.UnidadVentaID),
		nullID(c.ActivoID), nullUsuario(usuario)).Scan(&c.ID); err != nil {
		return c, err
	}
	doc := contab.LineInput{Cuenta: c.CtaOrigen, AnexoCodigo: c.AnexoCodigo, Importe: c.Principal, TipoDoc: c.DocTipo, NumDoc: c.DocNumero,
		FechaDoc: c.Fecha, FechaVen: c.DocVencimiento, Glosa: c.Glosa}
	var lines []contab.LineInput
	cuenta := cfg.cuentaDe(c.Tipo, estadoInicial(c.Tipo))
	letraDH, docDH, intDif := "H", "D", cfg.CtaIntDifPagar
	if c.Tipo == Cobrar {
		letraDH, docDH, intDif = "D", "H", cfg.CtaIntDifCobrar
	}
	doc.DH = docDH
	lines = append(lines, doc)
	for _, q := range c.Cuotas {
		l := Letra{Tipo: c.Tipo, Numero: q.Numero, AnexoCodigo: c.AnexoCodigo, FechaGiro: c.Fecha, Vencimiento: q.Vencimiento}
		if _, err := tx.Exec(ctx, `INSERT INTO letras (empresa_id, canje_id, tipo, numero, anexo_codigo, fecha_giro, vencimiento, principal,
				interes, importe, estado) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`, empresa, c.ID, c.Tipo, q.Numero, c.AnexoCodigo, c.Fecha,
			q.Vencimiento, q.Principal, q.Interes, q.Importe, estadoInicial(c.Tipo)); err != nil {
			return c, err
		}
		lines = append(lines, cfg.linea(cuenta, letraDH, q.Importe, l, "LETRA "+q.Numero))
		if q.Interes > 0 {
			lines = append(lines, cfg.linea(intDif, docDH, q.Interes, l, "INTERESES LETRA "+q.Numero))
		}
	}
	vid, err := s.contab.Save(ctx, empresa, usuario, contab.VoucherInput{Subdiario: cfg.Subdiario, Fecha: c.Fecha, Moneda: "MN",
		Conversion: contab.ConvVenta, Glosa: c.Glosa, Lines: lines})
	if err != nil {
		return c, err
	}
	if _, err := tx.Exec(ctx, `UPDATE letras_canjes SET comprobante_id=$2 WHERE id=$1`, c.ID, vid); err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		s.contab.Annul(context.WithoutCancel(ctx), empresa, vid)
		return c, err
	}
	c.ComprobanteID = vid
	return c, nil
}

func (s *Service) Canje(ctx context.Context, empresa int, id int64) (Canje, error) {
	var c Canje
	err := s.pool.QueryRow(ctx, `SELECT c.id, c.tipo, c.fecha, c.anexo_codigo, c.anexo_nombre, c.cta_origen, c.doc_tipo, c.doc_numero,
			c.doc_vencimiento, c.principal, c.tasa, c.metodo, c.glosa, COALESCE(c.comprobante_id, 0), COALESCE(k.subdiario || '-' || k.numero, ''),
			COALESCE(c.unidad_venta_id, 0), COALESCE(c.activo_id, 0)
		FROM letras_canjes c LEFT JOIN comprobantes k ON k.id = c.comprobante_id WHERE c.id=$1 AND c.empresa_id=$2`, id, empresa).Scan(
		&c.ID, &c.Tipo, &c.Fecha, &c.AnexoCodigo, &c.AnexoNombre, &c.CtaOrigen, &c.DocTipo, &c.DocNumero, &c.DocVencimiento, &c.Principal,
		&c.Tasa, &c.Metodo, &c.Glosa, &c.ComprobanteID, &c.Comprobante, &c.UnidadVentaID, &c.ActivoID)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, contab.ValidationError{"el canje no existe"}
	}
	return c, err
}

// CanjesDe lists the exchanges that finance a unit sale or an asset.
func (s *Service) CanjesDe(ctx context.Context, empresa int, unidadVenta, activo int64) ([]Canje, error) {
	rows, err := s.pool.Query(ctx, `SELECT id FROM letras_canjes WHERE empresa_id=$1 AND (($2 <> 0 AND unidad_venta_id = $2) OR
		($3 <> 0 AND activo_id = $3)) ORDER BY fecha, id`, empresa, unidadVenta, activo)
	if err != nil {
		return nil, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return nil, err
	}
	var out []Canje
	for _, id := range ids {
		c, err := s.Canje(ctx, empresa, id)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

// AnularCanje undoes an exchange whose bills are untouched (no event, no
// interest recognised): the bills go and the voucher is annulled.
func (s *Service) AnularCanje(ctx context.Context, empresa int, id int64) error {
	c, err := s.Canje(ctx, empresa, id)
	if err != nil {
		return err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(7102, $1)`, empresa); err != nil {
		return err
	}
	var tocadas bool
	tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM letras l WHERE l.canje_id=$1 AND (l.devengo_comprobante_id IS NOT NULL
		OR EXISTS (SELECT 1 FROM letras_eventos e WHERE e.letra_id = l.id)))`, id).Scan(&tocadas)
	if tocadas {
		return contab.ValidationError{"alguna letra del canje ya tiene movimientos o intereses devengados; anúlelos primero"}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM letras_canjes WHERE id=$1 AND empresa_id=$2`, id, empresa); err != nil {
		return err
	}
	if c.ComprobanteID != 0 {
		var estado string
		s.pool.QueryRow(ctx, `SELECT estado FROM comprobantes WHERE id=$1`, c.ComprobanteID).Scan(&estado)
		if estado == "V" {
			if err := s.contab.Annul(ctx, empresa, c.ComprobanteID); err != nil {
				return err
			}
		}
	}
	return tx.Commit(ctx)
}

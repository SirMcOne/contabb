// Package contab holds the accounting rules: voucher validation and
// posting, exchange-rate conversion and the legal books.
package contab

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"contabb/internal/money"
)

type Service struct {
	pool *pgxpool.Pool
	// Tasas, when set, supplies the official rate of a day that is not
	// registered yet; it is saved before use.
	Tasas ProveedorTasas
}

// ProveedorTasas returns the published dollar rate of a day.
type ProveedorTasas interface {
	TipoCambioDia(ctx context.Context, fecha time.Time) (time.Time, money.Rate, money.Rate, error)
}

func New(pool *pgxpool.Pool) *Service { return &Service{pool: pool} }

// GuardarTipoCambio registers or replaces the dollar rate of a day.
func (s *Service) GuardarTipoCambio(ctx context.Context, fecha time.Time, compra, venta money.Rate) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO tipos_cambio (moneda, fecha, compra, venta) VALUES ('US',$1,$2,$3)
		ON CONFLICT (licencia_id, moneda, fecha) DO UPDATE SET compra=EXCLUDED.compra, venta=EXCLUDED.venta`, fecha, compra, venta)
	return err
}

// traerTasa fetches and saves the rate of fecha when it is missing.
func (s *Service) traerTasa(ctx context.Context, fecha time.Time) {
	if s.Tasas == nil || fecha.After(time.Now()) {
		return
	}
	var existe bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM tipos_cambio WHERE moneda='US' AND fecha=$1)`, fecha).Scan(&existe); err != nil || existe {
		return
	}
	if f, compra, venta, err := s.Tasas.TipoCambioDia(ctx, fecha); err == nil && venta >= compra {
		s.GuardarTipoCambio(ctx, f, compra, venta)
	}
}

// ValidationError lists every problem found, so the user can fix them all at once.
type ValidationError []string

func (v ValidationError) Error() string { return strings.Join(v, "; ") }

type LineInput struct {
	Cuenta      string
	AnexoCodigo string
	CentroCosto string
	DH          string
	Importe     money.Amount
	TipoDoc     string
	NumDoc      string
	FechaDoc    time.Time
	FechaVen    time.Time
	Glosa       string
	// MN fixes the soles of a line of a voucher in dollars instead of
	// converting it at the voucher's rate: the historic value of the
	// document it settles, or the line of the exchange difference (with
	// Importe 0). Zero converts.
	MN money.Amount
	// US fixes the dollars of a line of a voucher in soles: cash in dollars
	// at its own amount. Zero converts.
	US money.Amount
}

type VoucherInput struct {
	ID         int64
	Subdiario  string
	Fecha      time.Time
	Moneda     string
	Conversion string // ConvVenta, ConvCompra, ConvEspecial or ConvFecha
	TipoCambio money.Rate
	Glosa      string
	Lines      []LineInput
}

type Line struct {
	LineInput
	Secuencia  int
	AnexoTipo  string
	ImporteMN  money.Amount
	ImporteUS  money.Amount
	Automatica bool
	CuentaDesc string
	AnexoDesc  string
}

type Voucher struct {
	ID         int64
	Anio, Mes  int
	Subdiario  string
	SubdDesc   string
	Numero     string
	Fecha      time.Time
	Moneda     string
	Conversion string
	TipoCambio money.Rate
	Glosa      string
	Estado     string
	Usuario    string
	Lines      []Line
	TotalDebe  money.Amount // in voucher currency
	TotalHaber money.Amount
}

type account struct {
	codigo, descripcion, tipoAnexo, nivelSaldo, ctaCargo, ctaAbono string
	imputable, requiereCC, requiereVenc, activo                    bool
	destinoCC                                                      bool // its class 9 destination follows the line's cost center
}

// RateFor returns the rate for a date: the exact day or the latest earlier
// one (weekends and holidays have no published rate).
func (s *Service) RateFor(ctx context.Context, fecha time.Time, conv string) (money.Rate, time.Time, error) {
	s.traerTasa(ctx, fecha)
	col := "venta"
	if conv == ConvCompra {
		col = "compra"
	}
	var r money.Rate
	var used time.Time
	err := s.pool.QueryRow(ctx, `SELECT `+col+`::text, fecha FROM tipos_cambio
		WHERE moneda = 'US' AND fecha <= $1 ORDER BY fecha DESC LIMIT 1`, fecha).Scan(&r, &used)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, time.Time{}, fmt.Errorf("no hay tipo de cambio registrado al %s", fecha.Format("02/01/2006"))
	}
	if err == nil && fecha.Sub(used) > 7*24*time.Hour {
		return 0, used, fmt.Errorf("el último tipo de cambio es del %s; registre el del %s",
			used.Format("02/01/2006"), fecha.Format("02/01/2006"))
	}
	return r, used, err
}

// Save validates and posts a voucher; a new one receives the next number of
// its subdiario and month.
func (s *Service) Save(ctx context.Context, empresa, usuario int, in VoucherInput) (int64, error) {
	return s.save(ctx, empresa, usuario, in, nil)
}

// SaveWithNotice also returns a note about the register document derived
// from the voucher, e.g. when a purchase has no document line.
func (s *Service) SaveWithNotice(ctx context.Context, empresa, usuario int, in VoucherInput) (int64, string, error) {
	var notice string
	id, err := s.save(ctx, empresa, usuario, in, &notice)
	return id, notice, err
}

func (s *Service) save(ctx context.Context, empresa, usuario int, in VoucherInput, notice *string) (int64, error) {
	var errs ValidationError
	in.Subdiario = strings.TrimSpace(in.Subdiario)
	in.Glosa = strings.TrimSpace(in.Glosa)
	if in.Moneda != "MN" && in.Moneda != "US" {
		errs = append(errs, "moneda debe ser MN o US")
	}
	if in.Conversion == "" {
		in.Conversion = ConvVenta
	}
	if in.Fecha.IsZero() {
		errs = append(errs, "fecha requerida")
	}
	if in.Glosa == "" {
		errs = append(errs, "glosa requerida")
	}
	if len(errs) > 0 {
		return 0, errs
	}
	anio, mes := in.Fecha.Year(), int(in.Fecha.Month())
	if in.Subdiario == "00" {
		mes = 0 // asiento de apertura
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)

	var ok bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM tablas_generales WHERE empresa_id=$1 AND tabla=$2 AND clave=$3)`,
		empresa, TablaSubdiarios, in.Subdiario).Scan(&ok); err != nil {
		return 0, err
	}
	if !ok {
		errs = append(errs, fmt.Sprintf("subdiario %q no existe", in.Subdiario))
	}
	var cerrado bool
	_ = tx.QueryRow(ctx, `SELECT cerrado FROM periodos WHERE empresa_id=$1 AND anio=$2 AND mes=$3`, empresa, anio, mes).Scan(&cerrado)
	if cerrado {
		errs = append(errs, fmt.Sprintf("el periodo %02d/%d está cerrado", mes, anio))
	}

	switch in.Conversion {
	case ConvEspecial, ConvFecha: // the user supplies the rate
		if in.TipoCambio <= 0 {
			errs = append(errs, "indique el tipo de cambio")
		}
	case ConvVenta, ConvCompra:
		r, _, err := s.RateFor(ctx, in.Fecha, in.Conversion)
		if err != nil {
			errs = append(errs, err.Error())
		}
		in.TipoCambio = r
	default:
		errs = append(errs, "tipo de conversión inválido")
	}

	lines, lerrs, err := s.buildLines(ctx, tx, empresa, in)
	if err != nil {
		return 0, err
	}
	errs = append(errs, lerrs...)
	if len(errs) > 0 {
		return 0, errs
	}

	var id int64
	if in.ID != 0 {
		var oldAnio, oldMes int
		var oldSub, estado string
		err := tx.QueryRow(ctx, `SELECT anio, mes, subdiario, estado FROM comprobantes WHERE id=$1 AND empresa_id=$2 FOR UPDATE`,
			in.ID, empresa).Scan(&oldAnio, &oldMes, &oldSub, &estado)
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, ValidationError{"el comprobante no existe"}
		} else if err != nil {
			return 0, err
		}
		if estado == "A" {
			return 0, ValidationError{"el comprobante está anulado"}
		}
		if oldAnio != anio || oldMes != mes || oldSub != in.Subdiario {
			return 0, ValidationError{"no se puede cambiar el subdiario ni el mes de un comprobante; anúlelo y registre uno nuevo"}
		}
		if _, err := tx.Exec(ctx, `UPDATE comprobantes SET fecha=$2, moneda=$3, tipo_conversion=$4, tipo_cambio=$5, glosa=$6,
			usuario_id=$7, modificado=now() WHERE id=$1`, in.ID, in.Fecha, in.Moneda, in.Conversion, in.TipoCambio, in.Glosa, nullID(usuario)); err != nil {
			return 0, err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM comprobante_lineas WHERE comprobante_id=$1`, in.ID); err != nil {
			return 0, err
		}
		id = in.ID
	} else {
		numero, err := nextNumber(ctx, tx, empresa, in.Subdiario, anio, mes)
		if err != nil {
			return 0, err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO comprobantes (empresa_id, anio, mes, subdiario, numero, fecha, moneda, tipo_conversion,
				tipo_cambio, glosa, usuario_id) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11) RETURNING id`,
			empresa, anio, mes, in.Subdiario, numero, in.Fecha, in.Moneda, in.Conversion, in.TipoCambio, in.Glosa, nullID(usuario)).Scan(&id); err != nil {
			return 0, err
		}
	}

	for i, l := range lines {
		if _, err := tx.Exec(ctx, `INSERT INTO comprobante_lineas (comprobante_id, secuencia, empresa_id, cuenta, anexo_tipo, anexo_codigo,
				centro_costo, dh, importe, importe_mn, importe_us, tipo_doc, num_doc, fecha_doc, fecha_ven, glosa, automatica, mn_fijo, us_fijo)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19)`,
			id, i+1, empresa, l.Cuenta, l.AnexoTipo, l.AnexoCodigo, l.CentroCosto, l.DH, l.Importe, l.ImporteMN, l.ImporteUS,
			l.TipoDoc, l.NumDoc, nullTime(l.FechaDoc), nullTime(l.FechaVen), l.Glosa, l.Automatica, l.MN != 0, l.US != 0); err != nil {
			return 0, err
		}
	}
	msg, err := s.syncRegistro(ctx, tx, empresa, id, in, lines, anio, mes)
	if err != nil {
		return 0, fmt.Errorf("registro de compras/ventas: %w", err)
	}
	if notice != nil {
		*notice = msg
	}
	return id, tx.Commit(ctx)
}

// buildLines validates each line against the plan's requirements, converts
// amounts to both currencies and appends the automatic destination lines.
func (s *Service) buildLines(ctx context.Context, tx pgx.Tx, empresa int, in VoucherInput) ([]Line, ValidationError, error) {
	var errs ValidationError
	if len(in.Lines) < 2 {
		errs = append(errs, "el comprobante necesita al menos dos líneas")
	}
	codes := map[string]bool{}
	for _, l := range in.Lines {
		codes[strings.TrimSpace(l.Cuenta)] = true
	}
	accounts, err := loadAccounts(ctx, tx, empresa, codes)
	if err != nil {
		return nil, nil, err
	}
	destinos, err := loadDestinos(ctx, tx, empresa)
	if err != nil {
		return nil, nil, err
	}
	// automatic accounts may not be referenced directly; load them too
	auto := map[string]bool{}
	for _, a := range accounts {
		if a.ctaCargo != "" {
			auto[a.ctaCargo] = true
		}
		if a.ctaAbono != "" {
			auto[a.ctaAbono] = true
		}
	}
	for _, d := range destinos {
		auto[d.cargo], auto[d.abono] = true, true
	}
	if len(auto) > 0 {
		more, err := loadAccounts(ctx, tx, empresa, auto)
		if err != nil {
			return nil, nil, err
		}
		for k, v := range more {
			accounts[k] = v
		}
	}
	centros, err := tableKeys(ctx, tx, empresa, TablaCentrosCosto)
	if err != nil {
		return nil, nil, err
	}
	docs, err := tableKeys(ctx, tx, empresa, TablaTiposDocumento)
	if err != nil {
		return nil, nil, err
	}

	var out []Line
	for i, li := range in.Lines {
		n := i + 1
		li.Cuenta = strings.TrimSpace(li.Cuenta)
		li.AnexoCodigo = strings.TrimSpace(li.AnexoCodigo)
		li.CentroCosto = strings.TrimSpace(li.CentroCosto)
		li.TipoDoc = strings.ToUpper(strings.TrimSpace(li.TipoDoc))
		li.NumDoc = strings.TrimSpace(li.NumDoc)
		if li.Glosa == "" {
			li.Glosa = in.Glosa
		}
		a, found := accounts[li.Cuenta]
		switch {
		case !found:
			errs = append(errs, fmt.Sprintf("línea %d: la cuenta %q no existe", n, li.Cuenta))
			continue
		case !a.imputable:
			errs = append(errs, fmt.Sprintf("línea %d: la cuenta %s es de título, no admite movimiento", n, li.Cuenta))
		case !a.activo:
			errs = append(errs, fmt.Sprintf("línea %d: la cuenta %s está anulada", n, li.Cuenta))
		}
		if li.DH != "D" && li.DH != "H" {
			errs = append(errs, fmt.Sprintf("línea %d: indique Debe o Haber", n))
		}
		if in.Moneda != "US" {
			li.MN = 0
		} else {
			li.US = 0
		}
		if li.US < 0 {
			errs = append(errs, fmt.Sprintf("línea %d: el importe en dólares no puede ser negativo", n))
		}
		switch {
		case li.MN < 0:
			errs = append(errs, fmt.Sprintf("línea %d: el importe en soles no puede ser negativo", n))
		case li.Importe < 0 || li.Importe == 0 && li.MN == 0:
			errs = append(errs, fmt.Sprintf("línea %d: el importe debe ser mayor que cero", n))
		}
		if a.tipoAnexo != "" {
			if li.AnexoCodigo == "" {
				errs = append(errs, fmt.Sprintf("línea %d: la cuenta %s exige anexo tipo %s", n, li.Cuenta, a.tipoAnexo))
			} else {
				var exists bool
				if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM anexos WHERE empresa_id=$1 AND tipo=$2 AND codigo=$3 AND activo)`,
					empresa, a.tipoAnexo, li.AnexoCodigo).Scan(&exists); err != nil {
					return nil, nil, err
				}
				if !exists {
					errs = append(errs, fmt.Sprintf("línea %d: el anexo %s/%s no existe", n, a.tipoAnexo, li.AnexoCodigo))
				}
			}
		} else {
			li.AnexoCodigo = ""
		}
		if a.requiereCC && li.CentroCosto == "" {
			errs = append(errs, fmt.Sprintf("línea %d: la cuenta %s exige centro de costo", n, li.Cuenta))
		}
		if li.CentroCosto != "" && !centros[li.CentroCosto] {
			errs = append(errs, fmt.Sprintf("línea %d: el centro de costo %q no existe", n, li.CentroCosto))
		}
		if a.nivelSaldo == "3" && (li.TipoDoc == "" || li.NumDoc == "") {
			errs = append(errs, fmt.Sprintf("línea %d: la cuenta %s se controla por documento; indique tipo y número", n, li.Cuenta))
		}
		if li.TipoDoc != "" && !docs[li.TipoDoc] {
			errs = append(errs, fmt.Sprintf("línea %d: el tipo de documento %q no existe", n, li.TipoDoc))
		}
		if a.requiereVenc && li.FechaVen.IsZero() {
			errs = append(errs, fmt.Sprintf("línea %d: la cuenta %s exige fecha de vencimiento", n, li.Cuenta))
		}

		l := Line{LineInput: li, AnexoTipo: a.tipoAnexo}
		convert(&l, in.Moneda, in.TipoCambio)
		if li.MN != 0 {
			l.ImporteMN = li.MN
		}
		if li.US != 0 {
			l.ImporteUS = li.US
		}
		out = append(out, l)

		// class 9 destination, in cascade: the line's cost center (or its
		// nearest parent) when the account follows it, else the account's own
		cargo, abono := a.ctaCargo, a.ctaAbono
		if a.destinoCC && li.CentroCosto != "" {
			if d, ok := destinoDe(destinos, li.CentroCosto); ok {
				cargo, abono = d.cargo, d.abono
			}
		}
		if cargo != "" && abono != "" {
			_, okC := accounts[cargo]
			_, okA := accounts[abono]
			if !okC || !okA {
				errs = append(errs, fmt.Sprintf("línea %d: las cuentas automáticas %s/%s de %s no existen", n, cargo, abono, li.Cuenta))
				continue
			}
			first, second := "D", "H"
			if li.DH == "H" {
				first, second = "H", "D"
			}
			for _, pair := range [][2]string{{cargo, first}, {abono, second}} {
				al := l
				al.Cuenta, al.DH, al.Automatica = pair[0], pair[1], true
				al.AnexoCodigo, al.AnexoTipo, al.TipoDoc, al.NumDoc = "", "", "", ""
				out = append(out, al)
			}
		}
	}
	if len(errs) > 0 {
		return nil, errs, nil
	}

	var d, h money.Amount
	for _, l := range out {
		if l.DH == "D" {
			d += l.Importe
		} else {
			h += l.Importe
		}
	}
	if d != h {
		return nil, ValidationError{fmt.Sprintf("el comprobante no cuadra: Debe %s, Haber %s, diferencia %s",
			d.Display(), h.Display(), (d - h).Display())}, nil
	}
	// with soles fixed, the voucher must add up in soles as given: the
	// exchange difference line (CuadrarCambio) absorbs the rest
	var dmn, hmn money.Amount
	fijo := false
	for _, l := range out {
		fijo = fijo || l.MN != 0
		if l.DH == "D" {
			dmn += l.ImporteMN
		} else {
			hmn += l.ImporteMN
		}
	}
	if fijo {
		if dmn != hmn {
			return nil, ValidationError{fmt.Sprintf("el comprobante no cuadra en soles: Debe %s, Haber %s; falta la línea de diferencia de cambio",
				dmn.Display(), hmn.Display())}, nil
		}
		return out, nil, nil
	}
	balanceRounding(out, in.Moneda)
	return out, nil, nil
}

func convert(l *Line, moneda string, r money.Rate) {
	if moneda == "MN" {
		l.ImporteMN, l.ImporteUS = l.Importe, l.Importe.Div(r)
	} else {
		l.ImporteUS, l.ImporteMN = l.Importe, l.Importe.Mul(r)
	}
}

// balanceRounding absorbs cent differences that appear after converting
// each line to the other currency, by adjusting the largest line on the
// heavier side.
func balanceRounding(lines []Line, moneda string) {
	other := func(l *Line) *money.Amount {
		if moneda == "MN" {
			return &l.ImporteUS
		}
		return &l.ImporteMN
	}
	var d, h money.Amount
	for i := range lines {
		if lines[i].DH == "D" {
			d += *other(&lines[i])
		} else {
			h += *other(&lines[i])
		}
	}
	diff := d - h
	if diff == 0 {
		return
	}
	side := "D"
	if diff < 0 {
		side, diff = "H", -diff
	}
	// a line with its dollars fixed (cash in dollars) keeps them
	fija := func(l *Line) bool { return moneda == "MN" && l.US != 0 }
	best := -1
	for i := range lines {
		if lines[i].DH == side && !fija(&lines[i]) && (best < 0 || *other(&lines[i]) > *other(&lines[best])) {
			best = i
		}
	}
	if best >= 0 {
		*other(&lines[best]) -= diff
	}
}

func nextNumber(ctx context.Context, tx pgx.Tx, empresa int, sub string, anio, mes int) (string, error) {
	// never fall behind the highest existing number, e.g. after an import
	if _, err := tx.Exec(ctx, `INSERT INTO correlativos (empresa_id, subdiario, anio, mes, ultimo)
		SELECT $1, $2, $3, $4, COALESCE(MAX(substr(numero, 3)::int), 0) FROM comprobantes
		WHERE empresa_id=$1 AND subdiario=$2 AND anio=$3 AND mes=$4 AND numero ~ '^[0-9]{6}$'
		ON CONFLICT (empresa_id, subdiario, anio, mes) DO UPDATE SET ultimo = GREATEST(correlativos.ultimo, EXCLUDED.ultimo)`,
		empresa, sub, anio, mes); err != nil {
		return "", err
	}
	var n int
	if err := tx.QueryRow(ctx, `UPDATE correlativos SET ultimo = ultimo + 1
		WHERE empresa_id=$1 AND subdiario=$2 AND anio=$3 AND mes=$4 RETURNING ultimo`, empresa, sub, anio, mes).Scan(&n); err != nil {
		return "", err
	}
	if n > 9999 {
		return "", ValidationError{"se agotó la numeración del subdiario en el mes"}
	}
	return fmt.Sprintf("%02d%04d", mes, n), nil
}

func loadAccounts(ctx context.Context, tx pgx.Tx, empresa int, codes map[string]bool) (map[string]account, error) {
	list := make([]string, 0, len(codes))
	for c := range codes {
		list = append(list, c)
	}
	rows, err := tx.Query(ctx, `SELECT codigo, descripcion, tipo_anexo, nivel_saldo, cta_cargo, cta_abono, imputable, requiere_cc,
		requiere_venc, activo, destino_cc FROM cuentas WHERE empresa_id=$1 AND codigo = ANY($2)`, empresa, list)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]account{}
	for rows.Next() {
		var a account
		if err := rows.Scan(&a.codigo, &a.descripcion, &a.tipoAnexo, &a.nivelSaldo, &a.ctaCargo, &a.ctaAbono, &a.imputable,
			&a.requiereCC, &a.requiereVenc, &a.activo, &a.destinoCC); err != nil {
			return nil, err
		}
		out[a.codigo] = a
	}
	return out, rows.Err()
}

func tableKeys(ctx context.Context, tx pgx.Tx, empresa int, tabla string) (map[string]bool, error) {
	rows, err := tx.Query(ctx, `SELECT clave FROM tablas_generales WHERE empresa_id=$1 AND tabla=$2`, empresa, tabla)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		out[k] = true
	}
	return out, rows.Err()
}

func nullTime(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t
}

// Annul marks a voucher as void; it stays numbered but leaves the books.
func (s *Service) Annul(ctx context.Context, empresa int, id int64) error {
	var anio, mes int
	if err := s.pool.QueryRow(ctx, `SELECT anio, mes FROM comprobantes WHERE id=$1 AND empresa_id=$2`, id, empresa).Scan(&anio, &mes); err != nil {
		return ValidationError{"el comprobante no existe"}
	}
	var cerrado bool
	_ = s.pool.QueryRow(ctx, `SELECT cerrado FROM periodos WHERE empresa_id=$1 AND anio=$2 AND mes=$3`, empresa, anio, mes).Scan(&cerrado)
	if cerrado {
		return ValidationError{"el periodo está cerrado"}
	}
	_, err := s.pool.Exec(ctx, `UPDATE comprobantes SET estado='A', modificado=now() WHERE id=$1 AND empresa_id=$2`, id, empresa)
	return err
}

func (s *Service) Get(ctx context.Context, empresa int, id int64) (*Voucher, error) {
	v := &Voucher{ID: id}
	err := s.pool.QueryRow(ctx, `SELECT c.anio, c.mes, c.subdiario, COALESCE(t.descripcion, ''), c.numero, c.fecha, c.moneda,
			c.tipo_conversion, c.tipo_cambio::text, c.glosa, c.estado, COALESCE(u.alias, '')
		FROM comprobantes c
		LEFT JOIN tablas_generales t ON t.empresa_id=c.empresa_id AND t.tabla=$3 AND t.clave=c.subdiario
		LEFT JOIN usuarios u ON u.id=c.usuario_id
		WHERE c.id=$1 AND c.empresa_id=$2`, id, empresa, TablaSubdiarios).Scan(&v.Anio, &v.Mes, &v.Subdiario, &v.SubdDesc, &v.Numero, &v.Fecha,
		&v.Moneda, &v.Conversion, &v.TipoCambio, &v.Glosa, &v.Estado, &v.Usuario)
	if err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT l.secuencia, l.cuenta, COALESCE(k.descripcion,''), l.anexo_tipo, l.anexo_codigo,
			COALESCE(a.descripcion,''), l.centro_costo, l.dh, l.importe::text, l.importe_mn::text, l.importe_us::text, l.tipo_doc,
			l.num_doc, COALESCE(l.fecha_doc, '0001-01-01'), COALESCE(l.fecha_ven, '0001-01-01'), l.glosa, l.automatica, l.mn_fijo, l.us_fijo
		FROM comprobante_lineas l
		LEFT JOIN cuentas k ON k.empresa_id=l.empresa_id AND k.codigo=l.cuenta
		LEFT JOIN anexos a ON a.empresa_id=l.empresa_id AND a.tipo=l.anexo_tipo AND a.codigo=l.anexo_codigo
		WHERE l.comprobante_id=$1 ORDER BY l.secuencia`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var l Line
		var fijo, usFijo bool
		if err := rows.Scan(&l.Secuencia, &l.Cuenta, &l.CuentaDesc, &l.AnexoTipo, &l.AnexoCodigo, &l.AnexoDesc, &l.CentroCosto, &l.DH,
			&l.Importe, &l.ImporteMN, &l.ImporteUS, &l.TipoDoc, &l.NumDoc, &l.FechaDoc, &l.FechaVen, &l.Glosa, &l.Automatica, &fijo, &usFijo); err != nil {
			return nil, err
		}
		if fijo {
			l.MN = l.ImporteMN
		}
		if usFijo {
			l.US = l.ImporteUS
		}
		if l.FechaDoc.Year() == 1 {
			l.FechaDoc = time.Time{}
		}
		if l.FechaVen.Year() == 1 {
			l.FechaVen = time.Time{}
		}
		if l.DH == "D" {
			v.TotalDebe += l.Importe
		} else {
			v.TotalHaber += l.Importe
		}
		v.Lines = append(v.Lines, l)
	}
	return v, rows.Err()
}

type VoucherRow struct {
	ID        int64
	Subdiario string
	Numero    string
	Fecha     time.Time
	Moneda    string
	Glosa     string
	Estado    string
	Total     money.Amount
}

func (s *Service) List(ctx context.Context, empresa, anio, mes int, subdiario string) ([]VoucherRow, error) {
	rows, err := s.pool.Query(ctx, `SELECT c.id, c.subdiario, c.numero, c.fecha, c.moneda, c.glosa, c.estado,
			COALESCE(SUM(l.importe) FILTER (WHERE l.dh='D'), 0)::text
		FROM comprobantes c LEFT JOIN comprobante_lineas l ON l.comprobante_id=c.id
		WHERE c.empresa_id=$1 AND c.anio=$2 AND c.mes=$3 AND ($4 = '' OR c.subdiario=$4)
		GROUP BY c.id ORDER BY c.subdiario, c.numero`, empresa, anio, mes, subdiario)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []VoucherRow
	for rows.Next() {
		var r VoucherRow
		if err := rows.Scan(&r.ID, &r.Subdiario, &r.Numero, &r.Fecha, &r.Moneda, &r.Glosa, &r.Estado, &r.Total); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func nullID(id int) any {
	if id == 0 {
		return nil
	}
	return id
}

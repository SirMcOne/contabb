// Package tesoreria reconciles the bank accounts and projects the cash
// flow. A bank statement is imported and each of its movements is matched
// with a line of the bank account in the ledger, automatically (same
// amount, close dates, the operation number) or by hand; a bank charge
// not in the ledger becomes an entry. The reconciliation explains the
// difference between the bank's balance and the books'. The cash flow
// projects the balances of cash and banks with the receivables and
// payables by due date and the items typed by hand.
package tesoreria

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"contabb/internal/compras"
	"contabb/internal/contab"
	"contabb/internal/crm"
	"contabb/internal/money"
)

type Service struct {
	pool   *pgxpool.Pool
	contab *contab.Service
	cmp    *compras.Service
	crm    *crm.Service
}

func New(pool *pgxpool.Pool, c *contab.Service, cmp *compras.Service, cr *crm.Service) *Service {
	return &Service{pool: pool, contab: c, cmp: cmp, crm: cr}
}

func hoy() time.Time {
	t := time.Now().In(time.FixedZone("PET", -5*3600))
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

func nullUsuario(id int) *int {
	if id == 0 {
		return nil
	}
	return &id
}

// ---- configuración y cuentas ----

type Config struct{ Subdiario string }

func (s *Service) Config(ctx context.Context, empresa int) (Config, error) {
	var c Config
	err := s.pool.QueryRow(ctx, `SELECT subdiario FROM tesoreria_config WHERE empresa_id=$1`, empresa).Scan(&c.Subdiario)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, nil
	}
	return c, err
}

func (s *Service) GuardarConfig(ctx context.Context, empresa int, c Config) error {
	c.Subdiario = strings.TrimSpace(c.Subdiario)
	if c.Subdiario != "" {
		var ok bool
		s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM tablas_generales WHERE empresa_id=$1 AND tabla=$2 AND clave=$3)`,
			empresa, contab.TablaSubdiarios, c.Subdiario).Scan(&ok)
		if !ok {
			return contab.ValidationError{"el subdiario no existe"}
		}
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO tesoreria_config (empresa_id, subdiario) VALUES ($1,$2)
		ON CONFLICT (empresa_id) DO UPDATE SET subdiario=EXCLUDED.subdiario`, empresa, c.Subdiario)
	return err
}

// CuentaBanco is a cash or bank account of the chart.
type CuentaBanco struct {
	Codigo, Descripcion string
	Moneda              string // MN or US
	Saldo               money.Amount
}

// columna is the ledger column of an account's currency.
func columna(moneda string) string {
	if moneda == "US" {
		return "importe_us"
	}
	return "importe_mn"
}

// Cuentas lists the imputable accounts 10 with their balance on a date.
func (s *Service) Cuentas(ctx context.Context, empresa int, al time.Time) ([]CuentaBanco, error) {
	rows, err := s.pool.Query(ctx, `SELECT c.codigo, c.descripcion, CASE WHEN c.moneda_ref = 'US' THEN 'US' ELSE 'MN' END,
			COALESCE((SELECT sum(CASE WHEN l.dh='D' THEN 1 ELSE -1 END * CASE WHEN c.moneda_ref = 'US' THEN l.importe_us ELSE l.importe_mn END)
				FROM comprobante_lineas l JOIN comprobantes v ON v.id = l.comprobante_id
				WHERE l.empresa_id = c.empresa_id AND l.cuenta = c.codigo AND v.estado = 'V' AND v.fecha <= $2), 0)
		FROM cuentas c WHERE c.empresa_id=$1 AND c.codigo LIKE '10%' AND c.imputable ORDER BY c.codigo`, empresa, al)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[CuentaBanco])
}

func (s *Service) cuenta(ctx context.Context, empresa int, codigo string) (CuentaBanco, error) {
	list, err := s.Cuentas(ctx, empresa, hoy())
	if err != nil {
		return CuentaBanco{}, err
	}
	for _, c := range list {
		if c.Codigo == codigo {
			return c, nil
		}
	}
	return CuentaBanco{}, contab.ValidationError{"la cuenta " + codigo + " no es una cuenta imputable de caja o bancos (10)"}
}

// ---- extractos ----

// Extracto is an imported bank statement.
type Extracto struct {
	ID                       int64
	Cuenta, Moneda           string
	Desde, Hasta             time.Time
	SaldoInicial, SaldoFinal money.Amount
	Nombre                   string
	Movimientos, Conciliados int
	Creado                   time.Time
}

// Pendientes is how many of its movements are not matched.
func (e Extracto) Pendientes() int { return e.Movimientos - e.Conciliados }

const extractoSelect = `SELECT e.id, e.cuenta, e.moneda, e.desde, e.hasta, e.saldo_inicial, e.saldo_final, e.nombre,
		(SELECT count(*) FROM bancos_movimientos m WHERE m.extracto_id = e.id)::int,
		(SELECT count(*) FROM bancos_movimientos m WHERE m.extracto_id = e.id AND m.comprobante_id IS NOT NULL)::int, e.creado
	FROM bancos_extractos e`

func (s *Service) Extractos(ctx context.Context, empresa int, cuenta string) ([]Extracto, error) {
	rows, err := s.pool.Query(ctx, extractoSelect+` WHERE e.empresa_id=$1 AND ($2 = '' OR e.cuenta=$2) ORDER BY e.hasta DESC, e.id DESC`,
		empresa, cuenta)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Extracto])
}

func (s *Service) Extracto(ctx context.Context, empresa int, id int64) (Extracto, error) {
	rows, err := s.pool.Query(ctx, extractoSelect+` WHERE e.empresa_id=$1 AND e.id=$2`, empresa, id)
	if err != nil {
		return Extracto{}, err
	}
	e, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[Extracto])
	if errors.Is(err, pgx.ErrNoRows) {
		return e, contab.ValidationError{"el extracto no existe"}
	}
	return e, err
}

// Movimiento is a line of a bank statement.
type Movimiento struct {
	ID                     int64
	Linea                  int
	Fecha                  time.Time
	Descripcion, Operacion string
	Importe                money.Amount // positive: money in
	ComprobanteID          int64        // the ledger line it matches
	Secuencia              int
	Asiento                string // the entry's number
	Automatico             bool
}

func (m Movimiento) Conciliado() bool { return m.ComprobanteID != 0 }

// leerImporte reads 1,234.50, -1234.50 or (1,234.50).
func leerImporte(s string) (money.Amount, bool) {
	s = strings.TrimSpace(strings.NewReplacer(",", "", "S/", "", "US$", "", "$", "", " ", "").Replace(s))
	if s == "" {
		return 0, true
	}
	neg := strings.HasPrefix(s, "(") && strings.HasSuffix(s, ")")
	s = strings.Trim(s, "()")
	a, err := money.ParseAmount(s)
	if err != nil {
		return 0, false
	}
	if neg {
		a = -a
	}
	return a, true
}

func leerFecha(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	for _, f := range []string{"02/01/2006", "2006-01-02", "02-01-2006", "2/1/2006", "02/01/06"} {
		if t, err := time.Parse(f, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// ImportarExtracto stores a bank statement: lines "fecha;descripción;
// operación;importe" (signed) or "fecha;descripción;operación;cargo;abono",
// separated by semicolons, tabs or commas outside the amounts. Lines that
// do not start with a date (the bank's headings) are skipped. The opening
// balance plus the movements must give the closing balance.
func (s *Service) ImportarExtracto(ctx context.Context, empresa, usuario int, cuenta string, saldoInicial, saldoFinal money.Amount,
	nombre, texto string) (int64, error) {
	c, err := s.cuenta(ctx, empresa, strings.TrimSpace(cuenta))
	if err != nil {
		return 0, err
	}
	var movs []Movimiento
	var errs contab.ValidationError
	for n, linea := range strings.Split(strings.ReplaceAll(texto, "\r", ""), "\n") {
		if strings.TrimSpace(linea) == "" {
			continue
		}
		sep := ";"
		switch {
		case strings.Contains(linea, "\t"):
			sep = "\t"
		case !strings.Contains(linea, ";"):
			sep = "|"
		}
		p := strings.Split(linea, sep)
		for i := range p {
			p[i] = strings.Trim(strings.TrimSpace(p[i]), `"`)
		}
		fecha, ok := leerFecha(p[0])
		if !ok {
			continue // a heading
		}
		m := Movimiento{Linea: len(movs) + 1, Fecha: fecha}
		switch len(p) {
		case 4:
			imp, ok := leerImporte(p[3])
			if !ok {
				errs = append(errs, fmt.Sprintf("línea %d: el importe no es un número", n+1))
				continue
			}
			m.Descripcion, m.Operacion, m.Importe = p[1], p[2], imp
		case 5:
			cargo, ok1 := leerImporte(p[3])
			abono, ok2 := leerImporte(p[4])
			if !ok1 || !ok2 {
				errs = append(errs, fmt.Sprintf("línea %d: el cargo o el abono no es un número", n+1))
				continue
			}
			if cargo < 0 {
				cargo = -cargo
			}
			m.Descripcion, m.Operacion, m.Importe = p[1], p[2], abono-cargo
		default:
			errs = append(errs, fmt.Sprintf("línea %d: use fecha;descripción;operación;importe o fecha;descripción;operación;cargo;abono", n+1))
			continue
		}
		if m.Importe == 0 {
			continue
		}
		movs = append(movs, m)
	}
	if len(errs) == 0 && len(movs) == 0 {
		errs = append(errs, "el extracto no tiene movimientos")
	}
	if len(errs) > 0 {
		return 0, errs
	}
	suma := saldoInicial
	desde, hasta := movs[0].Fecha, movs[0].Fecha
	for _, m := range movs {
		suma += m.Importe
		if m.Fecha.Before(desde) {
			desde = m.Fecha
		}
		if m.Fecha.After(hasta) {
			hasta = m.Fecha
		}
	}
	if suma != saldoFinal {
		return 0, contab.ValidationError{fmt.Sprintf("el saldo final no cuadra: el saldo inicial más los movimientos da %s y el extracto dice %s",
			suma.Display(), saldoFinal.Display())}
	}
	var repetido bool
	s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM bancos_extractos WHERE empresa_id=$1 AND cuenta=$2 AND desde <= $4 AND hasta >= $3)`,
		empresa, c.Codigo, desde, hasta).Scan(&repetido)
	if repetido {
		return 0, contab.ValidationError{"ya hay un extracto de esa cuenta con movimientos en esas fechas"}
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	var id int64
	if err := tx.QueryRow(ctx, `INSERT INTO bancos_extractos (empresa_id, cuenta, moneda, desde, hasta, saldo_inicial, saldo_final, nombre, usuario_id)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9) RETURNING id`, empresa, c.Codigo, c.Moneda, desde, hasta, saldoInicial, saldoFinal,
		strings.TrimSpace(nombre), nullUsuario(usuario)).Scan(&id); err != nil {
		return 0, err
	}
	for _, m := range movs {
		if _, err := tx.Exec(ctx, `INSERT INTO bancos_movimientos (extracto_id, empresa_id, linea, fecha, descripcion, operacion, importe)
			VALUES ($1,$2,$3,$4,$5,$6,$7)`, id, empresa, m.Linea, m.Fecha, m.Descripcion, m.Operacion, m.Importe); err != nil {
			return 0, err
		}
	}
	return id, tx.Commit(ctx)
}

// EliminarExtracto deletes a statement with its matches.
func (s *Service) EliminarExtracto(ctx context.Context, empresa int, id int64) error {
	t, err := s.pool.Exec(ctx, `DELETE FROM bancos_extractos WHERE id=$1 AND empresa_id=$2`, id, empresa)
	if err == nil && t.RowsAffected() == 0 {
		return contab.ValidationError{"el extracto no existe"}
	}
	return err
}

// Movimientos lists a statement's movements with their matches; a match
// with a voided entry no longer counts.
func (s *Service) Movimientos(ctx context.Context, empresa int, extracto int64) ([]Movimiento, error) {
	rows, err := s.pool.Query(ctx, `SELECT m.id, m.linea, m.fecha, m.descripcion, m.operacion, m.importe,
			CASE WHEN v.estado = 'V' THEN COALESCE(m.comprobante_id, 0) ELSE 0 END, CASE WHEN v.estado = 'V' THEN COALESCE(m.secuencia, 0) ELSE 0 END,
			CASE WHEN v.estado = 'V' THEN v.subdiario || '-' || v.numero ELSE '' END, m.automatico
		FROM bancos_movimientos m LEFT JOIN comprobantes v ON v.id = m.comprobante_id
		WHERE m.extracto_id=$1 AND m.empresa_id=$2 ORDER BY m.linea`, extracto, empresa)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Movimiento])
}

// LineaLibro is a line of the bank account in the ledger.
type LineaLibro struct {
	ComprobanteID int64
	Secuencia     int
	Fecha         time.Time
	Asiento       string
	Glosa         string
	NumDoc        string
	Importe       money.Amount // positive: debit, money in
	MovimientoID  int64        // the bank movement it matches
}

// lineasLibro lists the account's ledger lines in posted entries between
// two dates, with their matches.
func (s *Service) lineasLibro(ctx context.Context, empresa int, cuenta, moneda string, desde, hasta time.Time) ([]LineaLibro, error) {
	rows, err := s.pool.Query(ctx, `SELECT l.comprobante_id, l.secuencia, v.fecha, v.subdiario || '-' || v.numero,
			CASE WHEN l.glosa <> '' THEN l.glosa ELSE v.glosa END, l.num_doc,
			CASE WHEN l.dh = 'D' THEN 1 ELSE -1 END * l.`+columna(moneda)+`,
			COALESCE((SELECT m.id FROM bancos_movimientos m WHERE m.comprobante_id = l.comprobante_id AND m.secuencia = l.secuencia), 0)
		FROM comprobante_lineas l JOIN comprobantes v ON v.id = l.comprobante_id
		WHERE l.empresa_id=$1 AND l.cuenta=$2 AND v.estado='V' AND v.fecha BETWEEN $3 AND $4 AND l.`+columna(moneda)+` <> 0
		ORDER BY v.fecha, v.id, l.secuencia`, empresa, cuenta, desde, hasta)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[LineaLibro])
}

// inicioConciliacion is the first date reconciled of an account: the start
// of its first statement.
func (s *Service) inicioConciliacion(ctx context.Context, empresa int, cuenta string) time.Time {
	var d *time.Time
	s.pool.QueryRow(ctx, `SELECT min(desde) FROM bancos_extractos WHERE empresa_id=$1 AND cuenta=$2`, empresa, cuenta).Scan(&d)
	if d == nil {
		return hoy()
	}
	return *d
}

// LineasPendientes lists the account's ledger lines not matched yet, from
// the start of its reconciliation to hasta.
func (s *Service) LineasPendientes(ctx context.Context, empresa int, e Extracto) ([]LineaLibro, error) {
	// an entry may precede the bank's date by a few days, even before the first statement
	desde := s.inicioConciliacion(ctx, empresa, e.Cuenta).AddDate(0, 0, -diasMaximos)
	list, err := s.lineasLibro(ctx, empresa, e.Cuenta, e.Moneda, desde, e.Hasta.AddDate(0, 0, 10))
	if err != nil {
		return nil, err
	}
	var out []LineaLibro
	for _, l := range list {
		if l.MovimientoID == 0 {
			out = append(out, l)
		}
	}
	return out, nil
}

// diasMaximos is how far apart the bank's date and the entry's may be to
// match automatically.
const diasMaximos = 5

// Autoconciliar matches each unmatched movement of a statement with an
// unmatched ledger line of the same amount within five days, preferring
// the one whose description or document carries the operation number,
// then the closest date. It returns how many it matched.
func (s *Service) Autoconciliar(ctx context.Context, empresa, usuario int, extracto int64) (int, error) {
	e, err := s.Extracto(ctx, empresa, extracto)
	if err != nil {
		return 0, err
	}
	movs, err := s.Movimientos(ctx, empresa, extracto)
	if err != nil {
		return 0, err
	}
	lineas, err := s.LineasPendientes(ctx, empresa, e)
	if err != nil {
		return 0, err
	}
	usada := map[[2]int64]bool{}
	n := 0
	for _, m := range movs {
		if m.Conciliado() {
			continue
		}
		mejor, puntaje := -1, math.MaxInt
		for i, l := range lineas {
			k := [2]int64{l.ComprobanteID, int64(l.Secuencia)}
			if usada[k] || l.Importe != m.Importe {
				continue
			}
			dias := int(math.Abs(l.Fecha.Sub(m.Fecha).Hours() / 24))
			if dias > diasMaximos {
				continue
			}
			p := dias * 10
			if op := strings.TrimLeft(strings.TrimSpace(m.Operacion), "0"); len(op) >= 3 &&
				(strings.Contains(l.Glosa, op) || strings.Contains(l.NumDoc, op)) {
				p -= 1000
			}
			if p < puntaje {
				mejor, puntaje = i, p
			}
		}
		if mejor < 0 {
			continue
		}
		l := lineas[mejor]
		usada[[2]int64{l.ComprobanteID, int64(l.Secuencia)}] = true
		if err := s.marcar(ctx, empresa, usuario, m.ID, l.ComprobanteID, l.Secuencia, true); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

func (s *Service) marcar(ctx context.Context, empresa, usuario int, mov, comprobante int64, secuencia int, auto bool) error {
	_, err := s.pool.Exec(ctx, `UPDATE bancos_movimientos SET comprobante_id=$3, secuencia=$4, conciliado=now(), conciliado_por=$5, automatico=$6
		WHERE id=$1 AND empresa_id=$2`, mov, empresa, comprobante, secuencia, nullUsuario(usuario), auto)
	if err != nil && strings.Contains(err.Error(), "bancos_movimientos_linea") {
		return contab.ValidationError{"esa línea del asiento ya está conciliada con otro movimiento"}
	}
	return err
}

// Conciliar matches a movement with a ledger line of the same account and
// amount, by hand.
func (s *Service) Conciliar(ctx context.Context, empresa, usuario int, mov, comprobante int64, secuencia int) error {
	var cuenta, moneda string
	var importe money.Amount
	if err := s.pool.QueryRow(ctx, `SELECT e.cuenta, e.moneda, m.importe FROM bancos_movimientos m JOIN bancos_extractos e ON e.id = m.extracto_id
		WHERE m.id=$1 AND m.empresa_id=$2`, mov, empresa).Scan(&cuenta, &moneda, &importe); err != nil {
		return contab.ValidationError{"el movimiento no existe"}
	}
	var linea money.Amount
	var cuentaLinea, estado string
	if err := s.pool.QueryRow(ctx, `SELECT l.cuenta, v.estado, CASE WHEN l.dh = 'D' THEN 1 ELSE -1 END * l.`+columna(moneda)+`
		FROM comprobante_lineas l JOIN comprobantes v ON v.id = l.comprobante_id
		WHERE l.comprobante_id=$1 AND l.secuencia=$2 AND l.empresa_id=$3`, comprobante, secuencia, empresa).Scan(&cuentaLinea, &estado, &linea); err != nil {
		return contab.ValidationError{"la línea del asiento no existe"}
	}
	switch {
	case cuentaLinea != cuenta || estado != "V":
		return contab.ValidationError{"la línea no es de la cuenta " + cuenta + " en un asiento vigente"}
	case linea != importe:
		return contab.ValidationError{fmt.Sprintf("los importes no coinciden: banco %s, libros %s", importe.Display(), linea.Display())}
	}
	return s.marcar(ctx, empresa, usuario, mov, comprobante, secuencia, false)
}

// Desconciliar undoes a movement's match.
func (s *Service) Desconciliar(ctx context.Context, empresa int, mov int64) error {
	_, err := s.pool.Exec(ctx, `UPDATE bancos_movimientos SET comprobante_id=NULL, secuencia=NULL, conciliado=NULL, conciliado_por=NULL,
		automatico=false WHERE id=$1 AND empresa_id=$2`, mov, empresa)
	return err
}

// CrearAsiento posts a movement the books do not have yet (bank charges,
// ITF, interest, a transfer received…) against the given account, and
// matches it.
func (s *Service) CrearAsiento(ctx context.Context, empresa, usuario int, mov int64, contra, centro, glosa string) (int64, error) {
	cfg, err := s.Config(ctx, empresa)
	if err != nil {
		return 0, err
	}
	if cfg.Subdiario == "" {
		return 0, contab.ValidationError{"elija el subdiario de los asientos de tesorería en la configuración"}
	}
	var cuenta, moneda, descripcion, operacion string
	var fecha time.Time
	var importe money.Amount
	var conciliado *int64
	if err := s.pool.QueryRow(ctx, `SELECT e.cuenta, e.moneda, m.fecha, m.importe, m.descripcion, m.operacion, m.comprobante_id
		FROM bancos_movimientos m JOIN bancos_extractos e ON e.id = m.extracto_id WHERE m.id=$1 AND m.empresa_id=$2`, mov, empresa).
		Scan(&cuenta, &moneda, &fecha, &importe, &descripcion, &operacion, &conciliado); err != nil {
		return 0, contab.ValidationError{"el movimiento no existe"}
	}
	if conciliado != nil {
		return 0, contab.ValidationError{"el movimiento ya está conciliado"}
	}
	glosa = strings.TrimSpace(glosa)
	if glosa == "" {
		glosa = strings.TrimSpace(descripcion + " " + operacion)
	}
	banco, otra := "D", "H"
	abs := importe
	if importe < 0 {
		banco, otra, abs = "H", "D", -importe
	}
	// a bank account usually carries the current account as its anexo: reuse the last one
	var anexo string
	s.pool.QueryRow(ctx, `SELECT l.anexo_codigo FROM comprobante_lineas l JOIN comprobantes v ON v.id = l.comprobante_id
		WHERE l.empresa_id=$1 AND l.cuenta=$2 AND v.estado='V' AND l.anexo_codigo <> '' ORDER BY v.fecha DESC, v.id DESC LIMIT 1`, empresa, cuenta).Scan(&anexo)
	in := contab.VoucherInput{Subdiario: cfg.Subdiario, Fecha: fecha, Moneda: moneda, Conversion: contab.ConvVenta, Glosa: glosa,
		Lines: []contab.LineInput{{Cuenta: cuenta, AnexoCodigo: anexo, DH: banco, Importe: abs, NumDoc: operacion, Glosa: glosa},
			{Cuenta: strings.TrimSpace(contra), CentroCosto: strings.TrimSpace(centro), DH: otra, Importe: abs, Glosa: glosa}}}
	id, err := s.contab.Save(ctx, empresa, usuario, in)
	if err != nil {
		return 0, err
	}
	var sec int
	s.pool.QueryRow(ctx, `SELECT secuencia FROM comprobante_lineas WHERE comprobante_id=$1 AND cuenta=$2 ORDER BY secuencia LIMIT 1`, id, cuenta).Scan(&sec)
	return id, s.marcar(ctx, empresa, usuario, mov, id, sec, false)
}

// ---- estado de conciliación ----

// Conciliacion explains the difference between the bank's closing balance
// and the books' on the statement's last day.
type Conciliacion struct {
	Extracto
	SaldoLibros                                          money.Amount
	DepositosTransito                                    []LineaLibro // in the books, not in the bank yet
	PagosPendientes                                      []LineaLibro // cheques and transfers not charged yet
	AbonosNoContabilizados                               []Movimiento // in the bank, not in the books
	CargosNoContabilizados                               []Movimiento
	TotalDepositos, TotalPagos, TotalAbonos, TotalCargos money.Amount
}

// SaldoBancoAjustado is the bank's balance plus deposits in transit less
// pending payments.
func (c Conciliacion) SaldoBancoAjustado() money.Amount {
	return c.SaldoFinal + c.TotalDepositos - c.TotalPagos
}

// SaldoLibrosAjustado is the books' balance plus credits and less charges
// of the bank not posted yet.
func (c Conciliacion) SaldoLibrosAjustado() money.Amount {
	return c.SaldoLibros + c.TotalAbonos - c.TotalCargos
}

// Diferencia is what remains unexplained; zero when reconciled.
func (c Conciliacion) Diferencia() money.Amount {
	return c.SaldoBancoAjustado() - c.SaldoLibrosAjustado()
}

func (s *Service) Conciliacion(ctx context.Context, empresa int, extracto int64) (Conciliacion, error) {
	e, err := s.Extracto(ctx, empresa, extracto)
	if err != nil {
		return Conciliacion{}, err
	}
	c := Conciliacion{Extracto: e}
	s.pool.QueryRow(ctx, `SELECT COALESCE(sum(CASE WHEN l.dh='D' THEN 1 ELSE -1 END * l.`+columna(e.Moneda)+`), 0)
		FROM comprobante_lineas l JOIN comprobantes v ON v.id = l.comprobante_id
		WHERE l.empresa_id=$1 AND l.cuenta=$2 AND v.estado='V' AND v.fecha <= $3`, empresa, e.Cuenta, e.Hasta).Scan(&c.SaldoLibros)
	lineas, err := s.lineasLibro(ctx, empresa, e.Cuenta, e.Moneda, s.inicioConciliacion(ctx, empresa, e.Cuenta), e.Hasta)
	if err != nil {
		return c, err
	}
	// a ledger line matched with a movement of a later statement is still pending on this date
	rows, err := s.pool.Query(ctx, `SELECT m.comprobante_id, m.secuencia FROM bancos_movimientos m WHERE m.empresa_id=$1 AND m.comprobante_id IS NOT NULL
		AND m.fecha <= $2 AND m.extracto_id IN (SELECT id FROM bancos_extractos WHERE cuenta=$3 AND empresa_id=$1)`, empresa, e.Hasta, e.Cuenta)
	if err != nil {
		return c, err
	}
	enBanco := map[[2]int64]bool{}
	for rows.Next() {
		var comp int64
		var sec int
		rows.Scan(&comp, &sec)
		enBanco[[2]int64{comp, int64(sec)}] = true
	}
	rows.Close()
	for _, l := range lineas {
		if enBanco[[2]int64{l.ComprobanteID, int64(l.Secuencia)}] {
			continue
		}
		if l.Importe > 0 {
			c.DepositosTransito = append(c.DepositosTransito, l)
			c.TotalDepositos += l.Importe
		} else {
			c.PagosPendientes = append(c.PagosPendientes, l)
			c.TotalPagos -= l.Importe
		}
	}
	// the bank's movements up to this statement not posted
	rows, err = s.pool.Query(ctx, `SELECT m.id, m.linea, m.fecha, m.descripcion, m.operacion, m.importe, 0::bigint, 0, '', false
		FROM bancos_movimientos m JOIN bancos_extractos e ON e.id = m.extracto_id
		LEFT JOIN comprobantes v ON v.id = m.comprobante_id
		WHERE m.empresa_id=$1 AND e.cuenta=$2 AND m.fecha <= $3 AND (m.comprobante_id IS NULL OR v.estado <> 'V' OR v.fecha > $3)
		ORDER BY m.fecha, m.linea`, empresa, e.Cuenta, e.Hasta)
	if err != nil {
		return c, err
	}
	movs, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Movimiento])
	if err != nil {
		return c, err
	}
	for _, m := range movs {
		if m.Importe > 0 {
			c.AbonosNoContabilizados = append(c.AbonosNoContabilizados, m)
			c.TotalAbonos += m.Importe
		} else {
			c.CargosNoContabilizados = append(c.CargosNoContabilizados, m)
			c.TotalCargos -= m.Importe
		}
	}
	sort.SliceStable(c.DepositosTransito, func(i, j int) bool { return c.DepositosTransito[i].Fecha.Before(c.DepositosTransito[j].Fecha) })
	return c, nil
}

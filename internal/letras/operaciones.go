package letras

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"contabb/internal/contab"
	"contabb/internal/money"
)

// operacion is a change of state of a bill with the voucher lines it
// posts (none for a pure change of state in the same account).
type operacion struct {
	evento  Evento
	estado  string // the bill's new state
	lines   []contab.LineInput
	glosa   string
	antes   func(tx pgx.Tx, e *Evento) error // runs before the event is recorded (a renewal creates its new bill)
	despues func(tx pgx.Tx, vid int64) error
}

// aplicar posts the operation's voucher and records the event and the
// bill's new state, refusing it if the bill changed meanwhile.
func (s *Service) aplicar(ctx context.Context, empresa, usuario int, l Letra, op operacion) (Evento, error) {
	cfg, err := s.Config(ctx, empresa)
	if err != nil {
		return op.evento, err
	}
	if len(op.lines) > 0 && cfg.Subdiario == "" {
		return op.evento, contab.ValidationError{"configure el subdiario de las letras"}
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return op.evento, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(7102, $1)`, empresa); err != nil {
		return op.evento, err
	}
	var estado string
	if err := tx.QueryRow(ctx, `SELECT estado FROM letras WHERE id=$1 AND empresa_id=$2`, l.ID, empresa).Scan(&estado); err != nil {
		return op.evento, err
	}
	if estado != l.Estado {
		return op.evento, contab.ValidationError{"la letra cambió mientras tanto; vuelva a intentarlo"}
	}
	if op.antes != nil {
		if err := op.antes(tx, &op.evento); err != nil {
			return op.evento, err
		}
	}
	var vid int64
	if len(op.lines) > 0 {
		glosa := op.glosa
		if glosa == "" {
			glosa = strings.ToUpper(op.evento.NombreEvento() + " LETRA " + l.Numero)
		}
		vid, err = s.contab.Save(ctx, empresa, usuario, contab.VoucherInput{Subdiario: cfg.Subdiario, Fecha: op.evento.Fecha, Moneda: "MN",
			Conversion: contab.ConvVenta, Glosa: recortar(glosa, 60), Lines: op.lines})
		if err != nil {
			return op.evento, err
		}
	}
	e := op.evento
	err = tx.QueryRow(ctx, `INSERT INTO letras_eventos (empresa_id, letra_id, fecha, tipo, estado_anterior, importe, interes, cuenta, banco,
			numero_unico, glosa, nueva_letra_id, comprobante_id, usuario_id) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14) RETURNING id`,
		empresa, l.ID, e.Fecha, e.Tipo, l.Estado, e.Importe, e.Interes, e.Cuenta, e.Banco, e.NumeroUnico, recortar(e.Glosa, 120),
		nullID(e.NuevaLetraID), nullID(vid), nullUsuario(usuario)).Scan(&e.ID)
	if err == nil {
		_, err = tx.Exec(ctx, `UPDATE letras SET estado=$3, banco=CASE WHEN $4 = '' THEN banco ELSE $4 END,
				numero_unico=CASE WHEN $5 = '' THEN numero_unico ELSE $5 END WHERE id=$1 AND empresa_id=$2`,
			l.ID, empresa, op.estado, e.Banco, e.NumeroUnico)
	}
	if err == nil && op.despues != nil {
		err = op.despues(tx, vid)
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		if vid != 0 {
			s.contab.Annul(context.WithoutCancel(ctx), empresa, vid)
		}
		return e, err
	}
	e.ComprobanteID = vid
	return e, nil
}

// letraPara reads a bill and checks it can take an operation from its
// current state.
func (s *Service) letraPara(ctx context.Context, empresa int, id int64, que string, tipo string, desde ...string) (Letra, error) {
	l, err := s.Letra(ctx, empresa, id)
	if err != nil {
		return l, err
	}
	if tipo != "" && l.Tipo != tipo {
		return l, contab.ValidationError{fmt.Sprintf("%s solo aplica a letras por %s", que, tipo)}
	}
	if !slices.Contains(desde, l.Estado) {
		return l, contab.ValidationError{fmt.Sprintf("no se puede registrar %s de una letra %s", que, strings.ToLower(l.NombreEstado()))}
	}
	return l, nil
}

func validarFecha(l Letra, fecha time.Time) error {
	if fecha.IsZero() {
		return contab.ValidationError{"indique la fecha"}
	}
	if fecha.Before(l.FechaGiro) {
		return contab.ValidationError{"la fecha no puede ser anterior al giro de la letra"}
	}
	return nil
}

// mover adds the lines that move a receivable between the accounts of two
// states, when they differ.
func (cfg Config) mover(l Letra, desde, hacia, glosa string) []contab.LineInput {
	a, b := cfg.cuentaDe(l.Tipo, desde), cfg.cuentaDe(l.Tipo, hacia)
	if a == b {
		return nil
	}
	return []contab.LineInput{cfg.linea(b, "D", l.Importe, l, glosa), cfg.linea(a, "H", l.Importe, l, glosa)}
}

// caja is the line of the cash or bank account an operation moves, with
// the account's own anexo when it requires one (a bank account).
func caja(cuenta, anexo, dh string, importe money.Amount, glosa string) contab.LineInput {
	return contab.LineInput{Cuenta: cuenta, AnexoCodigo: strings.ToUpper(strings.TrimSpace(anexo)), DH: dh, Importe: importe, Glosa: recortar(glosa, 60)}
}

// EnviarCobranza sends a receivable to a bank for free or guarantee
// collection (tipo CobranzaLibre or CobranzaGarantia), moving it to the
// collection account when there is one.
func (s *Service) EnviarCobranza(ctx context.Context, empresa, usuario int, id int64, e Evento) (Evento, error) {
	if e.Tipo != CobranzaLibre && e.Tipo != CobranzaGarantia {
		return e, contab.ValidationError{"indique si la cobranza es libre o en garantía"}
	}
	l, err := s.letraPara(ctx, empresa, id, "el envío a cobranza", Cobrar, Cartera)
	if err != nil {
		return e, err
	}
	if err := validarFecha(l, e.Fecha); err != nil {
		return e, err
	}
	e.Banco, e.NumeroUnico = strings.ToUpper(strings.TrimSpace(e.Banco)), strings.ToUpper(strings.TrimSpace(e.NumeroUnico))
	if e.Banco == "" {
		return e, contab.ValidationError{"indique el banco"}
	}
	cfg, err := s.Config(ctx, empresa)
	if err != nil {
		return e, err
	}
	return s.aplicar(ctx, empresa, usuario, l, operacion{evento: e, estado: e.Tipo, lines: cfg.mover(l, Cartera, e.Tipo, "COBRANZA LETRA "+l.Numero)})
}

// RetornarCartera brings a receivable back from collection.
func (s *Service) RetornarCartera(ctx context.Context, empresa, usuario int, id int64, e Evento) (Evento, error) {
	l, err := s.letraPara(ctx, empresa, id, "el retorno a cartera", Cobrar, CobranzaLibre, CobranzaGarantia)
	if err != nil {
		return e, err
	}
	if err := validarFecha(l, e.Fecha); err != nil {
		return e, err
	}
	cfg, err := s.Config(ctx, empresa)
	if err != nil {
		return e, err
	}
	e.Tipo = Cartera
	return s.aplicar(ctx, empresa, usuario, l, operacion{evento: e, estado: Cartera, lines: cfg.mover(l, l.Estado, Cartera, "RETORNO LETRA "+l.Numero)})
}

// Descontar discounts a receivable with a bank: the bank pays the bill
// less its discount interest and holds the company liable until the
// customer pays (debit cash and 67, credit the bank financing account;
// the bill moves to the discount account when there is one). e.Banco is
// the bank's anexo when the financing account requires one.
func (s *Service) Descontar(ctx context.Context, empresa, usuario int, id int64, e Evento) (Evento, error) {
	l, err := s.letraPara(ctx, empresa, id, "el descuento", Cobrar, Cartera, CobranzaLibre, CobranzaGarantia)
	if err != nil {
		return e, err
	}
	if err := validarFecha(l, e.Fecha); err != nil {
		return e, err
	}
	cfg, err := s.Config(ctx, empresa)
	if err != nil {
		return e, err
	}
	e.Banco, e.NumeroUnico, e.Cuenta = strings.ToUpper(strings.TrimSpace(e.Banco)), strings.ToUpper(strings.TrimSpace(e.NumeroUnico)), strings.TrimSpace(e.Cuenta)
	var errs contab.ValidationError
	if cfg.CtaFinanciamiento == "" {
		errs = append(errs, "configure la cuenta de obligaciones por letras descontadas")
	}
	if e.Cuenta == "" {
		errs = append(errs, "indique la cuenta de caja o banco donde se abona el descuento")
	}
	if e.Interes < 0 || e.Interes >= l.Importe {
		errs = append(errs, "el interés del descuento debe ser menor que el importe de la letra")
	}
	if e.Interes > 0 && cfg.CtaGastoInteres == "" {
		errs = append(errs, "configure la cuenta de gasto por intereses (67)")
	}
	if len(errs) > 0 {
		return e, errs
	}
	e.Tipo, e.Importe = Descuento, l.Importe
	glosa := "DESCUENTO LETRA " + l.Numero
	lines := cfg.mover(l, l.Estado, Descuento, glosa)
	lines = append(lines, caja(e.Cuenta, e.CuentaAnexo, "D", l.Importe-e.Interes, glosa))
	if e.Interes > 0 {
		lines = append(lines, caja(cfg.CtaGastoInteres, "", "D", e.Interes, glosa))
	}
	fin := cfg.linea(cfg.CtaFinanciamiento, "H", l.Importe, l, glosa)
	fin.AnexoCodigo = e.Banco
	lines = append(lines, fin)
	return s.aplicar(ctx, empresa, usuario, l, operacion{evento: e, estado: Descuento, lines: lines})
}

// CancelacionBanco records that the customer paid the bank a discounted
// bill: the liability with the bank and the receivable cancel each other.
func (s *Service) CancelacionBanco(ctx context.Context, empresa, usuario int, id int64, e Evento) (Evento, error) {
	l, err := s.letraPara(ctx, empresa, id, "la cancelación al banco", Cobrar, Descuento)
	if err != nil {
		return e, err
	}
	if err := validarFecha(l, e.Fecha); err != nil {
		return e, err
	}
	cfg, err := s.Config(ctx, empresa)
	if err != nil {
		return e, err
	}
	glosa := "CANCELACION LETRA " + l.Numero
	fin := cfg.linea(cfg.CtaFinanciamiento, "D", l.Importe, l, glosa)
	fin.AnexoCodigo = l.Banco
	e.Tipo, e.Importe = EvCancelacionBanco, l.Importe
	return s.aplicar(ctx, empresa, usuario, l, operacion{evento: e, estado: Pagada,
		lines: []contab.LineInput{fin, cfg.linea(cfg.cuentaDe(Cobrar, Descuento), "H", l.Importe, l, glosa)}})
}

// DevolucionBanco records that the bank charged back an unpaid discounted
// bill: it pays the bank from e.Cuenta and the bill, protested, goes back
// to cartera.
func (s *Service) DevolucionBanco(ctx context.Context, empresa, usuario int, id int64, e Evento) (Evento, error) {
	l, err := s.letraPara(ctx, empresa, id, "la devolución del banco", Cobrar, Descuento)
	if err != nil {
		return e, err
	}
	if err := validarFecha(l, e.Fecha); err != nil {
		return e, err
	}
	if e.Cuenta = strings.TrimSpace(e.Cuenta); e.Cuenta == "" {
		return e, contab.ValidationError{"indique la cuenta de caja o banco con la que se paga al banco"}
	}
	cfg, err := s.Config(ctx, empresa)
	if err != nil {
		return e, err
	}
	glosa := "DEVOLUCION LETRA " + l.Numero
	fin := cfg.linea(cfg.CtaFinanciamiento, "D", l.Importe, l, glosa)
	fin.AnexoCodigo = l.Banco
	lines := append([]contab.LineInput{fin, caja(e.Cuenta, e.CuentaAnexo, "H", l.Importe, glosa)}, cfg.mover(l, Descuento, Protestada, glosa)...)
	e.Tipo, e.Importe = EvDevolucionBanco, l.Importe
	return s.aplicar(ctx, empresa, usuario, l, operacion{evento: e, estado: Protestada, lines: lines})
}

// Protestar records the protest of an unpaid bill; a receivable in
// collection goes back to the cartera account.
func (s *Service) Protestar(ctx context.Context, empresa, usuario int, id int64, e Evento) (Evento, error) {
	l, err := s.letraPara(ctx, empresa, id, "el protesto", "", Cartera, CobranzaLibre, CobranzaGarantia, Aceptada)
	if err != nil {
		return e, err
	}
	if err := validarFecha(l, e.Fecha); err != nil {
		return e, err
	}
	if !e.Fecha.After(l.Vencimiento) {
		return e, contab.ValidationError{"solo se protesta una letra vencida"}
	}
	cfg, err := s.Config(ctx, empresa)
	if err != nil {
		return e, err
	}
	e.Tipo = EvProtesto
	return s.aplicar(ctx, empresa, usuario, l, operacion{evento: e, estado: Protestada, lines: cfg.mover(l, l.Estado, Protestada, "PROTESTO LETRA "+l.Numero)})
}

// Pagar records the payment of a bill from or into e.Cuenta, with the
// late interest e.Interes when charged (77 for receivables, 67 for
// payables).
func (s *Service) Pagar(ctx context.Context, empresa, usuario int, id int64, e Evento) (Evento, error) {
	l, err := s.Letra(ctx, empresa, id)
	if err != nil {
		return e, err
	}
	desde := []string{Cartera, CobranzaLibre, CobranzaGarantia, Protestada}
	if l.Tipo == Pagar {
		desde = []string{Aceptada, Protestada}
	}
	if l, err = s.letraPara(ctx, empresa, id, "el pago", "", desde...); err != nil {
		return e, err
	}
	if err := validarFecha(l, e.Fecha); err != nil {
		return e, err
	}
	cfg, err := s.Config(ctx, empresa)
	if err != nil {
		return e, err
	}
	if e.Cuenta = strings.TrimSpace(e.Cuenta); e.Cuenta == "" {
		return e, contab.ValidationError{"indique la cuenta de caja o banco"}
	}
	interes := map[string]string{Cobrar: cfg.CtaIngresoInteres, Pagar: cfg.CtaGastoInteres}[l.Tipo]
	if e.Interes < 0 {
		return e, contab.ValidationError{"el interés moratorio no puede ser negativo"}
	}
	if e.Interes > 0 && interes == "" {
		return e, contab.ValidationError{"configure la cuenta de intereses (" + map[string]string{Cobrar: "77", Pagar: "67"}[l.Tipo] + ")"}
	}
	e.Tipo, e.Importe = EvPago, l.Importe
	glosa := "PAGO LETRA " + l.Numero
	var lines []contab.LineInput
	if l.Tipo == Cobrar {
		lines = append(lines, caja(e.Cuenta, e.CuentaAnexo, "D", l.Importe+e.Interes, glosa), cfg.linea(cfg.cuentaDe(Cobrar, l.Estado), "H", l.Importe, l, glosa))
		if e.Interes > 0 {
			lines = append(lines, caja(interes, "", "H", e.Interes, "MORA "+glosa))
		}
	} else {
		lines = append(lines, cfg.linea(cfg.CtaPagar, "D", l.Importe, l, glosa))
		if e.Interes > 0 {
			lines = append(lines, caja(interes, "", "D", e.Interes, "MORA "+glosa))
		}
		lines = append(lines, caja(e.Cuenta, e.CuentaAnexo, "H", l.Importe+e.Interes, glosa))
	}
	return s.aplicar(ctx, empresa, usuario, l, operacion{evento: e, estado: Pagada, lines: lines})
}

// Renovacion replaces a bill by a new one due later, for what is still
// owed after an optional payment (Amortizacion, from Cuenta) plus the new
// interest, which is deferred like the original.
type Renovacion struct {
	Fecha        time.Time
	Vencimiento  time.Time
	Amortizacion money.Amount
	Interes      money.Amount
	Cuenta       string
	CuentaAnexo  string // the cash or bank account's anexo, when it requires one
	Numero       string
	Glosa        string
}

// InteresRenovacion suggests the interest of renewing a bill at fecha
// until vencimiento after amortizacion, at its exchange's rate.
func (s *Service) InteresRenovacion(ctx context.Context, empresa int, id int64, fecha, vencimiento time.Time, amortizacion money.Amount) (money.Amount, error) {
	l, err := s.Letra(ctx, empresa, id)
	if err != nil {
		return 0, err
	}
	c, err := s.Canje(ctx, empresa, l.CanjeID)
	if err != nil {
		return 0, err
	}
	return InteresSobre(l.Importe-amortizacion, c.Tasa, int(vencimiento.Sub(fecha).Hours()/24)), nil
}

// Renovar records a renewal: the old bill leaves, the new one enters with
// the balance plus the new interest (37 / 49), and the old bill's interest
// is recognised if it had not been yet.
func (s *Service) Renovar(ctx context.Context, empresa, usuario int, id int64, r Renovacion) (Letra, error) {
	l, err := s.Letra(ctx, empresa, id)
	if err != nil {
		return Letra{}, err
	}
	desde := []string{Cartera, CobranzaLibre, CobranzaGarantia, Protestada}
	if l.Tipo == Pagar {
		desde = []string{Aceptada, Protestada}
	}
	if l, err = s.letraPara(ctx, empresa, id, "la renovación", "", desde...); err != nil {
		return Letra{}, err
	}
	if err := validarFecha(l, r.Fecha); err != nil {
		return Letra{}, err
	}
	cfg, err := s.Config(ctx, empresa)
	if err != nil {
		return Letra{}, err
	}
	r.Cuenta, r.Numero, r.Glosa = strings.TrimSpace(r.Cuenta), strings.ToUpper(strings.TrimSpace(r.Numero)), strings.ToUpper(strings.TrimSpace(r.Glosa))
	intDif := map[string]string{Cobrar: cfg.CtaIntDifCobrar, Pagar: cfg.CtaIntDifPagar}[l.Tipo]
	resultado := map[string]string{Cobrar: cfg.CtaIngresoInteres, Pagar: cfg.CtaGastoInteres}[l.Tipo]
	var errs contab.ValidationError
	if !r.Vencimiento.After(r.Fecha) {
		errs = append(errs, "el nuevo vencimiento debe ser posterior a la fecha de renovación")
	}
	if r.Amortizacion < 0 || r.Amortizacion >= l.Importe {
		errs = append(errs, "la amortización debe ser menor que el importe de la letra (para pagarla completa registre el pago)")
	}
	if r.Amortizacion > 0 && r.Cuenta == "" {
		errs = append(errs, "indique la cuenta de caja o banco de la amortización")
	}
	if r.Interes < 0 {
		errs = append(errs, "el interés no puede ser negativo")
	}
	if r.Interes > 0 && intDif == "" {
		errs = append(errs, "configure la cuenta de intereses diferidos")
	}
	if !l.Devengado && l.Interes > 0 && resultado == "" {
		errs = append(errs, "configure la cuenta de intereses (67 / 77) para devengar el interés de la letra renovada")
	}
	if len(errs) > 0 {
		return Letra{}, errs
	}
	if r.Numero == "" {
		r.Numero = s.numeroLibre(ctx, empresa, l.Tipo, nil)
	}
	nueva := Letra{CanjeID: l.CanjeID, Tipo: l.Tipo, Numero: r.Numero, AnexoCodigo: l.AnexoCodigo, FechaGiro: r.Fecha, Vencimiento: r.Vencimiento,
		Principal: l.Importe - r.Amortizacion, Interes: r.Interes, Estado: estadoInicial(l.Tipo), RenovadaDe: l.ID}
	nueva.Importe = nueva.Principal + nueva.Interes
	glosa := r.Glosa
	if glosa == "" {
		glosa = fmt.Sprintf("RENOVACION LETRA %s POR %s", l.Numero, nueva.Numero)
	}
	cuentaVieja, cuentaNueva := cfg.cuentaDe(l.Tipo, l.Estado), cfg.cuentaDe(l.Tipo, nueva.Estado)
	var lines []contab.LineInput
	if l.Tipo == Pagar {
		lines = append(lines, cfg.linea(cuentaVieja, "D", l.Importe, l, glosa))
		if r.Interes > 0 {
			lines = append(lines, cfg.linea(intDif, "D", r.Interes, nueva, "INTERESES LETRA "+nueva.Numero))
		}
		if r.Amortizacion > 0 {
			lines = append(lines, caja(r.Cuenta, r.CuentaAnexo, "H", r.Amortizacion, glosa))
		}
		lines = append(lines, cfg.linea(cuentaNueva, "H", nueva.Importe, nueva, glosa))
	} else {
		lines = append(lines, cfg.linea(cuentaNueva, "D", nueva.Importe, nueva, glosa))
		if r.Amortizacion > 0 {
			lines = append(lines, caja(r.Cuenta, r.CuentaAnexo, "D", r.Amortizacion, glosa))
		}
		lines = append(lines, cfg.linea(cuentaVieja, "H", l.Importe, l, glosa))
		if r.Interes > 0 {
			lines = append(lines, cfg.linea(intDif, "H", r.Interes, nueva, "INTERESES LETRA "+nueva.Numero))
		}
	}
	devengar := !l.Devengado && l.Interes > 0
	if devengar {
		g := "DEVENGO INTERESES LETRA " + l.Numero
		if l.Tipo == Pagar {
			lines = append(lines, caja(resultado, "", "D", l.Interes, g), cfg.linea(intDif, "H", l.Interes, l, g))
		} else {
			lines = append(lines, cfg.linea(intDif, "D", l.Interes, l, g), caja(resultado, "", "H", l.Interes, g))
		}
	}
	e := Evento{Fecha: r.Fecha, Tipo: EvRenovacion, Importe: r.Amortizacion, Interes: r.Interes, Cuenta: r.Cuenta, Glosa: r.Glosa}
	op := operacion{evento: e, estado: Renovada, lines: lines, glosa: glosa}
	op.antes = func(tx pgx.Tx, ev *Evento) error {
		var existe bool
		tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM letras WHERE empresa_id=$1 AND tipo=$2 AND numero=$3)`, empresa, l.Tipo, nueva.Numero).Scan(&existe)
		if existe {
			return contab.ValidationError{fmt.Sprintf("ya existe la letra %s", nueva.Numero)}
		}
		if err := tx.QueryRow(ctx, `INSERT INTO letras (empresa_id, canje_id, tipo, numero, anexo_codigo, fecha_giro, vencimiento, principal,
				interes, importe, estado, renovada_de) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12) RETURNING id`, empresa, nueva.CanjeID,
			nueva.Tipo, nueva.Numero, nueva.AnexoCodigo, nueva.FechaGiro, nueva.Vencimiento, nueva.Principal, nueva.Interes, nueva.Importe,
			nueva.Estado, l.ID).Scan(&nueva.ID); err != nil {
			return err
		}
		ev.NuevaLetraID = nueva.ID
		return nil
	}
	op.despues = func(tx pgx.Tx, vid int64) error {
		if !devengar {
			return nil
		}
		_, err := tx.Exec(ctx, `UPDATE letras SET devengo_comprobante_id=$2 WHERE id=$1`, l.ID, nullID(vid))
		return err
	}
	if _, err := s.aplicar(ctx, empresa, usuario, l, op); err != nil {
		return Letra{}, err
	}
	return s.Letra(ctx, empresa, nueva.ID)
}

// AnularEvento undoes a bill's last event: its voucher is annulled and the
// bill recovers its previous state. Undoing a renewal deletes the new
// bill, which must be untouched.
func (s *Service) AnularEvento(ctx context.Context, empresa int, letra int64) error {
	evs, err := s.Eventos(ctx, empresa, letra)
	if err != nil {
		return err
	}
	if len(evs) == 0 {
		return contab.ValidationError{"la letra no tiene movimientos que anular"}
	}
	e := evs[len(evs)-1]
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(7102, $1)`, empresa); err != nil {
		return err
	}
	if e.NuevaLetraID != 0 {
		var tocada bool
		tx.QueryRow(ctx, `SELECT devengo_comprobante_id IS NOT NULL OR EXISTS (SELECT 1 FROM letras_eventos WHERE letra_id=$1)
			FROM letras WHERE id=$1`, e.NuevaLetraID).Scan(&tocada)
		if tocada {
			return contab.ValidationError{"la letra de la renovación ya tiene movimientos o intereses devengados; anúlelos primero"}
		}
		if _, err := tx.Exec(ctx, `DELETE FROM letras WHERE id=$1 AND empresa_id=$2`, e.NuevaLetraID, empresa); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM letras_eventos WHERE id=$1 AND empresa_id=$2`, e.ID, empresa); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE letras SET estado=$3,
			devengo_comprobante_id = CASE WHEN devengo_comprobante_id = $4 AND devengo_anio IS NULL THEN NULL ELSE devengo_comprobante_id END
		WHERE id=$1 AND empresa_id=$2`, letra, empresa, e.EstadoAnterior, e.ComprobanteID); err != nil {
		return err
	}
	if e.ComprobanteID != 0 {
		var estado string
		s.pool.QueryRow(ctx, `SELECT estado FROM comprobantes WHERE id=$1`, e.ComprobanteID).Scan(&estado)
		if estado == "V" {
			if err := s.contab.Annul(ctx, empresa, e.ComprobanteID); err != nil {
				return err
			}
		}
	}
	return tx.Commit(ctx)
}

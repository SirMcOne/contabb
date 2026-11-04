package alquileres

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

// Kinds of deposit.
const (
	Garantia = "garantia" // security deposit (467)
	Adelanto = "adelanto" // rent paid in advance (122)
)

// Movements of a deposit.
const (
	Recepcion  = "recepcion"
	Aplicacion = "aplicacion" // to damages or debt, or an advance to the rent
	Devolucion = "devolucion"
)

// Garantia is a security deposit or a rent advance that a holding company
// receives under a contract.
type GarantiaContrato struct {
	ID          int64
	ContratoID  int64
	Tipo        string
	EmpresaID   int
	Empresa     string
	Descripcion string
	Importe     money.Amount // agreed
	Movimientos []Movimiento
	// from the movements
	Recibido, Aplicado, Devuelto money.Amount
}

// Saldo is what the company holds.
func (g GarantiaContrato) Saldo() money.Amount { return g.Recibido - g.Aplicado - g.Devuelto }

// Estado is the deposit's state: pending, held, applied or returned.
func (g GarantiaContrato) Estado() string {
	switch {
	case g.Recibido == 0:
		return "Por recibir"
	case g.Saldo() > 0 && g.Aplicado+g.Devuelto == 0:
		return "En custodia"
	case g.Saldo() > 0:
		return "En custodia (parcialmente aplicada o devuelta)"
	case g.Devuelto > 0 && g.Aplicado == 0:
		return "Devuelta"
	case g.Devuelto == 0:
		return "Aplicada"
	}
	return "Aplicada y devuelta"
}

// Movimiento is a movement of a deposit.
type Movimiento struct {
	ID            int64
	Fecha         time.Time
	Tipo          string
	Importe       money.Amount
	Cuenta        string
	CuentaAnexo   string // the cash or bank account's anexo, when it requires one (not stored)
	Glosa         string
	ComprobanteID int64
	Comprobante   string
}

func (s *Service) Garantias(ctx context.Context, contrato int64) ([]GarantiaContrato, error) {
	rows, err := s.pool.Query(ctx, `SELECT g.id, g.contrato_id, g.tipo, g.empresa_id, e.codigo || ' · ' || e.nombre, g.descripcion, g.importe
		FROM contrato_garantias g JOIN empresas e ON e.id = g.empresa_id WHERE g.contrato_id=$1 ORDER BY g.id`, contrato)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (GarantiaContrato, error) {
		var g GarantiaContrato
		err := r.Scan(&g.ID, &g.ContratoID, &g.Tipo, &g.EmpresaID, &g.Empresa, &g.Descripcion, &g.Importe)
		return g, err
	})
	if err != nil {
		return nil, err
	}
	for i := range list {
		if err := s.movimientos(ctx, &list[i]); err != nil {
			return nil, err
		}
	}
	return list, nil
}

func (s *Service) movimientos(ctx context.Context, g *GarantiaContrato) error {
	rows, err := s.pool.Query(ctx, `SELECT m.id, m.fecha, m.tipo, m.importe, m.cuenta, '', m.glosa, COALESCE(m.comprobante_id, 0),
			COALESCE(k.subdiario || '-' || k.numero, '')
		FROM garantia_movimientos m LEFT JOIN comprobantes k ON k.id = m.comprobante_id WHERE m.garantia_id=$1 ORDER BY m.fecha, m.id`, g.ID)
	if err != nil {
		return err
	}
	if g.Movimientos, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Movimiento]); err != nil {
		return err
	}
	g.Recibido, g.Aplicado, g.Devuelto = 0, 0, 0
	for _, m := range g.Movimientos {
		switch m.Tipo {
		case Recepcion:
			g.Recibido += m.Importe
		case Aplicacion:
			g.Aplicado += m.Importe
		case Devolucion:
			g.Devuelto += m.Importe
		}
	}
	return nil
}

func (s *Service) Garantia(ctx context.Context, id int64) (GarantiaContrato, error) {
	var g GarantiaContrato
	err := s.pool.QueryRow(ctx, `SELECT g.id, g.contrato_id, g.tipo, g.empresa_id, e.codigo || ' · ' || e.nombre, g.descripcion, g.importe
		FROM contrato_garantias g JOIN empresas e ON e.id = g.empresa_id WHERE g.id=$1`, id).Scan(&g.ID, &g.ContratoID, &g.Tipo, &g.EmpresaID,
		&g.Empresa, &g.Descripcion, &g.Importe)
	if errors.Is(err, pgx.ErrNoRows) {
		return g, contab.ValidationError{"la garantía no existe"}
	}
	if err != nil {
		return g, err
	}
	return g, s.movimientos(ctx, &g)
}

// AgregarGarantia records an agreed deposit or advance and the company
// that holds it (one of the contract's companies).
func (s *Service) AgregarGarantia(ctx context.Context, g GarantiaContrato) (int64, error) {
	c, err := s.Contrato(ctx, g.ContratoID)
	if err != nil {
		return 0, err
	}
	var errs contab.ValidationError
	if g.Tipo != Garantia && g.Tipo != Adelanto {
		errs = append(errs, "indique si es una garantía o un adelanto de renta")
	}
	if g.Importe <= 0 {
		errs = append(errs, "el importe debe ser mayor que cero")
	}
	del := false
	for _, k := range c.Conceptos {
		del = del || k.EmpresaID == g.EmpresaID
	}
	if !del {
		errs = append(errs, "la empresa titular debe facturar algún concepto del contrato")
	}
	if c.Estado == Finalizado || c.Estado == Resuelto {
		errs = append(errs, "el contrato está terminado")
	}
	if len(errs) > 0 {
		return 0, errs
	}
	var id int64
	err = s.pool.QueryRow(ctx, `INSERT INTO contrato_garantias (contrato_id, tipo, empresa_id, descripcion, importe) VALUES ($1,$2,$3,$4,$5)
		RETURNING id`, g.ContratoID, g.Tipo, g.EmpresaID, strings.ToUpper(strings.TrimSpace(g.Descripcion)), g.Importe).Scan(&id)
	return id, err
}

// EliminarGarantia deletes a deposit without movements.
func (s *Service) EliminarGarantia(ctx context.Context, id int64) error {
	var hay bool
	s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM garantia_movimientos WHERE garantia_id=$1)`, id).Scan(&hay)
	if hay {
		return contab.ValidationError{"la garantía tiene movimientos"}
	}
	_, err := s.pool.Exec(ctx, `DELETE FROM contrato_garantias WHERE id=$1`, id)
	return err
}

// Mover records a movement of a deposit in the holding company's books:
// receiving it (debit cash or bank, credit 467 or 122), applying it (debit
// 467 or 122, credit m.Cuenta: the debt or the damages income it covers)
// or returning it (debit 467 or 122, credit cash or bank). The tenant
// enters the company's customers if it was not one.
func (s *Service) Mover(ctx context.Context, usuario int, garantia int64, m Movimiento) (Movimiento, error) {
	g, err := s.Garantia(ctx, garantia)
	if err != nil {
		return m, err
	}
	c, err := s.Contrato(ctx, g.ContratoID)
	if err != nil {
		return m, err
	}
	cfg, err := s.Config(ctx, g.EmpresaID)
	if err != nil {
		return m, err
	}
	m.Cuenta, m.Glosa = strings.TrimSpace(m.Cuenta), strings.ToUpper(strings.TrimSpace(m.Glosa))
	cuenta := cfg.CtaGarantias
	if g.Tipo == Adelanto {
		cuenta = cfg.CtaAdelantos
	}
	var errs contab.ValidationError
	if cfg.Subdiario == "" || cuenta == "" {
		errs = append(errs, "configure el subdiario y las cuentas de garantías y adelantos de la empresa titular en Alquileres → Configuración")
	}
	if m.Fecha.IsZero() {
		errs = append(errs, "indique la fecha")
	}
	if m.Importe <= 0 {
		errs = append(errs, "el importe debe ser mayor que cero")
	}
	if m.Cuenta == "" {
		errs = append(errs, map[string]string{Recepcion: "indique la cuenta de caja o banco donde se recibe",
			Aplicacion: "indique la cuenta que se cancela con la aplicación (la deuda o el ingreso por daños)",
			Devolucion: "indique la cuenta de caja o banco con la que se devuelve"}[m.Tipo])
	}
	switch m.Tipo {
	case Recepcion:
		if c.Estado == Borrador {
			errs = append(errs, "active el contrato antes de recibir la garantía")
		}
	case Aplicacion, Devolucion:
		if m.Importe > g.Saldo() {
			errs = append(errs, fmt.Sprintf("el importe supera el saldo en custodia (%s)", g.Saldo().Display()))
		}
	default:
		errs = append(errs, "movimiento inválido")
	}
	if len(errs) > 0 {
		return m, errs
	}
	if m.Glosa == "" {
		m.Glosa = strings.ToUpper(fmt.Sprintf("%s %s CONTRATO %s %s", map[string]string{Recepcion: "RECEPCION", Aplicacion: "APLICACION",
			Devolucion: "DEVOLUCION"}[m.Tipo], map[string]string{Garantia: "GARANTIA", Adelanto: "ADELANTO"}[g.Tipo], c.Codigo, c.InquilinoNombre))
	}
	glosa := recortar(m.Glosa, 60)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return m, err
	}
	defer tx.Rollback(ctx)
	anexo, err := s.anexoInquilino(ctx, g.EmpresaID, cuenta, c)
	if err != nil {
		return m, err
	}
	deposito := contab.LineInput{Cuenta: cuenta, AnexoCodigo: anexo, Importe: m.Importe, TipoDoc: cfg.TipoDocumento, NumDoc: c.Codigo,
		FechaDoc: c.FechaFirma, FechaVen: c.Fin, Glosa: glosa}
	otra := contab.LineInput{Cuenta: m.Cuenta, AnexoCodigo: strings.ToUpper(strings.TrimSpace(m.CuentaAnexo)), Importe: m.Importe, Glosa: glosa}
	if m.Tipo == Aplicacion && otra.AnexoCodigo == "" {
		// the debt it cancels is the tenant's
		otra.AnexoCodigo, otra.TipoDoc, otra.NumDoc, otra.FechaDoc, otra.FechaVen = anexo, cfg.TipoDocumento, c.Codigo, c.FechaFirma, c.Fin
	}
	if m.Tipo == Recepcion {
		otra.DH, deposito.DH = "D", "H"
	} else {
		deposito.DH, otra.DH = "D", "H"
	}
	vid, err := s.contab.Save(ctx, g.EmpresaID, usuario, contab.VoucherInput{Subdiario: cfg.Subdiario, Fecha: m.Fecha, Moneda: "MN",
		Conversion: contab.ConvVenta, Glosa: glosa, Lines: []contab.LineInput{otra, deposito}})
	if err != nil {
		return m, err
	}
	err = tx.QueryRow(ctx, `INSERT INTO garantia_movimientos (garantia_id, fecha, tipo, importe, cuenta, glosa, comprobante_id, usuario_id)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8) RETURNING id`, garantia, m.Fecha, m.Tipo, m.Importe, m.Cuenta, glosa, vid, nullUsuario(usuario)).Scan(&m.ID)
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		s.contab.Annul(context.WithoutCancel(ctx), g.EmpresaID, vid)
		return m, err
	}
	m.ComprobanteID = vid
	return m, nil
}

// anexoInquilino is the tenant's code in a company's customers (its
// document), added there when the account requires an anexo it lacks.
// It is committed at once, so the voucher's validation sees it.
func (s *Service) anexoInquilino(ctx context.Context, empresa int, cuenta string, c Contrato) (string, error) {
	var tipo string
	s.pool.QueryRow(ctx, `SELECT tipo_anexo FROM cuentas WHERE empresa_id=$1 AND codigo=$2`, empresa, cuenta).Scan(&tipo)
	if tipo == "" {
		return "", nil
	}
	ruc := ""
	if c.InquilinoTipoDoc == "6" {
		ruc = c.InquilinoDoc
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO anexos (empresa_id, tipo, codigo, descripcion, ruc) VALUES ($1,$2,$3,$4,$5)
		ON CONFLICT (empresa_id, tipo, codigo) DO NOTHING`, empresa, tipo, c.InquilinoDoc, recortar(c.InquilinoNombre, 80), ruc)
	return c.InquilinoDoc, err
}

// AnularMovimiento undoes a deposit's last movement and annuls its voucher.
func (s *Service) AnularMovimiento(ctx context.Context, garantia int64) error {
	g, err := s.Garantia(ctx, garantia)
	if err != nil {
		return err
	}
	if len(g.Movimientos) == 0 {
		return contab.ValidationError{"la garantía no tiene movimientos"}
	}
	m := g.Movimientos[len(g.Movimientos)-1]
	if m.Tipo == Recepcion && g.Saldo()-m.Importe < 0 {
		return contab.ValidationError{"anule primero las aplicaciones y devoluciones"}
	}
	if _, err := s.pool.Exec(ctx, `DELETE FROM garantia_movimientos WHERE id=$1`, m.ID); err != nil {
		return err
	}
	if m.ComprobanteID != 0 {
		var estado string
		s.pool.QueryRow(ctx, `SELECT estado FROM comprobantes WHERE id=$1`, m.ComprobanteID).Scan(&estado)
		if estado == "V" {
			return s.contab.Annul(ctx, g.EmpresaID, m.ComprobanteID)
		}
	}
	return nil
}

func recortar(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

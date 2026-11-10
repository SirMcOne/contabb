package planilla

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"

	"contabb/internal/contab"
	"contabb/internal/money"
)

// Accounting (PCGE). The month's payroll charges pay to 62 and credits
// what is withheld to 40 and the net pay to 41 (by worker). Its posting
// also accrues the month's provisions of bonus, CTS and vacations (62
// against 41). Paying a benefit draws its provision: vacation pay
// consumes it up to its balance, and the bonus, the CTS deposit and the
// final settlement settle it, the difference going to the expense.

type claveAsiento struct{ cuenta, dh, anexo, cc string }

type asiento struct {
	montos map[claveAsiento]money.Amount
	orden  []claveAsiento
	falta  map[string]bool // accounts used but not configured
	sinCC  map[string]bool // workers whose expense has no cost center
}

func nuevoAsiento() *asiento {
	return &asiento{montos: map[claveAsiento]money.Amount{}, falta: map[string]bool{}, sinCC: map[string]bool{}}
}

// add posts m to an account on a side; a negative amount goes to the other.
func (a *asiento) add(cuenta, nombre, dh, anexo string, m money.Amount) {
	a.addCC(cuenta, nombre, dh, anexo, "", m)
}

// gasto charges an expense to the worker's cost center (quien names them
// when they have none).
func (a *asiento) gasto(cuenta, nombre, cc, quien string, m money.Amount) {
	if m != 0 && cc == "" {
		a.sinCC[quien] = true
	}
	a.addCC(cuenta, nombre, "D", "", cc, m)
}

func (a *asiento) addCC(cuenta, nombre, dh, anexo, cc string, m money.Amount) {
	if m == 0 {
		return
	}
	if cuenta == "" {
		a.falta[nombre] = true
		return
	}
	if m < 0 {
		m, dh = -m, map[string]string{"D": "H", "H": "D"}[dh]
	}
	k := claveAsiento{cuenta, dh, anexo, cc}
	if _, ok := a.montos[k]; !ok {
		a.orden = append(a.orden, k)
	}
	a.montos[k] += m
}

// lineas merges the lines of accounts kept without annex, drops what
// nets to zero and orders debits first.
func (s *Service) lineas(ctx context.Context, empresa int, a *asiento, glosa string) ([]contab.LineInput, error) {
	if len(a.falta) > 0 {
		var n []string
		for k := range a.falta {
			n = append(n, k)
		}
		sort.Strings(n)
		return nil, contab.ValidationError{"configure en Trabajadores > Configuración la cuenta de " + strings.Join(n, ", ")}
	}
	codigos := map[string]bool{}
	for _, k := range a.orden {
		codigos[k.cuenta] = true
	}
	var list []string
	for c := range codigos {
		list = append(list, c)
	}
	conAnexo, exigeCC := map[string]bool{}, map[string]bool{}
	rows, err := s.pool.Query(ctx, `SELECT codigo, tipo_anexo <> '', requiere_cc FROM cuentas WHERE empresa_id=$1 AND codigo = ANY($2)`,
		empresa, list)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var c string
		var ok, cc bool
		if err := rows.Scan(&c, &ok, &cc); err != nil {
			return nil, err
		}
		conAnexo[c], exigeCC[c] = ok, cc
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, k := range a.orden {
		if exigeCC[k.cuenta] && k.cc == "" && len(a.sinCC) > 0 {
			var n []string
			for q := range a.sinCC {
				n = append(n, q)
			}
			sort.Strings(n)
			return nil, contab.ValidationError{fmt.Sprintf("la cuenta %s exige centro de costo: regístrelo en la ficha de %s", k.cuenta,
				strings.Join(n, ", "))}
		}
	}
	// net each account (and annex) across sides
	type neta struct {
		cuenta, anexo, cc string
		monto             money.Amount
	}
	netos := map[[3]string]*neta{}
	var orden [][3]string
	for _, k := range a.orden {
		anexo := k.anexo
		if !conAnexo[k.cuenta] {
			anexo = ""
		}
		key := [3]string{k.cuenta, anexo, k.cc}
		n, ok := netos[key]
		if !ok {
			n = &neta{cuenta: k.cuenta, anexo: anexo, cc: k.cc}
			netos[key] = n
			orden = append(orden, key)
		}
		if k.dh == "D" {
			n.monto += a.montos[k]
		} else {
			n.monto -= a.montos[k]
		}
	}
	var debe, haber []contab.LineInput
	for _, key := range orden {
		n := netos[key]
		switch {
		case n.monto > 0:
			debe = append(debe, contab.LineInput{Cuenta: n.cuenta, AnexoCodigo: n.anexo, CentroCosto: n.cc, DH: "D", Importe: n.monto,
				Glosa: glosa})
		case n.monto < 0:
			haber = append(haber, contab.LineInput{Cuenta: n.cuenta, AnexoCodigo: n.anexo, CentroCosto: n.cc, DH: "H", Importe: -n.monto,
				Glosa: glosa})
		}
	}
	return append(debe, haber...), nil
}

// saldoProvision is what is owed to a worker for a benefit, outside a run.
func saldoProvision(ctx context.Context, tx pgx.Tx, trabajador int64, tipo string, excepto int64) (money.Amount, error) {
	var m money.Amount
	err := tx.QueryRow(ctx, `SELECT COALESCE(sum(monto), 0) FROM planilla_provisiones WHERE trabajador_id=$1 AND tipo=$2 AND proceso_id <> $3`,
		trabajador, tipo, excepto).Scan(&m)
	return m, err
}

func movimiento(ctx context.Context, tx pgx.Tx, empresa int, p Proceso, trabajador int64, tipo string, m money.Amount) error {
	if m == 0 {
		return nil
	}
	_, err := tx.Exec(ctx, `INSERT INTO planilla_provisiones (empresa_id, trabajador_id, proceso_id, tipo, anio, mes, monto)
		VALUES ($1,$2,$3,$4,$5,$6,$7)`, empresa, trabajador, p.ID, tipo, p.Anio, p.Mes, m)
	return err
}

// Contabilizar posts a run: its voucher and, for the month's payroll, the
// provisions of the month.
func (s *Service) Contabilizar(ctx context.Context, empresa int, pais string, usuario int, id int64) error {
	p, err := s.Proceso(ctx, empresa, id)
	if err != nil {
		return err
	}
	if !p.Contabilizado.IsZero() {
		return contab.ValidationError{"el proceso ya está contabilizado"}
	}
	cfg, err := s.Config(ctx, empresa)
	if err != nil {
		return err
	}
	if !cfg.Guardada || cfg.Subdiario == "" {
		return contab.ValidationError{"guarde la configuración de planillas con su subdiario y sus cuentas"}
	}
	boletas, err := s.Boletas(ctx, empresa, id, 0)
	if err != nil {
		return err
	}
	fecha := finMes(p.Anio, p.Mes)
	if p.Tipo == TipoLiquidacion && len(boletas) > 0 {
		fecha = boletas[0].Trabajador.FechaCese
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	a := nuevoAsiento()
	for _, b := range boletas {
		if err := s.asientoBoleta(ctx, tx, empresa, p, cfg, a, b); err != nil {
			return err
		}
	}
	glosa := strings.ToUpper(p.Nombre())
	lineas, err := s.lineas(ctx, empresa, a, glosa)
	if err != nil {
		return err
	}
	var comprobante, provision int64
	if len(lineas) > 0 {
		if comprobante, err = s.contab.Save(ctx, empresa, usuario, contab.VoucherInput{Subdiario: cfg.Subdiario, Fecha: fecha, Moneda: "MN",
			Conversion: contab.ConvVenta, Glosa: glosa, Lines: lineas}); err != nil {
			return err
		}
	}
	if p.Tipo == TipoMensual {
		if provision, err = s.provisionar(ctx, tx, empresa, pais, usuario, p, cfg, boletas); err != nil {
			if comprobante != 0 {
				s.contab.Annul(context.WithoutCancel(ctx), empresa, comprobante)
			}
			return err
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE planilla_procesos SET contabilizado=now(), comprobante_id=$3, provision_id=$4 WHERE empresa_id=$1 AND id=$2`,
		empresa, id, nullID(comprobante), nullID(provision)); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		for _, v := range []int64{comprobante, provision} {
			if v != 0 {
				s.contab.Annul(context.WithoutCancel(ctx), empresa, v)
			}
		}
		return err
	}
	return nil
}

func nullID(id int64) *int64 {
	if id == 0 {
		return nil
	}
	return &id
}

// asientoBoleta adds a pay slip to the run's voucher and records what it
// draws from the provisions.
func (s *Service) asientoBoleta(ctx context.Context, tx pgx.Tx, empresa int, p Proceso, c Config, a *asiento, b Boleta) error {
	anexo, cc, quien := b.Trabajador.Anexo, b.Trabajador.CentroCosto, b.Trabajador.NombreCompleto()
	var gasto money.Amount // pay charged to remuneraciones
	for _, l := range b.Lineas {
		switch l.Concepto {
		case CVacacional, CVacTruncas, CSubsidioInc, CSubsidioMat, CGratificacion, CGratiTrunca, CBonifExtra, CBonifExtraProp, CCTS,
			CIndemnizacion:
		case CTardanza:
			gasto -= l.Monto
		case CEsSalud:
			a.gasto(c.CtaEssalud, "EsSalud", cc, quien, l.Monto)
			a.add(c.CtaEssaludPagar, "EsSalud por pagar", "H", "", l.Monto)
		case CSCTRSalud, CSCTREPS, CSCTRPension:
			a.gasto(c.CtaSCTR, "SCTR", cc, quien, l.Monto)
			a.add(c.CtaSCTRPagar, "SCTR por pagar", "H", "", l.Monto)
		case CVidaLey:
			a.gasto(c.CtaVidaLey, "seguro Vida Ley", cc, quien, l.Monto)
			a.add(c.CtaSegurosPagar, "seguro Vida Ley por pagar", "H", "", l.Monto)
		case CSenati:
			a.gasto(c.CtaSenati, "SENATI", cc, quien, l.Monto)
			a.add(c.CtaSenatiPagar, "SENATI por pagar", "H", "", l.Monto)
		case CONP:
			a.add(c.CtaONPPagar, "ONP por pagar", "H", "", l.Monto)
		case CAFPAporte, CAFPPrima, CAFPComision:
			a.add(c.CtaAFPPagar, "AFP por pagar", "H", "", l.Monto)
		case CQuinta:
			a.add(c.CtaQuintaPagar, "renta de quinta categoría por pagar", "H", "", l.Monto)
		case CAdelanto:
			a.add(c.CtaAdelantos, "adelantos al personal", "H", anexo, l.Monto)
		case COtrosDesc:
			a.add(c.CtaOtrosDesc, "otros descuentos", "H", anexo, l.Monto)
		default:
			if l.Clase == Ingreso {
				gasto += l.Monto
			}
		}
	}
	a.gasto(c.CtaRemuneraciones, "remuneraciones", cc, quien, gasto)
	a.add(c.CtaSubsidios, "subsidios por cobrar a EsSalud", "D", "", b.Monto(CSubsidioInc)+b.Monto(CSubsidioMat))

	// what the worker is paid, by the account that holds it
	pagar := func(cuenta, nombre string, m money.Amount) { a.add(cuenta, nombre, "H", anexo, m) }
	descuentos := b.Descuentos - b.Monto(CTardanza)
	switch p.Tipo {
	case TipoMensual:
		vac := b.Monto(CVacacional)
		if vac > 0 {
			saldo, err := saldoProvision(ctx, tx, b.TrabajadorID, "vacaciones", p.ID)
			if err != nil {
				return err
			}
			usa := max(min(vac, saldo), 0)
			a.add(c.CtaVacPagar, "vacaciones por pagar", "D", anexo, usa)
			a.gasto(c.CtaVacaciones, "vacaciones", cc, quien, vac-usa)
			if err := movimiento(ctx, tx, empresa, p, b.TrabajadorID, "vacaciones", -usa); err != nil {
				return err
			}
		}
		pagar(c.CtaRemPagar, "remuneraciones por pagar", b.Neto)
	case TipoGratificacion:
		return s.liquidarProvision(ctx, tx, empresa, p, a, b, "gratificacion", c.CtaGratificaciones, c.CtaGratiPagar,
			b.Monto(CGratificacion)+b.Monto(CGratiTrunca)+b.Monto(CBonifExtra)+b.Monto(CBonifExtraProp))
	case TipoCTS:
		return s.liquidarProvision(ctx, tx, empresa, p, a, b, "cts", c.CtaCTS, c.CtaCTSPagar, b.Monto(CCTS))
	case TipoLiquidacion:
		if err := s.liquidarProvision(ctx, tx, empresa, p, a, b, "cts", c.CtaCTS, c.CtaCTSPagar, b.Monto(CCTS)); err != nil {
			return err
		}
		if err := s.liquidarProvision(ctx, tx, empresa, p, a, b, "gratificacion", c.CtaGratificaciones, c.CtaGratiPagar,
			b.Monto(CGratiTrunca)+b.Monto(CBonifExtraProp)); err != nil {
			return err
		}
		if err := s.liquidarProvision(ctx, tx, empresa, p, a, b, "vacaciones", c.CtaVacaciones, c.CtaVacPagar,
			b.Monto(CVacacional)+b.Monto(CVacTruncas)); err != nil {
			return err
		}
		a.gasto(c.CtaIndemnizacion, "indemnización por despido", cc, quien, b.Monto(CIndemnizacion))
		pagar(c.CtaRemPagar, "remuneraciones por pagar", b.Monto(CIndemnizacion))
		// what is withheld from the vacation pay
		a.add(c.CtaVacPagar, "vacaciones por pagar", "D", anexo, descuentos)
	}
	return nil
}

// liquidarProvision settles a benefit: what it costs becomes payable (in
// pagar, by worker); its provision is used up and the difference goes to
// the expense.
func (s *Service) liquidarProvision(ctx context.Context, tx pgx.Tx, empresa int, p Proceso, a *asiento, b Boleta, tipo, gasto, pagar string,
	monto money.Amount) error {
	if monto == 0 {
		return nil
	}
	saldo, err := saldoProvision(ctx, tx, b.TrabajadorID, tipo, p.ID)
	if err != nil {
		return err
	}
	saldo = max(saldo, 0)
	nombre := map[string]string{"gratificacion": "gratificaciones", "cts": "CTS", "vacaciones": "vacaciones"}[tipo]
	a.gasto(gasto, nombre, b.Trabajador.CentroCosto, b.Trabajador.NombreCompleto(), monto-saldo)
	a.add(pagar, nombre+" por pagar", "H", b.Trabajador.Anexo, monto-saldo)
	return movimiento(ctx, tx, empresa, p, b.TrabajadorID, tipo, -saldo)
}

// provisionar accrues the month's bonus, CTS and vacations of the workers
// paid in it, in its own voucher.
func (s *Service) provisionar(ctx context.Context, tx pgx.Tx, empresa int, pais string, usuario int, p Proceso, c Config,
	boletas []Boleta) (int64, error) {
	leg, err := s.Legislacion(ctx, pais, finMes(p.Anio, p.Mes))
	if err != nil {
		return 0, err
	}
	ley := leyDe(leg)
	regs := map[string]Regimen{}
	for _, g := range leg.Regimenes {
		regs[g.Codigo] = g
	}
	a := nuevoAsiento()
	for _, b := range boletas {
		g := regs[b.Trabajador.RegimenLaboral]
		pr := CalcularProvision(b.Trabajador, g, ley, p.Anio, p.Mes)
		anexo := b.Trabajador.Anexo
		for _, x := range []struct {
			tipo, gasto, pagar, nombre string
			m                          money.Amount
		}{{"gratificacion", c.CtaGratificaciones, c.CtaGratiPagar, "gratificaciones", pr.Gratificacion},
			{"cts", c.CtaCTS, c.CtaCTSPagar, "CTS", pr.CTS}, {"vacaciones", c.CtaVacaciones, c.CtaVacPagar, "vacaciones", pr.Vacaciones}} {
			a.gasto(x.gasto, x.nombre, b.Trabajador.CentroCosto, b.Trabajador.NombreCompleto(), x.m)
			a.add(x.pagar, x.nombre+" por pagar", "H", anexo, x.m)
			if err := movimiento(ctx, tx, empresa, p, b.TrabajadorID, x.tipo, x.m); err != nil {
				return 0, err
			}
		}
	}
	glosa := fmt.Sprintf("PROVISIÓN DE BENEFICIOS SOCIALES %02d/%d", p.Mes, p.Anio)
	lineas, err := s.lineas(ctx, empresa, a, glosa)
	if err != nil || len(lineas) == 0 {
		return 0, err
	}
	return s.contab.Save(ctx, empresa, usuario, contab.VoucherInput{Subdiario: c.Subdiario, Fecha: finMes(p.Anio, p.Mes), Moneda: "MN",
		Conversion: contab.ConvVenta, Glosa: glosa, Lines: lineas})
}

// Anular unposts a run: its vouchers are annulled and what it accrued or
// drew from the provisions is undone.
func (s *Service) Anular(ctx context.Context, empresa int, id int64) error {
	p, err := s.Proceso(ctx, empresa, id)
	if err != nil {
		return err
	}
	if p.Contabilizado.IsZero() {
		return contab.ValidationError{"el proceso no está contabilizado"}
	}
	// a later run that drew from these provisions must go first
	var posterior string
	err = s.pool.QueryRow(ctx, `SELECT COALESCE(min(q.tipo || ' ' || q.mes || '/' || q.anio), '') FROM planilla_procesos q
		WHERE q.empresa_id=$1 AND q.contabilizado IS NOT NULL AND q.id <> $2 AND (q.anio, q.mes) > ($3, $4)
			AND EXISTS (SELECT 1 FROM planilla_provisiones v WHERE v.proceso_id = q.id AND v.monto < 0)`, empresa, id, p.Anio, p.Mes).Scan(&posterior)
	if err != nil {
		return err
	}
	if posterior != "" && p.Tipo == TipoMensual {
		return contab.ValidationError{"un proceso posterior (" + posterior + ") ya usó estas provisiones: anúlelo primero"}
	}
	for _, v := range []int64{p.ComprobanteID, p.ProvisionID} {
		if v != 0 {
			if err := s.contab.Annul(ctx, empresa, v); err != nil {
				return err
			}
		}
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `DELETE FROM planilla_provisiones WHERE empresa_id=$1 AND proceso_id=$2`, empresa, id); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE planilla_procesos SET contabilizado=NULL, comprobante_id=NULL, provision_id=NULL
		WHERE empresa_id=$1 AND id=$2`, empresa, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// SaldoProvision is what is owed to a worker by benefit.
type SaldoProvision struct {
	Trabajador                     Trabajador
	Gratificacion, CTS, Vacaciones money.Amount
}

func (s *Service) SaldosProvision(ctx context.Context, empresa int) ([]SaldoProvision, error) {
	rows, err := s.pool.Query(ctx, `SELECT trabajador_id, tipo, sum(monto) FROM planilla_provisiones WHERE empresa_id=$1
		GROUP BY trabajador_id, tipo`, empresa)
	if err != nil {
		return nil, err
	}
	saldos := map[int64]*SaldoProvision{}
	for rows.Next() {
		var id int64
		var tipo string
		var m money.Amount
		if err := rows.Scan(&id, &tipo, &m); err != nil {
			return nil, err
		}
		if saldos[id] == nil {
			saldos[id] = &SaldoProvision{}
		}
		switch tipo {
		case "gratificacion":
			saldos[id].Gratificacion = m
		case "cts":
			saldos[id].CTS = m
		case "vacaciones":
			saldos[id].Vacaciones = m
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	list, err := s.Trabajadores(ctx, empresa, Filtro{Estado: "todos"})
	if err != nil {
		return nil, err
	}
	var out []SaldoProvision
	for _, t := range list {
		if x := saldos[t.ID]; x != nil && (x.Gratificacion != 0 || x.CTS != 0 || x.Vacaciones != 0) {
			x.Trabajador = t
			out = append(out, *x)
		}
	}
	return out, nil
}

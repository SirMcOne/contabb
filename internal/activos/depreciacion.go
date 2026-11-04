package activos

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"

	"contabb/internal/contab"
	"contabb/internal/localization/pe"
	"contabb/internal/money"
)

// unCentimo is what a charge may leave behind: a smaller remainder goes
// into the same month, so no asset ends with a fraction of a cent pending.
const unCentimo = money.Precise(100)

// cargo is the hard stop shared by both books: the regular charge, or the
// exact remainder when less than a full charge (plus a cent) is left, and
// nothing once acum reaches base.
func cargo(base, acum, regular money.Precise) money.Precise {
	resto := base - acum
	if resto <= 0 || regular <= 0 {
		return 0
	}
	if regular >= resto || resto-regular < unCentimo {
		return resto
	}
	return regular
}

func indice(anio, mes int) int { return anio*12 + mes - 1 }

func finDeMes(anio, mes int) time.Time {
	return time.Date(anio, time.Month(mes)+1, 0, 0, 0, 0, 0, time.UTC)
}

// FinDeMes is the last day of anio/mes; mes 0 is the whole year.
func FinDeMes(anio, mes int) time.Time {
	if mes < 1 {
		mes = 12
	}
	return finDeMes(anio, mes)
}

// Depreciable tells whether the asset takes a charge in anio/mes: from the
// month it is first used (art. 22 RLIR) until the month before its
// disposal.
func Depreciable(a Activo, anio, mes int) bool {
	p := indice(anio, mes)
	if p < indice(a.FechaInicioUso.Year(), int(a.FechaInicioUso.Month())) {
		return false
	}
	return a.Baja == nil || p < indice(a.Baja.Fecha.Year(), int(a.Baja.Fecha.Month()))
}

// CargoNIIF is the month's charge in the financial book: straight line
// over the useful life on cost less residual value, of the part still held
// after partial retirements. Indefinite-life intangibles (NIC 38) and
// assets without a life (land) take none.
func CargoNIIF(a Activo, acum money.Precise) money.Precise {
	if a.VidaIndefinida || a.VidaUtilMeses <= 0 {
		return 0
	}
	base := a.CostoVigente() - a.ResidualVigente()
	return cargo(base, acum, base.MulDiv(1, int64(a.VidaUtilMeses)))
}

// CargoTributario is the month's charge in the tax book: the annual rate
// over twelve months on the whole cost. An intangible under the one-year
// option deducts its cost in the first month of use; one of unlimited
// duration is never amortised (art. 44 g LIR).
func CargoTributario(a Activo, acum money.Precise) money.Precise {
	costo := a.CostoVigente()
	if a.Naturaleza == pe.Intangible {
		switch {
		case a.VidaIndefinida:
			return 0
		case a.OpcionTributaria == pe.IntangibleUnico:
			return cargo(costo, acum, costo)
		}
	}
	// TasaTributaria is a percent in hundredths: 10% = 1000
	return cargo(costo, acum, costo.MulDiv(int64(a.TasaTributaria), 100*100*12))
}

// Linea is one asset's charge in a month.
type Linea struct {
	Activo               Activo
	AntesNIIF, CargoNIIF money.Precise
	AntesTrib, CargoTrib money.Precise
}

// Posteo is what the voucher carries: the change of the accumulated
// amount rounded to cents, so the ledger equals the register to the cent.
func (l Linea) Posteo() money.Amount {
	return (l.AntesNIIF + l.CargoNIIF).Cents() - l.AntesNIIF.Cents()
}

// Previsualizar computes the month without saving it.
func (s *Service) Previsualizar(ctx context.Context, empresa, anio, mes int) ([]Linea, error) {
	pa, pm := anio, mes-1
	if pm == 0 {
		pa, pm = anio-1, 12
	}
	list, err := s.Activos(ctx, empresa, pa, pm, Filtro{ConBajas: true})
	if err != nil {
		return nil, err
	}
	repartos, err := s.repartos(ctx, empresa, 0)
	if err != nil {
		return nil, err
	}
	for i := range list {
		list[i].Centros = repartos[list[i].ID]
	}
	// partial retirements of the month: the month's charge falls on the
	// part still held, like a disposal stops the charge in its month
	delMes, err := s.retirosDelMes(ctx, empresa, anio, mes)
	if err != nil {
		return nil, err
	}
	var out []Linea
	for _, a := range list {
		if !Depreciable(a, anio, mes) {
			continue
		}
		if r, ok := delMes[a.ID]; ok {
			a.Retirado.sumar(r)
			a.AcumNIIF -= r.DepNIIF
			a.AcumTrib -= r.DepTrib
		}
		l := Linea{Activo: a, AntesNIIF: a.AcumNIIF, AntesTrib: a.AcumTrib}
		l.CargoNIIF, l.CargoTrib = CargoNIIF(a, a.AcumNIIF), CargoTributario(a, a.AcumTrib)
		if l.CargoNIIF != 0 || l.CargoTrib != 0 {
			out = append(out, l)
		}
	}
	return out, nil
}

// SinMesesPrevios lists the assets of a month's lines that were in use
// before it yet carry nothing accumulated in either book: computing the
// month would lose their earlier months for good, so their depreciation up
// to the previous month must be computed or entered as the initial one.
func SinMesesPrevios(lineas []Linea, anio, mes int) []string {
	var out []string
	for _, l := range lineas {
		a := l.Activo
		inicio := indice(a.FechaInicioUso.Year(), int(a.FechaInicioUso.Month()))
		if inicio < indice(anio, mes) && l.AntesNIIF == 0 && l.AntesTrib == 0 {
			out = append(out, fmt.Sprintf("%s se usa desde %s y no tiene depreciación anterior a %s",
				a.Codigo, periodo(a.FechaInicioUso.Year(), int(a.FechaInicioUso.Month())), periodo(anio, mes)))
		}
	}
	return out
}

// Calculo is a computed month.
type Calculo struct {
	Anio, Mes     int
	ComprobanteID int64
	Comprobante   string // subdiario-número
	Activos       int
	NIIF, Trib    money.Precise
	Creado        time.Time
}

func (s *Service) Calculos(ctx context.Context, empresa, anio int) ([]Calculo, error) {
	rows, err := s.pool.Query(ctx, `SELECT c.anio, c.mes, COALESCE(c.comprobante_id, 0), COALESCE(k.subdiario || '-' || k.numero, ''),
			count(d.activo_id), COALESCE(sum(d.cargo_niif), 0), COALESCE(sum(d.cargo_trib), 0), c.creado
		FROM activos_calculos c
		LEFT JOIN comprobantes k ON k.id = c.comprobante_id AND k.estado = 'V'
		LEFT JOIN activos_depreciacion d ON d.empresa_id = c.empresa_id AND d.anio = c.anio AND d.mes = c.mes
		WHERE c.empresa_id = $1 AND c.anio = $2
		GROUP BY c.anio, c.mes, c.comprobante_id, k.subdiario, k.numero, c.creado ORDER BY c.mes`, empresa, anio)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Calculo, error) {
		var c Calculo
		err := r.Scan(&c.Anio, &c.Mes, &c.ComprobanteID, &c.Comprobante, &c.Activos, &c.NIIF, &c.Trib, &c.Creado)
		return c, err
	})
}

// Calcular computes anio/mes in both books and posts the financial
// charge (68x against 39x). Running a month again replaces its charges and
// rebuilds its voucher; months are computed in order, so only the last
// one can be run again.
func (s *Service) Calcular(ctx context.Context, empresa, usuario, anio, mes int) (Calculo, error) {
	if mes < 1 || mes > 12 {
		return Calculo{}, contab.ValidationError{"elija un mes (la depreciación se calcula mes a mes)"}
	}
	cfg, err := s.Config(ctx, empresa)
	if err != nil {
		return Calculo{}, err
	}
	if cfg.Subdiario == "" {
		return Calculo{}, contab.ValidationError{"configure el subdiario de los asientos de activos fijos"}
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Calculo{}, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(7101, $1)`, empresa); err != nil {
		return Calculo{}, err
	}
	if err := ordenCalculo(ctx, tx, empresa, anio, mes); err != nil {
		return Calculo{}, err
	}
	var anterior int64
	err = tx.QueryRow(ctx, `SELECT COALESCE(c.comprobante_id, 0) FROM activos_calculos c
		JOIN comprobantes k ON k.id = c.comprobante_id AND k.estado = 'V'
		WHERE c.empresa_id=$1 AND c.anio=$2 AND c.mes=$3`, empresa, anio, mes).Scan(&anterior)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return Calculo{}, err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM activos_depreciacion WHERE empresa_id=$1 AND anio=$2 AND mes=$3`, empresa, anio, mes); err != nil {
		return Calculo{}, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO activos_calculos (empresa_id, anio, mes, usuario_id) VALUES ($1,$2,$3,$4)
		ON CONFLICT (empresa_id, anio, mes) DO UPDATE SET usuario_id=EXCLUDED.usuario_id, creado=now()`,
		empresa, anio, mes, nullUsuario(usuario)); err != nil {
		return Calculo{}, err
	}

	lineas, err := s.Previsualizar(ctx, empresa, anio, mes)
	if err != nil {
		return Calculo{}, err
	}
	if faltan := SinMesesPrevios(lineas, anio, mes); len(faltan) > 0 {
		return Calculo{}, contab.ValidationError(append(faltan,
			"calcule desde el mes en que empezaron a usarse o registre en cada activo su depreciación acumulada inicial"))
	}
	res := Calculo{Anio: anio, Mes: mes, Activos: len(lineas)}
	// expenses are summed by account and cost centre; each asset credits
	// its own accumulated-depreciation line (its code as the document), so
	// format 7.1 points every asset at a line of its own
	type clave struct{ cuenta, cc, dh, activo string }
	importes := map[clave]money.Amount{}
	for _, l := range lineas {
		a := l.Activo
		if _, err := tx.Exec(ctx, `INSERT INTO activos_depreciacion (empresa_id, activo_id, anio, mes, cargo_niif, cargo_trib,
				acum_niif, acum_trib) VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`, empresa, a.ID, anio, mes, l.CargoNIIF, l.CargoTrib,
			l.AntesNIIF+l.CargoNIIF, l.AntesTrib+l.CargoTrib); err != nil {
			return Calculo{}, err
		}
		res.NIIF += l.CargoNIIF
		res.Trib += l.CargoTrib
		if p := l.Posteo(); p != 0 {
			// the expense splits among the asset's cost centers; each month
			// keeps its own split for the expense report
			for _, x := range a.Repartir(p) {
				importes[clave{a.CtaGasto, x.Centro, "D", ""}] += x.Importe
				if _, err := tx.Exec(ctx, `INSERT INTO activos_depreciacion_cc (empresa_id, activo_id, anio, mes, centro, cuenta, importe)
					VALUES ($1,$2,$3,$4,$5,$6,$7)`, empresa, a.ID, anio, mes, x.Centro, a.CtaGasto, x.Importe); err != nil {
					return Calculo{}, err
				}
			}
			importes[clave{a.CtaDepreciacion, "", "H", a.Codigo}] += p
		}
	}
	claves := make([]clave, 0, len(importes))
	for k := range importes {
		claves = append(claves, k)
	}
	sort.Slice(claves, func(i, j int) bool {
		a, b := claves[i], claves[j]
		if a.dh != b.dh {
			return a.dh < b.dh
		}
		if a.cuenta != b.cuenta {
			return a.cuenta < b.cuenta
		}
		if a.cc != b.cc {
			return a.cc < b.cc
		}
		return a.activo < b.activo
	})
	var lines []contab.LineInput
	for _, k := range claves {
		if importes[k] > 0 {
			glosa := "DEPRECIACION " + periodo(anio, mes)
			if k.activo != "" {
				glosa += " " + k.activo
			}
			lines = append(lines, contab.LineInput{Cuenta: k.cuenta, CentroCosto: k.cc, DH: k.dh, Importe: importes[k],
				NumDoc: k.activo, Glosa: glosa})
		}
	}

	if len(lines) == 0 {
		if anterior != 0 {
			if err := s.contab.Annul(ctx, empresa, anterior); err != nil {
				return Calculo{}, err
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE activos_calculos SET comprobante_id=NULL WHERE empresa_id=$1 AND anio=$2 AND mes=$3`,
			empresa, anio, mes); err != nil {
			return Calculo{}, err
		}
		return res, tx.Commit(ctx)
	}
	id, err := s.contab.Save(ctx, empresa, usuario, contab.VoucherInput{ID: anterior, Subdiario: cfg.Subdiario,
		Fecha: finDeMes(anio, mes), Moneda: "MN", Conversion: contab.ConvVenta,
		Glosa: "DEPRECIACION Y AMORTIZACION " + periodo(anio, mes), Lines: lines})
	if err != nil {
		return Calculo{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE activos_calculos SET comprobante_id=$4 WHERE empresa_id=$1 AND anio=$2 AND mes=$3`,
		empresa, anio, mes, id); err != nil {
		return Calculo{}, err
	}
	res.ComprobanteID = id
	return res, tx.Commit(ctx)
}

// ordenCalculo keeps months in sequence: no later month computed, and the
// previous one computed unless this is the first.
func ordenCalculo(ctx context.Context, tx pgx.Tx, empresa, anio, mes int) error {
	var la, lm int
	err := tx.QueryRow(ctx, `SELECT anio, mes FROM activos_calculos WHERE empresa_id=$1 AND (anio, mes) > ($2, $3)
		ORDER BY anio DESC, mes DESC LIMIT 1`, empresa, anio, mes).Scan(&la, &lm)
	if err == nil {
		return contab.ValidationError{fmt.Sprintf("ya se calculó %s; elimine los meses posteriores para recalcular %s",
			periodo(la, lm), periodo(anio, mes))}
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	pa, pm := anio, mes-1
	if pm == 0 {
		pa, pm = anio-1, 12
	}
	var hayAntes, hayPrevio bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM activos_calculos WHERE empresa_id=$1 AND (anio, mes) < ($2, $3)),
			EXISTS (SELECT 1 FROM activos_calculos WHERE empresa_id=$1 AND anio=$4 AND mes=$5)`,
		empresa, anio, mes, pa, pm).Scan(&hayAntes, &hayPrevio); err != nil {
		return err
	}
	if hayAntes && !hayPrevio {
		return contab.ValidationError{fmt.Sprintf("calcule primero %s", periodo(pa, pm))}
	}
	return nil
}

// EliminarCalculo removes the last computed month and annuls its voucher.
func (s *Service) EliminarCalculo(ctx context.Context, empresa, anio, mes int) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(7101, $1)`, empresa); err != nil {
		return err
	}
	var id int64
	err = tx.QueryRow(ctx, `SELECT COALESCE(comprobante_id, 0) FROM activos_calculos WHERE empresa_id=$1 AND anio=$2 AND mes=$3`,
		empresa, anio, mes).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return contab.ValidationError{fmt.Sprintf("%s no está calculado", periodo(anio, mes))}
	}
	if err != nil {
		return err
	}
	var posterior bool
	tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM activos_calculos WHERE empresa_id=$1 AND (anio, mes) > ($2, $3))`,
		empresa, anio, mes).Scan(&posterior)
	if posterior {
		return contab.ValidationError{"solo se puede eliminar el último mes calculado"}
	}
	var baja bool
	tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM activos_bajas WHERE empresa_id=$1 AND (extract(year FROM fecha), extract(month FROM fecha)) > ($2, $3))`,
		empresa, anio, mes).Scan(&baja)
	if baja {
		return contab.ValidationError{"hay bajas posteriores que usan la depreciación de este mes; anúlelas primero"}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM activos_calculos WHERE empresa_id=$1 AND anio=$2 AND mes=$3`, empresa, anio, mes); err != nil {
		return err
	}
	var estado string
	s.pool.QueryRow(ctx, `SELECT estado FROM comprobantes WHERE id=$1`, id).Scan(&estado)
	if estado == "V" {
		if err := s.contab.Annul(ctx, empresa, id); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// Mes is an asset's charge of one month.
type Mes struct {
	Anio, Mes            int
	CargoNIIF, CargoTrib money.Precise
	AcumNIIF, AcumTrib   money.Precise
}

// Historial lists the months computed for an asset.
func (s *Service) Historial(ctx context.Context, empresa int, id int64) ([]Mes, error) {
	rows, err := s.pool.Query(ctx, `SELECT anio, mes, cargo_niif, cargo_trib, acum_niif, acum_trib FROM activos_depreciacion
		WHERE empresa_id=$1 AND activo_id=$2 ORDER BY anio, mes`, empresa, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Mes, error) {
		var m Mes
		err := r.Scan(&m.Anio, &m.Mes, &m.CargoNIIF, &m.CargoTrib, &m.AcumNIIF, &m.AcumTrib)
		return m, err
	})
}

func periodo(anio, mes int) string { return fmt.Sprintf("%02d/%d", mes, anio) }

func nullUsuario(id int) any {
	if id == 0 {
		return nil
	}
	return id
}

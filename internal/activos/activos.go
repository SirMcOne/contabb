// Package activos keeps the fixed asset register: tangible assets,
// investment property and intangibles, each with a financial book (NIIF,
// useful life in months) and a tax book (annual rate), the monthly
// depreciation run that posts its journal voucher, and disposals. The
// Peruvian tax rules (art. 22 RLIR, art. 44 g LIR, PLE 7.1) live in
// localization/pe.
package activos

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"contabb/internal/contab"
	"contabb/internal/localization/pe"
	"contabb/internal/money"
)

type Service struct {
	pool   *pgxpool.Pool
	contab *contab.Service
}

func New(pool *pgxpool.Pool, c *contab.Service) *Service { return &Service{pool: pool, contab: c} }

// Kinds of disposal.
const (
	Venta         = "venta"
	Castigo       = "castigo"
	Transferencia = "transferencia" // reclassification to another account
)

// Config holds the subdiario and the accounts of disposals.
type Config struct {
	Subdiario      string
	CtaBajaVenta   string // net cost of assets sold (655)
	CtaBajaCastigo string // assets written off
	CtaExistencias string // real-estate inventory (20/21), for reclassified units
}

func (s *Service) Config(ctx context.Context, empresa int) (Config, error) {
	var c Config
	err := s.pool.QueryRow(ctx, `SELECT subdiario, cta_baja_venta, cta_baja_castigo, cta_existencias FROM activos_config WHERE empresa_id=$1`,
		empresa).Scan(&c.Subdiario, &c.CtaBajaVenta, &c.CtaBajaCastigo, &c.CtaExistencias)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, nil
	}
	return c, err
}

func (s *Service) GuardarConfig(ctx context.Context, empresa int, c Config) error {
	c.Subdiario, c.CtaBajaVenta, c.CtaBajaCastigo = strings.TrimSpace(c.Subdiario), strings.TrimSpace(c.CtaBajaVenta), strings.TrimSpace(c.CtaBajaCastigo)
	c.CtaExistencias = strings.TrimSpace(c.CtaExistencias)
	var errs contab.ValidationError
	if c.Subdiario != "" {
		var ok bool
		s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM tablas_generales WHERE empresa_id=$1 AND tabla=$2 AND clave=$3)`,
			empresa, contab.TablaSubdiarios, c.Subdiario).Scan(&ok)
		if !ok {
			errs = append(errs, fmt.Sprintf("el subdiario %s no existe", c.Subdiario))
		}
	}
	for _, cta := range []string{c.CtaBajaVenta, c.CtaBajaCastigo, c.CtaExistencias} {
		if cta != "" {
			errs = append(errs, s.cuentaImputable(ctx, empresa, cta)...)
		}
	}
	if c.CtaExistencias != "" && !strings.HasPrefix(c.CtaExistencias, "20") && !strings.HasPrefix(c.CtaExistencias, "21") {
		errs = append(errs, "la cuenta de existencias inmobiliarias debe ser de la 20 o la 21")
	}
	if len(errs) > 0 {
		return errs
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO activos_config (empresa_id, subdiario, cta_baja_venta, cta_baja_castigo, cta_existencias)
		VALUES ($1,$2,$3,$4,$5)
		ON CONFLICT (empresa_id) DO UPDATE SET subdiario=EXCLUDED.subdiario, cta_baja_venta=EXCLUDED.cta_baja_venta,
			cta_baja_castigo=EXCLUDED.cta_baja_castigo, cta_existencias=EXCLUDED.cta_existencias, modificado=now()`,
		empresa, c.Subdiario, c.CtaBajaVenta, c.CtaBajaCastigo, c.CtaExistencias)
	return err
}

// contraBaja is the account that takes the net cost of a disposal or
// retirement: the asset's category's own, else the company's.
func (c Config) contraBaja(a Activo, tipo string) string {
	if tipo == Castigo {
		if a.CtaBajaCastigo != "" {
			return a.CtaBajaCastigo
		}
		return c.CtaBajaCastigo
	}
	if a.CtaBajaVenta != "" {
		return a.CtaBajaVenta
	}
	return c.CtaBajaVenta
}

// cuentaImputable reports why an account cannot take entries.
func (s *Service) cuentaImputable(ctx context.Context, empresa int, cuenta string) []string {
	var imputable, activo bool
	err := s.pool.QueryRow(ctx, `SELECT imputable, activo FROM cuentas WHERE empresa_id=$1 AND codigo=$2`, empresa, cuenta).Scan(&imputable, &activo)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return []string{fmt.Sprintf("la cuenta %s no existe en el plan de cuentas", cuenta)}
	case err != nil:
		return []string{err.Error()}
	case !imputable || !activo:
		return []string{fmt.Sprintf("la cuenta %s no admite movimiento", cuenta)}
	}
	return nil
}

// Categoria groups assets and gives them their default accounts, useful
// life and tax rate.
type Categoria struct {
	ID              int
	Codigo          string
	Descripcion     string
	Naturaleza      string // pe.Tangible, pe.Inversion or pe.Intangible
	CtaActivo       string
	CtaDepreciacion string
	CtaGasto        string
	VidaUtilMeses   int
	TasaTributaria  money.Amount // percent with two decimals
	ClaseTributaria string       // pe.ClasesTributarias
	CtaBajaVenta    string       // net cost of sales (655); empty: the company's
	CtaBajaCastigo  string       // write-offs; empty: the company's
	Activo          bool
}

func (s *Service) Categorias(ctx context.Context, empresa int) ([]Categoria, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, codigo, descripcion, naturaleza, cta_activo, cta_depreciacion, cta_gasto,
			vida_util_meses, tasa_tributaria, clase_tributaria, cta_baja_venta, cta_baja_castigo, activo
		FROM activo_categorias WHERE empresa_id=$1 ORDER BY codigo`, empresa)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Categoria, error) {
		var c Categoria
		err := r.Scan(&c.ID, &c.Codigo, &c.Descripcion, &c.Naturaleza, &c.CtaActivo, &c.CtaDepreciacion, &c.CtaGasto,
			&c.VidaUtilMeses, &c.TasaTributaria, &c.ClaseTributaria, &c.CtaBajaVenta, &c.CtaBajaCastigo, &c.Activo)
		return c, err
	})
}

func (s *Service) Categoria(ctx context.Context, empresa, id int) (Categoria, error) {
	list, err := s.Categorias(ctx, empresa)
	if err != nil {
		return Categoria{}, err
	}
	for _, c := range list {
		if c.ID == id {
			return c, nil
		}
	}
	return Categoria{}, contab.ValidationError{"la categoría no existe"}
}

// GuardarCategoria creates the category or, with ID, modifies it; the
// assets already registered keep their own accounts and rates.
func (s *Service) GuardarCategoria(ctx context.Context, empresa int, c Categoria) (int, error) {
	c.Codigo, c.Descripcion = strings.ToUpper(strings.TrimSpace(c.Codigo)), strings.TrimSpace(c.Descripcion)
	var errs contab.ValidationError
	if c.Codigo == "" || c.Descripcion == "" {
		errs = append(errs, "indique el código y la descripción")
	}
	if c.Naturaleza != pe.Tangible && c.Naturaleza != pe.Inversion && c.Naturaleza != pe.Intangible {
		errs = append(errs, "naturaleza inválida")
	}
	c.CtaDepreciacion, c.CtaGasto = strings.TrimSpace(c.CtaDepreciacion), strings.TrimSpace(c.CtaGasto)
	// a category that does not depreciate (land) needs no 39 or 68 account
	errs = append(errs, pe.ValidarCuentasActivo(c.Naturaleza, c.CtaActivo, c.CtaDepreciacion, c.CtaGasto,
		c.VidaUtilMeses > 0 || c.TasaTributaria > 0)...)
	c.CtaBajaVenta, c.CtaBajaCastigo = strings.TrimSpace(c.CtaBajaVenta), strings.TrimSpace(c.CtaBajaCastigo)
	for _, cta := range []string{c.CtaActivo, c.CtaDepreciacion, c.CtaGasto, c.CtaBajaVenta, c.CtaBajaCastigo} {
		if cta != "" {
			errs = append(errs, s.cuentaImputable(ctx, empresa, cta)...)
		}
	}
	if c.CtaBajaVenta != "" && !strings.HasPrefix(c.CtaBajaVenta, "65") {
		errs = append(errs, "la cuenta de costo neto de enajenación debe ser de la 65")
	}
	errs = append(errs, validarTasa(c.Naturaleza, c.ClaseTributaria, c.TasaTributaria)...)
	if c.VidaUtilMeses < 0 {
		errs = append(errs, "la vida útil no puede ser negativa")
	}
	if len(errs) > 0 {
		return 0, errs
	}
	if c.ID == 0 {
		err := s.pool.QueryRow(ctx, `INSERT INTO activo_categorias (empresa_id, codigo, descripcion, naturaleza, cta_activo,
				cta_depreciacion, cta_gasto, vida_util_meses, tasa_tributaria, clase_tributaria, activo, cta_baja_venta, cta_baja_castigo)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13) RETURNING id`, empresa, c.Codigo, c.Descripcion, c.Naturaleza, c.CtaActivo,
			c.CtaDepreciacion, c.CtaGasto, c.VidaUtilMeses, c.TasaTributaria, c.ClaseTributaria, c.Activo, c.CtaBajaVenta, c.CtaBajaCastigo).Scan(&c.ID)
		if err != nil && strings.Contains(err.Error(), "activo_categorias_empresa_id_codigo_key") {
			return 0, contab.ValidationError{fmt.Sprintf("ya existe la categoría %s", c.Codigo)}
		}
		return c.ID, err
	}
	_, err := s.pool.Exec(ctx, `UPDATE activo_categorias SET descripcion=$3, naturaleza=$4, cta_activo=$5, cta_depreciacion=$6,
			cta_gasto=$7, vida_util_meses=$8, tasa_tributaria=$9, clase_tributaria=$10, activo=$11, cta_baja_venta=$12, cta_baja_castigo=$13
		WHERE id=$1 AND empresa_id=$2`, c.ID, empresa, c.Descripcion, c.Naturaleza, c.CtaActivo, c.CtaDepreciacion, c.CtaGasto,
		c.VidaUtilMeses, c.TasaTributaria, c.ClaseTributaria, c.Activo, c.CtaBajaVenta, c.CtaBajaCastigo)
	return c.ID, err
}

// validarTasa checks a tangible rate against the maximum of its class.
func validarTasa(naturaleza, clase string, tasa money.Amount) []string {
	if tasa < 0 || tasa > 10000 {
		return []string{"la tasa tributaria debe estar entre 0 y 100 %"}
	}
	if naturaleza == pe.Intangible || clase == "" {
		return nil
	}
	c, ok := pe.Clase(clase)
	if !ok {
		return []string{"clase tributaria inválida"}
	}
	if tasa > c.TasaMaxima {
		return []string{fmt.Sprintf("la tasa tributaria de %s %% supera la máxima de %s %% (%s)", tasa, c.TasaMaxima, c.Descripcion)}
	}
	return nil
}

// Activo is one asset of the register.
type Activo struct {
	ID               int64
	EmpresaID        int
	CategoriaID      int
	Categoria        string
	Codigo           string
	Descripcion      string
	Naturaleza       string
	Marca, Modelo    string
	Serie            string
	Ubicacion        string
	CentroCosto      string
	Estado           string // PLE table 19: 1 en desuso, 2 obsoleto, 9 resto
	Catalogo         string // PLE table 13 when the invoice carried UNSPSC or GTIN
	CodigoExistencia string
	CtaActivo        string
	CtaDepreciacion  string
	CtaGasto         string
	FechaAdquisicion time.Time
	FechaInicioUso   time.Time
	Costo            money.Precise
	ValorResidual    money.Precise
	VidaIndefinida   bool
	VidaUtilMeses    int
	TasaTributaria   money.Amount // annual percent, two decimals
	ClaseTributaria  string       // from the category
	OpcionTributaria string       // intangibles: pe.IntangibleUnico or pe.IntangibleLineal
	DepInicialNIIF   money.Precise
	DepInicialTrib   money.Precise
	ComprobanteID    int64     // acquisition voucher
	Comprobante      string    // its subdiario-number
	UnidadID         int64     // real-estate unit it is a component of
	Unidad           string    // the unit's number
	Componente       string    // Terreno, Edificacion, Equipos or Otros
	Transferido      time.Time // entered by a reclassification on this date (zero otherwise)
	CtaBajaVenta     string    // from the category: net cost of sales; empty: the company's
	CtaBajaCastigo   string    // from the category: write-offs; empty: the company's
	// Centros splits the expense among cost centers (adding up to 100 %);
	// empty, it all goes to CentroCosto
	Centros []Reparto
	Baja    *Baja
	// filled for the period read: partial retirements so far, and the
	// accumulated depreciation net of what they removed
	Retirado           Parcial
	AcumNIIF, AcumTrib money.Precise
	Calculado          bool // has depreciation or retirements: costs and lives are fixed
}

// Parcial sums partial retirements.
type Parcial struct {
	Costo, Residual, DepNIIF, DepTrib money.Precise
}

func (p *Parcial) sumar(o Parcial) {
	p.Costo += o.Costo
	p.Residual += o.Residual
	p.DepNIIF += o.DepNIIF
	p.DepTrib += o.DepTrib
}

// CostoVigente is the cost still held: the historical cost less what
// partial retirements removed.
func (a Activo) CostoVigente() money.Precise { return a.Costo - a.Retirado.Costo }

// ResidualVigente is the residual value of the part still held.
func (a Activo) ResidualVigente() money.Precise { return a.ValorResidual - a.Retirado.Residual }

// Neto is the carrying amount in the financial book.
func (a Activo) Neto() money.Precise { return a.CostoVigente() - a.AcumNIIF }

// Components of a real-estate unit.
const (
	Terreno     = "terreno"
	Edificacion = "edificacion"
	Equipos     = "equipos"
	Otros       = "otros"
)

const activoCols = `a.id, a.categoria_id, c.descripcion, a.codigo, a.descripcion, a.naturaleza, a.marca, a.modelo, a.serie,
	a.ubicacion, a.centro_costo, a.estado, a.catalogo, a.codigo_existencia, a.cta_activo, a.cta_depreciacion, a.cta_gasto,
	a.fecha_adquisicion, a.fecha_inicio_uso, a.costo, a.valor_residual, a.vida_indefinida, a.vida_util_meses,
	a.tasa_tributaria, c.clase_tributaria, a.opcion_tributaria, a.dep_inicial_niif, a.dep_inicial_trib, COALESCE(a.comprobante_id, 0),
	COALESCE((SELECT k.subdiario || '-' || k.numero FROM comprobantes k WHERE k.id = a.comprobante_id), ''),
	b.fecha, COALESCE(b.tipo, ''), COALESCE(b.precio_venta, 0), COALESCE(b.costo, 0), COALESCE(b.dep_niif, 0),
	COALESCE(b.dep_trib, 0), COALESCE(b.glosa, ''), COALESCE(b.comprobante_id, 0), COALESCE(b.venta_id, 0),
	COALESCE(b.reclasificacion_id, 0), COALESCE(a.unidad_id, 0), a.componente,
	COALESCE((SELECT r.fecha FROM unidad_reclasificaciones r WHERE r.id = a.reclasificacion_id), '0001-01-01'::date),
	COALESCE((SELECT u.numero FROM unidades u WHERE u.id = a.unidad_id), ''), c.cta_baja_venta, c.cta_baja_castigo,
	EXISTS (SELECT 1 FROM activos_depreciacion d WHERE d.activo_id = a.id)
		OR EXISTS (SELECT 1 FROM activos_retiros x WHERE x.activo_id = a.id), a.empresa_id`

// retiradoHasta sums an asset's partial retirements up to a date ($n).
func retiradoHasta(n int) string {
	p := fmt.Sprintf("$%d", n)
	return `COALESCE((SELECT sum(x.costo) FROM activos_retiros x WHERE x.activo_id = a.id AND x.fecha <= ` + p + `), 0),
		COALESCE((SELECT sum(x.residual) FROM activos_retiros x WHERE x.activo_id = a.id AND x.fecha <= ` + p + `), 0),
		COALESCE((SELECT sum(x.dep_niif) FROM activos_retiros x WHERE x.activo_id = a.id AND x.fecha <= ` + p + `), 0),
		COALESCE((SELECT sum(x.dep_trib) FROM activos_retiros x WHERE x.activo_id = a.id AND x.fecha <= ` + p + `), 0)`
}

const activoFrom = ` FROM activos a JOIN activo_categorias c ON c.id = a.categoria_id
	LEFT JOIN activos_bajas b ON b.activo_id = a.id`

// scanActivo reads activoCols and then extra.
func scanActivo(r pgx.Row, extra ...any) (Activo, error) {
	var a Activo
	var b Baja
	var fechaBaja *time.Time
	dest := []any{&a.ID, &a.CategoriaID, &a.Categoria, &a.Codigo, &a.Descripcion, &a.Naturaleza, &a.Marca, &a.Modelo, &a.Serie,
		&a.Ubicacion, &a.CentroCosto, &a.Estado, &a.Catalogo, &a.CodigoExistencia, &a.CtaActivo, &a.CtaDepreciacion, &a.CtaGasto,
		&a.FechaAdquisicion, &a.FechaInicioUso, &a.Costo, &a.ValorResidual, &a.VidaIndefinida, &a.VidaUtilMeses,
		&a.TasaTributaria, &a.ClaseTributaria, &a.OpcionTributaria, &a.DepInicialNIIF, &a.DepInicialTrib, &a.ComprobanteID,
		&a.Comprobante, &fechaBaja, &b.Tipo, &b.PrecioVenta, &b.Costo, &b.DepNIIF, &b.DepTrib, &b.Glosa, &b.ComprobanteID,
		&b.VentaID, &b.ReclasID, &a.UnidadID, &a.Componente, &a.Transferido, &a.Unidad, &a.CtaBajaVenta, &a.CtaBajaCastigo, &a.Calculado, &a.EmpresaID}
	err := r.Scan(append(dest, extra...)...)
	if a.Transferido.Year() == 1 {
		a.Transferido = time.Time{}
	}
	if fechaBaja != nil {
		b.Fecha = *fechaBaja
		a.Baja = &b
	}
	return a, err
}

// Filtro narrows the register.
type Filtro struct {
	Texto       string
	CategoriaID int
	UnidadID    int64
	ConBajas    bool
}

// Activos lists the register with the accumulated depreciation at the
// close of anio/mes (mes 0: the whole year).
func (s *Service) Activos(ctx context.Context, empresa, anio, mes int, f Filtro) ([]Activo, error) {
	if mes < 1 {
		mes = 12
	}
	q := `SELECT ` + activoCols + `,
			a.dep_inicial_niif + COALESCE((SELECT sum(d.cargo_niif) FROM activos_depreciacion d WHERE d.activo_id = a.id
				AND (d.anio, d.mes) <= ($2, $3)), 0),
			a.dep_inicial_trib + COALESCE((SELECT sum(d.cargo_trib) FROM activos_depreciacion d WHERE d.activo_id = a.id
				AND (d.anio, d.mes) <= ($2, $3)), 0), ` + retiradoHasta(8) + activoFrom + `
		WHERE a.empresa_id = $1 AND ($4 = '' OR a.codigo ILIKE '%' || $4 || '%' OR a.descripcion ILIKE '%' || $4 || '%'
			OR a.serie ILIKE '%' || $4 || '%') AND ($5 = 0 OR a.categoria_id = $5) AND ($6 OR b.activo_id IS NULL)
			AND ($7 = 0 OR a.unidad_id = $7)
		ORDER BY a.codigo`
	rows, err := s.pool.Query(ctx, q, empresa, anio, mes, strings.TrimSpace(f.Texto), f.CategoriaID, f.ConBajas, f.UnidadID,
		finDeMes(anio, mes))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Activo, error) {
		var niif, trib money.Precise
		var ret Parcial
		a, err := scanActivo(r, &niif, &trib, &ret.Costo, &ret.Residual, &ret.DepNIIF, &ret.DepTrib)
		a.Retirado, a.AcumNIIF, a.AcumTrib = ret, niif-ret.DepNIIF, trib-ret.DepTrib
		return a, err
	})
}

func (s *Service) Activo(ctx context.Context, empresa int, id int64) (Activo, error) {
	a, err := scanActivo(s.pool.QueryRow(ctx, `SELECT `+activoCols+activoFrom+` WHERE a.id=$1 AND a.empresa_id=$2`, id, empresa))
	if errors.Is(err, pgx.ErrNoRows) {
		return a, contab.ValidationError{"el activo no existe"}
	}
	if err != nil {
		return a, err
	}
	err = s.pool.QueryRow(ctx, `SELECT $2::numeric + COALESCE((SELECT sum(cargo_niif) FROM activos_depreciacion WHERE activo_id=$1), 0),
			$3::numeric + COALESCE((SELECT sum(cargo_trib) FROM activos_depreciacion WHERE activo_id=$1), 0),
			COALESCE(sum(costo), 0), COALESCE(sum(residual), 0), COALESCE(sum(dep_niif), 0), COALESCE(sum(dep_trib), 0)
		FROM activos_retiros WHERE activo_id=$1`, id, a.DepInicialNIIF, a.DepInicialTrib).Scan(&a.AcumNIIF, &a.AcumTrib,
		&a.Retirado.Costo, &a.Retirado.Residual, &a.Retirado.DepNIIF, &a.Retirado.DepTrib)
	a.AcumNIIF -= a.Retirado.DepNIIF
	a.AcumTrib -= a.Retirado.DepTrib
	if err != nil {
		return a, err
	}
	repartos, err := s.repartos(ctx, empresa, id)
	a.Centros = repartos[id]
	return a, err
}

// Nuevo returns an empty asset with the category's defaults.
func (s *Service) Nuevo(ctx context.Context, empresa, categoria int) Activo {
	a := Activo{Estado: "9", CategoriaID: categoria}
	if c, err := s.Categoria(ctx, empresa, categoria); err == nil {
		a.Naturaleza, a.CtaActivo, a.CtaDepreciacion, a.CtaGasto = c.Naturaleza, c.CtaActivo, c.CtaDepreciacion, c.CtaGasto
		a.VidaUtilMeses, a.TasaTributaria, a.ClaseTributaria = c.VidaUtilMeses, c.TasaTributaria, c.ClaseTributaria
		if c.Naturaleza == pe.Intangible {
			a.OpcionTributaria = pe.IntangibleLineal
		}
	}
	return a
}

// Guardar validates and stores an asset. Once its depreciation has been
// computed, or it was disposed, only the descriptive data can change.
func (s *Service) Guardar(ctx context.Context, empresa int, a Activo) (int64, error) {
	a.Codigo = strings.ToUpper(strings.TrimSpace(a.Codigo))
	a.Descripcion = strings.TrimSpace(a.Descripcion)
	var errs contab.ValidationError
	if a.Codigo == "" || a.Descripcion == "" {
		errs = append(errs, "indique el código y la descripción")
	}
	cat, err := s.Categoria(ctx, empresa, a.CategoriaID)
	if err != nil {
		return 0, err
	}
	a.Naturaleza, a.ClaseTributaria = cat.Naturaleza, cat.ClaseTributaria
	if a.CtaActivo == "" {
		a.CtaActivo = cat.CtaActivo
	}
	if a.CtaDepreciacion == "" {
		a.CtaDepreciacion = cat.CtaDepreciacion
	}
	if a.CtaGasto == "" {
		a.CtaGasto = cat.CtaGasto
	}
	deprecia := a.VidaUtilMeses > 0 || a.TasaTributaria > 0 || a.DepInicialNIIF > 0 || a.DepInicialTrib > 0
	errs = append(errs, pe.ValidarCuentasActivo(a.Naturaleza, a.CtaActivo, a.CtaDepreciacion, a.CtaGasto, deprecia)...)
	for _, cta := range []string{a.CtaActivo, a.CtaDepreciacion, a.CtaGasto} {
		if cta != "" {
			errs = append(errs, s.cuentaImputable(ctx, empresa, cta)...)
		}
	}
	if a.CentroCosto != "" {
		var ok bool
		s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM tablas_generales WHERE empresa_id=$1 AND tabla=$2 AND clave=$3)`,
			empresa, contab.TablaCentrosCosto, a.CentroCosto).Scan(&ok)
		if !ok {
			errs = append(errs, fmt.Sprintf("el centro de costo %s no existe", a.CentroCosto))
		}
	}
	if a.Estado != "1" && a.Estado != "2" {
		a.Estado = "9"
	}
	if a.Catalogo != "" && a.Catalogo != "1" && a.Catalogo != "3" {
		errs = append(errs, "el catálogo de existencias debe ser UNSPSC (1) o GTIN (3)")
	}
	if a.Catalogo != "" && strings.TrimSpace(a.CodigoExistencia) == "" {
		errs = append(errs, "indique el código UNSPSC o GTIN")
	}
	if a.Catalogo == "" {
		a.CodigoExistencia = ""
	}
	errs = append(errs, validarValores(&a)...)
	switch a.Componente {
	case "", Terreno, Edificacion, Equipos, Otros:
	default:
		errs = append(errs, "componente inválido")
	}
	if a.UnidadID == 0 {
		a.Componente = ""
	} else {
		var ok bool
		s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM unidad_cuotas WHERE unidad_id=$1 AND empresa_id=$2)`, a.UnidadID, empresa).Scan(&ok)
		if !ok {
			errs = append(errs, "la empresa no tiene cuota ni administra la unidad inmobiliaria")
		}
		if a.Componente == "" {
			errs = append(errs, "indique qué componente de la unidad es el activo (terreno, edificación, equipos u otros)")
		}
		if a.Componente == Terreno && (a.VidaUtilMeses != 0 || a.TasaTributaria != 0) {
			errs = append(errs, "el terreno no se deprecia: vida útil y tasa en cero")
		}
	}
	if len(errs) > 0 {
		return 0, errs
	}

	if errs := s.validarReparto(ctx, empresa, &a); len(errs) > 0 {
		return 0, errs
	}
	if a.ID != 0 {
		prev, err := s.Activo(ctx, empresa, a.ID)
		if err != nil {
			return 0, err
		}
		if prev.Calculado || prev.Baja != nil {
			if cambiaValores(prev, a) {
				return 0, contab.ValidationError{"el activo ya tiene depreciación calculada o fue dado de baja: " +
					"solo se pueden cambiar sus datos descriptivos"}
			}
		}
		_, err = s.pool.Exec(ctx, `UPDATE activos SET categoria_id=$3, codigo=$4, descripcion=$5, naturaleza=$6, marca=$7, modelo=$8,
				serie=$9, ubicacion=$10, centro_costo=$11, estado=$12, catalogo=$13, codigo_existencia=$14, cta_activo=$15,
				cta_depreciacion=$16, cta_gasto=$17, fecha_adquisicion=$18, fecha_inicio_uso=$19, costo=$20, valor_residual=$21,
				vida_indefinida=$22, vida_util_meses=$23, tasa_tributaria=$24, opcion_tributaria=$25, dep_inicial_niif=$26,
				dep_inicial_trib=$27, comprobante_id=$28, unidad_id=$29, componente=$30, modificado=now()
			WHERE id=$1 AND empresa_id=$2`, a.ID, empresa, a.CategoriaID, a.Codigo, a.Descripcion, a.Naturaleza, a.Marca, a.Modelo,
			a.Serie, a.Ubicacion, a.CentroCosto, a.Estado, a.Catalogo, a.CodigoExistencia, a.CtaActivo, a.CtaDepreciacion, a.CtaGasto,
			a.FechaAdquisicion, a.FechaInicioUso, a.Costo, a.ValorResidual, a.VidaIndefinida, a.VidaUtilMeses, a.TasaTributaria,
			a.OpcionTributaria, a.DepInicialNIIF, a.DepInicialTrib, nullID(a.ComprobanteID), nullID(a.UnidadID), a.Componente)
		if err != nil {
			return a.ID, duplicado(err, a.Codigo)
		}
		return a.ID, s.guardarReparto(ctx, empresa, a)
	}
	err = s.pool.QueryRow(ctx, `INSERT INTO activos (empresa_id, categoria_id, codigo, descripcion, naturaleza, marca, modelo, serie,
			ubicacion, centro_costo, estado, catalogo, codigo_existencia, cta_activo, cta_depreciacion, cta_gasto, fecha_adquisicion,
			fecha_inicio_uso, costo, valor_residual, vida_indefinida, vida_util_meses, tasa_tributaria, opcion_tributaria,
			dep_inicial_niif, dep_inicial_trib, comprobante_id, unidad_id, componente)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,$26,$27,$28,$29) RETURNING id`,
		empresa, a.CategoriaID, a.Codigo, a.Descripcion, a.Naturaleza, a.Marca, a.Modelo, a.Serie, a.Ubicacion, a.CentroCosto,
		a.Estado, a.Catalogo, a.CodigoExistencia, a.CtaActivo, a.CtaDepreciacion, a.CtaGasto, a.FechaAdquisicion, a.FechaInicioUso,
		a.Costo, a.ValorResidual, a.VidaIndefinida, a.VidaUtilMeses, a.TasaTributaria, a.OpcionTributaria, a.DepInicialNIIF,
		a.DepInicialTrib, nullID(a.ComprobanteID), nullID(a.UnidadID), a.Componente).Scan(&a.ID)
	if err != nil {
		return a.ID, duplicado(err, a.Codigo)
	}
	return a.ID, s.guardarReparto(ctx, empresa, a)
}

// validarValores checks dates, amounts and both books, and applies the
// intangible rules of art. 44 g LIR.
func validarValores(a *Activo) []string {
	var errs []string
	if a.FechaAdquisicion.IsZero() || a.FechaInicioUso.IsZero() {
		errs = append(errs, "indique la fecha de adquisición y la de inicio de uso")
	} else if a.FechaInicioUso.Before(a.FechaAdquisicion) {
		errs = append(errs, "el inicio de uso no puede ser anterior a la adquisición")
	}
	if a.Costo <= 0 {
		errs = append(errs, "el costo histórico debe ser mayor que cero")
	}
	if a.ValorResidual < 0 || (a.Costo > 0 && a.ValorResidual >= a.Costo) {
		errs = append(errs, "el valor residual debe ser menor que el costo")
	}
	if a.VidaUtilMeses < 0 || a.VidaUtilMeses > 1200 {
		errs = append(errs, "vida útil inválida")
	}
	if a.DepInicialNIIF < 0 || a.DepInicialNIIF > a.Costo-a.ValorResidual {
		errs = append(errs, "la depreciación acumulada inicial NIIF no puede superar el costo menos el valor residual")
	}
	if a.DepInicialTrib < 0 || a.DepInicialTrib > a.Costo {
		errs = append(errs, "la depreciación acumulada inicial tributaria no puede superar el costo")
	}
	if a.VidaIndefinida && a.Naturaleza != pe.Intangible {
		errs = append(errs, "solo un intangible puede tener vida útil indefinida")
	}
	switch {
	case a.Naturaleza == pe.Intangible && a.VidaIndefinida:
		// NIC 38: no amortisation, impairment test only; art. 44 g LIR:
		// an intangible of unlimited duration is not amortised for tax
		a.VidaUtilMeses, a.TasaTributaria, a.OpcionTributaria = 0, 0, ""
		if a.DepInicialNIIF != 0 || a.DepInicialTrib != 0 {
			errs = append(errs, "un intangible de vida indefinida no tiene amortización acumulada")
		}
	case a.Naturaleza == pe.Intangible:
		if a.VidaUtilMeses == 0 {
			errs = append(errs, "indique la vida útil del intangible en meses")
		}
		switch a.OpcionTributaria {
		case pe.IntangibleUnico:
			a.TasaTributaria = 10000
		case pe.IntangibleLineal:
			if a.TasaTributaria < pe.TasaMinimaIntangible || a.TasaTributaria > 10000 {
				errs = append(errs, "la amortización tributaria lineal del intangible es de hasta 10 años: tasa entre 10 % y 100 %")
			}
		default:
			errs = append(errs, "elija el tratamiento tributario del intangible: 100 % en un ejercicio o lineal hasta en 10 años")
		}
	default:
		a.OpcionTributaria = ""
		errs = append(errs, validarTasa(a.Naturaleza, a.ClaseTributaria, a.TasaTributaria)...)
	}
	return errs
}

// cambiaValores tells whether an edit touches what the computed
// depreciation rests on.
func cambiaValores(prev, a Activo) bool {
	return prev.CategoriaID != a.CategoriaID || prev.CtaActivo != a.CtaActivo || prev.CtaDepreciacion != a.CtaDepreciacion ||
		prev.CtaGasto != a.CtaGasto || !prev.FechaAdquisicion.Equal(a.FechaAdquisicion) || !prev.FechaInicioUso.Equal(a.FechaInicioUso) ||
		prev.Costo != a.Costo || prev.ValorResidual != a.ValorResidual || prev.VidaIndefinida != a.VidaIndefinida ||
		prev.VidaUtilMeses != a.VidaUtilMeses || prev.TasaTributaria != a.TasaTributaria || prev.OpcionTributaria != a.OpcionTributaria ||
		prev.DepInicialNIIF != a.DepInicialNIIF || prev.DepInicialTrib != a.DepInicialTrib
}

func duplicado(err error, codigo string) error {
	if err != nil && strings.Contains(err.Error(), "activos_empresa_id_codigo_key") {
		return contab.ValidationError{fmt.Sprintf("ya existe el activo %s", codigo)}
	}
	return err
}

// Eliminar deletes an asset registered by mistake: one without computed
// depreciation or disposal.
func (s *Service) Eliminar(ctx context.Context, empresa int, id int64) error {
	a, err := s.Activo(ctx, empresa, id)
	if err != nil {
		return err
	}
	if a.Calculado || a.Baja != nil {
		return contab.ValidationError{"el activo tiene depreciación calculada o una baja; no se puede eliminar"}
	}
	_, err = s.pool.Exec(ctx, `DELETE FROM activos WHERE id=$1 AND empresa_id=$2`, id, empresa)
	return err
}

// BuscarComprobante resolves "subdiario-número" of the year to a voucher id.
func (s *Service) BuscarComprobante(ctx context.Context, empresa, anio int, ref string) (int64, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return 0, nil
	}
	sub, num, ok := strings.Cut(ref, "-")
	if !ok {
		return 0, contab.ValidationError{"indique el asiento de adquisición como subdiario-número, por ejemplo 21-030001"}
	}
	var id int64
	err := s.pool.QueryRow(ctx, `SELECT id FROM comprobantes WHERE empresa_id=$1 AND anio=$2 AND subdiario=$3 AND numero=$4`,
		empresa, anio, strings.TrimSpace(sub), strings.TrimSpace(num)).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, contab.ValidationError{fmt.Sprintf("no existe el asiento %s en %d", ref, anio)}
	}
	return id, err
}

func nullID(id int64) any {
	if id == 0 {
		return nil
	}
	return id
}

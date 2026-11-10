// Package planilla keeps a company's workers and the labour legislation
// their payroll follows. The legislation (parametric tables, legal values,
// pension fund rates, regimes and holidays) is common to every company of
// a country and maintained from the platform console; each company sets
// its regime and account map (PCGE) and registers its workers, whose
// changes are reported to the T-Registro.
package planilla

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"contabb/internal/contab"
	"contabb/internal/money"
	"contabb/internal/secreto"
)

type Service struct {
	pool   *pgxpool.Pool
	contab *contab.Service
	caja   *secreto.Caja
}

// New returns the service; c posts the payroll's vouchers, and without
// caja bank account numbers cannot be stored.
func New(pool *pgxpool.Pool, c *contab.Service, caja *secreto.Caja) *Service {
	return &Service{pool: pool, contab: c, caja: caja}
}

// CajaLista tells whether bank accounts can be stored (master key set).
func (s *Service) CajaLista() bool { return s.caja != nil }

// Names of the SUNAT parametric tables (laboral_tablas.tabla).
const (
	TablaTipoDocumento      = "tipo_documento"
	TablaNacionalidad       = "nacionalidad"
	TablaVia                = "via"
	TablaZona               = "zona"
	TablaTipoTrabajador     = "tipo_trabajador"
	TablaSituacionEducativa = "situacion_educativa"
	TablaRegimenPensionario = "regimen_pensionario"
	TablaTipoContrato       = "tipo_contrato"
	TablaPeriodicidad       = "periodicidad"
	TablaEPS                = "eps"
	TablaTipoPago           = "tipo_pago"
	TablaMotivoBaja         = "motivo_baja"
	TablaVinculoFamiliar    = "vinculo_familiar"
	TablaMotivoBajaDH       = "motivo_baja_dh"
	TablaCategoria          = "categoria_ocupacional"
	TablaConvenio           = "convenio"
	TablaPaisEmisor         = "pais_emisor"
	TablaAcreditaVinculo    = "acredita_vinculo"
	TablaOcupacion          = "ocupacion"
	TablaRegimenSalud       = "regimen_salud"
	TablaRegimenLaboral     = "regimen_laboral"
	TablaSituacionEspecial  = "situacion_especial"
	TablaEntidadFinanciera  = "entidad_financiera"
	TablaConcepto           = "concepto"
	TablaSuspension         = "suspension"
	TablaSituacion          = "situacion"
)

// Opcion is a row of a parametric table.
type Opcion struct {
	Clave, Descripcion, Abreviada string
	Activo                        bool
	Extra                         map[string]any
}

// Tabla returns a parametric table in code order; con inactive rows only
// when todos is set.
func (s *Service) Tabla(ctx context.Context, pais, tabla string, todos bool) ([]Opcion, error) {
	rows, err := s.pool.Query(ctx, `SELECT clave, descripcion, abreviada, activo, extra FROM laboral_tablas
		WHERE pais=$1 AND tabla=$2 AND (activo OR $3) ORDER BY clave`, pais, tabla, todos)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Opcion, error) {
		var o Opcion
		err := r.Scan(&o.Clave, &o.Descripcion, &o.Abreviada, &o.Activo, &o.Extra)
		return o, err
	})
}

// Opcion looks up one code; ok is false when it does not exist or is no
// longer active.
func (s *Service) Opcion(ctx context.Context, pais, tabla, clave string) (o Opcion, ok bool, err error) {
	err = s.pool.QueryRow(ctx, `SELECT clave, descripcion, abreviada, activo, extra FROM laboral_tablas WHERE pais=$1 AND tabla=$2 AND clave=$3`,
		pais, tabla, clave).Scan(&o.Clave, &o.Descripcion, &o.Abreviada, &o.Activo, &o.Extra)
	if errors.Is(err, pgx.ErrNoRows) {
		return o, false, nil
	}
	return o, err == nil && o.Activo, err
}

// BuscarOcupaciones searches the occupations by code or name.
func (s *Service) BuscarOcupaciones(ctx context.Context, pais, q string) ([]Opcion, error) {
	q = strings.ToUpper(strings.TrimSpace(q))
	rows, err := s.pool.Query(ctx, `SELECT clave, descripcion, abreviada, activo, extra FROM laboral_tablas
		WHERE pais=$1 AND tabla=$2 AND activo AND (clave LIKE $3 || '%' OR descripcion LIKE '%' || $3 || '%') ORDER BY clave LIMIT 30`,
		pais, TablaOcupacion, q)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Opcion, error) {
		var o Opcion
		err := r.Scan(&o.Clave, &o.Descripcion, &o.Abreviada, &o.Activo, &o.Extra)
		return o, err
	})
}

// Config holds a company's regime, workplace, voucher book and account map.
type Config struct {
	Regimen                                     string
	Periodicidad                                string
	Establecimiento                             string
	Subdiario                                   string
	CtaRemuneraciones                           string
	CtaGratificaciones                          string
	CtaVacaciones                               string
	CtaEssalud                                  string
	CtaCTS                                      string
	CtaRemPagar                                 string
	CtaGratiPagar                               string
	CtaVacPagar                                 string
	CtaCTSPagar                                 string
	CtaEssaludPagar                             string
	CtaONPPagar                                 string
	CtaAFPPagar                                 string
	CtaQuintaPagar                              string
	CtaAdelantos                                string
	CtaOtrosDesc                                string
	CtaSubsidios                                string
	CtaIndemnizacion                            string
	CtaSCTR                                     string
	CtaVidaLey                                  string
	CtaSenati                                   string
	CtaSCTRPagar                                string
	CtaSegurosPagar                             string
	CtaSenatiPagar                              string
	SCTRSaludTasa, SCTRPensionTasa, VidaLeyTasa money.Rate // % of the pay, set by the company's policies
	Senati                                      bool
	Guardada                                    bool // false while the company has not saved its settings
}

// CampoCuenta describes one account of the map.
type CampoCuenta struct {
	Campo, Nombre, Prefijo, Sugerida string
	Valor                            *string
}

// Cuentas lists the account map in form order: expenses (62) and the
// liabilities they settle against (40, 41).
func (c *Config) Cuentas() []CampoCuenta {
	return []CampoCuenta{
		{"cta_remuneraciones", "Remuneraciones", "621", "6211", &c.CtaRemuneraciones},
		{"cta_gratificaciones", "Gratificaciones", "621", "6214", &c.CtaGratificaciones},
		{"cta_vacaciones", "Vacaciones", "621", "6215", &c.CtaVacaciones},
		{"cta_essalud", "EsSalud a cargo del empleador", "627", "6271", &c.CtaEssalud},
		{"cta_cts", "Compensación por tiempo de servicios", "629", "6291", &c.CtaCTS},
		{"cta_rem_pagar", "Remuneraciones por pagar", "411", "4111", &c.CtaRemPagar},
		{"cta_grati_pagar", "Gratificaciones por pagar", "411", "4114", &c.CtaGratiPagar},
		{"cta_vac_pagar", "Vacaciones por pagar", "411", "4115", &c.CtaVacPagar},
		{"cta_cts_pagar", "CTS por pagar", "415", "4151", &c.CtaCTSPagar},
		{"cta_essalud_pagar", "EsSalud por pagar", "403", "4031", &c.CtaEssaludPagar},
		{"cta_onp_pagar", "ONP por pagar", "403", "4032", &c.CtaONPPagar},
		{"cta_afp_pagar", "AFP por pagar", "407", "407", &c.CtaAFPPagar},
		{"cta_quinta_pagar", "Renta de quinta categoría por pagar", "4017", "40173", &c.CtaQuintaPagar},
		{"cta_indemnizacion", "Indemnización por despido", "623", "6231", &c.CtaIndemnizacion},
		{"cta_adelantos", "Adelantos de remuneraciones", "14", "141", &c.CtaAdelantos},
		{"cta_otros_desc", "Otros descuentos (judiciales, sindicales)", "4", "469", &c.CtaOtrosDesc},
		{"cta_subsidios", "Subsidios por cobrar a EsSalud", "16", "168", &c.CtaSubsidios},
		{"cta_sctr", "SCTR", "627", "6273", &c.CtaSCTR},
		{"cta_vida_ley", "Seguro Vida Ley", "627", "6274", &c.CtaVidaLey},
		{"cta_senati", "Contribución al SENATI", "627", "6277", &c.CtaSenati},
		{"cta_sctr_pagar", "SCTR por pagar", "4", "403102", &c.CtaSCTRPagar},
		{"cta_seguros_pagar", "Seguro Vida Ley por pagar", "4", "469", &c.CtaSegurosPagar},
		{"cta_senati_pagar", "SENATI por pagar", "403", "4033", &c.CtaSenatiPagar},
	}
}

// Config returns the company's settings; before they are saved, it
// suggests the first account of the plan under each PCGE code.
func (s *Service) Config(ctx context.Context, empresa int) (Config, error) {
	c := Config{Regimen: "01", Periodicidad: "1", Establecimiento: "0000"}
	err := s.pool.QueryRow(ctx, `SELECT regimen, periodicidad, establecimiento, subdiario, cta_remuneraciones, cta_gratificaciones,
			cta_vacaciones, cta_essalud, cta_cts, cta_rem_pagar, cta_grati_pagar, cta_vac_pagar, cta_cts_pagar, cta_essalud_pagar,
			cta_onp_pagar, cta_afp_pagar, cta_quinta_pagar, cta_adelantos, cta_otros_desc, cta_subsidios, cta_indemnizacion, cta_sctr, cta_vida_ley,
			cta_senati, cta_sctr_pagar, cta_seguros_pagar, cta_senati_pagar, sctr_salud_tasa, sctr_pension_tasa, vida_ley_tasa, senati
		FROM planilla_config WHERE empresa_id=$1`, empresa).Scan(&c.Regimen, &c.Periodicidad, &c.Establecimiento, &c.Subdiario,
		&c.CtaRemuneraciones, &c.CtaGratificaciones, &c.CtaVacaciones, &c.CtaEssalud, &c.CtaCTS, &c.CtaRemPagar, &c.CtaGratiPagar,
		&c.CtaVacPagar, &c.CtaCTSPagar, &c.CtaEssaludPagar, &c.CtaONPPagar, &c.CtaAFPPagar, &c.CtaQuintaPagar, &c.CtaAdelantos, &c.CtaOtrosDesc,
		&c.CtaSubsidios, &c.CtaIndemnizacion, &c.CtaSCTR, &c.CtaVidaLey, &c.CtaSenati, &c.CtaSCTRPagar, &c.CtaSegurosPagar,
		&c.CtaSenatiPagar, &c.SCTRSaludTasa, &c.SCTRPensionTasa, &c.VidaLeyTasa, &c.Senati)
	if err == nil {
		c.Guardada = true
		return c, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return c, err
	}
	for _, x := range c.Cuentas() {
		err := s.pool.QueryRow(ctx, `SELECT codigo FROM cuentas WHERE empresa_id=$1 AND imputable AND activo AND codigo LIKE $2 || '%'
			ORDER BY codigo LIMIT 1`, empresa, x.Sugerida).Scan(x.Valor)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return c, err
		}
	}
	return c, nil
}

var reEstablecimiento = regexp.MustCompile(`^[0-9]{4}$`)

// GuardarConfig validates the regime against the legislation of pais and
// the accounts against the plan and the PCGE elements they belong to.
func (s *Service) GuardarConfig(ctx context.Context, empresa int, pais string, c Config) error {
	c.Subdiario = strings.TrimSpace(c.Subdiario)
	c.Establecimiento = strings.TrimSpace(c.Establecimiento)
	var errs contab.ValidationError
	var activo bool
	err := s.pool.QueryRow(ctx, `SELECT activo FROM laboral_regimenes WHERE pais=$1 AND codigo=$2`, pais, c.Regimen).Scan(&activo)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && !activo {
		errs = append(errs, "elija un régimen laboral de la lista")
	} else if err != nil {
		return err
	}
	if _, ok, err := s.Opcion(ctx, pais, TablaPeriodicidad, c.Periodicidad); err != nil {
		return err
	} else if !ok {
		errs = append(errs, "elija la periodicidad de la planilla")
	}
	for _, x := range []money.Rate{c.SCTRSaludTasa, c.SCTRPensionTasa, c.VidaLeyTasa} {
		if x < 0 || x > 10_000_000 {
			errs = append(errs, "las tasas de SCTR y Vida Ley van de 0 % a 10 %")
			break
		}
	}
	if !reEstablecimiento.MatchString(c.Establecimiento) {
		errs = append(errs, "el código de establecimiento tiene 4 dígitos (0000 es el domicilio fiscal)")
	}
	if c.Subdiario != "" {
		var ok bool
		if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM tablas_generales WHERE empresa_id=$1 AND tabla=$2 AND clave=$3)`,
			empresa, contab.TablaSubdiarios, c.Subdiario).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			errs = append(errs, fmt.Sprintf("el subdiario %s no existe", c.Subdiario))
		}
	}
	for _, x := range c.Cuentas() {
		*x.Valor = strings.TrimSpace(*x.Valor)
		if *x.Valor == "" {
			continue
		}
		if !strings.HasPrefix(*x.Valor, x.Prefijo) {
			errs = append(errs, fmt.Sprintf("la cuenta de %s debe ser de la %s", strings.ToLower(x.Nombre), x.Prefijo))
			continue
		}
		errs = append(errs, s.cuentaImputable(ctx, empresa, *x.Valor)...)
	}
	if len(errs) > 0 {
		return errs
	}
	_, err = s.pool.Exec(ctx, `INSERT INTO planilla_config (empresa_id, regimen, periodicidad, establecimiento, subdiario,
			cta_remuneraciones, cta_gratificaciones, cta_vacaciones, cta_essalud, cta_cts, cta_rem_pagar, cta_grati_pagar, cta_vac_pagar,
			cta_cts_pagar, cta_essalud_pagar, cta_onp_pagar, cta_afp_pagar, cta_quinta_pagar, cta_adelantos, cta_otros_desc, cta_subsidios,
			cta_indemnizacion, cta_sctr, cta_vida_ley, cta_senati, cta_sctr_pagar, cta_seguros_pagar, cta_senati_pagar, sctr_salud_tasa,
			sctr_pension_tasa, vida_ley_tasa, senati)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,$26,$27,$28,$29,$30,$31,$32)
		ON CONFLICT (empresa_id) DO UPDATE SET regimen=EXCLUDED.regimen, periodicidad=EXCLUDED.periodicidad,
			establecimiento=EXCLUDED.establecimiento, subdiario=EXCLUDED.subdiario, cta_remuneraciones=EXCLUDED.cta_remuneraciones,
			cta_gratificaciones=EXCLUDED.cta_gratificaciones, cta_vacaciones=EXCLUDED.cta_vacaciones, cta_essalud=EXCLUDED.cta_essalud,
			cta_cts=EXCLUDED.cta_cts, cta_rem_pagar=EXCLUDED.cta_rem_pagar, cta_grati_pagar=EXCLUDED.cta_grati_pagar,
			cta_vac_pagar=EXCLUDED.cta_vac_pagar, cta_cts_pagar=EXCLUDED.cta_cts_pagar, cta_essalud_pagar=EXCLUDED.cta_essalud_pagar,
			cta_onp_pagar=EXCLUDED.cta_onp_pagar, cta_afp_pagar=EXCLUDED.cta_afp_pagar, cta_quinta_pagar=EXCLUDED.cta_quinta_pagar,
			cta_adelantos=EXCLUDED.cta_adelantos, cta_otros_desc=EXCLUDED.cta_otros_desc, cta_subsidios=EXCLUDED.cta_subsidios,
			cta_indemnizacion=EXCLUDED.cta_indemnizacion, cta_sctr=EXCLUDED.cta_sctr, cta_vida_ley=EXCLUDED.cta_vida_ley,
			cta_senati=EXCLUDED.cta_senati, cta_sctr_pagar=EXCLUDED.cta_sctr_pagar, cta_seguros_pagar=EXCLUDED.cta_seguros_pagar,
			cta_senati_pagar=EXCLUDED.cta_senati_pagar, sctr_salud_tasa=EXCLUDED.sctr_salud_tasa, sctr_pension_tasa=EXCLUDED.sctr_pension_tasa,
			vida_ley_tasa=EXCLUDED.vida_ley_tasa, senati=EXCLUDED.senati, modificado=now()`,
		empresa, c.Regimen, c.Periodicidad, c.Establecimiento, c.Subdiario, c.CtaRemuneraciones, c.CtaGratificaciones, c.CtaVacaciones,
		c.CtaEssalud, c.CtaCTS, c.CtaRemPagar, c.CtaGratiPagar, c.CtaVacPagar, c.CtaCTSPagar, c.CtaEssaludPagar, c.CtaONPPagar,
		c.CtaAFPPagar, c.CtaQuintaPagar, c.CtaAdelantos, c.CtaOtrosDesc, c.CtaSubsidios, c.CtaIndemnizacion, c.CtaSCTR, c.CtaVidaLey,
		c.CtaSenati, c.CtaSCTRPagar, c.CtaSegurosPagar, c.CtaSenatiPagar, c.SCTRSaludTasa, c.SCTRPensionTasa, c.VidaLeyTasa, c.Senati)
	return err
}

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

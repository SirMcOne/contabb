package planilla

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"contabb/internal/contab"
	"contabb/internal/money"
)

// TipoAnexo is the annex type of workers in the chart of accounts.
const TipoAnexo = "T"

// Kinds of T-Registro period (structure 11).
const (
	PeriodoVinculo   = "1"
	PeriodoTipo      = "2"
	PeriodoSalud     = "3"
	PeriodoPension   = "4"
	PeriodoSCTRSalud = "5"
	pagoDeposito     = "2" // table 16: deposit to an account
	saludConEPS1     = "01"
	saludConEPS2     = "03"
	saludSIS         = "21"
	regimenMicro     = "16"
	contratoParcial  = "02"
	periodicidadMes  = "1"
)

var nombresPeriodo = map[string]string{PeriodoVinculo: "Vínculo laboral", PeriodoTipo: "Tipo de trabajador", PeriodoSalud: "Régimen de salud",
	PeriodoPension: "Régimen pensionario", PeriodoSCTRSalud: "SCTR salud"}

// NombrePeriodo is a kind of period in words.
func NombrePeriodo(tipo string) string { return nombresPeriodo[tipo] }

// Trabajador is a worker as the T-Registro describes them. Cuenta and
// CuentaCTS travel in clear only when typed; stored, they are sealed and
// CuentaFin / CuentaCTSFin keep their last digits.
type Trabajador struct {
	ID                                                    int64
	TipoDoc, NumeroDoc, PaisEmisor                        string
	FechaNac                                              time.Time
	ApPaterno, ApMaterno, Nombres, Sexo, Nacionalidad     string
	Telefono, Correo                                      string
	ViaTipo, ViaNombre, ViaNumero, Departamento, Interior string
	Manzana, Lote, Kilometro, Block, Etapa                string
	ZonaTipo, ZonaNombre, Referencia, Ubigeo              string
	FechaIngreso, FechaCese                               time.Time
	MotivoCese                                            string
	RegimenLaboral, TipoTrabajador, Categoria, Ocupacion  string
	Cargo, SituacionEducativa, TipoContrato               string
	ContratoFin                                           time.Time
	JornadaMaxima, JornadaAtipica, HorarioNocturno        bool
	SituacionEspecial                                     string
	Discapacidad, Sindicalizado, QuintaExonerada          bool
	Convenio, Periodicidad                                string
	Remuneracion                                          money.Amount
	AsignacionFamiliar                                    bool
	VacacionesPrevias                                     int // days taken before contabb
	CentroCosto                                           string
	RegimenPensionario, CUSPP, ComisionAFP                string
	RegimenSalud, EPS, SCTRSalud, SCTRPension             string
	TipoPago, Banco, Cuenta, CuentaFin                    string
	BancoCTS, CuentaCTS, CuentaCTSFin                     string
	Anexo                                                 string
	TregInformado, Modificado                             time.Time
	cuentaSellada, ctsSellada                             []byte
}

// NombreCompleto is "PATERNO MATERNO, NOMBRES".
func (t Trabajador) NombreCompleto() string {
	ap := strings.TrimSpace(t.ApPaterno + " " + t.ApMaterno)
	if ap == "" {
		return t.Nombres
	}
	return ap + ", " + t.Nombres
}

func (t Trabajador) Activo() bool { return t.FechaCese.IsZero() }

// PendienteTRegistro tells whether the worker has changes not yet uploaded.
func (t Trabajador) PendienteTRegistro() bool {
	return t.TregInformado.IsZero() || t.Modificado.After(t.TregInformado)
}

// EsAFP tells whether the pension regime is a private fund (SPP).
func EsAFP(regimen string) bool { return regimen >= "21" && regimen <= "25" }

// Worker types the T-Registro asks no occupational category for (table 24 note).
var sinCategoria = []string{"19", "20", "21", "23", "66", "71", "88", "89", "90", "91", "98"}

// Occupation columns of table 30 by worker type.
var columnaOcupacion = map[string]string{"19": "ejecutivo", "20": "obrero", "21": "empleado"}

// DocsTrabajador are the identity documents a worker may hold (structure 5, field 1).
var DocsTrabajador = []string{"01", "04", "07", "09", "22", "23", "24", "26"}

const columnasTrabajador = `id, tipo_doc, numero_doc, pais_emisor, fecha_nac, ap_paterno, ap_materno, nombres, sexo, nacionalidad, telefono, correo,
	via_tipo, via_nombre, via_numero, departamento, interior, manzana, lote, kilometro, block, etapa, zona_tipo, zona_nombre, referencia, ubigeo,
	fecha_ingreso, fecha_cese, motivo_cese, regimen_laboral, tipo_trabajador, categoria, ocupacion, cargo, situacion_educativa, tipo_contrato,
	contrato_fin, jornada_maxima, jornada_atipica, horario_nocturno, situacion_especial, discapacidad, sindicalizado, quinta_exonerada,
	convenio, periodicidad, remuneracion, asignacion_familiar, centro_costo, regimen_pensionario, cuspp, comision_afp, regimen_salud, eps,
	sctr_salud, sctr_pension, tipo_pago, banco, cuenta, cuenta_fin, banco_cts, cuenta_cts, cuenta_cts_fin, anexo, treg_informado, modificado, vacaciones_previas`

func scanTrabajador(r pgx.Row) (Trabajador, error) {
	var t Trabajador
	var cese, fin, informado *time.Time
	err := r.Scan(&t.ID, &t.TipoDoc, &t.NumeroDoc, &t.PaisEmisor, &t.FechaNac, &t.ApPaterno, &t.ApMaterno, &t.Nombres, &t.Sexo, &t.Nacionalidad,
		&t.Telefono, &t.Correo, &t.ViaTipo, &t.ViaNombre, &t.ViaNumero, &t.Departamento, &t.Interior, &t.Manzana, &t.Lote, &t.Kilometro,
		&t.Block, &t.Etapa, &t.ZonaTipo, &t.ZonaNombre, &t.Referencia, &t.Ubigeo, &t.FechaIngreso, &cese, &t.MotivoCese, &t.RegimenLaboral,
		&t.TipoTrabajador, &t.Categoria, &t.Ocupacion, &t.Cargo, &t.SituacionEducativa, &t.TipoContrato, &fin, &t.JornadaMaxima,
		&t.JornadaAtipica, &t.HorarioNocturno, &t.SituacionEspecial, &t.Discapacidad, &t.Sindicalizado, &t.QuintaExonerada, &t.Convenio,
		&t.Periodicidad, &t.Remuneracion, &t.AsignacionFamiliar, &t.CentroCosto, &t.RegimenPensionario, &t.CUSPP, &t.ComisionAFP,
		&t.RegimenSalud, &t.EPS, &t.SCTRSalud, &t.SCTRPension, &t.TipoPago, &t.Banco, &t.cuentaSellada, &t.CuentaFin, &t.BancoCTS,
		&t.ctsSellada, &t.CuentaCTSFin, &t.Anexo, &informado, &t.Modificado, &t.VacacionesPrevias)
	if cese != nil {
		t.FechaCese = *cese
	}
	if fin != nil {
		t.ContratoFin = *fin
	}
	if informado != nil {
		t.TregInformado = *informado
	}
	return t, err
}

// Filtro selects workers: Estado is "activos" (default), "cesados" or
// "todos"; Texto matches the document or the name.
type Filtro struct{ Estado, Texto string }

func (s *Service) Trabajadores(ctx context.Context, empresa int, f Filtro) ([]Trabajador, error) {
	texto := strings.ToUpper(strings.TrimSpace(f.Texto))
	rows, err := s.pool.Query(ctx, `SELECT `+columnasTrabajador+` FROM trabajadores
		WHERE empresa_id=$1 AND ($2 = 'todos' OR ($2 = 'cesados') = (fecha_cese IS NOT NULL))
			AND ($3 = '' OR numero_doc LIKE $3 || '%' OR (ap_paterno || ' ' || ap_materno || ' ' || nombres) LIKE '%' || $3 || '%')
		ORDER BY ap_paterno, ap_materno, nombres`, empresa, f.Estado, texto)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Trabajador, error) { return scanTrabajador(r) })
}

var ErrNoEncontrado = errors.New("trabajador no encontrado")

func (s *Service) Trabajador(ctx context.Context, empresa int, id int64) (Trabajador, error) {
	t, err := scanTrabajador(s.pool.QueryRow(ctx, `SELECT `+columnasTrabajador+` FROM trabajadores WHERE empresa_id=$1 AND id=$2`, empresa, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return t, ErrNoEncontrado
	}
	return t, err
}

// Cuentas opens the sealed bank accounts of a worker.
func (s *Service) Cuentas(t Trabajador) (sueldo, cts string, err error) {
	abrir := func(b []byte) (string, error) {
		if len(b) == 0 {
			return "", nil
		}
		if s.caja == nil {
			return "", errors.New("el servidor no tiene la clave maestra para leer las cuentas bancarias")
		}
		p, err := s.caja.Descifrar(b, "planilla:cuenta")
		return string(p), err
	}
	if sueldo, err = abrir(t.cuentaSellada); err != nil {
		return
	}
	cts, err = abrir(t.ctsSellada)
	return
}

var (
	reDNI    = regexp.MustCompile(`^[0-9]{8}$`)
	reDocExt = regexp.MustCompile(`^[A-Z0-9]{4,15}$`)
	reCelu   = regexp.MustCompile(`^9[0-9]{8}$`)
	reCuenta = regexp.MustCompile(`^[0-9]{6,20}$`)
	reCUSPP  = regexp.MustCompile(`^[A-Z0-9]{12}$`)
	reUbigeo = regexp.MustCompile(`^[0-9]{6}$`)
)

func limpiar(p ...*string) {
	for _, x := range p {
		*x = strings.ToUpper(strings.Join(strings.Fields(*x), " "))
	}
}

// GuardarTrabajador validates the worker against the parametric tables and
// the legislation of pais, then stores it with its annex and keeps the
// T-Registro periods in step: a change of worker type, health, pension or
// SCTR regime closes the open period the day before cambio and opens one
// from cambio (zero means the hiring date for a new worker, today for an
// existing one). The identity document cannot change once saved.
func (s *Service) GuardarTrabajador(ctx context.Context, empresa int, pais string, t *Trabajador, cambio time.Time) error {
	limpiar(&t.TipoDoc, &t.NumeroDoc, &t.PaisEmisor, &t.ApPaterno, &t.ApMaterno, &t.Nombres, &t.ViaNombre, &t.ViaNumero, &t.Departamento,
		&t.Interior, &t.Manzana, &t.Lote, &t.Kilometro, &t.Block, &t.Etapa, &t.ZonaNombre, &t.Referencia, &t.Cargo, &t.CUSPP, &t.CentroCosto)
	t.Correo = strings.ToLower(strings.TrimSpace(t.Correo))
	t.Telefono = strings.TrimSpace(t.Telefono)
	t.Cuenta = strings.TrimSpace(t.Cuenta)
	t.CuentaCTS = strings.TrimSpace(t.CuentaCTS)

	var anterior Trabajador
	if t.ID != 0 {
		var err error
		if anterior, err = s.Trabajador(ctx, empresa, t.ID); err != nil {
			return err
		}
		t.TipoDoc, t.NumeroDoc, t.FechaCese, t.MotivoCese = anterior.TipoDoc, anterior.NumeroDoc, anterior.FechaCese, anterior.MotivoCese
	}
	errs, err := s.validar(ctx, empresa, pais, t, anterior)
	if err != nil {
		return err
	}
	if t.ID != 0 && cambio.IsZero() {
		cambio = hoy()
	}
	if t.ID == 0 || cambio.Before(t.FechaIngreso) {
		cambio = t.FechaIngreso
	}
	if len(errs) > 0 {
		return errs
	}

	sellar := func(plano string, actual []byte) ([]byte, error) {
		if plano == "" {
			return actual, nil
		}
		return s.caja.Cifrar([]byte(plano), "planilla:cuenta")
	}
	cuenta, err := sellar(t.Cuenta, anterior.cuentaSellada)
	if err != nil {
		return err
	}
	cts, err := sellar(t.CuentaCTS, anterior.ctsSellada)
	if err != nil {
		return err
	}
	if t.Cuenta != "" {
		t.CuentaFin = t.Cuenta[len(t.Cuenta)-4:]
	} else {
		t.CuentaFin = anterior.CuentaFin
	}
	if t.CuentaCTS != "" {
		t.CuentaCTSFin = t.CuentaCTS[len(t.CuentaCTS)-4:]
	} else {
		t.CuentaCTSFin = anterior.CuentaCTSFin
	}
	if t.TipoPago != pagoDeposito {
		t.Banco, cuenta, t.CuentaFin = "", nil, ""
	}
	if t.BancoCTS == "" {
		cts, t.CuentaCTSFin = nil, ""
	}
	t.Anexo = t.NumeroDoc

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	args := []any{empresa, t.TipoDoc, t.NumeroDoc, t.PaisEmisor, t.FechaNac, t.ApPaterno, t.ApMaterno, t.Nombres, t.Sexo, t.Nacionalidad,
		t.Telefono, t.Correo, t.ViaTipo, t.ViaNombre, t.ViaNumero, t.Departamento, t.Interior, t.Manzana, t.Lote, t.Kilometro, t.Block,
		t.Etapa, t.ZonaTipo, t.ZonaNombre, t.Referencia, t.Ubigeo, t.FechaIngreso, t.RegimenLaboral, t.TipoTrabajador, t.Categoria,
		t.Ocupacion, t.Cargo, t.SituacionEducativa, t.TipoContrato, fechaNula(t.ContratoFin), t.JornadaMaxima, t.JornadaAtipica,
		t.HorarioNocturno, t.SituacionEspecial, t.Discapacidad, t.Sindicalizado, t.QuintaExonerada, t.Convenio, t.Periodicidad,
		t.Remuneracion, t.AsignacionFamiliar, t.CentroCosto, t.RegimenPensionario, t.CUSPP, t.ComisionAFP, t.RegimenSalud, t.EPS,
		t.SCTRSalud, t.SCTRPension, t.TipoPago, t.Banco, cuenta, t.CuentaFin, t.BancoCTS, cts, t.CuentaCTSFin, t.Anexo, t.VacacionesPrevias}
	if t.ID == 0 {
		err = tx.QueryRow(ctx, `INSERT INTO trabajadores (empresa_id, tipo_doc, numero_doc, pais_emisor, fecha_nac, ap_paterno, ap_materno,
				nombres, sexo, nacionalidad, telefono, correo, via_tipo, via_nombre, via_numero, departamento, interior, manzana, lote,
				kilometro, block, etapa, zona_tipo, zona_nombre, referencia, ubigeo, fecha_ingreso, regimen_laboral, tipo_trabajador,
				categoria, ocupacion, cargo, situacion_educativa, tipo_contrato, contrato_fin, jornada_maxima, jornada_atipica,
				horario_nocturno, situacion_especial, discapacidad, sindicalizado, quinta_exonerada, convenio, periodicidad, remuneracion,
				asignacion_familiar, centro_costo, regimen_pensionario, cuspp, comision_afp, regimen_salud, eps, sctr_salud, sctr_pension,
				tipo_pago, banco, cuenta, cuenta_fin, banco_cts, cuenta_cts, cuenta_cts_fin, anexo, vacaciones_previas)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,$26,$27,$28,$29,$30,$31,
				$32,$33,$34,$35,$36,$37,$38,$39,$40,$41,$42,$43,$44,$45,$46,$47,$48,$49,$50,$51,$52,$53,$54,$55,$56,$57,$58,$59,$60,$61,$62,$63)
			RETURNING id`, args...).Scan(&t.ID)
		if err != nil && strings.Contains(err.Error(), "duplicate key") {
			return contab.ValidationError{fmt.Sprintf("ya existe un trabajador con el documento %s", t.NumeroDoc)}
		}
	} else {
		_, err = tx.Exec(ctx, `UPDATE trabajadores SET tipo_doc=$2, numero_doc=$3, pais_emisor=$4, fecha_nac=$5, ap_paterno=$6, ap_materno=$7, nombres=$8, sexo=$9,
				nacionalidad=$10, telefono=$11, correo=$12, via_tipo=$13, via_nombre=$14, via_numero=$15, departamento=$16, interior=$17,
				manzana=$18, lote=$19, kilometro=$20, block=$21, etapa=$22, zona_tipo=$23, zona_nombre=$24, referencia=$25, ubigeo=$26,
				fecha_ingreso=$27, regimen_laboral=$28, tipo_trabajador=$29, categoria=$30, ocupacion=$31, cargo=$32,
				situacion_educativa=$33, tipo_contrato=$34, contrato_fin=$35, jornada_maxima=$36, jornada_atipica=$37,
				horario_nocturno=$38, situacion_especial=$39, discapacidad=$40, sindicalizado=$41, quinta_exonerada=$42, convenio=$43,
				periodicidad=$44, remuneracion=$45, asignacion_familiar=$46, centro_costo=$47, regimen_pensionario=$48, cuspp=$49,
				comision_afp=$50, regimen_salud=$51, eps=$52, sctr_salud=$53, sctr_pension=$54, tipo_pago=$55, banco=$56, cuenta=$57,
				cuenta_fin=$58, banco_cts=$59, cuenta_cts=$60, cuenta_cts_fin=$61, anexo=$62, vacaciones_previas=$63, modificado=now()
			WHERE empresa_id=$1 AND id=$64`, append(args, t.ID)...)
	}
	if err != nil {
		return err
	}
	if err := s.guardarAnexo(ctx, tx, empresa, *t); err != nil {
		return err
	}
	if err := sincronizarPeriodos(ctx, tx, empresa, *t, cambio); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func hoy() time.Time {
	n := time.Now()
	return time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, time.UTC)
}

func fechaNula(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

// validar checks a worker; database failures come back as the error.
func (s *Service) validar(ctx context.Context, empresa int, pais string, t *Trabajador, anterior Trabajador) (contab.ValidationError, error) {
	var errs contab.ValidationError
	var fallo error
	tabla := func(nombre, clave, msg string) bool {
		if fallo != nil {
			return false
		}
		_, ok, err := s.Opcion(ctx, pais, nombre, clave)
		if err != nil {
			fallo = err
		}
		if !ok && err == nil {
			errs = append(errs, msg)
		}
		return ok
	}
	add := func(msg string) { errs = append(errs, msg) }

	// identity
	switch {
	case !slices.Contains(DocsTrabajador, t.TipoDoc):
		add("elija el tipo de documento de identidad")
	case t.TipoDoc == "01" && !reDNI.MatchString(t.NumeroDoc):
		add("el DNI tiene 8 dígitos")
	case t.TipoDoc != "01" && !reDocExt.MatchString(t.NumeroDoc):
		add("el número de documento tiene de 4 a 15 letras o dígitos")
	}
	if t.TipoDoc == "07" || t.TipoDoc == "24" {
		tabla(TablaPaisEmisor, t.PaisEmisor, "indique el país que emitió el documento")
	} else {
		t.PaisEmisor = ""
	}
	if t.Nombres == "" || t.ApPaterno == "" && t.ApMaterno == "" {
		add("indique los nombres y al menos un apellido")
	}
	if t.Sexo != "1" && t.Sexo != "2" {
		add("indique el sexo")
	}
	switch {
	case t.FechaNac.IsZero():
		add("indique la fecha de nacimiento")
	case !t.FechaIngreso.IsZero() && t.FechaNac.AddDate(14, 0, 0).After(t.FechaIngreso):
		add("el trabajador debe tener al menos 14 años al ingresar")
	}
	tabla(TablaNacionalidad, t.Nacionalidad, "elija la nacionalidad")

	// contact and address, required by the T-Registro since March 2018
	if !reCelu.MatchString(t.Telefono) {
		add("el teléfono móvil tiene 9 dígitos y empieza con 9")
	}
	if !strings.Contains(t.Correo, "@") || strings.ContainsAny(t.Correo, " |") || len(t.Correo) > 50 {
		add("indique un correo electrónico válido (hasta 50 caracteres)")
	}
	if t.ViaTipo != "" {
		tabla(TablaVia, t.ViaTipo, "el tipo de vía no existe")
	}
	if t.ZonaTipo != "" {
		tabla(TablaZona, t.ZonaTipo, "el tipo de zona no existe")
	}
	if t.ViaNombre == "" && t.ZonaNombre == "" {
		add("indique el nombre de la vía o de la zona del domicilio")
	}
	if t.ViaNombre != "" && t.ViaTipo == "" || t.ZonaNombre != "" && t.ZonaTipo == "" {
		add("indique el tipo de la vía y de la zona del domicilio")
	}
	if !reUbigeo.MatchString(t.Ubigeo) {
		add("indique el ubigeo (distrito) del domicilio")
	} else if fallo == nil {
		var ok bool
		fallo = s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM ubigeos WHERE pais=$1 AND codigo=$2)`, pais, t.Ubigeo).Scan(&ok)
		if fallo == nil && !ok {
			add("el ubigeo " + t.Ubigeo + " no existe")
		}
	}
	for _, x := range []struct {
		v      string
		n      int
		nombre string
	}{{t.ViaNombre, 20, "nombre de la vía"}, {t.ViaNumero, 4, "número"}, {t.Departamento, 4, "departamento"}, {t.Interior, 4, "interior"},
		{t.Manzana, 4, "manzana"}, {t.Lote, 4, "lote"}, {t.Kilometro, 4, "kilómetro"}, {t.Block, 4, "block"}, {t.Etapa, 4, "etapa"},
		{t.ZonaNombre, 20, "nombre de la zona"}, {t.Referencia, 40, "referencia"}, {t.ApPaterno, 40, "apellido paterno"},
		{t.ApMaterno, 40, "apellido materno"}, {t.Nombres, 40, "nombres"}} {
		if len([]rune(x.v)) > x.n || strings.Contains(x.v, "|") {
			add(fmt.Sprintf("el %s admite hasta %d caracteres, sin «|»", x.nombre, x.n))
		}
	}

	// employment
	if t.FechaIngreso.IsZero() {
		add("indique la fecha de ingreso")
	}
	if _, ok, err := s.regimen(ctx, pais, t.RegimenLaboral); err != nil {
		return nil, err
	} else if !ok {
		add("elija un régimen laboral con sus beneficios configurados")
	}
	if tabla(TablaTipoTrabajador, t.TipoTrabajador, "elija el tipo de trabajador") {
		if slices.Contains(sinCategoria, t.TipoTrabajador) {
			t.Categoria = ""
		} else {
			tabla(TablaCategoria, t.Categoria, "elija la categoría ocupacional")
		}
	}
	if o, ok, err := s.Opcion(ctx, pais, TablaOcupacion, t.Ocupacion); err != nil {
		return nil, err
	} else if !ok {
		add("elija la ocupación de la tabla de SUNAT")
	} else if col := columnaOcupacion[t.TipoTrabajador]; col != "" && o.Extra[col] == false {
		add(fmt.Sprintf("la ocupación %s no corresponde a un %s", t.Ocupacion, col))
	}
	tabla(TablaSituacionEducativa, t.SituacionEducativa, "elija la situación educativa")
	if tabla(TablaTipoContrato, t.TipoContrato, "elija el tipo de contrato") {
		modal := t.TipoContrato >= "03" && t.TipoContrato <= "13"
		switch {
		case modal && t.ContratoFin.IsZero():
			add("un contrato a plazo fijo necesita su fecha de fin")
		case !t.ContratoFin.IsZero() && t.ContratoFin.Before(t.FechaIngreso):
			add("el contrato no puede terminar antes del ingreso")
		}
	}
	tabla(TablaSituacionEspecial, t.SituacionEspecial, "elija la situación especial")
	tabla(TablaConvenio, t.Convenio, "elija el convenio para evitar la doble tributación")
	tabla(TablaPeriodicidad, t.Periodicidad, "elija la periodicidad de la remuneración")
	if t.CentroCosto != "" && fallo == nil {
		var ok bool
		fallo = s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM tablas_generales WHERE empresa_id=$1 AND tabla=$2 AND clave=$3)`,
			empresa, contab.TablaCentrosCosto, t.CentroCosto).Scan(&ok)
		if fallo == nil && !ok {
			add("el centro de costo " + t.CentroCosto + " no existe")
		}
	}

	// pay: a full-time monthly salary cannot be under the minimum wage
	if t.VacacionesPrevias < 0 {
		add("los días de vacaciones gozadas no pueden ser negativos")
	}
	if t.Remuneracion <= 0 {
		add("indique la remuneración básica")
	} else if t.Periodicidad == periodicidadMes && t.TipoContrato != contratoParcial && !t.FechaIngreso.IsZero() {
		rmv, err := s.valor(ctx, pais, "rmv", maxFecha(t.FechaIngreso, hoy()))
		if err != nil {
			add(err.Error())
		} else if minimo := money.Amount(int64(rmv) / 10_000); t.Remuneracion < minimo {
			add(fmt.Sprintf("la remuneración de una jornada completa no puede ser menor a la RMV (S/ %s)", minimo.Display()))
		}
	}
	if tabla(TablaTipoPago, t.TipoPago, "elija el tipo de pago") && t.TipoPago == pagoDeposito {
		tabla(TablaEntidadFinanciera, t.Banco, "elija el banco de la cuenta de sueldo")
		if t.Cuenta == "" && len(anterior.cuentaSellada) == 0 {
			add("indique la cuenta de sueldo")
		}
	}
	if t.Cuenta != "" && !reCuenta.MatchString(t.Cuenta) || t.CuentaCTS != "" && !reCuenta.MatchString(t.CuentaCTS) {
		add("las cuentas bancarias tienen de 6 a 20 dígitos, sin guiones")
	}
	if t.BancoCTS != "" {
		tabla(TablaEntidadFinanciera, t.BancoCTS, "elija el banco de la cuenta CTS")
		if t.CuentaCTS == "" && len(anterior.ctsSellada) == 0 {
			add("indique la cuenta CTS")
		}
	}
	if (t.Cuenta != "" || t.CuentaCTS != "") && s.caja == nil {
		add("el servidor no tiene la clave maestra (CONTABB_CLAVE_MAESTRA): no se pueden guardar cuentas bancarias")
	}

	// social security
	if tabla(TablaRegimenPensionario, t.RegimenPensionario, "elija el régimen pensionario") {
		if EsAFP(t.RegimenPensionario) {
			if !reCUSPP.MatchString(t.CUSPP) {
				add("el CUSPP tiene 12 caracteres")
			}
			if t.ComisionAFP != "flujo" && t.ComisionAFP != "mixta" {
				add("indique si la comisión de la AFP es sobre el flujo o mixta")
			}
			if fallo == nil {
				var hay bool
				fallo = s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM laboral_afp WHERE pais=$1 AND codigo=$2)`, pais,
					t.RegimenPensionario).Scan(&hay)
				if fallo == nil && !hay {
					add("la AFP elegida no tiene tasas en la legislación")
				}
			}
		} else {
			t.CUSPP, t.ComisionAFP = "", ""
		}
	}
	if tabla(TablaRegimenSalud, t.RegimenSalud, "elija el régimen de salud") {
		switch t.RegimenSalud {
		case saludConEPS1, saludConEPS2:
			tabla(TablaEPS, t.EPS, "elija la EPS o los servicios propios")
		case saludSIS:
			if t.RegimenLaboral != regimenMicro {
				add("el SIS solo corresponde a la microempresa")
			}
			t.EPS = ""
		default:
			t.EPS = ""
		}
	}
	if t.SCTRSalud != "" && t.SCTRSalud != "1" && t.SCTRSalud != "2" || t.SCTRPension != "0" && t.SCTRPension != "1" && t.SCTRPension != "2" {
		add("revise el SCTR")
	}
	if fallo != nil {
		return nil, fallo
	}
	return errs, nil
}

func maxFecha(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

// guardarAnexo keeps the worker's annex (type T, code = document number)
// for the payroll accounts.
func (s *Service) guardarAnexo(ctx context.Context, tx pgx.Tx, empresa int, t Trabajador) error {
	if _, err := tx.Exec(ctx, `INSERT INTO tablas_generales (empresa_id, tabla, clave, descripcion) VALUES ($1,$2,$3,'TRABAJADORES')
		ON CONFLICT (empresa_id, tabla, clave) DO NOTHING`, empresa, contab.TablaTiposAnexo, TipoAnexo); err != nil {
		return err
	}
	nombre := strings.TrimSpace(t.ApPaterno + " " + t.ApMaterno + " " + t.Nombres)
	_, err := tx.Exec(ctx, `INSERT INTO anexos (empresa_id, tipo, codigo, descripcion, ruc, activo, ubigeo, email)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
		ON CONFLICT (empresa_id, tipo, codigo) DO UPDATE SET descripcion=EXCLUDED.descripcion, ruc=EXCLUDED.ruc, activo=EXCLUDED.activo,
			ubigeo=EXCLUDED.ubigeo, email=EXCLUDED.email`,
		empresa, TipoAnexo, t.Anexo, nombre, map[bool]string{true: t.NumeroDoc}[t.TipoDoc == "01"], true, t.Ubigeo, t.Correo)
	return err
}

// Periodo is a T-Registro period of a worker.
type Periodo struct {
	ID          int64
	Tipo        string
	Valor, EPS  string
	Inicio, Fin time.Time
	Informado   bool
}

func (s *Service) Periodos(ctx context.Context, empresa int, trabajador int64) ([]Periodo, error) {
	return periodos(ctx, s.pool, empresa, trabajador)
}

type consultor interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

func periodos(ctx context.Context, q consultor, empresa int, trabajador int64) ([]Periodo, error) {
	rows, err := q.Query(ctx, `SELECT id, tipo, valor, eps, inicio, fin, informado FROM trabajador_periodos
		WHERE empresa_id=$1 AND trabajador_id=$2 ORDER BY tipo, inicio`, empresa, trabajador)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Periodo, error) {
		var p Periodo
		var fin *time.Time
		err := r.Scan(&p.ID, &p.Tipo, &p.Valor, &p.EPS, &p.Inicio, &fin, &p.Informado)
		if fin != nil {
			p.Fin = *fin
		}
		return p, err
	})
}

// sincronizarPeriodos brings the open periods in line with the worker.
func sincronizarPeriodos(ctx context.Context, tx pgx.Tx, empresa int, t Trabajador, cambio time.Time) error {
	list, err := periodos(ctx, tx, empresa, t.ID)
	if err != nil {
		return err
	}
	abierto := map[string]Periodo{}
	for _, p := range list {
		if p.Fin.IsZero() {
			abierto[p.Tipo] = p
		}
	}
	if !t.Activo() {
		return nil
	}
	// the employment period follows the hiring date until it is reported
	if v, ok := abierto[PeriodoVinculo]; !ok {
		if _, err := tx.Exec(ctx, `INSERT INTO trabajador_periodos (empresa_id, trabajador_id, tipo, inicio) VALUES ($1,$2,$3,$4)`,
			empresa, t.ID, PeriodoVinculo, t.FechaIngreso); err != nil {
			return err
		}
	} else if !v.Inicio.Equal(t.FechaIngreso) && !v.Informado {
		if _, err := tx.Exec(ctx, `UPDATE trabajador_periodos SET inicio=$2 WHERE id=$1`, v.ID, t.FechaIngreso); err != nil {
			return err
		}
	}
	eps := ""
	if t.RegimenSalud == saludConEPS1 || t.RegimenSalud == saludConEPS2 {
		eps = t.EPS
	}
	for _, x := range []struct{ tipo, valor, eps string }{{PeriodoTipo, t.TipoTrabajador, ""}, {PeriodoSalud, t.RegimenSalud, eps},
		{PeriodoPension, t.RegimenPensionario, ""}, {PeriodoSCTRSalud, t.SCTRSalud, ""}} {
		p, ok := abierto[x.tipo]
		switch {
		case ok && p.Valor == x.valor && p.EPS == x.eps:
			continue
		case ok && (!cambio.After(p.Inicio) || !p.Informado):
			// a correction, or a change of something not yet reported
			if x.valor == "" {
				_, err = tx.Exec(ctx, `DELETE FROM trabajador_periodos WHERE id=$1`, p.ID)
			} else {
				_, err = tx.Exec(ctx, `UPDATE trabajador_periodos SET valor=$2, eps=$3, informado=false WHERE id=$1`, p.ID, x.valor, x.eps)
			}
			if err != nil {
				return err
			}
			continue
		case ok:
			if _, err := tx.Exec(ctx, `UPDATE trabajador_periodos SET fin=$2, informado=false WHERE id=$1`, p.ID, cambio.AddDate(0, 0, -1)); err != nil {
				return err
			}
		}
		if x.valor == "" {
			continue
		}
		inicio := cambio
		if !ok {
			inicio = t.FechaIngreso
			if !cambio.Equal(t.FechaIngreso) && x.tipo == PeriodoSCTRSalud {
				inicio = cambio // SCTR taken out later
			}
		}
		if _, err := tx.Exec(ctx, `INSERT INTO trabajador_periodos (empresa_id, trabajador_id, tipo, valor, eps, inicio) VALUES ($1,$2,$3,$4,$5,$6)`,
			empresa, t.ID, x.tipo, x.valor, x.eps, inicio); err != nil {
			return err
		}
	}
	return nil
}

// Cesar ends the employment on fecha for motivo (table 17) and closes the
// open periods; they await the T-Registro upload.
func (s *Service) Cesar(ctx context.Context, empresa int, pais string, id int64, fecha time.Time, motivo string) error {
	t, err := s.Trabajador(ctx, empresa, id)
	if err != nil {
		return err
	}
	var errs contab.ValidationError
	if !t.Activo() {
		errs = append(errs, "el trabajador ya cesó")
	}
	if fecha.IsZero() || fecha.Before(t.FechaIngreso) {
		errs = append(errs, "la fecha de cese no puede ser anterior al ingreso")
	}
	if _, ok, err := s.Opcion(ctx, pais, TablaMotivoBaja, motivo); err != nil {
		return err
	} else if !ok {
		errs = append(errs, "elija el motivo del cese")
	}
	if len(errs) > 0 {
		return errs
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `UPDATE trabajadores SET fecha_cese=$3, motivo_cese=$4, modificado=now() WHERE empresa_id=$1 AND id=$2`,
		empresa, id, fecha, motivo); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE trabajador_periodos SET fin=greatest($3, inicio), informado=false,
			valor=CASE WHEN tipo=$4 THEN $5 ELSE valor END
		WHERE empresa_id=$1 AND trabajador_id=$2 AND fin IS NULL`, empresa, id, fecha, PeriodoVinculo, motivo); err != nil {
		return err
	}
	// the annex stays active: the settlement and its payment still post to it
	return tx.Commit(ctx)
}

// AnularCese reverts a termination entered by mistake, while it has not
// been reported to the T-Registro.
func (s *Service) AnularCese(ctx context.Context, empresa int, id int64) error {
	t, err := s.Trabajador(ctx, empresa, id)
	if err != nil {
		return err
	}
	if t.Activo() {
		return contab.ValidationError{"el trabajador no tiene cese"}
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE trabajador_periodos SET fin=NULL, valor=CASE WHEN tipo=$4 THEN '' ELSE valor END
		WHERE empresa_id=$1 AND trabajador_id=$2 AND fin=$3 AND NOT informado`, empresa, id, t.FechaCese, PeriodoVinculo)
	if err != nil {
		return err
	}
	var informados bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM trabajador_periodos WHERE empresa_id=$1 AND trabajador_id=$2 AND tipo=$3
			AND fin=$4 AND informado)`, empresa, id, PeriodoVinculo, t.FechaCese).Scan(&informados); err != nil {
		return err
	}
	if informados || tag.RowsAffected() == 0 {
		return contab.ValidationError{"el cese ya se informó al T-Registro: registre un reingreso"}
	}
	if _, err := tx.Exec(ctx, `UPDATE trabajadores SET fecha_cese=NULL, motivo_cese='', modificado=now() WHERE empresa_id=$1 AND id=$2`,
		empresa, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

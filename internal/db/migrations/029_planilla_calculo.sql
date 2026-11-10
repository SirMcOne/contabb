-- Payroll, phases 2 to 4: the monthly time sheet, payroll runs (monthly,
-- bonus, CTS deposit and final settlement) with their pay slips, the
-- monthly provisions of benefits and what each payment draws from them.

ALTER TABLE trabajadores ADD COLUMN vacaciones_previas integer NOT NULL DEFAULT 0 CHECK (vacaciones_previas >= 0); -- days taken before contabb

ALTER TABLE planilla_config
    ADD COLUMN cta_adelantos       text NOT NULL DEFAULT '',  -- 1412 advances on pay
    ADD COLUMN cta_otros_desc      text NOT NULL DEFAULT '',  -- 4699 other deductions (court orders, union dues)
    ADD COLUMN cta_subsidios       text NOT NULL DEFAULT '',  -- 1689 subsidies paid on behalf of EsSalud
    ADD COLUMN cta_indemnizacion   text NOT NULL DEFAULT '';  -- 6231 severance pay

-- What happened in a worker's month: days not worked by kind (table 21),
-- overtime and the variable amounts of the month.
CREATE TABLE planilla_tareo (
    id               bigserial PRIMARY KEY,
    licencia_id      integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                     REFERENCES licencias ON DELETE CASCADE,
    empresa_id       integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    trabajador_id    bigint NOT NULL REFERENCES trabajadores ON DELETE CASCADE,
    anio             integer NOT NULL,
    mes              integer NOT NULL CHECK (mes BETWEEN 1 AND 12),
    faltas           integer NOT NULL DEFAULT 0,  -- 07 unjustified absences
    vacaciones       integer NOT NULL DEFAULT 0,  -- 23 vacation days taken
    descanso_medico  integer NOT NULL DEFAULT 0,  -- 20 sick leave paid by the employer (first 20 days)
    incapacidad      integer NOT NULL DEFAULT 0,  -- 21 sick leave subsidised by EsSalud
    maternidad       integer NOT NULL DEFAULT 0,  -- 22 maternity leave subsidised by EsSalud
    sin_goce         integer NOT NULL DEFAULT 0,  -- 05 unpaid leave
    con_goce         integer NOT NULL DEFAULT 0,  -- 26 paid leave
    horas_extra_25   numeric(6, 2) NOT NULL DEFAULT 0,
    horas_extra_35   numeric(6, 2) NOT NULL DEFAULT 0,
    tardanza_minutos integer NOT NULL DEFAULT 0,
    bonificacion     numeric(12, 2) NOT NULL DEFAULT 0, -- regular bonus, part of pay
    movilidad        numeric(12, 2) NOT NULL DEFAULT 0, -- transport tied to attendance, not pay
    subsidio         numeric(12, 2) NOT NULL DEFAULT 0, -- subsidy the employer pays for EsSalud
    adelanto         numeric(12, 2) NOT NULL DEFAULT 0,
    otros_descuentos numeric(12, 2) NOT NULL DEFAULT 0,
    UNIQUE (trabajador_id, anio, mes),
    CHECK (faltas >= 0 AND vacaciones >= 0 AND descanso_medico >= 0 AND incapacidad >= 0 AND maternidad >= 0 AND sin_goce >= 0
        AND con_goce >= 0 AND horas_extra_25 >= 0 AND horas_extra_35 >= 0 AND tardanza_minutos >= 0 AND bonificacion >= 0
        AND movilidad >= 0 AND subsidio >= 0 AND adelanto >= 0 AND otros_descuentos >= 0)
);

-- A payroll run: the month's pay, the July or December bonus, the CTS
-- deposit (May or November) or a worker's final settlement.
CREATE TABLE planilla_procesos (
    id             bigserial PRIMARY KEY,
    licencia_id    integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                   REFERENCES licencias ON DELETE CASCADE,
    empresa_id     integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    tipo           text NOT NULL CHECK (tipo IN ('mensual', 'gratificacion', 'cts', 'liquidacion')),
    anio           integer NOT NULL,
    mes            integer NOT NULL CHECK (mes BETWEEN 1 AND 12),
    trabajador_id  bigint REFERENCES trabajadores ON DELETE CASCADE, -- final settlement only
    indemnizacion  numeric(12, 2) NOT NULL DEFAULT 0,               -- final settlement only
    comprobante_id bigint REFERENCES comprobantes ON DELETE SET NULL,
    provision_id   bigint REFERENCES comprobantes ON DELETE SET NULL, -- the month's provisions
    usuario_id     integer REFERENCES usuarios ON DELETE SET NULL,
    calculado      timestamptz NOT NULL DEFAULT now(),
    contabilizado  timestamptz,
    CHECK ((tipo = 'liquidacion') = (trabajador_id IS NOT NULL))
);
CREATE UNIQUE INDEX planilla_procesos_periodo ON planilla_procesos (empresa_id, tipo, anio, mes) WHERE tipo <> 'liquidacion';
CREATE UNIQUE INDEX planilla_procesos_liquidacion ON planilla_procesos (trabajador_id) WHERE tipo = 'liquidacion';

-- A worker's pay slip in a run, with its lines by SUNAT concept (table 22).
CREATE TABLE planilla_boletas (
    id            bigserial PRIMARY KEY,
    licencia_id   integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                  REFERENCES licencias ON DELETE CASCADE,
    empresa_id    integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    proceso_id    bigint NOT NULL REFERENCES planilla_procesos ON DELETE CASCADE,
    trabajador_id bigint NOT NULL REFERENCES trabajadores ON DELETE CASCADE,
    dias          integer NOT NULL DEFAULT 0,  -- days paid
    horas         integer NOT NULL DEFAULT 0,  -- ordinary hours worked
    ingresos      numeric(12, 2) NOT NULL,
    descuentos    numeric(12, 2) NOT NULL,
    aportes       numeric(12, 2) NOT NULL,     -- employer's contributions
    neto          numeric(12, 2) NOT NULL,
    base_pension  numeric(12, 2) NOT NULL DEFAULT 0,
    base_essalud  numeric(12, 2) NOT NULL DEFAULT 0,
    base_quinta   numeric(12, 2) NOT NULL DEFAULT 0,
    detalle       text NOT NULL DEFAULT '',    -- how the amounts were reached, for the reader
    enviada_a     text NOT NULL DEFAULT '',
    enviada       timestamptz,
    UNIQUE (proceso_id, trabajador_id)
);

CREATE TABLE planilla_boleta_lineas (
    id          bigserial PRIMARY KEY,
    licencia_id integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                REFERENCES licencias ON DELETE CASCADE,
    boleta_id   bigint NOT NULL REFERENCES planilla_boletas ON DELETE CASCADE,
    orden       integer NOT NULL,
    concepto    text NOT NULL,            -- table 22 code
    nombre      text NOT NULL,
    clase       text NOT NULL CHECK (clase IN ('ingreso', 'descuento', 'aporte')),
    monto       numeric(12, 2) NOT NULL CHECK (monto > 0)
);
CREATE INDEX planilla_boleta_lineas_boleta ON planilla_boleta_lineas (boleta_id, orden);

-- Provisions of benefits by worker: the monthly accrual (positive) and
-- what a payment draws from it (negative); the sum is what is owed.
CREATE TABLE planilla_provisiones (
    id            bigserial PRIMARY KEY,
    licencia_id   integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                  REFERENCES licencias ON DELETE CASCADE,
    empresa_id    integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    trabajador_id bigint NOT NULL REFERENCES trabajadores ON DELETE CASCADE,
    proceso_id    bigint NOT NULL REFERENCES planilla_procesos ON DELETE CASCADE,
    tipo          text NOT NULL CHECK (tipo IN ('gratificacion', 'vacaciones', 'cts')),
    anio          integer NOT NULL,
    mes           integer NOT NULL,
    monto         numeric(12, 2) NOT NULL
);
CREATE INDEX planilla_provisiones_trabajador ON planilla_provisiones (trabajador_id, tipo);

DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['planilla_tareo', 'planilla_procesos', 'planilla_boletas', 'planilla_boleta_lineas', 'planilla_provisiones'] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
        EXECUTE format('CREATE POLICY licencia ON %I
            USING (licencia_id = NULLIF(current_setting(''app.licencia'', true), '''')::integer)
            WITH CHECK (licencia_id = NULLIF(current_setting(''app.licencia'', true), '''')::integer)', t);
    END LOOP;
END $$;

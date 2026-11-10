-- Workers and payroll, phase 1: labour legislation by country (maintained
-- from the platform console, read-only for the companies), each company's
-- payroll settings and its workers with their T-Registro history.

-- SUNAT parametric tables (Anexo 2 of the electronic payroll), filled by 027.
CREATE TABLE laboral_tablas (
    pais        text NOT NULL,
    tabla       text NOT NULL,
    clave       text NOT NULL,
    descripcion text NOT NULL,
    abreviada   text NOT NULL DEFAULT '',
    activo      boolean NOT NULL DEFAULT true,
    extra       jsonb NOT NULL DEFAULT '{}',
    PRIMARY KEY (pais, tabla, clave)
);

-- Values set by law that change over time (UIT, RMV, rates): the payroll
-- uses the latest one whose desde is not after the period.
CREATE TABLE laboral_parametros (
    pais  text NOT NULL,
    clave text NOT NULL,
    desde date NOT NULL,
    valor numeric(14, 4) NOT NULL,
    PRIMARY KEY (pais, clave, desde)
);

-- Income tax brackets for employment income (renta de quinta categoría),
-- in UIT: hasta_uit is the top of the bracket, null for the last one.
CREATE TABLE laboral_quinta_tramos (
    pais      text NOT NULL,
    desde     date NOT NULL,
    hasta_uit numeric(8, 2),
    tasa      numeric(7, 4) NOT NULL,
    UNIQUE (pais, desde, hasta_uit)
);

-- Private pension funds (codes of table 11): rates in % of the pay and the
-- maximum insurable pay for the premium, by month in force.
CREATE TABLE laboral_afp (
    pais           text NOT NULL,
    codigo         text NOT NULL,
    desde          date NOT NULL,
    aporte         numeric(7, 4) NOT NULL,
    prima          numeric(7, 4) NOT NULL,
    comision_flujo numeric(7, 4) NOT NULL,
    comision_mixta numeric(7, 4) NOT NULL,  -- part charged on the pay under the mixed scheme
    comision_saldo numeric(7, 4) NOT NULL,  -- yearly, on the fund balance (for reference)
    tope           numeric(12, 2) NOT NULL,
    PRIMARY KEY (pais, codigo, desde)
);

-- Labour regimes (codes of table 33) and the benefits each one grants.
CREATE TABLE laboral_regimenes (
    pais                text NOT NULL,
    codigo              text NOT NULL,
    nombre              text NOT NULL,
    gratificacion       numeric(5, 4) NOT NULL,  -- salaries per bonus (July and December)
    cts_dias            integer NOT NULL,        -- days of pay deposited per year of service
    vacaciones_dias     integer NOT NULL,
    asignacion_familiar boolean NOT NULL,
    indemnizacion_dias  integer NOT NULL,        -- days of pay per year, for unfair dismissal
    indemnizacion_tope  integer NOT NULL,        -- days of pay at most
    utilidades          boolean NOT NULL,        -- workers share in profits
    calculo_especial    boolean NOT NULL DEFAULT false, -- benefits follow rules of their own (daily wage, jornales)
    notas               text NOT NULL DEFAULT '',
    activo              boolean NOT NULL DEFAULT true,
    PRIMARY KEY (pais, codigo)
);

CREATE TABLE laboral_feriados (
    pais        text NOT NULL,
    fecha       date NOT NULL,
    descripcion text NOT NULL,
    PRIMARY KEY (pais, fecha)
);

-- Payroll settings of a company and its account map (PCGE).
CREATE TABLE planilla_config (
    empresa_id          integer PRIMARY KEY REFERENCES empresas ON DELETE CASCADE,
    licencia_id         integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                        REFERENCES licencias ON DELETE CASCADE,
    regimen             text NOT NULL DEFAULT '01',
    periodicidad        text NOT NULL DEFAULT '1',
    establecimiento     text NOT NULL DEFAULT '0000', -- code in the RUC of the workplace (0000: tax address)
    subdiario           text NOT NULL DEFAULT '',
    cta_remuneraciones  text NOT NULL DEFAULT '',  -- 6211
    cta_gratificaciones text NOT NULL DEFAULT '',  -- 6214
    cta_vacaciones      text NOT NULL DEFAULT '',  -- 6215
    cta_essalud         text NOT NULL DEFAULT '',  -- 6271
    cta_cts             text NOT NULL DEFAULT '',  -- 6291
    cta_rem_pagar       text NOT NULL DEFAULT '',  -- 4111
    cta_grati_pagar     text NOT NULL DEFAULT '',  -- 4114
    cta_vac_pagar       text NOT NULL DEFAULT '',  -- 4115
    cta_cts_pagar       text NOT NULL DEFAULT '',  -- 4151
    cta_essalud_pagar   text NOT NULL DEFAULT '',  -- 4031
    cta_onp_pagar       text NOT NULL DEFAULT '',  -- 4032
    cta_afp_pagar       text NOT NULL DEFAULT '',  -- 407
    cta_quinta_pagar    text NOT NULL DEFAULT '',  -- 40173
    modificado          timestamptz NOT NULL DEFAULT now()
);

-- Workers. Codes refer to laboral_tablas (SUNAT tables); the bank accounts
-- are sealed with the master key and only their last digits stay readable.
CREATE TABLE trabajadores (
    id                   bigserial PRIMARY KEY,
    licencia_id          integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                         REFERENCES licencias ON DELETE CASCADE,
    empresa_id           integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    tipo_doc             text NOT NULL,
    numero_doc           text NOT NULL,
    pais_emisor          text NOT NULL DEFAULT '',
    fecha_nac            date NOT NULL,
    ap_paterno           text NOT NULL DEFAULT '',
    ap_materno           text NOT NULL DEFAULT '',
    nombres              text NOT NULL,
    sexo                 text NOT NULL CHECK (sexo IN ('1', '2')),
    nacionalidad         text NOT NULL DEFAULT '9589',
    telefono             text NOT NULL DEFAULT '',
    correo               text NOT NULL DEFAULT '',
    via_tipo             text NOT NULL DEFAULT '',
    via_nombre           text NOT NULL DEFAULT '',
    via_numero           text NOT NULL DEFAULT '',
    departamento         text NOT NULL DEFAULT '',  -- flat number
    interior             text NOT NULL DEFAULT '',
    manzana              text NOT NULL DEFAULT '',
    lote                 text NOT NULL DEFAULT '',
    kilometro            text NOT NULL DEFAULT '',
    block                text NOT NULL DEFAULT '',
    etapa                text NOT NULL DEFAULT '',
    zona_tipo            text NOT NULL DEFAULT '',
    zona_nombre          text NOT NULL DEFAULT '',
    referencia           text NOT NULL DEFAULT '',
    ubigeo               text NOT NULL DEFAULT '',
    fecha_ingreso        date NOT NULL,
    fecha_cese           date,
    motivo_cese          text NOT NULL DEFAULT '',
    regimen_laboral      text NOT NULL,
    tipo_trabajador      text NOT NULL,
    categoria            text NOT NULL DEFAULT '',  -- occupational category (table 24)
    ocupacion            text NOT NULL DEFAULT '',
    cargo                text NOT NULL DEFAULT '',
    situacion_educativa  text NOT NULL DEFAULT '',
    tipo_contrato        text NOT NULL,
    contrato_fin         date,
    jornada_maxima       boolean NOT NULL DEFAULT true,
    jornada_atipica      boolean NOT NULL DEFAULT false,
    horario_nocturno     boolean NOT NULL DEFAULT false,
    situacion_especial   text NOT NULL DEFAULT '0',
    discapacidad         boolean NOT NULL DEFAULT false,
    sindicalizado        boolean NOT NULL DEFAULT false,
    quinta_exonerada     boolean NOT NULL DEFAULT false,
    convenio             text NOT NULL DEFAULT '0',
    periodicidad         text NOT NULL DEFAULT '1',
    remuneracion         numeric(12, 2) NOT NULL CHECK (remuneracion >= 0),
    asignacion_familiar  boolean NOT NULL DEFAULT false,
    centro_costo         text NOT NULL DEFAULT '',
    regimen_pensionario  text NOT NULL,
    cuspp                text NOT NULL DEFAULT '',
    comision_afp         text NOT NULL DEFAULT '' CHECK (comision_afp IN ('', 'flujo', 'mixta')),
    regimen_salud        text NOT NULL DEFAULT '00',
    eps                  text NOT NULL DEFAULT '',
    sctr_salud           text NOT NULL DEFAULT '' CHECK (sctr_salud IN ('', '1', '2')),  -- 1 EsSalud, 2 EPS
    sctr_pension         text NOT NULL DEFAULT '0' CHECK (sctr_pension IN ('0', '1', '2')), -- 1 ONP, 2 private insurer
    tipo_pago            text NOT NULL DEFAULT '2',
    banco                text NOT NULL DEFAULT '',
    cuenta               bytea,
    cuenta_fin           text NOT NULL DEFAULT '',
    banco_cts            text NOT NULL DEFAULT '',
    cuenta_cts           bytea,
    cuenta_cts_fin       text NOT NULL DEFAULT '',
    anexo                text NOT NULL DEFAULT '',  -- code of its annex of type T
    treg_informado       timestamptz,               -- last upload to the T-Registro
    creado               timestamptz NOT NULL DEFAULT now(),
    modificado           timestamptz NOT NULL DEFAULT now(),
    UNIQUE (empresa_id, tipo_doc, numero_doc),
    CHECK (fecha_cese IS NULL OR fecha_cese >= fecha_ingreso)
);
CREATE INDEX trabajadores_empresa ON trabajadores (empresa_id, ap_paterno, ap_materno, nombres);

-- What the T-Registro keeps by period (structure 11): the employment
-- itself (tipo 1) and the worker type, health, pension and SCTR health
-- regimes (2 to 5), each with its code and dates.
CREATE TABLE trabajador_periodos (
    id             bigserial PRIMARY KEY,
    licencia_id    integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                   REFERENCES licencias ON DELETE CASCADE,
    empresa_id     integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    trabajador_id  bigint NOT NULL REFERENCES trabajadores ON DELETE CASCADE,
    tipo           text NOT NULL CHECK (tipo IN ('1', '2', '3', '4', '5')),
    valor          text NOT NULL DEFAULT '',  -- end reason for tipo 1, the code for the others
    eps            text NOT NULL DEFAULT '',
    inicio         date NOT NULL,
    fin            date,
    informado      boolean NOT NULL DEFAULT false,
    CHECK (fin IS NULL OR fin >= inicio)
);
CREATE INDEX trabajador_periodos_trabajador ON trabajador_periodos (trabajador_id, tipo, inicio);

-- Dependants registered for health insurance (and family allowance).
CREATE TABLE trabajador_derechohabientes (
    id                 bigserial PRIMARY KEY,
    licencia_id        integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                       REFERENCES licencias ON DELETE CASCADE,
    empresa_id         integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    trabajador_id      bigint NOT NULL REFERENCES trabajadores ON DELETE CASCADE,
    tipo_doc           text NOT NULL,
    numero_doc         text NOT NULL,
    pais_emisor        text NOT NULL DEFAULT '',
    fecha_nac          date NOT NULL,
    ap_paterno         text NOT NULL DEFAULT '',
    ap_materno         text NOT NULL DEFAULT '',
    nombres            text NOT NULL,
    sexo               text NOT NULL CHECK (sexo IN ('1', '2')),
    vinculo            text NOT NULL,
    doc_vinculo_tipo   text NOT NULL DEFAULT '',
    doc_vinculo_numero text NOT NULL DEFAULT '',
    mes_concepcion     text NOT NULL DEFAULT '',  -- mmaaaa, expectant mothers only
    alta               date NOT NULL DEFAULT CURRENT_DATE,
    baja               date,
    motivo_baja        text NOT NULL DEFAULT '',
    informado          boolean NOT NULL DEFAULT false,
    baja_informada     boolean NOT NULL DEFAULT false,
    UNIQUE (trabajador_id, tipo_doc, numero_doc)
);

DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['planilla_config', 'trabajadores', 'trabajador_periodos', 'trabajador_derechohabientes'] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
        EXECUTE format('CREATE POLICY licencia ON %I
            USING (licencia_id = NULLIF(current_setting(''app.licencia'', true), '''')::integer)
            WITH CHECK (licencia_id = NULLIF(current_setting(''app.licencia'', true), '''')::integer)', t);
    END LOOP;
END $$;

-- Peru: values in force in November 2026.
INSERT INTO laboral_parametros (pais, clave, desde, valor) VALUES
('PE', 'uit', '2025-01-01', 5350),
('PE', 'uit', '2026-01-01', 5500),          -- D.S. 301-2025-EF
('PE', 'rmv', '2025-01-01', 1130),
('PE', 'rmv', '2026-10-01', 1230),          -- D.S. 015-2026-TR
('PE', 'essalud', '2000-01-01', 9),         -- Ley 26790
('PE', 'eps_credito', '2000-01-01', 25),    -- credit against EsSalud with an EPS
('PE', 'onp', '2000-01-01', 13),
('PE', 'asignacion_familiar', '2000-01-01', 10),  -- % of the RMV, Ley 25129
('PE', 'sobretiempo_25', '2002-01-01', 25), -- D.S. 007-2002-TR: first two hours
('PE', 'sobretiempo_35', '2002-01-01', 35), -- the following ones
('PE', 'nocturno', '2002-01-01', 35),       -- night work, % over the RMV
('PE', 'bonificacion_essalud', '2015-07-01', 9),    -- Ley 30334
('PE', 'bonificacion_eps', '2015-07-01', 6.75),
('PE', 'quinta_deduccion_uit', '2015-01-01', 7),
('PE', 'quinta_gastos_uit', '2017-01-01', 3);

INSERT INTO laboral_quinta_tramos (pais, desde, hasta_uit, tasa) VALUES
('PE', '2015-01-01', 5, 8),
('PE', '2015-01-01', 20, 14),
('PE', '2015-01-01', 35, 17),
('PE', '2015-01-01', 45, 20),
('PE', '2015-01-01', NULL, 30);

-- SBS, accrual months October to December 2026.
INSERT INTO laboral_afp (pais, codigo, desde, aporte, prima, comision_flujo, comision_mixta, comision_saldo, tope) VALUES
('PE', '21', '2026-10-01', 10, 1.37, 1.55, 0, 0.78, 12732.70),  -- Integra
('PE', '23', '2026-10-01', 10, 1.37, 1.69, 0, 0.68, 12732.70),  -- Profuturo
('PE', '24', '2026-10-01', 10, 1.37, 1.60, 0, 1.25, 12732.70),  -- Prima
('PE', '25', '2026-10-01', 10, 1.37, 1.47, 0, 1.25, 12732.70);  -- Habitat

INSERT INTO laboral_regimenes (pais, codigo, nombre, gratificacion, cts_dias, vacaciones_dias, asignacion_familiar,
    indemnizacion_dias, indemnizacion_tope, utilidades, calculo_especial, notas) VALUES
('PE', '01', 'Privado general (D.Leg. 728)', 1, 30, 30, true, 45, 360, true, false, ''),
('PE', '17', 'Pequeña empresa (REMYPE)', 0.5, 15, 15, false, 20, 120, true, false,
    'Gratificación de media remuneración, CTS de 15 remuneraciones diarias por año y vacaciones de 15 días.'),
('PE', '16', 'Microempresa (REMYPE)', 0, 0, 15, false, 10, 90, false, false,
    'Sin gratificaciones ni CTS; salud por EsSalud o SIS.'),
('PE', '26', 'Agrario (Ley 31110)', 1, 30, 30, true, 45, 360, true, true,
    'La remuneración diaria puede incluir la CTS y las gratificaciones, y se paga la bonificación especial BETA.'),
('PE', '21', 'Construcción civil', 0, 0, 30, false, 0, 0, false, true,
    'Beneficios por jornales según la convención colectiva del sector.');

INSERT INTO laboral_feriados (pais, fecha, descripcion) VALUES
('PE', '2026-01-01', 'Año Nuevo'),
('PE', '2026-04-02', 'Jueves Santo'),
('PE', '2026-04-03', 'Viernes Santo'),
('PE', '2026-05-01', 'Día del Trabajo'),
('PE', '2026-06-07', 'Batalla de Arica y Día de la Bandera'),
('PE', '2026-06-29', 'San Pedro y San Pablo'),
('PE', '2026-07-23', 'Día de la Fuerza Aérea del Perú'),
('PE', '2026-07-28', 'Fiestas Patrias'),
('PE', '2026-07-29', 'Fiestas Patrias'),
('PE', '2026-08-06', 'Batalla de Junín'),
('PE', '2026-08-30', 'Santa Rosa de Lima'),
('PE', '2026-10-08', 'Combate de Angamos'),
('PE', '2026-11-01', 'Todos los Santos'),
('PE', '2026-12-08', 'Inmaculada Concepción'),
('PE', '2026-12-09', 'Batalla de Ayacucho'),
('PE', '2026-12-25', 'Navidad'),
('PE', '2027-01-01', 'Año Nuevo'),
('PE', '2027-03-25', 'Jueves Santo'),
('PE', '2027-03-26', 'Viernes Santo'),
('PE', '2027-05-01', 'Día del Trabajo'),
('PE', '2027-06-07', 'Batalla de Arica y Día de la Bandera'),
('PE', '2027-06-29', 'San Pedro y San Pablo'),
('PE', '2027-07-23', 'Día de la Fuerza Aérea del Perú'),
('PE', '2027-07-28', 'Fiestas Patrias'),
('PE', '2027-07-29', 'Fiestas Patrias'),
('PE', '2027-08-06', 'Batalla de Junín'),
('PE', '2027-08-30', 'Santa Rosa de Lima'),
('PE', '2027-10-08', 'Combate de Angamos'),
('PE', '2027-11-01', 'Todos los Santos'),
('PE', '2027-12-08', 'Inmaculada Concepción'),
('PE', '2027-12-09', 'Batalla de Ayacucho'),
('PE', '2027-12-25', 'Navidad');

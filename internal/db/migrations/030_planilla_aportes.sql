-- Payroll: the employer's other contributions and holidays worked.
-- SCTR and Vida Ley rates depend on each company's policy and activity;
-- SENATI (0.75 %, Ley 26272) applies to industrial activities.

ALTER TABLE planilla_config
    ADD COLUMN sctr_salud_tasa   numeric(7, 4) NOT NULL DEFAULT 0 CHECK (sctr_salud_tasa BETWEEN 0 AND 10),
    ADD COLUMN sctr_pension_tasa numeric(7, 4) NOT NULL DEFAULT 0 CHECK (sctr_pension_tasa BETWEEN 0 AND 10),
    ADD COLUMN vida_ley_tasa     numeric(7, 4) NOT NULL DEFAULT 0 CHECK (vida_ley_tasa BETWEEN 0 AND 10),
    ADD COLUMN senati            boolean NOT NULL DEFAULT false,
    ADD COLUMN cta_sctr          text NOT NULL DEFAULT '',  -- 6273
    ADD COLUMN cta_vida_ley      text NOT NULL DEFAULT '',  -- 6274
    ADD COLUMN cta_senati        text NOT NULL DEFAULT '',  -- 6277
    ADD COLUMN cta_sctr_pagar    text NOT NULL DEFAULT '',  -- 403102 (EsSalud) or the insurer
    ADD COLUMN cta_seguros_pagar text NOT NULL DEFAULT '',  -- 469, the Vida Ley insurer
    ADD COLUMN cta_senati_pagar  text NOT NULL DEFAULT '';  -- 403301

-- holidays or weekly rest days worked without a substitute day off
ALTER TABLE planilla_tareo ADD COLUMN feriados integer NOT NULL DEFAULT 0 CHECK (feriados >= 0);

INSERT INTO laboral_parametros (pais, clave, desde, valor) VALUES ('PE', 'senati', '2000-01-01', 0.75)
ON CONFLICT DO NOTHING;

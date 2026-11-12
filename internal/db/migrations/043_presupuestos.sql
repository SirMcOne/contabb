-- Presupuestos: lo que se espera gastar o ingresar por cuenta, centro de
-- costo y mes, para compararlo con lo contabilizado. Cada año puede tener
-- varias versiones en borrador; solo una aprobada, que es la que se ejecuta.

CREATE TABLE presupuestos (
    licencia_id  integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                 REFERENCES licencias ON DELETE CASCADE,
    id           bigserial PRIMARY KEY,
    empresa_id   integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    anio         integer NOT NULL,
    nombre       text NOT NULL,
    estado       text NOT NULL DEFAULT 'borrador' CHECK (estado IN ('borrador', 'aprobado')),
    aprobado     timestamptz,
    aprobado_por integer REFERENCES usuarios ON DELETE SET NULL,
    creado       timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX presupuestos_aprobado ON presupuestos (empresa_id, anio) WHERE estado = 'aprobado';

CREATE TABLE presupuesto_importes (
    licencia_id    integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                   REFERENCES licencias ON DELETE CASCADE,
    presupuesto_id bigint NOT NULL REFERENCES presupuestos ON DELETE CASCADE,
    cuenta         text NOT NULL,
    centro         text NOT NULL DEFAULT '',      -- empty: the whole company
    mes            integer NOT NULL CHECK (mes BETWEEN 1 AND 12),
    importe        numeric(16, 2) NOT NULL,
    PRIMARY KEY (presupuesto_id, cuenta, centro, mes)
);

DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['presupuestos', 'presupuesto_importes'] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
        EXECUTE format($p$CREATE POLICY licencia ON %I
            USING (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer)
            WITH CHECK (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer)$p$, t);
    END LOOP;
END $$;

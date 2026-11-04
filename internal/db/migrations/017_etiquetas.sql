-- Etiquetas analíticas libres, agrupadas por dimensión (Proyecto, Régimen,
-- Estado comercial...). Son de la licencia (el grupo económico), no de una
-- empresa: sirven igual en todas y en la vista consolidada. Un activo, una
-- unidad inmobiliaria o una letra lleva a lo más una etiqueta por dimensión;
-- un activo componente toma la de su unidad salvo que tenga la suya.

CREATE TABLE etiqueta_dimensiones (
    id          serial PRIMARY KEY,
    licencia_id integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                REFERENCES licencias ON DELETE CASCADE,
    codigo      text NOT NULL,
    nombre      text NOT NULL,
    activo      boolean NOT NULL DEFAULT true,
    UNIQUE (licencia_id, codigo)
);

CREATE TABLE etiquetas (
    id           serial PRIMARY KEY,
    licencia_id  integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                 REFERENCES licencias ON DELETE CASCADE,
    dimension_id integer NOT NULL REFERENCES etiqueta_dimensiones ON DELETE CASCADE,
    codigo       text NOT NULL,
    nombre       text NOT NULL,
    activo       boolean NOT NULL DEFAULT true,
    UNIQUE (dimension_id, codigo)
);

CREATE TABLE etiqueta_asignaciones (
    licencia_id  integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                 REFERENCES licencias ON DELETE CASCADE,
    objeto       text NOT NULL CHECK (objeto IN ('activo', 'unidad', 'letra')),
    objeto_id    bigint NOT NULL,
    dimension_id integer NOT NULL REFERENCES etiqueta_dimensiones ON DELETE CASCADE,
    etiqueta_id  integer NOT NULL REFERENCES etiquetas ON DELETE CASCADE,
    PRIMARY KEY (objeto, objeto_id, dimension_id)
);
CREATE INDEX etiqueta_asignaciones_etiqueta ON etiqueta_asignaciones (etiqueta_id);

DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['etiqueta_dimensiones', 'etiquetas', 'etiqueta_asignaciones'] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
        EXECUTE format('CREATE POLICY licencia ON %I
            USING (licencia_id = NULLIF(current_setting(''app.licencia'', true), '''')::integer)
            WITH CHECK (licencia_id = NULLIF(current_setting(''app.licencia'', true), '''')::integer)', t);
    END LOOP;
END $$;

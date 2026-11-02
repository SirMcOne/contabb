-- Consultas en lenguaje natural: el SQL que genera la IA corre con el rol
-- contabb_ia (solo lectura de tablas contables, sin usuarios, sesiones ni
-- credenciales). Además de la licencia (RLS existente), esta política
-- restrictiva limita a contabb_ia a las empresas del usuario (app.empresas).

DO $$
DECLARE
    t text;
    col text;
BEGIN
    FOREACH t IN ARRAY ARRAY['empresas', 'cuentas', 'anexos', 'comprobantes', 'comprobante_lineas', 'registros',
                             'tablas_generales', 'periodos', 'cpe'] LOOP
        col := CASE WHEN t = 'empresas' THEN 'id' ELSE 'empresa_id' END;
        EXECUTE format('CREATE POLICY ia_empresas ON %I AS RESTRICTIVE FOR SELECT
                        USING (current_user <> ''contabb_ia''
                               OR %I = ANY (string_to_array(NULLIF(current_setting(''app.empresas'', true), ''''), '','')::integer[]))',
                       t, col);
    END LOOP;
END $$;

-- bitácora de consultas
CREATE TABLE ia_consultas (
    id          bigserial PRIMARY KEY,
    licencia_id integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                REFERENCES licencias ON DELETE CASCADE,
    empresa_id  integer REFERENCES empresas ON DELETE SET NULL,
    usuario_id  integer REFERENCES usuarios ON DELETE SET NULL,
    pregunta    text NOT NULL,
    sql         text NOT NULL DEFAULT '',
    filas       integer NOT NULL DEFAULT 0,
    error       text NOT NULL DEFAULT '',
    creado      timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ia_consultas_licencia ON ia_consultas (licencia_id, creado);
ALTER TABLE ia_consultas ENABLE ROW LEVEL SECURITY;
ALTER TABLE ia_consultas FORCE ROW LEVEL SECURITY;
CREATE POLICY licencia ON ia_consultas
    USING (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer)
    WITH CHECK (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer);

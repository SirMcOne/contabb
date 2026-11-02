-- Licencias: cada cliente de la plataforma (un contador, un grupo de
-- empresas) comparte la base con los demás y solo ve sus propios datos.
-- Toda tabla con datos de un cliente lleva licencia_id, y la seguridad por
-- filas (RLS) la compara con la licencia de la sesión (app.licencia).

CREATE TABLE licencias (
    id         serial PRIMARY KEY,
    codigo     text NOT NULL UNIQUE CHECK (codigo ~ '^[a-z0-9]{1,8}$'),
    nombre     text NOT NULL,
    subdominio text UNIQUE CHECK (subdominio ~ '^[a-z0-9]{1,8}$'),
    plan       text NOT NULL DEFAULT 'mype' CHECK (plan IN ('mype', 'enterprise')),
    activo     boolean NOT NULL DEFAULT true,
    creado     timestamptz NOT NULL DEFAULT now()
);

-- Los datos existentes pasan a una primera licencia.
INSERT INTO licencias (codigo, nombre)
SELECT 'inicial', 'LICENCIA INICIAL'
WHERE EXISTS (SELECT 1 FROM empresas) OR EXISTS (SELECT 1 FROM usuarios);

DO $$
DECLARE
    t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['empresas', 'usuarios', 'sesiones', 'tipos_cambio', 'tablas_generales', 'cuentas', 'anexos',
                             'periodos', 'correlativos', 'comprobantes', 'comprobante_lineas', 'registros'] LOOP
        EXECUTE format('ALTER TABLE %I ADD COLUMN licencia_id integer REFERENCES licencias ON DELETE CASCADE', t);
        EXECUTE format('UPDATE %I SET licencia_id = (SELECT id FROM licencias WHERE codigo = ''inicial'')', t);
        -- las filas nuevas toman la licencia de la sesión; sin licencia, el NOT NULL las rechaza
        EXECUTE format('ALTER TABLE %I ALTER COLUMN licencia_id SET NOT NULL,
                        ALTER COLUMN licencia_id SET DEFAULT NULLIF(current_setting(''app.licencia'', true), '''')::integer', t);
    END LOOP;
END $$;

-- Códigos y alias se repiten entre licencias; el tipo de cambio es de cada licencia.
ALTER TABLE empresas DROP CONSTRAINT empresas_codigo_key;
ALTER TABLE empresas ADD CONSTRAINT empresas_codigo_key UNIQUE (licencia_id, codigo);
ALTER TABLE usuarios DROP CONSTRAINT usuarios_alias_key;
ALTER TABLE usuarios ADD CONSTRAINT usuarios_alias_key UNIQUE (licencia_id, alias);
ALTER TABLE tipos_cambio DROP CONSTRAINT tipos_cambio_pkey;
ALTER TABLE tipos_cambio ADD PRIMARY KEY (licencia_id, moneda, fecha);

-- Permisos: el administrador de la licencia puede todo; los demás usuarios,
-- solo las acciones de su lista y en las empresas asignadas.
ALTER TABLE usuarios ADD COLUMN es_admin boolean NOT NULL DEFAULT false;
ALTER TABLE usuarios ADD COLUMN permisos text[] NOT NULL DEFAULT '{}';
UPDATE usuarios SET es_admin = (rol = 'admin'),
    permisos = CASE rol WHEN 'contador' THEN ARRAY['comprobantes', 'anular', 'documentos', 'anexos', 'tipo_cambio']
                        ELSE '{}' END;
ALTER TABLE usuarios DROP COLUMN rol;

CREATE TABLE usuario_empresas (
    licencia_id integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                REFERENCES licencias ON DELETE CASCADE,
    usuario_id  integer NOT NULL REFERENCES usuarios ON DELETE CASCADE,
    empresa_id  integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    PRIMARY KEY (usuario_id, empresa_id)
);
INSERT INTO usuario_empresas (licencia_id, usuario_id, empresa_id)
SELECT u.licencia_id, u.id, e.id FROM usuarios u JOIN empresas e ON e.licencia_id = u.licencia_id WHERE NOT u.es_admin;

-- Seguridad por filas. sesiones queda fuera: se busca por su token secreto
-- antes de conocer la licencia, y no guarda datos contables.
DO $$
DECLARE
    t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['empresas', 'usuarios', 'usuario_empresas', 'tipos_cambio', 'tablas_generales', 'cuentas',
                             'anexos', 'periodos', 'correlativos', 'comprobantes', 'comprobante_lineas', 'registros'] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
        EXECUTE format('CREATE POLICY licencia ON %I
                        USING (licencia_id = NULLIF(current_setting(''app.licencia'', true), '''')::integer)
                        WITH CHECK (licencia_id = NULLIF(current_setting(''app.licencia'', true), '''')::integer)', t);
    END LOOP;
END $$;

CREATE INDEX sesiones_licencia ON sesiones (licencia_id);

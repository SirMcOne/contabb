-- Facturación electrónica: configuración por empresa, series, catálogo de
-- productos y comprobantes emitidos. Las credenciales (token del OSE,
-- clave SOL, certificado) se guardan cifradas con la clave maestra del
-- servidor (CONTABB_CLAVE_MAESTRA); la base nunca las tiene en claro.

ALTER TABLE anexos ADD COLUMN direccion text NOT NULL DEFAULT '';
ALTER TABLE anexos ADD COLUMN email text NOT NULL DEFAULT '';

CREATE TABLE facturacion_config (
    licencia_id       integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                      REFERENCES licencias ON DELETE CASCADE,
    empresa_id        integer PRIMARY KEY REFERENCES empresas ON DELETE CASCADE,
    canal             text NOT NULL DEFAULT '' CHECK (canal IN ('', 'nubefact', 'sunat')),
    ambiente          text NOT NULL DEFAULT 'beta' CHECK (ambiente IN ('beta', 'produccion')),
    nubefact_ruta     text NOT NULL DEFAULT '',
    nubefact_token    bytea,
    sol_usuario       text NOT NULL DEFAULT '',
    sol_clave         bytea,
    certificado       bytea,
    certificado_clave bytea,
    enviar_cliente    boolean NOT NULL DEFAULT false,
    formato_pdf       text NOT NULL DEFAULT '',
    -- asiento de provisión
    subdiario         text NOT NULL DEFAULT '',
    cta_cobrar_mn     text NOT NULL DEFAULT '',
    cta_cobrar_me     text NOT NULL DEFAULT '',
    cta_igv           text NOT NULL DEFAULT '',
    cta_ventas        text NOT NULL DEFAULT '',
    cta_isc           text NOT NULL DEFAULT '',
    cta_icbper        text NOT NULL DEFAULT '',
    cta_otros_cargos  text NOT NULL DEFAULT '',
    cta_anticipos     text NOT NULL DEFAULT '',
    cta_percepcion    text NOT NULL DEFAULT ''
);

CREATE TABLE series (
    licencia_id integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                REFERENCES licencias ON DELETE CASCADE,
    empresa_id  integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    serie       text NOT NULL CHECK (serie ~ '^[A-Z0-9]{4}$'),
    tipo        text NOT NULL CHECK (tipo IN ('01', '03', '07', '08')),
    ultimo      integer NOT NULL DEFAULT 0 CHECK (ultimo >= 0),
    activo      boolean NOT NULL DEFAULT true,
    PRIMARY KEY (empresa_id, serie, tipo)
);

CREATE TABLE productos (
    licencia_id    integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                   REFERENCES licencias ON DELETE CASCADE,
    empresa_id     integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    codigo         text NOT NULL,
    descripcion    text NOT NULL,
    unidad         text NOT NULL DEFAULT 'NIU',
    codigo_sunat   text NOT NULL DEFAULT '',
    valor_unitario numeric(22, 10) NOT NULL DEFAULT 0 CHECK (valor_unitario >= 0), -- sin IGV
    moneda         text NOT NULL DEFAULT 'PEN',
    tipo_igv       integer NOT NULL DEFAULT 1,
    cuenta_ventas  text NOT NULL DEFAULT '',
    activo         boolean NOT NULL DEFAULT true,
    PRIMARY KEY (empresa_id, codigo)
);

-- datos guarda el comprobante completo (cabecera, ítems, cuotas, guías y
-- totales calculados); las columnas sueltas sirven para listar y buscar.
CREATE TABLE cpe (
    id                bigserial PRIMARY KEY,
    licencia_id       integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                      REFERENCES licencias ON DELETE CASCADE,
    empresa_id        integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    tipo              text NOT NULL CHECK (tipo IN ('01', '03', '07', '08')),
    serie             text NOT NULL,
    numero            integer,                    -- se asigna al emitir
    fecha_emision     date NOT NULL,
    cliente_doc       text NOT NULL DEFAULT '',
    cliente_nombre    text NOT NULL DEFAULT '',
    moneda            text NOT NULL,
    total             numeric(16, 2) NOT NULL DEFAULT 0,
    estado            text NOT NULL DEFAULT 'borrador'
                      CHECK (estado IN ('borrador', 'pendiente', 'aceptado', 'rechazado', 'baja_pendiente', 'anulado')),
    canal             text NOT NULL DEFAULT '',
    datos             jsonb NOT NULL,
    respuesta         jsonb,
    enlace_pdf        text NOT NULL DEFAULT '',
    enlace_xml        text NOT NULL DEFAULT '',
    enlace_cdr        text NOT NULL DEFAULT '',
    sunat_codigo      text NOT NULL DEFAULT '',
    sunat_descripcion text NOT NULL DEFAULT '',
    motivo_baja       text NOT NULL DEFAULT '',
    comprobante_id    bigint REFERENCES comprobantes ON DELETE SET NULL, -- asiento de provisión
    usuario_id        integer REFERENCES usuarios ON DELETE SET NULL,
    creado            timestamptz NOT NULL DEFAULT now(),
    modificado        timestamptz NOT NULL DEFAULT now(),
    UNIQUE (empresa_id, tipo, serie, numero)
);
CREATE INDEX cpe_periodo ON cpe (empresa_id, fecha_emision);

DO $$
DECLARE
    t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['facturacion_config', 'series', 'productos', 'cpe'] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
        EXECUTE format('CREATE POLICY licencia ON %I
                        USING (licencia_id = NULLIF(current_setting(''app.licencia'', true), '''')::integer)
                        WITH CHECK (licencia_id = NULLIF(current_setting(''app.licencia'', true), '''')::integer)', t);
    END LOOP;
END $$;

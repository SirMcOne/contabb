-- Guías de remisión electrónicas remitente (tipo 09). Usan las mismas
-- series y el mismo canal que los comprobantes; por envío directo van a la
-- API REST de SUNAT, que responde con un ticket. datos guarda la guía
-- completa; las columnas sueltas sirven para listar y buscar.

ALTER TABLE series DROP CONSTRAINT series_tipo_check;
ALTER TABLE series ADD CONSTRAINT series_tipo_check CHECK (tipo IN ('01', '03', '07', '08', '09'));

CREATE TABLE guias (
    id                  bigserial PRIMARY KEY,
    licencia_id         integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                        REFERENCES licencias ON DELETE CASCADE,
    empresa_id          integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    tipo                text NOT NULL DEFAULT '09' CHECK (tipo IN ('09')),
    serie               text NOT NULL,
    numero              integer,                    -- se asigna al emitir
    fecha_emision       date NOT NULL,
    fecha_traslado      date NOT NULL,
    destinatario_doc    text NOT NULL DEFAULT '',
    destinatario_nombre text NOT NULL DEFAULT '',
    estado              text NOT NULL DEFAULT 'borrador'
                        CHECK (estado IN ('borrador', 'pendiente', 'aceptado', 'rechazado', 'anulado')),
    canal               text NOT NULL DEFAULT '',
    ambiente            text NOT NULL DEFAULT '',
    datos               jsonb NOT NULL,
    respuesta           jsonb,
    ticket              text NOT NULL DEFAULT '',
    enlace_pdf          text NOT NULL DEFAULT '',
    enlace_xml          text NOT NULL DEFAULT '',
    enlace_cdr          text NOT NULL DEFAULT '',
    enlace_qr           text NOT NULL DEFAULT '',  -- consulta de la guía en SUNAT, va en el QR
    sunat_codigo        text NOT NULL DEFAULT '',
    sunat_descripcion   text NOT NULL DEFAULT '',
    motivo_baja         text NOT NULL DEFAULT '',
    xml_firmado         bytea,
    cdr                 bytea,
    hash                text NOT NULL DEFAULT '',
    cpe_id              bigint REFERENCES cpe ON DELETE SET NULL, -- comprobante del que se generó
    usuario_id          integer REFERENCES usuarios ON DELETE SET NULL,
    creado              timestamptz NOT NULL DEFAULT now(),
    modificado          timestamptz NOT NULL DEFAULT now(),
    UNIQUE (empresa_id, tipo, serie, numero)
);
CREATE INDEX guias_periodo ON guias (empresa_id, fecha_emision);

ALTER TABLE guias ENABLE ROW LEVEL SECURITY;
ALTER TABLE guias FORCE ROW LEVEL SECURITY;
CREATE POLICY licencia ON guias
    USING (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer)
    WITH CHECK (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer);

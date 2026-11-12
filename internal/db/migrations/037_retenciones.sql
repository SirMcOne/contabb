-- Comprobantes de retención electrónicos (tipo 20): los emite la empresa
-- agente de retención al pagar las facturas de un proveedor, desde la
-- programación de pago que retuvo el IGV. Se envían directo a SUNAT.

ALTER TABLE series DROP CONSTRAINT series_tipo_check;
ALTER TABLE series ADD CONSTRAINT series_tipo_check CHECK (tipo IN ('01', '03', '07', '08', '09', '20'));

CREATE TABLE retenciones (
    licencia_id       integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                      REFERENCES licencias ON DELETE CASCADE,
    id                bigserial PRIMARY KEY,
    empresa_id        integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    serie             text NOT NULL,
    numero            integer,                          -- given when it is sent
    fecha             date NOT NULL,
    proveedor_doc     text NOT NULL,
    proveedor_nombre  text NOT NULL,
    programacion_id   bigint REFERENCES programaciones_pago ON DELETE SET NULL,
    total_retenido    numeric(14, 2) NOT NULL,
    total_pagado      numeric(14, 2) NOT NULL,
    datos             jsonb NOT NULL,
    estado            text NOT NULL DEFAULT 'borrador'
                      CHECK (estado IN ('borrador', 'aceptado', 'rechazado', 'baja_pendiente', 'anulado')),
    ambiente          text NOT NULL DEFAULT '',
    sunat_codigo      text NOT NULL DEFAULT '',
    sunat_descripcion text NOT NULL DEFAULT '',
    hash              text NOT NULL DEFAULT '',
    xml_firmado       bytea,
    cdr               bytea,
    ticket_baja       text NOT NULL DEFAULT '',
    motivo_baja       text NOT NULL DEFAULT '',
    usuario_id        integer REFERENCES usuarios ON DELETE SET NULL,
    creado            timestamptz NOT NULL DEFAULT now(),
    modificado        timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX retenciones_numero ON retenciones (empresa_id, serie, numero) WHERE numero IS NOT NULL;
CREATE INDEX retenciones_programacion ON retenciones (programacion_id) WHERE programacion_id IS NOT NULL;

ALTER TABLE retenciones ENABLE ROW LEVEL SECURITY;
ALTER TABLE retenciones FORCE ROW LEVEL SECURITY;
CREATE POLICY licencia ON retenciones
    USING (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer)
    WITH CHECK (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer);

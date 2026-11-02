-- Bajas por envío directo: SUNAT responde con un ticket que se consulta
-- después. Las comunicaciones de baja (RA) y resúmenes diarios (RC) llevan
-- un correlativo por empresa, tipo y día de envío.

ALTER TABLE cpe ADD COLUMN ticket_baja text NOT NULL DEFAULT '';
ALTER TABLE cpe ADD COLUMN id_baja     text NOT NULL DEFAULT '';
ALTER TABLE cpe ADD COLUMN cdr_baja    bytea;

CREATE TABLE correlativos_baja (
    licencia_id integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                REFERENCES licencias ON DELETE CASCADE,
    empresa_id  integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    tipo        text NOT NULL CHECK (tipo IN ('RA', 'RC')),
    fecha       date NOT NULL,
    ultimo      integer NOT NULL DEFAULT 0,
    PRIMARY KEY (empresa_id, tipo, fecha)
);
ALTER TABLE correlativos_baja ENABLE ROW LEVEL SECURITY;
ALTER TABLE correlativos_baja FORCE ROW LEVEL SECURITY;
CREATE POLICY licencia ON correlativos_baja
    USING (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer)
    WITH CHECK (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer);

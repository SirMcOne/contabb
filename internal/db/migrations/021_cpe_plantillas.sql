-- Plantillas de venta: un detalle de ítems con nombre, sin tipo de
-- comprobante, que se carga al emitir uno.
CREATE TABLE cpe_plantillas (
    licencia_id   integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                  REFERENCES licencias ON DELETE CASCADE,
    id            bigserial PRIMARY KEY,
    empresa_id    integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    nombre        text NOT NULL,
    observaciones text NOT NULL DEFAULT '',
    items         jsonb NOT NULL,
    modificado    timestamptz NOT NULL DEFAULT now(),
    UNIQUE (empresa_id, nombre)
);

ALTER TABLE cpe_plantillas ENABLE ROW LEVEL SECURITY;
ALTER TABLE cpe_plantillas FORCE ROW LEVEL SECURITY;
CREATE POLICY licencia ON cpe_plantillas
    USING (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer)
    WITH CHECK (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer);

-- Fase T1a: la tasa del IGV por empresa y periodo. Sin tramos la tasa es
-- 18 %; un tramo (por ejemplo, la tasa especial de las MYPE de restaurantes
-- y hoteles) rige para los comprobantes emitidos entre sus fechas.

CREATE TABLE tasas_igv (
    licencia_id integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                REFERENCES licencias ON DELETE CASCADE,
    id          bigserial PRIMARY KEY,
    empresa_id  integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    desde       date NOT NULL,
    hasta       date,                -- null: in force
    porcentaje  numeric(5, 2) NOT NULL CHECK (porcentaje > 0 AND porcentaje <= 18),
    base_legal  text NOT NULL DEFAULT '',
    creado      timestamptz NOT NULL DEFAULT now(),
    CHECK (hasta IS NULL OR hasta >= desde)
);
CREATE INDEX tasas_igv_empresa ON tasas_igv (empresa_id, desde);

ALTER TABLE tasas_igv ENABLE ROW LEVEL SECURITY;
ALTER TABLE tasas_igv FORCE ROW LEVEL SECURITY;
CREATE POLICY licencia ON tasas_igv
    USING (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer)
    WITH CHECK (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer);

-- Punto de venta multirrubro, fase 1: almacén por caja y por producto,
-- áreas de venta (cocina, bar, mostrador) con su centro de costo, código de
-- barras, control de stock al vender y la diferencia de arqueo contabilizada.

CREATE TABLE pos_areas (
    licencia_id  integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                 REFERENCES licencias ON DELETE CASCADE,
    empresa_id   integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    codigo       text NOT NULL,
    descripcion  text NOT NULL,
    centro_costo text NOT NULL DEFAULT '',   -- copied to the sales line of its items
    almacen      text NOT NULL DEFAULT '',   -- where its goods leave from, before the till's
    comanda      boolean NOT NULL DEFAULT false, -- prints kitchen tickets (phase 4)
    activo       boolean NOT NULL DEFAULT true,
    PRIMARY KEY (empresa_id, codigo)
);

-- an item's area wins over its category's; its sales warehouse over the till's
ALTER TABLE catalogo_categorias ADD COLUMN area text NOT NULL DEFAULT '';
ALTER TABLE productos ADD COLUMN area text NOT NULL DEFAULT '';
ALTER TABLE productos ADD COLUMN almacen_venta text NOT NULL DEFAULT '';
ALTER TABLE productos ADD COLUMN codigo_barras text NOT NULL DEFAULT '';
CREATE UNIQUE INDEX productos_codigo_barras ON productos (empresa_id, codigo_barras) WHERE codigo_barras <> '';

-- empty: the warehouse of the inventory setup
ALTER TABLE pos_cajas ADD COLUMN almacen text NOT NULL DEFAULT '';

ALTER TABLE pos_config ADD COLUMN cta_faltante text NOT NULL DEFAULT '';  -- cash short at the count (659 or 141)
ALTER TABLE pos_config ADD COLUMN cta_sobrante text NOT NULL DEFAULT '';  -- cash over (759)
ALTER TABLE pos_config ADD COLUMN stock text NOT NULL DEFAULT 'permitir'
    CHECK (stock IN ('permitir', 'avisar', 'bloquear'));

ALTER TABLE pos_turnos ADD COLUMN diferencia_comprobante_id bigint REFERENCES comprobantes ON DELETE SET NULL;

DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['pos_areas'] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
        EXECUTE format($p$CREATE POLICY licencia ON %I
            USING (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer)
            WITH CHECK (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer)$p$, t);
    END LOOP;
END $$;

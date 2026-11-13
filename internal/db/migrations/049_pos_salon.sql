-- Punto de venta multirrubro, fase 4: restaurante. Mesas, pedidos por mesa,
-- para llevar o delivery, rondas que se envían a cocina como comandas por
-- área, precuenta y cuenta dividida (cobro parcial de un pedido).

-- what a till offers: directa (counter), llevar, delivery, salon (tables)
ALTER TABLE pos_cajas ADD COLUMN modalidades text[] NOT NULL DEFAULT '{directa}';

CREATE TABLE pos_mesas (
    licencia_id integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                REFERENCES licencias ON DELETE CASCADE,
    id          serial PRIMARY KEY,
    empresa_id  integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    codigo      text NOT NULL,
    nombre      text NOT NULL,
    zona        text NOT NULL DEFAULT '',    -- salón, terraza, barra…
    capacidad   integer NOT NULL DEFAULT 0,
    activo      boolean NOT NULL DEFAULT true,
    UNIQUE (empresa_id, codigo)
);

ALTER TABLE pos_pedidos ADD COLUMN mesa_id integer REFERENCES pos_mesas;
ALTER TABLE pos_pedidos ADD COLUMN personas integer NOT NULL DEFAULT 0;
ALTER TABLE pos_pedidos ADD COLUMN mozo_id integer REFERENCES usuarios ON DELETE SET NULL;
-- a table has one open order
CREATE UNIQUE INDEX pos_pedidos_mesa ON pos_pedidos (mesa_id) WHERE estado = 'abierto' AND mesa_id IS NOT NULL;

ALTER TABLE pos_pedido_lineas ADD COLUMN area text NOT NULL DEFAULT '';
ALTER TABLE pos_pedido_lineas ADD COLUMN ronda integer NOT NULL DEFAULT 0;     -- 0: not sent to the kitchen yet
ALTER TABLE pos_pedido_lineas ADD COLUMN enviado timestamptz;
ALTER TABLE pos_pedido_lineas ADD COLUMN anulada_por integer REFERENCES usuarios ON DELETE SET NULL;
ALTER TABLE pos_pedido_lineas ADD COLUMN motivo text NOT NULL DEFAULT '';      -- why a line sent to the kitchen was voided

-- a kitchen ticket: the lines of one round for one area
CREATE TABLE pos_comandas (
    licencia_id integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                REFERENCES licencias ON DELETE CASCADE,
    id          bigserial PRIMARY KEY,
    empresa_id  integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    pedido_id   bigint NOT NULL REFERENCES pos_pedidos ON DELETE CASCADE,
    area        text NOT NULL DEFAULT '',
    ronda       integer NOT NULL,
    creado      timestamptz NOT NULL DEFAULT now(),
    lista       timestamptz                    -- marked ready on the kitchen screen
);
CREATE INDEX pos_comandas_pendientes ON pos_comandas (empresa_id, area) WHERE lista IS NULL;

-- a service item added to delivery orders (delivery fee)
ALTER TABLE pos_config ADD COLUMN producto_recargo text NOT NULL DEFAULT '';

DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['pos_mesas', 'pos_comandas'] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
        EXECUTE format($p$CREATE POLICY licencia ON %I
            USING (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer)
            WITH CHECK (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer)$p$, t);
    END LOOP;
END $$;

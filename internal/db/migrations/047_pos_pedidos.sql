-- Punto de venta multirrubro, fase 2: cuentas en espera (pedidos de la caja
-- que se cobran después), vista en cuadrícula, ancho del ticket y lista de
-- precios elegida al vender.

ALTER TABLE pos_cajas ADD COLUMN vista text NOT NULL DEFAULT 'lista' CHECK (vista IN ('lista', 'cuadricula'));
ALTER TABLE pos_cajas ADD COLUMN ancho_ticket integer NOT NULL DEFAULT 80 CHECK (ancho_ticket IN (58, 80));

CREATE TABLE pos_pedidos (
    licencia_id    integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                   REFERENCES licencias ON DELETE CASCADE,
    id             bigserial PRIMARY KEY,
    empresa_id     integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    caja_id        integer NOT NULL REFERENCES pos_cajas,
    numero         integer NOT NULL,             -- per company, shown as P-000123
    modalidad      text NOT NULL DEFAULT 'directa'
                   CHECK (modalidad IN ('directa', 'llevar', 'delivery', 'salon')),
    referencia     text NOT NULL DEFAULT '',     -- who it is for: a name, a table later
    tipo           text NOT NULL DEFAULT '03',   -- the voucher it will take
    cliente_doc    text NOT NULL DEFAULT '',
    cliente_nombre text NOT NULL DEFAULT '',
    telefono       text NOT NULL DEFAULT '',
    direccion      text NOT NULL DEFAULT '',
    lista          text NOT NULL DEFAULT '',     -- price list chosen at the till; empty: the till's
    estado         text NOT NULL DEFAULT 'abierto' CHECK (estado IN ('abierto', 'cobrado', 'anulado')),
    usuario_id     integer REFERENCES usuarios ON DELETE SET NULL,
    creado         timestamptz NOT NULL DEFAULT now(),
    cerrado        timestamptz,
    UNIQUE (empresa_id, numero)
);
CREATE INDEX pos_pedidos_abiertos ON pos_pedidos (caja_id) WHERE estado = 'abierto';

-- the price is not kept: it comes from the price list when charged
CREATE TABLE pos_pedido_lineas (
    licencia_id integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                REFERENCES licencias ON DELETE CASCADE,
    pedido_id   bigint NOT NULL REFERENCES pos_pedidos ON DELETE CASCADE,
    linea       integer NOT NULL,
    producto    text NOT NULL,
    cantidad    numeric(22, 10) NOT NULL CHECK (cantidad > 0),
    cobrada     numeric(22, 10) NOT NULL DEFAULT 0,  -- quantity already charged
    almacen     text NOT NULL DEFAULT '',
    nota        text NOT NULL DEFAULT '',
    anulada     boolean NOT NULL DEFAULT false,
    PRIMARY KEY (pedido_id, linea)
);

ALTER TABLE pos_ventas ADD COLUMN pedido_id bigint REFERENCES pos_pedidos;
ALTER TABLE pos_ventas ADD COLUMN lista text NOT NULL DEFAULT '';

DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['pos_pedidos', 'pos_pedido_lineas'] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
        EXECUTE format($p$CREATE POLICY licencia ON %I
            USING (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer)
            WITH CHECK (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer)$p$, t);
    END LOOP;
END $$;

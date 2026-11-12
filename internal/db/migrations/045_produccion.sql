-- Producción: recetas (lista de materiales y costos de conversión por lote)
-- y órdenes de producción que, al terminarse, sacan los materiales del
-- almacén (operación 10) e ingresan el producto terminado (operación 19) a
-- su costo real. El costeo mensual contabiliza ambos movimientos.

ALTER TABLE inventario_config
    ADD COLUMN cta_consumo    text NOT NULL DEFAULT '',   -- debited with the materials consumed
    ADD COLUMN cta_produccion text NOT NULL DEFAULT '';   -- credited with the goods finished (71)

CREATE TABLE recetas (
    licencia_id integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                REFERENCES licencias ON DELETE CASCADE,
    id          bigserial PRIMARY KEY,
    empresa_id  integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    producto    text NOT NULL,                     -- what it makes
    nombre      text NOT NULL,
    cantidad    numeric(14, 4) NOT NULL CHECK (cantidad > 0), -- a batch yields this much
    mano_obra   numeric(16, 2) NOT NULL DEFAULT 0 CHECK (mano_obra >= 0),  -- per batch
    indirectos  numeric(16, 2) NOT NULL DEFAULT 0 CHECK (indirectos >= 0), -- overhead per batch
    activo      boolean NOT NULL DEFAULT true,
    notas       text NOT NULL DEFAULT '',
    UNIQUE (empresa_id, producto, nombre)
);

CREATE TABLE receta_insumos (
    licencia_id integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                REFERENCES licencias ON DELETE CASCADE,
    receta_id   bigint NOT NULL REFERENCES recetas ON DELETE CASCADE,
    linea       integer NOT NULL,
    producto    text NOT NULL,
    cantidad    numeric(14, 4) NOT NULL CHECK (cantidad > 0), -- per batch
    merma       numeric(6, 2) NOT NULL DEFAULT 0 CHECK (merma >= 0 AND merma < 100), -- % lost on the way
    PRIMARY KEY (receta_id, linea)
);

CREATE TABLE produccion_ordenes (
    licencia_id      integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                     REFERENCES licencias ON DELETE CASCADE,
    id               bigserial PRIMARY KEY,
    empresa_id       integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    numero           integer NOT NULL,
    fecha            date NOT NULL,
    receta_id        bigint NOT NULL REFERENCES recetas,
    producto         text NOT NULL,
    cantidad         numeric(14, 4) NOT NULL CHECK (cantidad > 0), -- planned
    almacen_insumos  text NOT NULL,
    almacen_producto text NOT NULL,
    estado           text NOT NULL DEFAULT 'planificada' CHECK (estado IN ('planificada', 'terminada', 'anulada')),
    producida        numeric(14, 4),
    lote             text NOT NULL DEFAULT '',
    vencimiento      date,
    costo_materiales numeric(16, 2) NOT NULL DEFAULT 0,
    costo_conversion numeric(16, 2) NOT NULL DEFAULT 0, -- labour and overhead
    salida_id        bigint REFERENCES inventario_movimientos,
    entrada_id       bigint REFERENCES inventario_movimientos,
    terminada        date,
    observaciones    text NOT NULL DEFAULT '',
    usuario_id       integer REFERENCES usuarios ON DELETE SET NULL,
    creado           timestamptz NOT NULL DEFAULT now(),
    UNIQUE (empresa_id, numero)
);

-- What an order should use (the recipe scaled, with its waste) and what it used.
CREATE TABLE produccion_consumos (
    licencia_id integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                REFERENCES licencias ON DELETE CASCADE,
    orden_id    bigint NOT NULL REFERENCES produccion_ordenes ON DELETE CASCADE,
    linea       integer NOT NULL,
    producto    text NOT NULL,
    estandar    numeric(14, 4) NOT NULL,
    real        numeric(14, 4),
    PRIMARY KEY (orden_id, linea)
);

DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['recetas', 'receta_insumos', 'produccion_ordenes', 'produccion_consumos'] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
        EXECUTE format($p$CREATE POLICY licencia ON %I
            USING (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer)
            WITH CHECK (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer)$p$, t);
    END LOOP;
END $$;

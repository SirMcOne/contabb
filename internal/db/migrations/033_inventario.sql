-- Inventarios (opcional por empresa): almacenes, movimientos manuales,
-- lotes, tomas de inventario y el costeo mensual. El kardex se calcula de
-- estos movimientos y de los documentos que ya existen: las recepciones de
-- las órdenes de compra, las guías de remisión de venta y los comprobantes
-- electrónicos vendidos sin guía.

CREATE TABLE inventario_config (
    licencia_id       integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                      REFERENCES licencias ON DELETE CASCADE,
    empresa_id        integer PRIMARY KEY REFERENCES empresas ON DELETE CASCADE,
    metodo            text NOT NULL DEFAULT 'promedio' CHECK (metodo IN ('promedio', 'peps')),
    desde             date,                               -- documents before it do not move stock
    almacen           text NOT NULL DEFAULT '',           -- where receptions and sales move stock
    subdiario         text NOT NULL DEFAULT '',           -- the monthly cost entry's
    cta_faltantes     text NOT NULL DEFAULT '',           -- count shortages (659)
    cta_sobrantes     text NOT NULL DEFAULT '',           -- count surpluses (759)
    cta_otras_salidas text NOT NULL DEFAULT ''            -- shrinkage, withdrawals, donations… (659)
);

CREATE TABLE almacenes (
    licencia_id     integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                    REFERENCES licencias ON DELETE CASCADE,
    empresa_id      integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    codigo          text NOT NULL,
    descripcion     text NOT NULL,
    direccion       text NOT NULL DEFAULT '',
    establecimiento text NOT NULL DEFAULT '0000',          -- SUNAT annex code, for the PLE
    activo          boolean NOT NULL DEFAULT true,
    PRIMARY KEY (empresa_id, codigo)
);

ALTER TABLE productos
    ADD COLUMN stock_minimo numeric(22, 10) NOT NULL DEFAULT 0,
    ADD COLUMN lotes        boolean NOT NULL DEFAULT false;   -- stock kept by lot

ALTER TABLE recepciones ADD COLUMN almacen text NOT NULL DEFAULT '';
ALTER TABLE recepciones_lineas
    ADD COLUMN lote        text NOT NULL DEFAULT '',
    ADD COLUMN vencimiento date;

-- Movimientos registered by hand: entries, exits and transfers.
CREATE TABLE inventario_movimientos (
    licencia_id     integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                    REFERENCES licencias ON DELETE CASCADE,
    id              bigserial PRIMARY KEY,
    empresa_id      integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    numero          integer NOT NULL,
    fecha           date NOT NULL,
    tipo            char(1) NOT NULL CHECK (tipo IN ('E', 'S', 'T')), -- entry, exit, transfer
    operacion       text NOT NULL,                     -- SUNAT table 12
    almacen         text NOT NULL,
    almacen_destino text NOT NULL DEFAULT '',          -- transfers
    doc_tipo        text NOT NULL DEFAULT '00',        -- SUNAT table 10
    doc_serie       text NOT NULL DEFAULT '',
    doc_numero      text NOT NULL DEFAULT '',
    glosa           text NOT NULL DEFAULT '',
    origen          text NOT NULL DEFAULT '',          -- '' by hand, 'toma' from a physical count
    anulado         boolean NOT NULL DEFAULT false,
    usuario_id      integer,
    creado          timestamptz NOT NULL DEFAULT now(),
    UNIQUE (empresa_id, numero)
);

CREATE INDEX inventario_movimientos_fecha ON inventario_movimientos (empresa_id, fecha);

CREATE TABLE inventario_movimientos_lineas (
    licencia_id    integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                   REFERENCES licencias ON DELETE CASCADE,
    movimiento_id  bigint NOT NULL REFERENCES inventario_movimientos ON DELETE CASCADE,
    linea          integer NOT NULL,
    producto       text NOT NULL,
    lote           text NOT NULL DEFAULT '',
    vencimiento    date,
    cantidad       numeric(22, 10) NOT NULL CHECK (cantidad > 0),
    costo_unitario numeric(22, 10),                    -- entries; NULL: at the running cost
    PRIMARY KEY (movimiento_id, linea)
);

-- Tomas de inventario: physical counts of a warehouse; closing one posts
-- the differences as an adjustment (table 12, 28).
CREATE TABLE tomas_inventario (
    licencia_id   integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                  REFERENCES licencias ON DELETE CASCADE,
    id            bigserial PRIMARY KEY,
    empresa_id    integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    numero        integer NOT NULL,
    fecha         date NOT NULL,
    almacen       text NOT NULL,
    estado        text NOT NULL DEFAULT 'abierta' CHECK (estado IN ('abierta', 'cerrada', 'anulada')),
    observaciones text NOT NULL DEFAULT '',
    usuario_id    integer,
    creado        timestamptz NOT NULL DEFAULT now(),
    UNIQUE (empresa_id, numero)
);

CREATE TABLE tomas_inventario_lineas (
    licencia_id integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                REFERENCES licencias ON DELETE CASCADE,
    toma_id     bigint NOT NULL REFERENCES tomas_inventario ON DELETE CASCADE,
    producto    text NOT NULL,
    lote        text NOT NULL DEFAULT '',
    sistema     numeric(22, 10) NOT NULL,              -- the stock when the count began
    contado     numeric(22, 10),                       -- NULL: not counted yet
    PRIMARY KEY (toma_id, producto, lote)
);

-- the adjustments (an entry for surpluses, an exit for shortages) of a closed count
ALTER TABLE inventario_movimientos ADD COLUMN toma_id bigint REFERENCES tomas_inventario ON DELETE CASCADE;

-- The monthly cost entry (cost of sales, shortages, surpluses and other exits).
CREATE TABLE inventario_costeos (
    licencia_id    integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                   REFERENCES licencias ON DELETE CASCADE,
    empresa_id     integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    anio           integer NOT NULL,
    mes            integer NOT NULL CHECK (mes BETWEEN 1 AND 12),
    comprobante_id bigint REFERENCES comprobantes ON DELETE SET NULL,
    calculado      timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (empresa_id, anio, mes)
);

DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['inventario_config', 'almacenes', 'inventario_movimientos', 'inventario_movimientos_lineas',
                             'tomas_inventario', 'tomas_inventario_lineas', 'inventario_costeos'] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
        EXECUTE format($p$CREATE POLICY licencia ON %I
            USING (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer)
            WITH CHECK (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer)$p$, t);
    END LOOP;
END $$;

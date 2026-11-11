-- Sales and purchasing, phase 1: a single catalogue of goods and services
-- (with categories, purchase data and price lists), the purchasing setup,
-- structured lines of the sales orders and quick purchase orders.

-- Categories group items and give them their accounts; an item's own
-- accounts take precedence.
CREATE TABLE catalogo_categorias (
    licencia_id        integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                       REFERENCES licencias ON DELETE CASCADE,
    empresa_id         integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    codigo             text NOT NULL,
    descripcion        text NOT NULL,
    cuenta_ventas      text NOT NULL DEFAULT '', -- 70x
    cuenta_compras     text NOT NULL DEFAULT '', -- 60x, or an expense (63x, 65x)
    cuenta_existencias text NOT NULL DEFAULT '', -- 20x, 24x, 25x (stocked goods)
    cuenta_variacion   text NOT NULL DEFAULT '', -- 61x
    cuenta_costo       text NOT NULL DEFAULT '', -- 69x
    activo             boolean NOT NULL DEFAULT true,
    PRIMARY KEY (empresa_id, codigo)
);

-- tipo: B goods, S services. Only goods can be stocked, and only when the
-- company keeps inventories; the rest are quick items of a sale or purchase.
ALTER TABLE productos
    ADD COLUMN tipo            text NOT NULL DEFAULT 'B' CHECK (tipo IN ('B', 'S')),
    ADD COLUMN inventariable   boolean NOT NULL DEFAULT false,
    ADD COLUMN categoria       text NOT NULL DEFAULT '',
    ADD COLUMN marca           text NOT NULL DEFAULT '',
    ADD COLUMN tipo_existencia text NOT NULL DEFAULT '',  -- SUNAT table 5
    ADD COLUMN valor_compra    numeric(22, 10) NOT NULL DEFAULT 0 CHECK (valor_compra >= 0), -- reference cost, before IGV
    ADD COLUMN cuenta_compras  text NOT NULL DEFAULT '',
    ADD COLUMN detraccion      text NOT NULL DEFAULT '',  -- SUNAT table 54 (goods and services subject to SPOT)
    ADD CONSTRAINT servicio_no_inventariable CHECK (tipo = 'B' OR NOT inventariable);
UPDATE productos SET tipo = 'S' WHERE unidad = 'ZZ';

-- Price lists (wholesale, retail, per customer): values before IGV.
CREATE TABLE listas_precios (
    licencia_id integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                REFERENCES licencias ON DELETE CASCADE,
    empresa_id  integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    codigo      text NOT NULL,
    descripcion text NOT NULL,
    moneda      text NOT NULL DEFAULT 'PEN',
    activo      boolean NOT NULL DEFAULT true,
    PRIMARY KEY (empresa_id, codigo)
);
CREATE TABLE listas_precios_items (
    licencia_id    integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                   REFERENCES licencias ON DELETE CASCADE,
    empresa_id     integer NOT NULL,
    lista          text NOT NULL,
    producto       text NOT NULL,
    valor_unitario numeric(22, 10) NOT NULL CHECK (valor_unitario >= 0),
    PRIMARY KEY (empresa_id, lista, producto),
    FOREIGN KEY (empresa_id, lista) REFERENCES listas_precios ON DELETE CASCADE,
    FOREIGN KEY (empresa_id, producto) REFERENCES productos ON DELETE CASCADE
);

-- Purchasing setup: the entry of a registered purchase and whether the
-- company keeps inventories.
CREATE TABLE compras_config (
    licencia_id    integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                   REFERENCES licencias ON DELETE CASCADE,
    empresa_id     integer PRIMARY KEY REFERENCES empresas ON DELETE CASCADE,
    inventario     boolean NOT NULL DEFAULT false,
    subdiario      text NOT NULL DEFAULT '',  -- purchase register
    cta_pagar_mn   text NOT NULL DEFAULT '',  -- 4212
    cta_pagar_me   text NOT NULL DEFAULT '',
    cta_igv        text NOT NULL DEFAULT '',  -- 40111
    cta_compras    text NOT NULL DEFAULT '',  -- default for items without an account
    condicion_pago text NOT NULL DEFAULT ''   -- proposed on new orders
);

-- Lines of the sales orders, kept from their items for reports and stock.
ALTER TABLE ordenes_venta ADD COLUMN lista_precios text NOT NULL DEFAULT '';
CREATE TABLE ordenes_venta_lineas (
    licencia_id    integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                   REFERENCES licencias ON DELETE CASCADE,
    orden_id       bigint NOT NULL REFERENCES ordenes_venta ON DELETE CASCADE,
    linea          integer NOT NULL,
    producto       text NOT NULL DEFAULT '',
    descripcion    text NOT NULL,
    unidad         text NOT NULL,
    cantidad       numeric(22, 10) NOT NULL,
    valor_unitario numeric(22, 10) NOT NULL,
    subtotal       numeric(14, 2) NOT NULL,
    igv            numeric(14, 2) NOT NULL,
    total          numeric(14, 2) NOT NULL,
    PRIMARY KEY (orden_id, linea)
);
INSERT INTO ordenes_venta_lineas (licencia_id, orden_id, linea, producto, descripcion, unidad, cantidad, valor_unitario, subtotal, igv, total)
SELECT o.licencia_id, o.id, i.n, COALESCE(i.it->>'producto', ''), COALESCE(i.it->>'descripcion', ''), COALESCE(i.it->>'unidad', ''),
       COALESCE(NULLIF(i.it->>'cantidad', ''), '0')::numeric, COALESCE(NULLIF(i.it->>'valor_unitario', ''), '0')::numeric,
       COALESCE(NULLIF(i.it->>'subtotal', ''), '0')::numeric, COALESCE(NULLIF(i.it->>'igv', ''), '0')::numeric,
       COALESCE(NULLIF(i.it->>'total', ''), '0')::numeric
FROM ordenes_venta o, jsonb_array_elements(COALESCE(o.datos->'items', '[]'::jsonb)) WITH ORDINALITY AS i(it, n);

-- Purchase orders: sent to the supplier, then registered as a purchase
-- with the supplier's invoice (comprobante_id is that entry).
CREATE TABLE ordenes_compra (
    licencia_id        integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                       REFERENCES licencias ON DELETE CASCADE,
    id                 bigserial PRIMARY KEY,
    empresa_id         integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    numero             integer NOT NULL,
    fecha              date NOT NULL,
    proveedor_tipo_doc text NOT NULL DEFAULT '6',
    proveedor_doc      text NOT NULL DEFAULT '',
    proveedor_nombre   text NOT NULL,
    proveedor_email    text NOT NULL DEFAULT '',
    moneda             text NOT NULL DEFAULT 'PEN',
    condicion_pago     text NOT NULL DEFAULT '',
    fecha_entrega      date,
    lugar_entrega      text NOT NULL DEFAULT '',
    observaciones      text NOT NULL DEFAULT '',
    gravada            numeric(14, 2) NOT NULL DEFAULT 0,
    no_gravada         numeric(14, 2) NOT NULL DEFAULT 0, -- exempt and unaffected
    igv                numeric(14, 2) NOT NULL DEFAULT 0,
    total              numeric(14, 2) NOT NULL DEFAULT 0,
    anulada            boolean NOT NULL DEFAULT false,
    comprobante_id     bigint REFERENCES comprobantes ON DELETE SET NULL,
    doc_tipo           text NOT NULL DEFAULT '',  -- the supplier's invoice
    doc_numero         text NOT NULL DEFAULT '',
    enviada            timestamptz,
    enviada_a          text NOT NULL DEFAULT '',
    usuario_id         integer,
    creado             timestamptz NOT NULL DEFAULT now(),
    modificado         timestamptz NOT NULL DEFAULT now(),
    UNIQUE (empresa_id, numero)
);
CREATE INDEX ordenes_compra_comprobante ON ordenes_compra (comprobante_id) WHERE comprobante_id IS NOT NULL;
CREATE TABLE ordenes_compra_lineas (
    licencia_id    integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                   REFERENCES licencias ON DELETE CASCADE,
    orden_id       bigint NOT NULL REFERENCES ordenes_compra ON DELETE CASCADE,
    linea          integer NOT NULL,
    producto       text NOT NULL DEFAULT '',
    descripcion    text NOT NULL,
    unidad         text NOT NULL DEFAULT 'NIU',
    cantidad       numeric(22, 10) NOT NULL CHECK (cantidad > 0),
    valor_unitario numeric(22, 10) NOT NULL CHECK (valor_unitario >= 0), -- before IGV
    tipo_igv       integer NOT NULL DEFAULT 1,     -- 1 taxed, 8 exempt, 9 unaffected
    cuenta         text NOT NULL DEFAULT '',       -- empty: the item's, its category's or the setup's
    centro_costo   text NOT NULL DEFAULT '',
    subtotal       numeric(14, 2) NOT NULL,
    igv            numeric(14, 2) NOT NULL,
    total          numeric(14, 2) NOT NULL,
    PRIMARY KEY (orden_id, linea)
);

DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['catalogo_categorias', 'listas_precios', 'listas_precios_items', 'compras_config',
                             'ordenes_venta_lineas', 'ordenes_compra', 'ordenes_compra_lineas'] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
        EXECUTE format($p$CREATE POLICY licencia ON %I
            USING (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer)
            WITH CHECK (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer)$p$, t);
    END LOOP;
END $$;

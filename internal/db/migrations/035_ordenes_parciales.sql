-- Órdenes de venta: facturación y entrega parcial, enlace para el cliente y
-- evidencias de pago.

-- Quantities of each order line invoiced by each voucher. Voided or
-- rejected vouchers do not count; deleting a draft frees its quantities.
CREATE TABLE ordenes_venta_canjes (
    licencia_id integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                REFERENCES licencias ON DELETE CASCADE,
    orden_id    bigint NOT NULL REFERENCES ordenes_venta ON DELETE CASCADE,
    cpe_id      bigint NOT NULL REFERENCES cpe ON DELETE CASCADE,
    linea       integer NOT NULL,
    cantidad    numeric(22, 10) NOT NULL CHECK (cantidad > 0),
    PRIMARY KEY (orden_id, cpe_id, linea)
);
CREATE INDEX ordenes_venta_canjes_cpe ON ordenes_venta_canjes (cpe_id);

INSERT INTO ordenes_venta_canjes (licencia_id, orden_id, cpe_id, linea, cantidad)
SELECT o.licencia_id, o.id, o.cpe_id, l.linea, l.cantidad
FROM ordenes_venta o JOIN ordenes_venta_lineas l ON l.orden_id = o.id
WHERE o.cpe_id IS NOT NULL AND l.cantidad > 0;

ALTER TABLE ordenes_venta DROP COLUMN cpe_id;
ALTER TABLE ordenes_venta
    ADD COLUMN cerrada boolean NOT NULL DEFAULT false, -- the rest of a partly invoiced order will not be invoiced
    ADD COLUMN enlace  text UNIQUE;                    -- token of the customer's link

-- Guías de remisión made from an order: their items carry linea_orden.
ALTER TABLE guias ADD COLUMN orden_id bigint REFERENCES ordenes_venta ON DELETE SET NULL;
CREATE INDEX guias_orden ON guias (orden_id) WHERE orden_id IS NOT NULL;

-- Payment evidence the customer uploads from the order's link.
CREATE TABLE ordenes_venta_pagos (
    licencia_id    integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                   REFERENCES licencias ON DELETE CASCADE,
    id             bigserial PRIMARY KEY,
    empresa_id     integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    orden_id       bigint NOT NULL REFERENCES ordenes_venta ON DELETE CASCADE,
    fecha          date NOT NULL,
    importe        numeric(14, 2) NOT NULL CHECK (importe > 0),
    medio          text NOT NULL DEFAULT '',
    operacion      text NOT NULL DEFAULT '',
    comentario     text NOT NULL DEFAULT '',
    archivo        bytea NOT NULL,
    archivo_nombre text NOT NULL,
    archivo_tipo   text NOT NULL,
    estado         text NOT NULL DEFAULT 'pendiente' CHECK (estado IN ('pendiente', 'aceptado', 'rechazado')),
    nota           text NOT NULL DEFAULT '',
    revisado_por   integer REFERENCES usuarios ON DELETE SET NULL,
    revisado       timestamptz,
    creado         timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ordenes_venta_pagos_orden ON ordenes_venta_pagos (orden_id);

DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['ordenes_venta_canjes', 'ordenes_venta_pagos'] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
        EXECUTE format($p$CREATE POLICY licencia ON %I
            USING (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer)
            WITH CHECK (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer)$p$, t);
    END LOOP;
END $$;

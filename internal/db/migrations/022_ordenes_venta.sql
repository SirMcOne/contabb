-- Órdenes de venta: recibos internos (no van a SUNAT ni generan asiento)
-- que luego se canjean por una factura o boleta. El comprobante del canje
-- queda en cpe_id; si se elimina el borrador, o el comprobante se anula o
-- se rechaza, la orden vuelve a estar por canjear.
CREATE TABLE ordenes_venta (
    licencia_id    integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                   REFERENCES licencias ON DELETE CASCADE,
    id             bigserial PRIMARY KEY,
    empresa_id     integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    numero         integer NOT NULL,
    fecha          date NOT NULL,
    cliente_doc    text NOT NULL DEFAULT '',
    cliente_nombre text NOT NULL,
    moneda         text NOT NULL,
    total          numeric(14, 2) NOT NULL,
    datos          jsonb NOT NULL,                 -- cliente, ítems y totales, como en cpe.datos
    anulada        boolean NOT NULL DEFAULT false,
    cpe_id         bigint REFERENCES cpe ON DELETE SET NULL,
    usuario_id     integer,
    creado         timestamptz NOT NULL DEFAULT now(),
    modificado     timestamptz NOT NULL DEFAULT now(),
    UNIQUE (empresa_id, numero)
);
CREATE INDEX ordenes_venta_cpe ON ordenes_venta (cpe_id) WHERE cpe_id IS NOT NULL;

ALTER TABLE ordenes_venta ENABLE ROW LEVEL SECURITY;
ALTER TABLE ordenes_venta FORCE ROW LEVEL SECURITY;
CREATE POLICY licencia ON ordenes_venta
    USING (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer)
    WITH CHECK (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer);

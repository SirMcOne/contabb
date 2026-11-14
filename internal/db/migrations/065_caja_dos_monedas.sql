-- Fase H9c: caja del punto de venta en dos monedas y tipo de cambio
-- comercial por empresa.
--
-- El tipo de cambio comercial (fijado por día o con un margen sobre el de
-- SUNAT) pasa del hotel a la empresa: lo usan el hotel y todas las cajas.

ALTER TABLE empresas
    ADD COLUMN tc_margen_compra numeric(5, 2) NOT NULL DEFAULT 0 CHECK (tc_margen_compra BETWEEN 0 AND 50),
    ADD COLUMN tc_margen_venta  numeric(5, 2) NOT NULL DEFAULT 0 CHECK (tc_margen_venta BETWEEN 0 AND 50);
UPDATE empresas e SET tc_margen_compra = h.margen_compra, tc_margen_venta = h.margen_venta FROM hot_config h WHERE h.empresa_id = e.id;
ALTER TABLE hot_config DROP COLUMN margen_compra, DROP COLUMN margen_venta;
ALTER TABLE hot_tipos_cambio RENAME TO tipos_cambio_comercial;

-- the soles of a line of a voucher in soles fixed to its dollars: cash in
-- dollars at its own amount
ALTER TABLE comprobante_lineas ADD COLUMN us_fijo boolean NOT NULL DEFAULT false;

-- the accounts in foreign currency: the till's dollar cash (1012) and the
-- bank accounts where cards and transfers in dollars land (104)
ALTER TABLE pos_cajas
    ADD COLUMN cta_efectivo_me   text NOT NULL DEFAULT '',
    ADD COLUMN anexo_efectivo_me text NOT NULL DEFAULT '';
ALTER TABLE pos_config
    ADD COLUMN cta_tarjeta_me         text NOT NULL DEFAULT '',
    ADD COLUMN anexo_tarjeta_me       text NOT NULL DEFAULT '',
    ADD COLUMN cta_transferencia_me   text NOT NULL DEFAULT '',
    ADD COLUMN anexo_transferencia_me text NOT NULL DEFAULT '';

-- the dollars in the drawer: the fund at opening and the count at closing
ALTER TABLE pos_turnos
    ADD COLUMN fondo_usd   numeric(16, 2) NOT NULL DEFAULT 0 CHECK (fondo_usd >= 0),
    ADD COLUMN contado_usd numeric(16, 2),
    ADD COLUMN diferencia_usd_comprobante_id bigint REFERENCES comprobantes ON DELETE SET NULL;

-- the dollar cash handed by the customer
ALTER TABLE pos_ventas ADD COLUMN recibido_usd numeric(16, 2) NOT NULL DEFAULT 0;

-- a payment in dollars: importe is what it pays of the sale (in the sale's
-- currency), importe_moneda what came in its own currency (cash net of the
-- change in that currency) and tc the commercial rate. vuelto is the change
-- handed in the other currency out of this payment (the soles given back
-- for dollars).
ALTER TABLE pos_pagos DROP CONSTRAINT pos_pagos_medio_check;
ALTER TABLE pos_pagos ADD CONSTRAINT pos_pagos_medio_check
    CHECK (medio IN ('efectivo', 'tarjeta', 'billetera', 'transferencia', 'credito', 'habitacion', 'efectivo_usd', 'tarjeta_usd',
        'transferencia_usd'));
ALTER TABLE pos_pagos
    ADD COLUMN moneda         text NOT NULL DEFAULT 'PEN' CHECK (moneda IN ('PEN', 'USD')),
    ADD COLUMN importe_moneda numeric(16, 2),
    ADD COLUMN tc             numeric(14, 6),
    ADD COLUMN vuelto         numeric(16, 2) NOT NULL DEFAULT 0 CHECK (vuelto >= 0),
    ADD COLUMN vuelto_moneda  text NOT NULL DEFAULT 'PEN' CHECK (vuelto_moneda IN ('PEN', 'USD'));

ALTER TABLE pos_movimientos ADD COLUMN moneda text NOT NULL DEFAULT 'PEN' CHECK (moneda IN ('PEN', 'USD'));

-- a receipt whose money is in another currency than its documents (cash in
-- dollars for a voucher in soles), and the change handed in the documents'
-- currency out of another account
ALTER TABLE cobranzas
    ADD COLUMN moneda_caja  text NOT NULL DEFAULT '' CHECK (moneda_caja IN ('', 'MN', 'US')),
    ADD COLUMN importe_caja numeric(16, 2),
    ADD COLUMN vuelto       numeric(16, 2) NOT NULL DEFAULT 0;

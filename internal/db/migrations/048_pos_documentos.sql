-- Punto de venta multirrubro, fase 3: la caja también emite notas de venta
-- (órdenes de venta que llevan la cuenta del cliente y se canjean después
-- por el comprobante) y vende al crédito con la línea de crédito del CRM.

-- a sale is a voucher or a sales order, never both
ALTER TABLE pos_ventas ALTER COLUMN cpe_id DROP NOT NULL;
ALTER TABLE pos_ventas ADD COLUMN orden_id bigint UNIQUE REFERENCES ordenes_venta;
ALTER TABLE pos_ventas ADD CONSTRAINT pos_ventas_documento CHECK ((cpe_id IS NULL) <> (orden_id IS NULL));

-- credito: what the customer owes, with no receipt at the close
ALTER TABLE pos_pagos DROP CONSTRAINT pos_pagos_medio_check;
ALTER TABLE pos_pagos ADD CONSTRAINT pos_pagos_medio_check
    CHECK (medio IN ('efectivo', 'tarjeta', 'billetera', 'transferencia', 'credito'));
-- a payment of a sales order not yet invoiced is posted as an advance (122);
-- once its voucher is accepted, the advance is applied to the receivable
ALTER TABLE pos_pagos ADD COLUMN anticipo_id bigint REFERENCES comprobantes ON DELETE SET NULL;
ALTER TABLE pos_pagos ADD COLUMN aplicacion_id bigint REFERENCES comprobantes ON DELETE SET NULL;

ALTER TABLE pos_config ADD COLUMN cta_anticipos text NOT NULL DEFAULT '';   -- advances from customers (122)
ALTER TABLE pos_config ADD COLUMN notas_venta boolean NOT NULL DEFAULT false;

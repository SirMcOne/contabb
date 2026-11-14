-- Hoteles, fase H4: cargo a habitación desde el punto de venta (una caja que
-- lo ofrece deja la venta como orden de venta del folio, sin cobro) y el
-- tablero de limpieza (camarera, nota y último cambio de cada habitación).

ALTER TABLE pos_cajas ADD COLUMN cargo_habitacion boolean NOT NULL DEFAULT false;

ALTER TABLE hot_habitaciones
    ADD COLUMN camarera            text NOT NULL DEFAULT '',
    ADD COLUMN limpieza_nota       text NOT NULL DEFAULT '',
    ADD COLUMN limpieza_cambio     timestamptz,
    ADD COLUMN limpieza_usuario_id integer REFERENCES usuarios ON DELETE SET NULL;

-- a charge to a room is paid by no one at the till: the check-out invoices it
ALTER TABLE pos_pagos DROP CONSTRAINT pos_pagos_medio_check;
ALTER TABLE pos_pagos ADD CONSTRAINT pos_pagos_medio_check
    CHECK (medio IN ('efectivo', 'tarjeta', 'billetera', 'transferencia', 'credito', 'habitacion'));

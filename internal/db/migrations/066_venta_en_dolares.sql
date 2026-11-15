-- A till sale in the currency of its voucher (H9d1): soles or dollars.
-- total, recibido and the payments' importe are in that currency.
ALTER TABLE pos_ventas ADD COLUMN moneda text NOT NULL DEFAULT 'PEN' CHECK (moneda IN ('PEN', 'USD'));

-- every payment keeps what came in its own currency, soles too: a sale in
-- dollars may be paid in soles
UPDATE pos_pagos SET importe_moneda = importe WHERE importe_moneda IS NULL;
ALTER TABLE pos_pagos ALTER COLUMN importe_moneda SET NOT NULL;

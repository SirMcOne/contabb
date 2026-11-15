-- The hotel's public booking page (H10): enabled per company, under a
-- public code; the rack, plans and packages it sells; how long a booking
-- that asks a deposit is held while its payment evidence comes; the
-- complaints book, the booking's terms and how to pay.
ALTER TABLE hot_config
    ADD COLUMN web_activo    boolean NOT NULL DEFAULT false,
    ADD COLUMN web_codigo    text UNIQUE,
    ADD COLUMN web_rack      boolean NOT NULL DEFAULT false,
    ADD COLUMN web_retencion integer NOT NULL DEFAULT 30 CHECK (web_retencion BETWEEN 5 AND 1440), -- minutes
    ADD COLUMN web_libro_url text NOT NULL DEFAULT '',
    ADD COLUMN web_terminos  text NOT NULL DEFAULT '',
    ADD COLUMN web_pago      text NOT NULL DEFAULT '';
ALTER TABLE hot_planes ADD COLUMN web boolean NOT NULL DEFAULT false;
ALTER TABLE hot_paquetes ADD COLUMN web boolean NOT NULL DEFAULT false;

-- a booking made on the page: the guest's private link, when the hold of
-- its rooms ends without payment evidence and when the guest agreed to the
-- processing of personal data (Ley 29733) and the terms
ALTER TABLE hot_reservas
    ADD COLUMN enlace         text UNIQUE,
    ADD COLUMN retenida_hasta timestamptz,
    ADD COLUMN consentimiento timestamptz;

-- payment evidence a guest uploads on the booking's page, reviewed at the
-- front desk (which then takes the deposit with its voucher)
CREATE TABLE hot_reserva_pagos (
    licencia_id    integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                   REFERENCES licencias ON DELETE CASCADE,
    id             bigserial PRIMARY KEY,
    empresa_id     integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    reserva_id     bigint NOT NULL REFERENCES hot_reservas ON DELETE CASCADE,
    fecha          date NOT NULL,
    importe        numeric(14, 2) NOT NULL CHECK (importe > 0),
    moneda         text NOT NULL CHECK (moneda IN ('PEN', 'USD')),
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
CREATE INDEX hot_reserva_pagos_reserva ON hot_reserva_pagos (reserva_id);
ALTER TABLE hot_reserva_pagos ENABLE ROW LEVEL SECURITY;
ALTER TABLE hot_reserva_pagos FORCE ROW LEVEL SECURITY;
CREATE POLICY licencia ON hot_reserva_pagos
    USING (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer)
    WITH CHECK (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer);

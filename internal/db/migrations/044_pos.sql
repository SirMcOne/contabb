-- Punto de venta: cajas con sus series, turnos con fondo y arqueo, ventas
-- que se emiten como boletas o facturas, y sus pagos por medio. Al cerrar el
-- turno, los cobros se registran como cobranzas (un recibo por medio).

CREATE TABLE pos_config (
    licencia_id       integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                      REFERENCES licencias ON DELETE CASCADE,
    empresa_id        integer PRIMARY KEY REFERENCES empresas ON DELETE CASCADE,
    cta_tarjeta       text NOT NULL DEFAULT '',   -- where card sales are paid (10)
    cta_billetera     text NOT NULL DEFAULT '',   -- Yape, Plin…
    cta_transferencia text NOT NULL DEFAULT '',
    -- the anexo of each account when it asks for one (a bank's current account)
    anexo_tarjeta       text NOT NULL DEFAULT '',
    anexo_billetera     text NOT NULL DEFAULT '',
    anexo_transferencia text NOT NULL DEFAULT ''
);

CREATE TABLE pos_cajas (
    licencia_id    integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                   REFERENCES licencias ON DELETE CASCADE,
    id             serial PRIMARY KEY,
    empresa_id     integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    codigo         text NOT NULL,
    nombre         text NOT NULL,
    serie_boleta   text NOT NULL,
    serie_factura  text NOT NULL DEFAULT '',
    lista          text NOT NULL DEFAULT '',      -- price list
    cta_efectivo   text NOT NULL,                 -- the cash account of the till (10)
    anexo_efectivo text NOT NULL DEFAULT '',
    activo         boolean NOT NULL DEFAULT true,
    UNIQUE (empresa_id, codigo)
);

CREATE TABLE pos_turnos (
    licencia_id    integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                   REFERENCES licencias ON DELETE CASCADE,
    id             bigserial PRIMARY KEY,
    empresa_id     integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    caja_id        integer NOT NULL REFERENCES pos_cajas,
    usuario_id     integer REFERENCES usuarios ON DELETE SET NULL,
    abierto        timestamptz NOT NULL DEFAULT now(),
    fondo          numeric(16, 2) NOT NULL DEFAULT 0 CHECK (fondo >= 0),
    cerrado        timestamptz,
    cerrado_por    integer REFERENCES usuarios ON DELETE SET NULL,
    contado        numeric(16, 2),                -- the cash counted at closing
    observaciones  text NOT NULL DEFAULT ''
);
CREATE UNIQUE INDEX pos_turnos_abierto ON pos_turnos (caja_id) WHERE cerrado IS NULL;

CREATE TABLE pos_ventas (
    licencia_id  integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                 REFERENCES licencias ON DELETE CASCADE,
    id           bigserial PRIMARY KEY,
    empresa_id   integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    turno_id     bigint NOT NULL REFERENCES pos_turnos,
    cpe_id       bigint NOT NULL UNIQUE REFERENCES cpe,
    total        numeric(16, 2) NOT NULL,
    recibido     numeric(16, 2) NOT NULL DEFAULT 0, -- cash handed by the customer
    creado       timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX pos_ventas_turno ON pos_ventas (turno_id);

CREATE TABLE pos_pagos (
    licencia_id integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                REFERENCES licencias ON DELETE CASCADE,
    venta_id    bigint NOT NULL REFERENCES pos_ventas ON DELETE CASCADE,
    medio       text NOT NULL CHECK (medio IN ('efectivo', 'tarjeta', 'billetera', 'transferencia')),
    importe     numeric(16, 2) NOT NULL CHECK (importe > 0), -- applied to the sale, net of change
    referencia  text NOT NULL DEFAULT '',
    cobranza_id bigint REFERENCES cobranzas,          -- the receipt that posted it
    PRIMARY KEY (venta_id, medio)
);

-- Cash put in or taken out of the till during the shift (a withdrawal to
-- the safe, change brought in); they count in the cash expected.
CREATE TABLE pos_movimientos (
    licencia_id integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                REFERENCES licencias ON DELETE CASCADE,
    id          bigserial PRIMARY KEY,
    turno_id    bigint NOT NULL REFERENCES pos_turnos,
    tipo        text NOT NULL CHECK (tipo IN ('ingreso', 'retiro')),
    importe     numeric(16, 2) NOT NULL CHECK (importe > 0),
    motivo      text NOT NULL,
    usuario_id  integer REFERENCES usuarios ON DELETE SET NULL,
    creado      timestamptz NOT NULL DEFAULT now()
);

DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['pos_config', 'pos_cajas', 'pos_turnos', 'pos_ventas', 'pos_pagos', 'pos_movimientos'] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
        EXECUTE format($p$CREATE POLICY licencia ON %I
            USING (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer)
            WITH CHECK (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer)$p$, t);
    END LOOP;
END $$;

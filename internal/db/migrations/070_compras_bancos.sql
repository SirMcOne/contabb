-- Paying suppliers by file: each supplier's bank accounts (and its SPOT
-- account at the Banco de la Nación), the bank and number of the company's
-- accounts 10 that pay, the SPOT code of each scheduled deposit and the
-- batch of SUNAT's mass deposit file.

-- a supplier's bank accounts; banco is the SUNAT code of the financial
-- entity (entidad_financiera, the first three digits of a CCI)
CREATE TABLE proveedor_cuentas (
    licencia_id   integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                  REFERENCES licencias ON DELETE CASCADE,
    id            serial PRIMARY KEY,
    empresa_id    integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    proveedor_doc text NOT NULL,
    banco         text NOT NULL,
    tipo          text NOT NULL CHECK (tipo IN ('corriente', 'ahorros', 'detracciones')),
    moneda        text NOT NULL CHECK (moneda IN ('MN', 'US')),
    numero        text NOT NULL,
    cci           text NOT NULL DEFAULT '',
    principal     boolean NOT NULL DEFAULT false, -- the one paid into, by currency, when no account is of the paying bank
    UNIQUE (empresa_id, proveedor_doc, banco, numero)
);
CREATE INDEX proveedor_cuentas_doc ON proveedor_cuentas (empresa_id, proveedor_doc);

-- the bank and number of the company's cash and bank accounts (10) that pay
CREATE TABLE compras_cuentas_banco (
    licencia_id integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                REFERENCES licencias ON DELETE CASCADE,
    empresa_id  integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    cuenta      text NOT NULL,                  -- of the chart, as 104101
    banco       text NOT NULL,
    numero      text NOT NULL,
    cci         text NOT NULL DEFAULT '',
    PRIMARY KEY (empresa_id, cuenta)
);

DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['proveedor_cuentas', 'compras_cuentas_banco'] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
        EXECUTE format($p$CREATE POLICY licencia ON %I
            USING (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer)
            WITH CHECK (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer)$p$, t);
    END LOOP;
END $$;

-- the good or service of SUNAT table 54 a scheduled deposit is for
ALTER TABLE programaciones_pago_lineas ADD COLUMN detraccion_codigo text NOT NULL DEFAULT '';

-- the batch number (AANNNN) of the mass deposit file made from a payment batch
ALTER TABLE programaciones_pago ADD COLUMN detraccion_lote text NOT NULL DEFAULT '';
CREATE UNIQUE INDEX programaciones_pago_lote ON programaciones_pago (empresa_id, detraccion_lote) WHERE detraccion_lote <> '';

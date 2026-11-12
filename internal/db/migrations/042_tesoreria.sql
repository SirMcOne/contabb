-- Tesorería: conciliación bancaria (los extractos del banco cruzados con las
-- líneas de la cuenta de bancos en los asientos) y el flujo de caja.

CREATE TABLE tesoreria_config (
    licencia_id integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                REFERENCES licencias ON DELETE CASCADE,
    empresa_id  integer PRIMARY KEY REFERENCES empresas ON DELETE CASCADE,
    subdiario   text NOT NULL DEFAULT ''          -- of the entries made from the bank statement
);

CREATE TABLE bancos_extractos (
    licencia_id   integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                  REFERENCES licencias ON DELETE CASCADE,
    id            bigserial PRIMARY KEY,
    empresa_id    integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    cuenta        text NOT NULL,                   -- the bank account in the chart (10)
    moneda        text NOT NULL CHECK (moneda IN ('MN', 'US')),
    desde         date NOT NULL,
    hasta         date NOT NULL,
    saldo_inicial numeric(16, 2) NOT NULL,
    saldo_final   numeric(16, 2) NOT NULL,
    nombre        text NOT NULL DEFAULT '',        -- the file it came from
    usuario_id    integer REFERENCES usuarios ON DELETE SET NULL,
    creado        timestamptz NOT NULL DEFAULT now(),
    CHECK (hasta >= desde)
);
CREATE INDEX bancos_extractos_cuenta ON bancos_extractos (empresa_id, cuenta, hasta);

CREATE TABLE bancos_movimientos (
    licencia_id    integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                   REFERENCES licencias ON DELETE CASCADE,
    id             bigserial PRIMARY KEY,
    extracto_id    bigint NOT NULL REFERENCES bancos_extractos ON DELETE CASCADE,
    empresa_id     integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    linea          integer NOT NULL,
    fecha          date NOT NULL,
    descripcion    text NOT NULL DEFAULT '',
    operacion      text NOT NULL DEFAULT '',
    importe        numeric(16, 2) NOT NULL,        -- positive: money in; negative: out
    comprobante_id bigint,                         -- the ledger line it matches
    secuencia      integer,
    conciliado     timestamptz,
    conciliado_por integer REFERENCES usuarios ON DELETE SET NULL,
    automatico     boolean NOT NULL DEFAULT false,
    FOREIGN KEY (comprobante_id, secuencia) REFERENCES comprobante_lineas ON DELETE SET NULL,
    CHECK ((comprobante_id IS NULL) = (secuencia IS NULL))
);
CREATE UNIQUE INDEX bancos_movimientos_linea ON bancos_movimientos (comprobante_id, secuencia) WHERE comprobante_id IS NOT NULL;
CREATE INDEX bancos_movimientos_extracto ON bancos_movimientos (extracto_id, linea);

-- Expected receipts and payments typed by hand for the cash flow (payroll,
-- rents, taxes, loans…), once or every month until a date.
CREATE TABLE flujo_partidas (
    licencia_id integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                REFERENCES licencias ON DELETE CASCADE,
    id          bigserial PRIMARY KEY,
    empresa_id  integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    fecha       date NOT NULL,
    concepto    text NOT NULL,
    tipo        text NOT NULL CHECK (tipo IN ('ingreso', 'egreso')),
    importe     numeric(16, 2) NOT NULL CHECK (importe > 0),
    moneda      text NOT NULL CHECK (moneda IN ('MN', 'US')),
    mensual     boolean NOT NULL DEFAULT false,
    hasta       date,                              -- the last month of a monthly one
    creado      timestamptz NOT NULL DEFAULT now()
);

DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['tesoreria_config', 'bancos_extractos', 'bancos_movimientos', 'flujo_partidas'] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
        EXECUTE format($p$CREATE POLICY licencia ON %I
            USING (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer)
            WITH CHECK (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer)$p$, t);
    END LOOP;
END $$;

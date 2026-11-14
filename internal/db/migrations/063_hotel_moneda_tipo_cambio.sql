-- Hotel, fase H9a: tipo de cambio comercial del hotel (fijado por día o con
-- un margen sobre el de SUNAT), planes tarifarios en dólares con tarifas
-- propias, reservas con su moneda y cargos que guardan el importe original y
-- el tipo de cambio con que se convirtieron.

-- the hotel's rate when no rate is fixed for the day: SUNAT's less (buying)
-- or plus (selling) a margin, in percent
ALTER TABLE hot_config
    ADD COLUMN margen_compra numeric(5, 2) NOT NULL DEFAULT 0 CHECK (margen_compra BETWEEN 0 AND 50),
    ADD COLUMN margen_venta  numeric(5, 2) NOT NULL DEFAULT 0 CHECK (margen_venta BETWEEN 0 AND 50);

-- the hotel's rate fixed by hand for a day (soles per dollar)
CREATE TABLE hot_tipos_cambio (
    licencia_id integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                REFERENCES licencias ON DELETE CASCADE,
    empresa_id  integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    fecha       date NOT NULL,
    compra      numeric(14, 6) NOT NULL CHECK (compra > 0),
    venta       numeric(14, 6) NOT NULL CHECK (venta > 0),
    CHECK (compra <= venta),
    PRIMARY KEY (empresa_id, fecha)
);
ALTER TABLE hot_tipos_cambio ENABLE ROW LEVEL SECURITY;
ALTER TABLE hot_tipos_cambio FORCE ROW LEVEL SECURITY;
CREATE POLICY licencia ON hot_tipos_cambio
    USING (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer)
    WITH CHECK (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer);

-- a plan in dollars has its own seasons (in dollars) and is not derived from
-- the rack, which stays in soles
ALTER TABLE hot_planes ADD COLUMN moneda text NOT NULL DEFAULT 'PEN' CHECK (moneda IN ('PEN', 'USD'));

-- every room of a booking takes a plan in the booking's currency
ALTER TABLE hot_reservas ADD COLUMN moneda text NOT NULL DEFAULT 'PEN' CHECK (moneda IN ('PEN', 'USD'));

-- a charge converted from another currency keeps what it was and the rate
ALTER TABLE hot_cargos
    ADD COLUMN moneda_origen  text NOT NULL DEFAULT 'PEN' CHECK (moneda_origen IN ('PEN', 'USD')),
    ADD COLUMN importe_origen numeric(12, 2),
    ADD COLUMN tc_origen      numeric(14, 6);

-- Hotel, fase H6: ocupación por edades (adultos, niños e infantes), personas
-- adicionales sobre la ocupación base de cada tipo, y las noches de cada
-- reserva con su precio congelado.

ALTER TABLE hot_config
    ADD COLUMN edad_nino_desde   integer NOT NULL DEFAULT 3 CHECK (edad_nino_desde BETWEEN 0 AND 17),
    ADD COLUMN edad_adulto_desde integer NOT NULL DEFAULT 12 CHECK (edad_adulto_desde BETWEEN 1 AND 18),
    ADD COLUMN infante_aforo     boolean NOT NULL DEFAULT false;   -- an infant takes a place of the capacity

-- adultos and ninos are the base occupancy included in the rate
ALTER TABLE hot_tipos
    ADD COLUMN max_adicionales         integer NOT NULL DEFAULT 0 CHECK (max_adicionales >= 0),
    ADD COLUMN aforo_maximo            integer NOT NULL DEFAULT 0 CHECK (aforo_maximo >= 0), -- 0: base + extras
    ADD COLUMN max_infantes            integer NOT NULL DEFAULT 1 CHECK (max_infantes >= 0),
    ADD COLUMN precio_adulto_adicional numeric(12, 2) NOT NULL DEFAULT 0 CHECK (precio_adulto_adicional >= 0),
    ADD COLUMN precio_nino_adicional   numeric(12, 2) NOT NULL DEFAULT 0 CHECK (precio_nino_adicional >= 0),
    ADD COLUMN precio_infante          numeric(12, 2) NOT NULL DEFAULT 0 CHECK (precio_infante >= 0);

-- the ages of a room's minors ("5, 2"); ninos keeps how many they are
ALTER TABLE hot_reserva_habitaciones ADD COLUMN edades text NOT NULL DEFAULT '';

CREATE TABLE hot_reserva_noches (
    licencia_id integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                REFERENCES licencias ON DELETE CASCADE,
    reserva_id  bigint NOT NULL REFERENCES hot_reservas ON DELETE CASCADE,
    linea       integer NOT NULL,
    fecha       date NOT NULL,
    tarifa      text NOT NULL DEFAULT '',          -- the rate applied; '' the rack rate; 'pactado' a price typed
    base        numeric(12, 2) NOT NULL,           -- with IGV
    adicional   numeric(12, 2) NOT NULL DEFAULT 0, -- the extras' price that night, with IGV
    PRIMARY KEY (reserva_id, linea, fecha)
);
ALTER TABLE hot_reserva_noches ENABLE ROW LEVEL SECURITY;
ALTER TABLE hot_reserva_noches FORCE ROW LEVEL SECURITY;
CREATE POLICY licencia ON hot_reserva_noches
    USING (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer)
    WITH CHECK (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer);

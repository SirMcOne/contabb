-- Hotel, fase H8: paquetes (alojamiento con productos del catálogo bajo un
-- precio único, repartido entre sus componentes) y promociones (código,
-- reserva anticipada, última hora y estancia larga).

CREATE TABLE hot_paquetes (
    licencia_id  integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                 REFERENCES licencias ON DELETE CASCADE,
    id           serial PRIMARY KEY,
    empresa_id   integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    codigo       text NOT NULL,
    nombre       text NOT NULL,
    plan_id      integer REFERENCES hot_planes ON DELETE SET NULL, -- the room's plan and policy; NULL: the booking's
    precio_noche numeric(12, 2) CHECK (precio_noche >= 0), -- per night at the base occupancy, with IGV; NULL: the sum of its parts
    activo       boolean NOT NULL DEFAULT true,
    UNIQUE (empresa_id, codigo)
);
ALTER TABLE hot_paquetes ENABLE ROW LEVEL SECURITY;
ALTER TABLE hot_paquetes FORCE ROW LEVEL SECURITY;
CREATE POLICY licencia ON hot_paquetes
    USING (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer)
    WITH CHECK (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer);

CREATE TABLE hot_paquete_componentes (
    licencia_id  integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                 REFERENCES licencias ON DELETE CASCADE,
    paquete_id   integer NOT NULL REFERENCES hot_paquetes ON DELETE CASCADE,
    linea        integer NOT NULL,
    producto     text NOT NULL,                     -- a product of the catalogue
    cantidad     numeric(12, 3) NOT NULL DEFAULT 1 CHECK (cantidad > 0),
    frecuencia   text NOT NULL DEFAULT 'noche' CHECK (frecuencia IN ('noche', 'estadia')),
    por          text NOT NULL DEFAULT 'habitacion' CHECK (por IN ('habitacion', 'adulto', 'nino', 'huesped')),
    alimentacion boolean NOT NULL DEFAULT false,    -- food: it can go with an exported lodging
    centro_costo text NOT NULL DEFAULT '',          -- of its sales line (department); '' none
    PRIMARY KEY (paquete_id, linea)
);
ALTER TABLE hot_paquete_componentes ENABLE ROW LEVEL SECURITY;
ALTER TABLE hot_paquete_componentes FORCE ROW LEVEL SECURITY;
CREATE POLICY licencia ON hot_paquete_componentes
    USING (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer)
    WITH CHECK (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer);

CREATE TABLE hot_promociones (
    licencia_id          integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                         REFERENCES licencias ON DELETE CASCADE,
    id                   serial PRIMARY KEY,
    empresa_id           integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    codigo               text NOT NULL,             -- the promotional code the guest gives, for tipo 'codigo'
    nombre               text NOT NULL,
    tipo                 text NOT NULL CHECK (tipo IN ('codigo', 'anticipada', 'ultima_hora', 'estancia_larga')),
    descuento_porcentaje numeric(5, 2) NOT NULL DEFAULT 0 CHECK (descuento_porcentaje BETWEEN 0 AND 100),
    dias                 integer NOT NULL DEFAULT 0 CHECK (dias >= 0), -- days ahead: at least (anticipada), at most (ultima_hora)
    noches_minimas       integer NOT NULL DEFAULT 0 CHECK (noches_minimas >= 0), -- estancia_larga: "stay 4…"
    noches_gratis        integer NOT NULL DEFAULT 0 CHECK (noches_gratis >= 0),  -- "…pay 3": 1
    reserva_desde        date,                      -- booked in this window; NULL open
    reserva_hasta        date,
    estadia_desde        date,                      -- arriving in this window; NULL open
    estadia_hasta        date,
    tipos                integer[] NOT NULL DEFAULT '{}', -- room types it applies to; empty all
    planes               integer[] NOT NULL DEFAULT '{}', -- plans (0 the rack); empty all
    cupo                 integer NOT NULL DEFAULT 0 CHECK (cupo >= 0), -- rooms it can be used in; 0 no limit
    acumulable           boolean NOT NULL DEFAULT false,
    activo               boolean NOT NULL DEFAULT true,
    UNIQUE (empresa_id, codigo)
);
ALTER TABLE hot_promociones ENABLE ROW LEVEL SECURITY;
ALTER TABLE hot_promociones FORCE ROW LEVEL SECURITY;
CREATE POLICY licencia ON hot_promociones
    USING (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer)
    WITH CHECK (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer);

ALTER TABLE hot_reservas ADD COLUMN codigo_promocional text NOT NULL DEFAULT '';

ALTER TABLE hot_reserva_habitaciones
    ADD COLUMN paquete_id integer REFERENCES hot_paquetes ON DELETE SET NULL,
    ADD COLUMN paquete    text NOT NULL DEFAULT '';

-- the promotions' discount of the night, with IGV
ALTER TABLE hot_reserva_noches ADD COLUMN descuento numeric(12, 2) NOT NULL DEFAULT 0;

-- the promotions a room of a booking got (and that use their quota)
CREATE TABLE hot_reserva_promociones (
    licencia_id  integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                 REFERENCES licencias ON DELETE CASCADE,
    reserva_id   bigint NOT NULL REFERENCES hot_reservas ON DELETE CASCADE,
    linea        integer NOT NULL,
    promocion_id integer NOT NULL REFERENCES hot_promociones ON DELETE CASCADE,
    nombre       text NOT NULL,
    descuento    numeric(12, 2) NOT NULL,
    PRIMARY KEY (reserva_id, linea, promocion_id)
);
ALTER TABLE hot_reserva_promociones ENABLE ROW LEVEL SECURITY;
ALTER TABLE hot_reserva_promociones FORCE ROW LEVEL SECURITY;
CREATE POLICY licencia ON hot_reserva_promociones
    USING (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer)
    WITH CHECK (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer);

-- the package's components of a room of a booking, at their allocated price
CREATE TABLE hot_reserva_componentes (
    licencia_id  integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                 REFERENCES licencias ON DELETE CASCADE,
    id           bigserial PRIMARY KEY,
    reserva_id   bigint NOT NULL REFERENCES hot_reservas ON DELETE CASCADE,
    linea        integer NOT NULL,
    fecha        date,                              -- the night it goes with; NULL once for the stay
    producto     text NOT NULL,
    descripcion  text NOT NULL,
    cantidad     numeric(12, 3) NOT NULL,
    importe      numeric(12, 2) NOT NULL,           -- allocated, with IGV
    alimentacion boolean NOT NULL DEFAULT false,
    centro_costo text NOT NULL DEFAULT '',
    cargo_id     bigint REFERENCES hot_cargos ON DELETE SET NULL -- charged to the stay
);
ALTER TABLE hot_reserva_componentes ENABLE ROW LEVEL SECURITY;
ALTER TABLE hot_reserva_componentes FORCE ROW LEVEL SECURITY;
CREATE POLICY licencia ON hot_reserva_componentes
    USING (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer)
    WITH CHECK (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer);
CREATE INDEX ON hot_reserva_componentes (reserva_id, linea);

-- a package's components are charged as their own lines
ALTER TABLE hot_cargos DROP CONSTRAINT hot_cargos_concepto_check;
ALTER TABLE hot_cargos ADD CONSTRAINT hot_cargos_concepto_check
    CHECK (concepto IN ('noche', 'consumo', 'servicio', 'ajuste', 'paquete', 'alimentacion'));

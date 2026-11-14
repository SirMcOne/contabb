-- Hoteles, fase H2: huéspedes (registro de huéspedes), estadías con su
-- check-in, la cuenta de la habitación (folio) y el cierre del día hotelero,
-- que carga cada noche como orden de venta del cliente.

CREATE TABLE hot_huespedes (
    licencia_id      integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                     REFERENCES licencias ON DELETE CASCADE,
    id               serial PRIMARY KEY,
    empresa_id       integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    tipo_doc         text NOT NULL,   -- SUNAT table 2: 1 DNI, 4 carné de extranjería, 7 pasaporte, 0 otro
    numero_doc       text NOT NULL,
    nombres          text NOT NULL,
    apellidos        text NOT NULL DEFAULT '',
    nacionalidad     text NOT NULL DEFAULT '',
    pais_residencia  text NOT NULL DEFAULT '',
    fecha_nacimiento date,
    sexo             text NOT NULL DEFAULT '' CHECK (sexo IN ('', 'F', 'M')),
    telefono         text NOT NULL DEFAULT '',
    correo           text NOT NULL DEFAULT '',
    procedencia      text NOT NULL DEFAULT '',   -- the city they come from
    profesion        text NOT NULL DEFAULT '',
    motivo_viaje     text NOT NULL DEFAULT '',
    tarjeta_andina   text NOT NULL DEFAULT '',   -- a non-resident's migration card
    ingreso_pais     date,                       -- when a non-resident entered the country
    UNIQUE (empresa_id, tipo_doc, numero_doc)
);

CREATE TABLE hot_estadias (
    licencia_id     integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                    REFERENCES licencias ON DELETE CASCADE,
    id              bigserial PRIMARY KEY,
    empresa_id      integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    numero          integer NOT NULL,                     -- shown as E-000123
    reserva_id      bigint REFERENCES hot_reservas,
    reserva_linea   integer,
    habitacion_id   integer NOT NULL REFERENCES hot_habitaciones,
    llegada         date NOT NULL,                        -- the hotel day of the check-in
    salida_prevista date NOT NULL,
    checkin         timestamptz NOT NULL DEFAULT now(),
    checkout        timestamptz,
    precio          numeric(12, 2) NOT NULL CHECK (precio >= 0), -- per night, with IGV
    -- who pays: the booking's customer, a company or the guest
    cliente_tipo    text NOT NULL DEFAULT '-',
    cliente_doc     text NOT NULL DEFAULT '',
    cliente_nombre  text NOT NULL,
    estado          text NOT NULL DEFAULT 'en_casa' CHECK (estado IN ('en_casa', 'cerrada')),
    observaciones   text NOT NULL DEFAULT '',
    usuario_id      integer REFERENCES usuarios ON DELETE SET NULL,
    UNIQUE (empresa_id, numero),
    CHECK (llegada < salida_prevista)
);
-- a room holds one stay at a time
CREATE UNIQUE INDEX hot_estadias_habitacion ON hot_estadias (habitacion_id) WHERE estado = 'en_casa';

CREATE TABLE hot_estadia_huespedes (
    licencia_id integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                REFERENCES licencias ON DELETE CASCADE,
    estadia_id  bigint NOT NULL REFERENCES hot_estadias ON DELETE CASCADE,
    huesped_id  integer NOT NULL REFERENCES hot_huespedes,
    titular     boolean NOT NULL DEFAULT false,
    PRIMARY KEY (estadia_id, huesped_id)
);

-- the folio: what the stay was charged, each line a sales order of the
-- customer that the check-out exchanges for the voucher
CREATE TABLE hot_cargos (
    licencia_id integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                REFERENCES licencias ON DELETE CASCADE,
    id          bigserial PRIMARY KEY,
    empresa_id  integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    estadia_id  bigint NOT NULL REFERENCES hot_estadias ON DELETE CASCADE,
    fecha       date NOT NULL,                 -- the hotel day
    concepto    text NOT NULL CHECK (concepto IN ('noche', 'consumo', 'servicio', 'ajuste')),
    descripcion text NOT NULL,
    importe     numeric(12, 2) NOT NULL,       -- with IGV
    orden_id    bigint REFERENCES ordenes_venta,
    folio       text NOT NULL DEFAULT 'A' CHECK (folio IN ('A', 'B')),
    anulado     boolean NOT NULL DEFAULT false,
    motivo      text NOT NULL DEFAULT '',
    usuario_id  integer REFERENCES usuarios ON DELETE SET NULL,
    creado      timestamptz NOT NULL DEFAULT now()
);
-- a night is charged once
CREATE UNIQUE INDEX hot_cargos_noche ON hot_cargos (estadia_id, fecha) WHERE concepto = 'noche' AND NOT anulado;

-- the close of a hotel day (night audit)
CREATE TABLE hot_dias (
    licencia_id integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                REFERENCES licencias ON DELETE CASCADE,
    empresa_id  integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    fecha       date NOT NULL,
    noches      integer NOT NULL DEFAULT 0,
    no_show     integer NOT NULL DEFAULT 0,
    usuario_id  integer REFERENCES usuarios ON DELETE SET NULL,
    cerrado     timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (empresa_id, fecha)
);

DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['hot_huespedes', 'hot_estadias', 'hot_estadia_huespedes', 'hot_cargos', 'hot_dias'] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
        EXECUTE format($p$CREATE POLICY licencia ON %I
            USING (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer)
            WITH CHECK (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer)$p$, t);
    END LOOP;
END $$;

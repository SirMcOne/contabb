-- Hoteles, fase H1: tipos de habitación, habitaciones, tarifas por
-- temporada y reservas con su disponibilidad. Las estadías, el folio y el
-- cobro llegan en las fases siguientes.

CREATE TABLE hot_config (
    licencia_id          integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                         REFERENCES licencias ON DELETE CASCADE,
    empresa_id           integer PRIMARY KEY REFERENCES empresas ON DELETE CASCADE,
    hora_checkin         text NOT NULL DEFAULT '14:00',
    hora_checkout        text NOT NULL DEFAULT '12:00',
    producto_alojamiento text NOT NULL DEFAULT '',   -- the service the nights are invoiced with
    dias_tentativa       integer NOT NULL DEFAULT 2  -- a tentative booking lapses after these days unless confirmed
);

CREATE TABLE hot_tipos (
    licencia_id integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                REFERENCES licencias ON DELETE CASCADE,
    id          serial PRIMARY KEY,
    empresa_id  integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    codigo      text NOT NULL,
    descripcion text NOT NULL,
    adultos     integer NOT NULL DEFAULT 2 CHECK (adultos > 0),
    ninos       integer NOT NULL DEFAULT 0 CHECK (ninos >= 0),
    camas       text NOT NULL DEFAULT '',
    precio      numeric(12, 2) NOT NULL DEFAULT 0 CHECK (precio >= 0), -- rack rate per night, with IGV
    producto    text NOT NULL DEFAULT '',               -- its own lodging service; empty: the setup's
    activo      boolean NOT NULL DEFAULT true,
    UNIQUE (empresa_id, codigo)
);

CREATE TABLE hot_habitaciones (
    licencia_id     integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                    REFERENCES licencias ON DELETE CASCADE,
    id              serial PRIMARY KEY,
    empresa_id      integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    numero          text NOT NULL,
    piso            text NOT NULL DEFAULT '',
    tipo_id         integer NOT NULL REFERENCES hot_tipos,
    estado_limpieza text NOT NULL DEFAULT 'limpia' CHECK (estado_limpieza IN ('limpia', 'sucia', 'inspeccion', 'mantenimiento')),
    -- out of order between two dates (both included)
    bloqueo_desde   date,
    bloqueo_hasta   date,
    bloqueo_motivo  text NOT NULL DEFAULT '',
    activo          boolean NOT NULL DEFAULT true,
    UNIQUE (empresa_id, numero),
    CHECK (bloqueo_hasta IS NULL OR bloqueo_desde <= bloqueo_hasta)
);

-- a rate of a room type for a season; the most specific one (shortest
-- range) applies to each night
CREATE TABLE hot_tarifas (
    licencia_id     integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                    REFERENCES licencias ON DELETE CASCADE,
    id              serial PRIMARY KEY,
    empresa_id      integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    tipo_id         integer NOT NULL REFERENCES hot_tipos ON DELETE CASCADE,
    nombre          text NOT NULL,                  -- temporada alta, fin de semana, corporativa…
    desde           date NOT NULL,
    hasta           date NOT NULL,
    dias            text NOT NULL DEFAULT '1234567', -- ISO weekdays it applies to (1 Monday … 7 Sunday)
    precio          numeric(12, 2) NOT NULL CHECK (precio >= 0), -- per night, with IGV
    estancia_minima integer NOT NULL DEFAULT 1 CHECK (estancia_minima > 0),
    activo          boolean NOT NULL DEFAULT true,
    CHECK (desde <= hasta)
);

CREATE TABLE hot_reservas (
    licencia_id    integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                   REFERENCES licencias ON DELETE CASCADE,
    id             bigserial PRIMARY KEY,
    empresa_id     integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    numero         integer NOT NULL,                -- shown as R-000123
    cliente_doc    text NOT NULL DEFAULT '',
    cliente_nombre text NOT NULL,
    telefono       text NOT NULL DEFAULT '',
    correo         text NOT NULL DEFAULT '',
    llegada        date NOT NULL,
    salida         date NOT NULL,
    canal          text NOT NULL DEFAULT 'directo' CHECK (canal IN ('directo', 'telefono', 'correo', 'web', 'agencia', 'otro')),
    estado         text NOT NULL DEFAULT 'tentativa'
                   CHECK (estado IN ('tentativa', 'confirmada', 'en_casa', 'salida', 'cancelada', 'no_show')),
    observaciones  text NOT NULL DEFAULT '',
    motivo         text NOT NULL DEFAULT '',        -- of a cancellation
    usuario_id     integer REFERENCES usuarios ON DELETE SET NULL,
    creado         timestamptz NOT NULL DEFAULT now(),
    modificado     timestamptz NOT NULL DEFAULT now(),
    UNIQUE (empresa_id, numero),
    CHECK (llegada < salida)
);
CREATE INDEX hot_reservas_fechas ON hot_reservas (empresa_id, llegada, salida);

-- the rooms a booking takes: a type, and the room once assigned
CREATE TABLE hot_reserva_habitaciones (
    licencia_id  integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                 REFERENCES licencias ON DELETE CASCADE,
    reserva_id   bigint NOT NULL REFERENCES hot_reservas ON DELETE CASCADE,
    linea        integer NOT NULL,
    tipo_id      integer NOT NULL REFERENCES hot_tipos,
    habitacion_id integer REFERENCES hot_habitaciones,
    adultos      integer NOT NULL DEFAULT 1 CHECK (adultos > 0),
    ninos        integer NOT NULL DEFAULT 0 CHECK (ninos >= 0),
    precio       numeric(12, 2) NOT NULL CHECK (precio >= 0), -- agreed per night, with IGV
    huesped      text NOT NULL DEFAULT '',          -- who stays, when not the customer
    PRIMARY KEY (reserva_id, linea)
);

DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['hot_config', 'hot_tipos', 'hot_habitaciones', 'hot_tarifas', 'hot_reservas', 'hot_reserva_habitaciones'] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
        EXECUTE format($p$CREATE POLICY licencia ON %I
            USING (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer)
            WITH CHECK (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer)$p$, t);
    END LOOP;
END $$;

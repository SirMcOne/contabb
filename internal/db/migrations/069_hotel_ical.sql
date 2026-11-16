-- OTA listings synced by iCal (H11), one room each: contabb reads the
-- OTA's calendar every few minutes and gives it the room's under a public
-- token. The last read is kept with its result.
CREATE TABLE hot_calendarios (
    licencia_id   integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                  REFERENCES licencias ON DELETE CASCADE,
    id            serial PRIMARY KEY,
    empresa_id    integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    habitacion_id integer NOT NULL REFERENCES hot_habitaciones ON DELETE CASCADE,
    nombre        text NOT NULL,                  -- Airbnb, Booking.com
    importar      text NOT NULL DEFAULT '',       -- the OTA's calendar address; '' exports only
    token         text NOT NULL UNIQUE,           -- of the room's calendar given to the OTA
    activo        boolean NOT NULL DEFAULT true,
    leido         timestamptz,
    resultado     text NOT NULL DEFAULT '',
    eventos       integer NOT NULL DEFAULT 0,
    UNIQUE (empresa_id, habitacion_id, nombre)
);
ALTER TABLE hot_calendarios ENABLE ROW LEVEL SECURITY;
ALTER TABLE hot_calendarios FORCE ROW LEVEL SECURITY;
CREATE POLICY licencia ON hot_calendarios
    USING (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer)
    WITH CHECK (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer);

-- a booking brought from an OTA's calendar: the calendar and the event's UID
ALTER TABLE hot_reservas
    ADD COLUMN calendario_id integer REFERENCES hot_calendarios ON DELETE SET NULL,
    ADD COLUMN uid           text NOT NULL DEFAULT '';
CREATE UNIQUE INDEX hot_reservas_uid ON hot_reservas (calendario_id, uid) WHERE calendario_id IS NOT NULL;

ALTER TABLE hot_reservas DROP CONSTRAINT hot_reservas_canal_check;
ALTER TABLE hot_reservas ADD CONSTRAINT hot_reservas_canal_check
    CHECK (canal IN ('directo', 'telefono', 'correo', 'web', 'agencia', 'ota', 'otro'));

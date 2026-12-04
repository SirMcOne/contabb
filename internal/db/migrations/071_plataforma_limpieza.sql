-- Limpieza de los datos de una licencia: solo con un respaldo completo de la
-- base descargado en la última hora, y se ejecuta 12 horas después de
-- programarla. Tablas de la consola: sin licencia_id ni RLS.

CREATE TABLE plataforma_respaldos (
    id         serial PRIMARY KEY,
    usuario_id integer REFERENCES plataforma_usuarios ON DELETE SET NULL,
    bytes      bigint NOT NULL CHECK (bytes > 0),
    creado     timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE licencia_limpiezas (
    id             serial PRIMARY KEY,
    licencia_id    integer NOT NULL REFERENCES licencias ON DELETE CASCADE,
    respaldo_id    integer NOT NULL REFERENCES plataforma_respaldos,
    programada_por integer REFERENCES plataforma_usuarios ON DELETE SET NULL,
    creado         timestamptz NOT NULL DEFAULT now(),
    ejecutar_en    timestamptz NOT NULL,
    cancelada      timestamptz,
    cancelada_por  integer REFERENCES plataforma_usuarios ON DELETE SET NULL,
    ejecutada      timestamptz,
    error          text NOT NULL DEFAULT '',
    CHECK (cancelada IS NULL OR ejecutada IS NULL)
);
-- una sola pendiente por licencia
CREATE UNIQUE INDEX licencia_limpiezas_pendiente ON licencia_limpiezas (licencia_id)
    WHERE cancelada IS NULL AND ejecutada IS NULL;

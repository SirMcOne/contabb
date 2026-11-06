-- Solicitudes de demostración dejadas en el sitio público. Son de la
-- plataforma, no de una licencia: no llevan licencia_id ni RLS.
CREATE TABLE contactos (
    id       serial PRIMARY KEY,
    nombre   text NOT NULL,
    correo   text NOT NULL,
    pais     char(2) NOT NULL DEFAULT '',      -- país del teléfono (ISO 3166-1)
    telefono text NOT NULL DEFAULT '',          -- con su prefijo, p. ej. +51 987654321
    mensaje  text NOT NULL DEFAULT '',
    ip       text NOT NULL DEFAULT '',
    estado   text NOT NULL DEFAULT 'nuevo' CHECK (estado IN ('nuevo', 'atendido', 'descartado')),
    creado   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX contactos_creado ON contactos (creado DESC);

-- Consola de la plataforma: la usa el dueño del sistema, no las licencias.
-- Sus tablas no llevan licencia_id ni RLS; el rol de IA no las ve.

CREATE TABLE plataforma_usuarios (
    id            serial PRIMARY KEY,
    correo        text NOT NULL UNIQUE,
    nombre        text NOT NULL,
    password_hash text NOT NULL,
    activo        boolean NOT NULL DEFAULT true,
    creado        timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE plataforma_sesiones (
    token      text PRIMARY KEY,
    usuario_id integer NOT NULL REFERENCES plataforma_usuarios ON DELETE CASCADE,
    csrf       text NOT NULL,
    expira     timestamptz NOT NULL,
    creado     timestamptz NOT NULL DEFAULT now()
);

-- Datos comerciales de cada licencia.
ALTER TABLE licencias
    ADD COLUMN ruc               text NOT NULL DEFAULT '',
    ADD COLUMN contacto_nombre   text NOT NULL DEFAULT '',
    ADD COLUMN contacto_correo   text NOT NULL DEFAULT '',
    ADD COLUMN contacto_telefono text NOT NULL DEFAULT '',
    ADD COLUMN cuota             numeric(14, 2) NOT NULL DEFAULT 0 CHECK (cuota >= 0),
    ADD COLUMN moneda            char(3) NOT NULL DEFAULT 'PEN' CHECK (moneda IN ('PEN', 'USD')),
    ADD COLUMN periodicidad      text NOT NULL DEFAULT 'mensual' CHECK (periodicidad IN ('mensual', 'trimestral', 'semestral', 'anual')),
    ADD COLUMN vence             date,           -- pagada hasta esta fecha
    ADD COLUMN notas             text NOT NULL DEFAULT '';

CREATE TABLE licencia_pagos (
    id          serial PRIMARY KEY,
    licencia_id integer NOT NULL REFERENCES licencias ON DELETE CASCADE,
    fecha       date NOT NULL,
    desde       date NOT NULL,
    hasta       date NOT NULL CHECK (hasta >= desde),
    importe     numeric(14, 2) NOT NULL CHECK (importe > 0),
    moneda      char(3) NOT NULL CHECK (moneda IN ('PEN', 'USD')),
    medio       text NOT NULL DEFAULT '',        -- transferencia, Yape, depósito…
    referencia  text NOT NULL DEFAULT '',
    notas       text NOT NULL DEFAULT '',
    usuario_id  integer REFERENCES plataforma_usuarios ON DELETE SET NULL,
    creado      timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX licencia_pagos_licencia ON licencia_pagos (licencia_id, hasta DESC);

-- Seguimiento de las solicitudes del sitio.
ALTER TABLE contactos
    ADD COLUMN notas        text NOT NULL DEFAULT '',
    ADD COLUMN licencia_id  integer REFERENCES licencias ON DELETE SET NULL,
    ADD COLUMN demo_enviado timestamptz,
    ADD COLUMN demo_error   text NOT NULL DEFAULT '';

-- Una sola fila: la cuenta de correo de la plataforma y el correo de la demo.
-- Las claves se guardan cifradas con la clave maestra del servidor.
CREATE TABLE plataforma_config (
    id             integer PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    smtp_servidor  text NOT NULL DEFAULT '',
    smtp_puerto    integer NOT NULL DEFAULT 587,
    smtp_usuario   text NOT NULL DEFAULT '',
    smtp_clave     bytea,
    smtp_remitente text NOT NULL DEFAULT '',
    smtp_nombre    text NOT NULL DEFAULT 'contabb',
    aviso_correo   text NOT NULL DEFAULT '',     -- a quién avisar de cada solicitud
    demo_activo    boolean NOT NULL DEFAULT false,
    demo_licencia  text NOT NULL DEFAULT '',
    demo_usuario   text NOT NULL DEFAULT '',
    demo_clave     bytea,
    demo_url       text NOT NULL DEFAULT 'https://contabb.com/login',
    demo_asunto    text NOT NULL DEFAULT 'Sus datos de acceso a la demo de contabb',
    demo_mensaje   text NOT NULL DEFAULT 'Hola {nombre}:

Gracias por su interés en contabb. Estos son sus datos para ingresar a la versión demo:

Dirección: {url}
Licencia: {licencia}
Usuario: {usuario}
Clave: {clave}

La demo tiene datos de ejemplo; puede registrar lo que quiera para probar el sistema.
Si tiene preguntas, responda a este correo.

Saludos,
El equipo de contabb'
);
INSERT INTO plataforma_config DEFAULT VALUES;

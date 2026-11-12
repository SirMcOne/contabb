-- Control de asistencia: horarios, el registro de marcaciones de entrada y
-- salida que exige el D.S. 004-2006-TR, solicitudes de permisos, licencias
-- y vacaciones, horas extra aprobadas y el acceso de los trabajadores.
-- Una marcación no se modifica ni se borra: se anula con el motivo y se
-- registra la correcta, de modo que el registro conserva lo marcado.

CREATE TABLE asistencia_config (
    licencia_id      integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                     REFERENCES licencias ON DELETE CASCADE,
    empresa_id       integer PRIMARY KEY REFERENCES empresas ON DELETE CASCADE,
    tolerancia       integer NOT NULL DEFAULT 5 CHECK (tolerancia BETWEEN 0 AND 60),    -- minutes late not counted
    marcacion_portal boolean NOT NULL DEFAULT true,                                    -- workers mark from their phone
    exigir_ubicacion boolean NOT NULL DEFAULT false,
    latitud          double precision,                                                 -- the workplace, for the portal
    longitud         double precision,
    radio            integer NOT NULL DEFAULT 150 CHECK (radio BETWEEN 20 AND 5000),    -- metres
    exigir_foto      boolean NOT NULL DEFAULT false
);

CREATE TABLE asistencia_horarios (
    licencia_id  integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                 REFERENCES licencias ON DELETE CASCADE,
    id           bigserial PRIMARY KEY,
    empresa_id   integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    codigo       text NOT NULL,
    nombre       text NOT NULL,
    dias         jsonb NOT NULL,          -- Monday to Sunday: {"entrada": "08:00", "salida": "17:00"} or null for a rest day
    refrigerio   integer NOT NULL DEFAULT 60 CHECK (refrigerio BETWEEN 0 AND 180), -- minutes, not worked
    activo       boolean NOT NULL DEFAULT true,
    UNIQUE (empresa_id, codigo)
);

ALTER TABLE trabajadores
    ADD COLUMN horario_id    bigint REFERENCES asistencia_horarios ON DELETE SET NULL,
    ADD COLUMN pin_hash      text NOT NULL DEFAULT '',     -- to mark and enter the portal
    ADD COLUMN pin_fallos    integer NOT NULL DEFAULT 0,
    ADD COLUMN pin_bloqueo   timestamptz;                  -- locked until, after too many wrong PINs

CREATE TABLE asistencia_marcas (
    licencia_id    integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                   REFERENCES licencias ON DELETE CASCADE,
    id             bigserial PRIMARY KEY,
    empresa_id     integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    trabajador_id  bigint NOT NULL REFERENCES trabajadores ON DELETE CASCADE,
    momento        timestamptz NOT NULL,
    tipo           text NOT NULL CHECK (tipo IN ('entrada', 'salida')),
    origen         text NOT NULL CHECK (origen IN ('portal', 'quiosco', 'reloj', 'manual')),
    latitud        double precision,
    longitud       double precision,
    precision_m    double precision,
    distancia      integer,                               -- metres from the workplace
    foto           bytea,
    ip             text NOT NULL DEFAULT '',
    motivo         text NOT NULL DEFAULT '',              -- of a mark registered by hand
    registrado_por integer REFERENCES usuarios ON DELETE SET NULL,
    anulada        timestamptz,
    anulada_por    integer REFERENCES usuarios ON DELETE SET NULL,
    motivo_anulada text NOT NULL DEFAULT '',
    creado         timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX asistencia_marcas_trabajador ON asistencia_marcas (trabajador_id, momento);
CREATE INDEX asistencia_marcas_empresa ON asistencia_marcas (empresa_id, momento);

-- a mark is only ever voided, once, with its reason
CREATE FUNCTION asistencia_marca_fija() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF pg_trigger_depth() > 1 THEN
        RETURN CASE WHEN TG_OP = 'DELETE' THEN OLD ELSE NEW END;
    END IF;
    IF TG_OP = 'DELETE' THEN
        RAISE EXCEPTION 'una marcación no se borra: se anula' USING ERRCODE = 'check_violation';
    END IF;
    IF OLD.anulada IS NOT NULL OR NEW.anulada IS NULL OR NEW.motivo_anulada = ''
        OR (NEW.trabajador_id, NEW.momento, NEW.tipo, NEW.origen, NEW.motivo, NEW.foto IS NULL)
            IS DISTINCT FROM (OLD.trabajador_id, OLD.momento, OLD.tipo, OLD.origen, OLD.motivo, OLD.foto IS NULL) THEN
        RAISE EXCEPTION 'una marcación no se modifica: solo se anula, una vez y con el motivo' USING ERRCODE = 'check_violation';
    END IF;
    RETURN NEW;
END $$;
CREATE TRIGGER fija BEFORE UPDATE OR DELETE ON asistencia_marcas FOR EACH ROW EXECUTE FUNCTION asistencia_marca_fija();

CREATE TABLE asistencia_solicitudes (
    licencia_id    integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                   REFERENCES licencias ON DELETE CASCADE,
    id             bigserial PRIMARY KEY,
    empresa_id     integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    trabajador_id  bigint NOT NULL REFERENCES trabajadores ON DELETE CASCADE,
    tipo           text NOT NULL CHECK (tipo IN ('vacaciones', 'descanso_medico', 'maternidad', 'con_goce', 'sin_goce', 'permiso', 'omision')),
    desde          date NOT NULL,
    hasta          date NOT NULL,
    hora_desde     text NOT NULL DEFAULT '',              -- a permit of hours, or the mark forgotten
    hora_hasta     text NOT NULL DEFAULT '',
    marca_tipo     text NOT NULL DEFAULT '' CHECK (marca_tipo IN ('', 'entrada', 'salida')), -- the mark forgotten
    motivo         text NOT NULL,
    archivo        bytea,                                 -- the medical certificate…
    archivo_nombre text NOT NULL DEFAULT '',
    archivo_tipo   text NOT NULL DEFAULT '',
    estado         text NOT NULL DEFAULT 'pendiente' CHECK (estado IN ('pendiente', 'aprobada', 'rechazada', 'anulada')),
    nota           text NOT NULL DEFAULT '',
    revisado_por   integer REFERENCES usuarios ON DELETE SET NULL,
    revisado       timestamptz,
    registrada_por integer REFERENCES usuarios ON DELETE SET NULL, -- NULL: by the worker from the portal
    creado         timestamptz NOT NULL DEFAULT now(),
    CHECK (hasta >= desde)
);
CREATE INDEX asistencia_solicitudes_trabajador ON asistencia_solicitudes (trabajador_id, desde);

-- Overtime is paid only when agreed: a supervisor approves the minutes of a day.
CREATE TABLE asistencia_extras (
    licencia_id   integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                  REFERENCES licencias ON DELETE CASCADE,
    trabajador_id bigint NOT NULL REFERENCES trabajadores ON DELETE CASCADE,
    fecha         date NOT NULL,
    minutos       integer NOT NULL CHECK (minutos >= 0),
    aprobado_por  integer REFERENCES usuarios ON DELETE SET NULL,
    aprobado      timestamptz NOT NULL DEFAULT now(),
    nota          text NOT NULL DEFAULT '',
    PRIMARY KEY (trabajador_id, fecha)
);

-- The workers' sessions in their portal.
CREATE TABLE trabajador_sesiones (
    token         text PRIMARY KEY,                       -- SHA-256 of the cookie's value
    licencia_id   integer NOT NULL REFERENCES licencias ON DELETE CASCADE,
    trabajador_id bigint NOT NULL REFERENCES trabajadores ON DELETE CASCADE,
    csrf          text NOT NULL,
    expira        timestamptz NOT NULL,
    creado        timestamptz NOT NULL DEFAULT now()
);

DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['asistencia_config', 'asistencia_horarios', 'asistencia_marcas', 'asistencia_solicitudes', 'asistencia_extras'] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
        EXECUTE format($p$CREATE POLICY licencia ON %I
            USING (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer)
            WITH CHECK (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer)$p$, t);
    END LOOP;
END $$;

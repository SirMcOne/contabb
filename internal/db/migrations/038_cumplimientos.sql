-- Cumplimientos: la matriz de obligaciones de la empresa (normas legales,
-- contratos, mantenimientos y trabajos administrativos de cada área), sus
-- recurrencias y las órdenes que las ejecutan con checklist, evidencias y
-- aprobación. Una orden cerrada no se modifica ni se borra: la base de
-- datos lo impide, y su historial solo crece.

CREATE TABLE cumplimiento_config (
    licencia_id integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                REFERENCES licencias ON DELETE CASCADE,
    empresa_id  integer PRIMARY KEY REFERENCES empresas ON DELETE CASCADE,
    dias_aviso  integer NOT NULL DEFAULT 7 CHECK (dias_aviso BETWEEN 0 AND 90),  -- "por vencer" from this many days
    correos     text NOT NULL DEFAULT ''                                         -- who gets the notices
);

CREATE TABLE cumplimiento_obligaciones (
    licencia_id     integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                    REFERENCES licencias ON DELETE CASCADE,
    id              bigserial PRIMARY KEY,
    empresa_id      integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    codigo          text NOT NULL,
    nombre          text NOT NULL,
    descripcion     text NOT NULL DEFAULT '',
    tipo            text NOT NULL CHECK (tipo IN ('legal', 'contrato', 'mantenimiento', 'interna')),
    categoria       text NOT NULL DEFAULT '',
    norma           text NOT NULL DEFAULT '',          -- the rule and article
    autoridad       text NOT NULL DEFAULT '',          -- SUNAFIL, municipalidad, DIGESA…
    elemento        text NOT NULL DEFAULT '',          -- the asset, place or service it applies to
    area            text NOT NULL DEFAULT '',          -- a cost centre
    responsable_id  integer REFERENCES usuarios ON DELETE SET NULL,
    aprobador_id    integer REFERENCES usuarios ON DELETE SET NULL,
    ejecucion       text NOT NULL DEFAULT 'interno' CHECK (ejecucion IN ('interno', 'tercero')),
    proveedor       text NOT NULL DEFAULT '',          -- contractor (phase 2 links the supplier)
    contrato        text NOT NULL DEFAULT '',
    sla_dias        integer NOT NULL DEFAULT 0 CHECK (sla_dias >= 0),
    costo           numeric(14, 2) NOT NULL DEFAULT 0,
    multa_uit       numeric(10, 2) NOT NULL DEFAULT 0, -- the fine for not complying
    impacto         integer NOT NULL DEFAULT 3 CHECK (impacto BETWEEN 1 AND 5),
    probabilidad    integer NOT NULL DEFAULT 3 CHECK (probabilidad BETWEEN 1 AND 5),
    frecuencia      text NOT NULL DEFAULT 'anual'
                    CHECK (frecuencia IN ('unica', 'diaria', 'semanal', 'mensual', 'trimestral', 'semestral', 'anual', 'dias')),
    cada_dias       integer NOT NULL DEFAULT 0 CHECK (cada_dias >= 0),
    modo            text NOT NULL DEFAULT 'calendario' CHECK (modo IN ('calendario', 'ultima', 'vencimiento')),
    anticipacion    integer NOT NULL DEFAULT 15 CHECK (anticipacion BETWEEN 0 AND 365),
    proxima         date,                              -- next due date; NULL: none
    checklist       jsonb NOT NULL DEFAULT '[]',       -- steps every order inherits
    evidencia       boolean NOT NULL DEFAULT true,     -- an order closes only with evidence
    aprobacion      boolean NOT NULL DEFAULT true,     -- an order closes only when another user approves it
    correos         text NOT NULL DEFAULT '',          -- extra notice addresses
    activa          boolean NOT NULL DEFAULT true,
    creado          timestamptz NOT NULL DEFAULT now(),
    modificado      timestamptz NOT NULL DEFAULT now(),
    UNIQUE (empresa_id, codigo)
);

CREATE TABLE cumplimiento_ordenes (
    licencia_id     integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                    REFERENCES licencias ON DELETE CASCADE,
    id              bigserial PRIMARY KEY,
    empresa_id      integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    numero          integer NOT NULL,
    obligacion_id   bigint NOT NULL REFERENCES cumplimiento_obligaciones,
    titulo          text NOT NULL,
    vence           date NOT NULL,
    prioridad       text NOT NULL CHECK (prioridad IN ('baja', 'media', 'alta', 'critica')),
    responsable_id  integer REFERENCES usuarios ON DELETE SET NULL,
    aprobador_id    integer REFERENCES usuarios ON DELETE SET NULL,
    estado          text NOT NULL DEFAULT 'por_iniciar'
                    CHECK (estado IN ('por_iniciar', 'en_proceso', 'en_revision', 'finalizada', 'no_aplica')),
    origen          text NOT NULL DEFAULT 'manual' CHECK (origen IN ('auto', 'manual')),
    observacion     text NOT NULL DEFAULT '',          -- the reviewer's, when sent back
    notas           text NOT NULL DEFAULT '',
    monto           numeric(14, 2) NOT NULL DEFAULT 0, -- what it cost
    documento       text NOT NULL DEFAULT '',          -- the supplier's invoice or the purchase order
    nuevo_vence     date,                              -- the renewed document's expiry
    justificacion   text NOT NULL DEFAULT '',          -- why it did not apply
    enviada_por     integer REFERENCES usuarios ON DELETE SET NULL,
    cerrada         timestamptz,
    cerrada_por     integer REFERENCES usuarios ON DELETE SET NULL,
    sello           text NOT NULL DEFAULT '',          -- SHA-256 of the closed order's content
    corrige_id      bigint REFERENCES cumplimiento_ordenes, -- the closed order it corrects
    avisada         date,                              -- last notice sent
    creado          timestamptz NOT NULL DEFAULT now(),
    UNIQUE (empresa_id, numero)
);
CREATE INDEX cumplimiento_ordenes_obligacion ON cumplimiento_ordenes (obligacion_id, vence);
CREATE INDEX cumplimiento_ordenes_abiertas ON cumplimiento_ordenes (empresa_id, vence) WHERE estado NOT IN ('finalizada', 'no_aplica');

CREATE TABLE cumplimiento_checklist (
    licencia_id integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                REFERENCES licencias ON DELETE CASCADE,
    orden_id    bigint NOT NULL REFERENCES cumplimiento_ordenes ON DELETE CASCADE,
    n           integer NOT NULL,
    texto       text NOT NULL,
    hecho       timestamptz,
    hecho_por   integer REFERENCES usuarios ON DELETE SET NULL,
    PRIMARY KEY (orden_id, n)
);

-- Evidence of the orders and base documents of the obligations.
CREATE TABLE cumplimiento_archivos (
    licencia_id   integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                  REFERENCES licencias ON DELETE CASCADE,
    id            bigserial PRIMARY KEY,
    empresa_id    integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    orden_id      bigint REFERENCES cumplimiento_ordenes ON DELETE CASCADE,
    obligacion_id bigint REFERENCES cumplimiento_obligaciones ON DELETE CASCADE,
    nombre        text NOT NULL,
    tipo          text NOT NULL,
    tamano        integer NOT NULL,
    sha256        text NOT NULL,
    contenido     bytea NOT NULL,
    subido_por    integer REFERENCES usuarios ON DELETE SET NULL,
    creado        timestamptz NOT NULL DEFAULT now(),
    CHECK ((orden_id IS NULL) <> (obligacion_id IS NULL))
);
CREATE INDEX cumplimiento_archivos_orden ON cumplimiento_archivos (orden_id) WHERE orden_id IS NOT NULL;

-- What happened to each order: only grows.
CREATE TABLE cumplimiento_historial (
    licencia_id integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                REFERENCES licencias ON DELETE CASCADE,
    id          bigserial PRIMARY KEY,
    empresa_id  integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    orden_id    bigint NOT NULL REFERENCES cumplimiento_ordenes ON DELETE CASCADE,
    fecha       timestamptz NOT NULL DEFAULT now(),
    usuario_id  integer REFERENCES usuarios ON DELETE SET NULL,
    accion      text NOT NULL,
    detalle     text NOT NULL DEFAULT ''
);
CREATE INDEX cumplimiento_historial_orden ON cumplimiento_historial (orden_id, id);

-- Immutability. Deletions cascaded from a company or licence are let
-- through (pg_trigger_depth > 1: they come from the foreign key's trigger).
CREATE FUNCTION cumplimiento_orden_cerrada() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF pg_trigger_depth() > 1 THEN
        RETURN CASE WHEN TG_OP = 'DELETE' THEN OLD ELSE NEW END;
    END IF;
    IF OLD.estado IN ('finalizada', 'no_aplica') THEN
        RAISE EXCEPTION 'la orden de cumplimiento % está cerrada: no se modifica ni se borra', OLD.numero
            USING ERRCODE = 'check_violation';
    END IF;
    RETURN CASE WHEN TG_OP = 'DELETE' THEN OLD ELSE NEW END;
END $$;
CREATE TRIGGER cerrada BEFORE UPDATE OR DELETE ON cumplimiento_ordenes
    FOR EACH ROW EXECUTE FUNCTION cumplimiento_orden_cerrada();

-- the checklist and evidence of a closed order are frozen too
CREATE FUNCTION cumplimiento_detalle_cerrado() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    fila  record;
    orden bigint;
BEGIN
    IF pg_trigger_depth() > 1 THEN
        RETURN CASE WHEN TG_OP = 'DELETE' THEN OLD ELSE NEW END;
    END IF;
    fila := CASE WHEN TG_OP = 'INSERT' THEN NEW ELSE OLD END;
    orden := fila.orden_id;
    IF orden IS NOT NULL AND EXISTS (SELECT 1 FROM cumplimiento_ordenes o WHERE o.id = orden AND o.estado IN ('finalizada', 'no_aplica')) THEN
        RAISE EXCEPTION 'la orden de cumplimiento está cerrada: su checklist y evidencias no cambian'
            USING ERRCODE = 'check_violation';
    END IF;
    RETURN CASE WHEN TG_OP = 'DELETE' THEN OLD ELSE NEW END;
END $$;
CREATE TRIGGER cerrada BEFORE INSERT OR UPDATE OR DELETE ON cumplimiento_checklist
    FOR EACH ROW EXECUTE FUNCTION cumplimiento_detalle_cerrado();
CREATE TRIGGER cerrada BEFORE INSERT OR UPDATE OR DELETE ON cumplimiento_archivos
    FOR EACH ROW EXECUTE FUNCTION cumplimiento_detalle_cerrado();

CREATE FUNCTION cumplimiento_historial_fijo() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF pg_trigger_depth() > 1 THEN
        RETURN OLD;
    END IF;
    RAISE EXCEPTION 'el historial de cumplimientos no se modifica' USING ERRCODE = 'check_violation';
END $$;
CREATE TRIGGER fijo BEFORE UPDATE OR DELETE ON cumplimiento_historial
    FOR EACH ROW EXECUTE FUNCTION cumplimiento_historial_fijo();

DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['cumplimiento_config', 'cumplimiento_obligaciones', 'cumplimiento_ordenes', 'cumplimiento_checklist',
                             'cumplimiento_archivos', 'cumplimiento_historial'] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
        EXECUTE format($p$CREATE POLICY licencia ON %I
            USING (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer)
            WITH CHECK (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer)$p$, t);
    END LOOP;
END $$;

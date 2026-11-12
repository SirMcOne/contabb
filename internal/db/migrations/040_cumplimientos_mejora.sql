-- Cumplimientos, fase 3: hallazgos con su análisis de causa y acciones
-- correctivas verificadas, el cronograma tributario de SUNAT por último
-- dígito del RUC, y el contratista de cada orden tal como era al abrirse.

-- The contractor of an order, kept when it opens: changing the obligation's
-- contractor later does not move the past orders.
ALTER TABLE cumplimiento_ordenes ADD COLUMN proveedor_doc text NOT NULL DEFAULT '';
ALTER TABLE cumplimiento_ordenes DISABLE TRIGGER cerrada;
UPDATE cumplimiento_ordenes o SET proveedor_doc = b.proveedor_doc
FROM cumplimiento_obligaciones b WHERE b.id = o.obligacion_id AND b.proveedor_doc <> '';
ALTER TABLE cumplimiento_ordenes ENABLE TRIGGER cerrada;
CREATE INDEX cumplimiento_ordenes_proveedor ON cumplimiento_ordenes (empresa_id, proveedor_doc) WHERE proveedor_doc <> '';

-- SUNAT's due dates of the monthly obligations, by period and last digit of
-- the RUC. Common to every licence; the platform console loads them.
CREATE TABLE cumplimiento_cronograma (
    tipo    text NOT NULL CHECK (tipo IN ('mensuales', 'ple')),  -- IGV-Renta and PLAME, or electronic books
    anio    integer NOT NULL,
    mes     integer NOT NULL CHECK (mes BETWEEN 1 AND 12),       -- the period declared
    digito  integer NOT NULL CHECK (digito BETWEEN 0 AND 9),
    fecha   date NOT NULL,
    PRIMARY KEY (tipo, anio, mes, digito)
);

ALTER TABLE cumplimiento_obligaciones
    DROP CONSTRAINT cumplimiento_obligaciones_modo_check,
    ADD CONSTRAINT cumplimiento_obligaciones_modo_check CHECK (modo IN ('calendario', 'ultima', 'vencimiento', 'sunat')),
    ADD COLUMN cronograma text NOT NULL DEFAULT '' CHECK (cronograma IN ('', 'mensuales', 'ple')),
    ADD COLUMN plantilla  text NOT NULL DEFAULT '';               -- the Peruvian template it came from

-- Findings: a nonconformity, observation or improvement found in an order,
-- an audit or an inspection, with its root cause and actions.
CREATE TABLE cumplimiento_hallazgos (
    licencia_id     integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                    REFERENCES licencias ON DELETE CASCADE,
    id              bigserial PRIMARY KEY,
    empresa_id      integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    numero          integer NOT NULL,
    fecha           date NOT NULL,
    origen          text NOT NULL CHECK (origen IN ('orden', 'auditoria_interna', 'auditoria_externa', 'inspeccion', 'reclamo', 'otro')),
    tipo            text NOT NULL CHECK (tipo IN ('no_conformidad', 'observacion', 'mejora')),
    severidad       text NOT NULL CHECK (severidad IN ('menor', 'mayor', 'critica')),
    orden_id        bigint REFERENCES cumplimiento_ordenes,
    obligacion_id   bigint REFERENCES cumplimiento_obligaciones,
    area            text NOT NULL DEFAULT '',
    descripcion     text NOT NULL,
    causa           text NOT NULL DEFAULT '',          -- root cause analysis
    responsable_id  integer REFERENCES usuarios ON DELETE SET NULL,
    limite          date NOT NULL,                     -- by when it must be solved
    estado          text NOT NULL DEFAULT 'abierto'
                    CHECK (estado IN ('abierto', 'en_tratamiento', 'por_verificar', 'cerrado', 'anulado')),
    verificacion    text NOT NULL DEFAULT '',          -- how its effectiveness was checked
    verificado_por  integer REFERENCES usuarios ON DELETE SET NULL,
    verificado      timestamptz,
    creado_por      integer REFERENCES usuarios ON DELETE SET NULL,
    creado          timestamptz NOT NULL DEFAULT now(),
    UNIQUE (empresa_id, numero)
);

CREATE TABLE cumplimiento_acciones (
    licencia_id    integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                   REFERENCES licencias ON DELETE CASCADE,
    id             bigserial PRIMARY KEY,
    hallazgo_id    bigint NOT NULL REFERENCES cumplimiento_hallazgos ON DELETE CASCADE,
    tipo           text NOT NULL CHECK (tipo IN ('correccion', 'correctiva', 'preventiva')),
    descripcion    text NOT NULL,
    responsable_id integer REFERENCES usuarios ON DELETE SET NULL,
    limite         date NOT NULL,
    hecha          timestamptz,
    hecha_por      integer REFERENCES usuarios ON DELETE SET NULL,
    resultado      text NOT NULL DEFAULT '',
    creado         timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX cumplimiento_acciones_hallazgo ON cumplimiento_acciones (hallazgo_id);

-- a closed finding, and its actions, are frozen like a closed order
CREATE FUNCTION cumplimiento_hallazgo_cerrado() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    fila     record;
    hallazgo bigint;
BEGIN
    IF pg_trigger_depth() > 1 THEN
        RETURN CASE WHEN TG_OP = 'DELETE' THEN OLD ELSE NEW END;
    END IF;
    fila := CASE WHEN TG_OP = 'INSERT' THEN NEW ELSE OLD END;
    IF TG_TABLE_NAME = 'cumplimiento_hallazgos' THEN
        hallazgo := fila.id;
    ELSE
        hallazgo := fila.hallazgo_id;
    END IF;
    IF TG_OP <> 'INSERT' OR TG_TABLE_NAME <> 'cumplimiento_hallazgos' THEN
        IF EXISTS (SELECT 1 FROM cumplimiento_hallazgos h WHERE h.id = hallazgo AND h.estado IN ('cerrado', 'anulado')) THEN
            RAISE EXCEPTION 'el hallazgo está cerrado: no se modifica ni se borra' USING ERRCODE = 'check_violation';
        END IF;
    END IF;
    RETURN CASE WHEN TG_OP = 'DELETE' THEN OLD ELSE NEW END;
END $$;
CREATE TRIGGER cerrado BEFORE UPDATE OR DELETE ON cumplimiento_hallazgos
    FOR EACH ROW EXECUTE FUNCTION cumplimiento_hallazgo_cerrado();
CREATE TRIGGER cerrado BEFORE INSERT OR UPDATE OR DELETE ON cumplimiento_acciones
    FOR EACH ROW EXECUTE FUNCTION cumplimiento_hallazgo_cerrado();

-- the evidence of the actions goes with the finding
ALTER TABLE cumplimiento_archivos
    ADD COLUMN hallazgo_id bigint REFERENCES cumplimiento_hallazgos ON DELETE CASCADE,
    DROP CONSTRAINT cumplimiento_archivos_check,
    ADD CONSTRAINT cumplimiento_archivos_dueno CHECK (num_nonnulls(orden_id, obligacion_id, hallazgo_id) = 1);
CREATE FUNCTION cumplimiento_archivo_hallazgo() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    fila record;
BEGIN
    IF pg_trigger_depth() > 1 THEN
        RETURN CASE WHEN TG_OP = 'DELETE' THEN OLD ELSE NEW END;
    END IF;
    fila := CASE WHEN TG_OP = 'INSERT' THEN NEW ELSE OLD END;
    IF fila.hallazgo_id IS NOT NULL AND EXISTS (SELECT 1 FROM cumplimiento_hallazgos h WHERE h.id = fila.hallazgo_id
            AND h.estado IN ('cerrado', 'anulado')) THEN
        RAISE EXCEPTION 'el hallazgo está cerrado: sus evidencias no cambian' USING ERRCODE = 'check_violation';
    END IF;
    RETURN CASE WHEN TG_OP = 'DELETE' THEN OLD ELSE NEW END;
END $$;
CREATE TRIGGER hallazgo_cerrado BEFORE INSERT OR UPDATE OR DELETE ON cumplimiento_archivos
    FOR EACH ROW EXECUTE FUNCTION cumplimiento_archivo_hallazgo();

DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['cumplimiento_hallazgos', 'cumplimiento_acciones'] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
        EXECUTE format($p$CREATE POLICY licencia ON %I
            USING (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer)
            WITH CHECK (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer)$p$, t);
    END LOOP;
END $$;

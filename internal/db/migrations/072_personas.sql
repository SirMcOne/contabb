-- Personas: una sola por licencia (compartida por las empresas del grupo),
-- con sus documentos de identidad. El anexo sigue siendo el rol contable
-- por empresa y tipo, y apunta a su persona; trabajadores, huéspedes y
-- prospectos también. El DNI y el RUC 10 que lo contiene son la misma
-- persona. El nombre, la dirección, el correo y el ubigeo viven en la
-- persona: los de los anexos son su copia y se mantienen por disparadores.

CREATE TABLE personas (
    licencia_id integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                REFERENCES licencias ON DELETE CASCADE,
    id          serial PRIMARY KEY,
    nombre      text NOT NULL,
    direccion   text NOT NULL DEFAULT '',
    email       text NOT NULL DEFAULT '',
    ubigeo      text NOT NULL DEFAULT '',
    creado      timestamptz NOT NULL DEFAULT now(),
    modificado  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX personas_licencia ON personas (licencia_id);

-- tipo: SUNAT table 2 (1 DNI, 4 carné de extranjería, 6 RUC, 7 pasaporte,
-- 0 other or unknown)
CREATE TABLE persona_documentos (
    licencia_id integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                REFERENCES licencias ON DELETE CASCADE,
    persona_id  integer NOT NULL REFERENCES personas ON DELETE CASCADE,
    tipo        text NOT NULL,
    numero      text NOT NULL,
    PRIMARY KEY (licencia_id, tipo, numero)
);
CREATE INDEX persona_documentos_persona ON persona_documentos (persona_id);

DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['personas', 'persona_documentos'] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
        EXECUTE format($p$CREATE POLICY licencia ON %I
            USING (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer)
            WITH CHECK (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer)$p$, t);
    END LOOP;
END $$;

ALTER TABLE anexos ADD COLUMN persona_id integer REFERENCES personas ON DELETE SET NULL;
ALTER TABLE trabajadores ADD COLUMN persona_id integer REFERENCES personas ON DELETE SET NULL;
ALTER TABLE hot_huespedes ADD COLUMN persona_id integer REFERENCES personas ON DELETE SET NULL;
ALTER TABLE prospectos ADD COLUMN persona_id integer REFERENCES personas ON DELETE SET NULL;
CREATE INDEX anexos_persona ON anexos (persona_id);
CREATE INDEX trabajadores_persona ON trabajadores (persona_id);
CREATE INDEX hot_huespedes_persona ON hot_huespedes (persona_id);
CREATE INDEX prospectos_persona ON prospectos (persona_id);

-- the SUNAT table 2 code of a document: payroll's two digits (01, 06…)
-- lose the zero; without a type, 11 digits are a RUC and 8 a DNI
CREATE FUNCTION persona_tipo_doc(tipo text, numero text) RETURNS text IMMUTABLE LANGUAGE sql AS $$
    SELECT CASE
        WHEN COALESCE(btrim(tipo), '') <> '' THEN COALESCE(NULLIF(ltrim(btrim(tipo), '0'), ''), '0')
        WHEN numero ~ '^(10|15|16|17|20)[0-9]{9}$' THEN '6'
        WHEN numero ~ '^[0-9]{8}$' THEN '1'
        ELSE '0'
    END
$$;

-- persona_de returns the licence's person with that document, creating it
-- (and adding the document) when missing. A RUC 10 holds its owner's DNI,
-- so either finds the other. Numbers with no digit other than zero
-- ("clientes varios") are no one.
CREATE FUNCTION persona_de(licencia integer, tipo text, numero text, nombre text) RETURNS integer LANGUAGE plpgsql AS $$
DECLARE
    n text := upper(btrim(COALESCE(numero, '')));
    t text;
    p integer;
BEGIN
    IF n !~ '[1-9A-Z]' THEN
        RETURN NULL;
    END IF;
    t := persona_tipo_doc(tipo, n);
    SELECT d.persona_id INTO p FROM persona_documentos d WHERE d.licencia_id = licencia AND d.tipo = t AND d.numero = n;
    IF p IS NULL AND t = '6' AND n LIKE '10%' THEN
        SELECT d.persona_id INTO p FROM persona_documentos d WHERE d.licencia_id = licencia AND d.tipo = '1' AND d.numero = substr(n, 3, 8);
    ELSIF p IS NULL AND t = '1' THEN
        SELECT d.persona_id INTO p FROM persona_documentos d WHERE d.licencia_id = licencia AND d.tipo = '6'
            AND d.numero ~ ('^10' || n || '[0-9]$') LIMIT 1;
    ELSIF p IS NULL AND t NOT IN ('1', '6') THEN
        -- a carné or passport registered elsewhere without its type
        SELECT d.persona_id INTO p FROM persona_documentos d WHERE d.licencia_id = licencia AND d.numero = n
            AND d.tipo NOT IN ('1', '6') AND (t = '0' OR d.tipo = '0') LIMIT 1;
    END IF;
    IF p IS NULL THEN
        INSERT INTO personas (licencia_id, nombre) VALUES (licencia, COALESCE(NULLIF(upper(btrim(nombre)), ''), n)) RETURNING id INTO p;
    END IF;
    INSERT INTO persona_documentos (licencia_id, persona_id, tipo, numero) VALUES (licencia, p, t, n) ON CONFLICT DO NOTHING;
    RETURN p;
END $$;

-- An annex's person comes from its RUC/DNI (or a code that is one). What a
-- write brings updates the person, what it leaves empty comes from it, and
-- the person's other annexes get the same data.
CREATE FUNCTION anexos_persona() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    p personas;
BEGIN
    IF pg_trigger_depth() > 1 THEN
        RETURN NEW; -- a copy written from its person
    END IF;
    IF TG_OP = 'INSERT' OR NEW.persona_id IS NULL OR NEW.ruc IS DISTINCT FROM OLD.ruc OR NEW.codigo IS DISTINCT FROM OLD.codigo THEN
        NEW.persona_id := persona_de(NEW.licencia_id, '',
            COALESCE(NULLIF(btrim(NEW.ruc), ''), CASE WHEN NEW.codigo ~ '^([0-9]{8}|[0-9]{11})$' THEN NEW.codigo END), NEW.descripcion);
    END IF;
    IF NEW.persona_id IS NULL THEN
        RETURN NEW;
    END IF;
    UPDATE personas SET nombre = COALESCE(NULLIF(btrim(NEW.descripcion), ''), nombre),
            direccion = COALESCE(NULLIF(btrim(NEW.direccion), ''), direccion),
            email = COALESCE(NULLIF(btrim(NEW.email), ''), email),
            ubigeo = COALESCE(NULLIF(btrim(NEW.ubigeo), ''), ubigeo), modificado = now()
        WHERE id = NEW.persona_id RETURNING * INTO p;
    NEW.descripcion := p.nombre;
    NEW.direccion := p.direccion;
    NEW.email := p.email;
    NEW.ubigeo := p.ubigeo;
    UPDATE anexos a SET descripcion = p.nombre, direccion = p.direccion, email = p.email, ubigeo = p.ubigeo
        WHERE a.persona_id = p.id AND (a.descripcion, a.direccion, a.email, a.ubigeo) IS DISTINCT FROM (p.nombre, p.direccion, p.email, p.ubigeo)
            -- not the row being written (an INSERT … ON CONFLICT may find it already there)
            AND (a.empresa_id, a.tipo, a.codigo) IS DISTINCT FROM
                (CASE WHEN TG_OP = 'INSERT' THEN NEW.empresa_id ELSE OLD.empresa_id END,
                 CASE WHEN TG_OP = 'INSERT' THEN NEW.tipo ELSE OLD.tipo END,
                 CASE WHEN TG_OP = 'INSERT' THEN NEW.codigo ELSE OLD.codigo END);
    RETURN NEW;
END $$;
CREATE TRIGGER anexos_persona BEFORE INSERT OR UPDATE ON anexos FOR EACH ROW EXECUTE FUNCTION anexos_persona();

-- a person edited directly passes its data to its annexes
CREATE FUNCTION personas_anexos() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF pg_trigger_depth() = 1 THEN
        UPDATE anexos SET descripcion = NEW.nombre, direccion = NEW.direccion, email = NEW.email, ubigeo = NEW.ubigeo
            WHERE persona_id = NEW.id;
    END IF;
    RETURN NULL;
END $$;
CREATE TRIGGER personas_anexos AFTER UPDATE OF nombre, direccion, email, ubigeo ON personas FOR EACH ROW EXECUTE FUNCTION personas_anexos();

-- workers, guests and prospects point to the person of their document
CREATE FUNCTION documento_persona() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_TABLE_NAME = 'trabajadores' THEN
        NEW.persona_id := persona_de(NEW.licencia_id, NEW.tipo_doc, NEW.numero_doc, concat_ws(' ', NEW.ap_paterno, NEW.ap_materno, NEW.nombres));
    ELSIF TG_TABLE_NAME = 'hot_huespedes' THEN
        NEW.persona_id := persona_de(NEW.licencia_id, NEW.tipo_doc, NEW.numero_doc, concat_ws(' ', NEW.apellidos, NEW.nombres));
    ELSE
        NEW.persona_id := persona_de(NEW.licencia_id, NEW.doc_tipo, NEW.doc, COALESCE(NULLIF(NEW.razon_social, ''), NEW.contacto));
    END IF;
    RETURN NEW;
END $$;
CREATE TRIGGER trabajadores_persona BEFORE INSERT OR UPDATE OF tipo_doc, numero_doc ON trabajadores
    FOR EACH ROW EXECUTE FUNCTION documento_persona();
CREATE TRIGGER hot_huespedes_persona BEFORE INSERT OR UPDATE OF tipo_doc, numero_doc ON hot_huespedes
    FOR EACH ROW EXECUTE FUNCTION documento_persona();
CREATE TRIGGER prospectos_persona BEFORE INSERT OR UPDATE OF doc_tipo, doc ON prospectos
    FOR EACH ROW EXECUTE FUNCTION documento_persona();

-- the existing data: annexes one by one (each may update the others), then
-- the rest
DO $$
DECLARE r record;
BEGIN
    FOR r IN SELECT empresa_id, tipo, codigo FROM anexos ORDER BY licencia_id, empresa_id, tipo, codigo LOOP
        UPDATE anexos SET persona_id = NULL WHERE empresa_id = r.empresa_id AND tipo = r.tipo AND codigo = r.codigo;
    END LOOP;
END $$;
UPDATE trabajadores SET numero_doc = numero_doc;
UPDATE hot_huespedes SET numero_doc = numero_doc;
UPDATE prospectos SET doc = doc;

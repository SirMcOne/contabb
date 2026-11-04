-- Alquileres: contratos de la licencia (el grupo) sobre unidades
-- inmobiliarias. Cada concepto pactado lo factura una empresa (el alquiler
-- la propietaria o las copropietarias, el mantenimiento la administradora);
-- el cronograma tiene una cuota mensual por concepto. Las garantías y los
-- adelantos los recibe una empresa titular y se contabilizan en ella.

CREATE TABLE alquileres_config (
    empresa_id    integer PRIMARY KEY REFERENCES empresas ON DELETE CASCADE,
    licencia_id   integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                  REFERENCES licencias ON DELETE CASCADE,
    subdiario     text NOT NULL DEFAULT '',
    cta_garantias text NOT NULL DEFAULT '',  -- 467 depósitos recibidos en garantía
    cta_adelantos text NOT NULL DEFAULT '',  -- 122 anticipos de clientes
    tipo_documento text NOT NULL DEFAULT 'OT', -- documento de los asientos de garantías y adelantos (número: el contrato)
    modificado    timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE contratos (
    id                  bigserial PRIMARY KEY,
    licencia_id         integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                        REFERENCES licencias ON DELETE CASCADE,
    codigo              text NOT NULL,
    fecha_firma         date NOT NULL,
    inicio              date NOT NULL,
    fin                 date NOT NULL,
    dia_pago            integer NOT NULL DEFAULT 1 CHECK (dia_pago BETWEEN 1 AND 28),
    inquilino_tipo_doc  text NOT NULL,   -- 6 RUC, 1 DNI, 4 carné de extranjería...
    inquilino_doc       text NOT NULL,
    inquilino_nombre    text NOT NULL,
    inquilino_email     text NOT NULL DEFAULT '',
    inquilino_direccion text NOT NULL DEFAULT '',
    estado              text NOT NULL DEFAULT 'borrador' CHECK (estado IN ('borrador', 'vigente', 'finalizado', 'resuelto')),
    fecha_termino       date,             -- finalizado o resuelto
    observaciones       text NOT NULL DEFAULT '',
    usuario_id          integer REFERENCES usuarios ON DELETE SET NULL,
    creado              timestamptz NOT NULL DEFAULT now(),
    UNIQUE (licencia_id, codigo),
    CHECK (fin >= inicio)
);

CREATE TABLE contrato_unidades (
    licencia_id integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                REFERENCES licencias ON DELETE CASCADE,
    contrato_id bigint NOT NULL REFERENCES contratos ON DELETE CASCADE,
    unidad_id   bigint NOT NULL REFERENCES unidades,
    PRIMARY KEY (contrato_id, unidad_id)
);
CREATE INDEX contrato_unidades_unidad ON contrato_unidades (unidad_id);

CREATE TABLE contrato_conceptos (
    id          bigserial PRIMARY KEY,
    licencia_id integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                REFERENCES licencias ON DELETE CASCADE,
    contrato_id bigint NOT NULL REFERENCES contratos ON DELETE CASCADE,
    tipo        text NOT NULL CHECK (tipo IN ('alquiler', 'mantenimiento', 'servicios', 'otro')),
    descripcion text NOT NULL,
    empresa_id  integer NOT NULL REFERENCES empresas,  -- la que lo factura
    unidad_id   bigint REFERENCES unidades,
    importe     numeric(18, 2) NOT NULL CHECK (importe > 0),  -- mensual, sin IGV
    afecto_igv  boolean NOT NULL DEFAULT true
);

-- Una cuota por concepto y mes
CREATE TABLE contrato_cuotas (
    id          bigserial PRIMARY KEY,
    licencia_id integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                REFERENCES licencias ON DELETE CASCADE,
    contrato_id bigint NOT NULL REFERENCES contratos ON DELETE CASCADE,
    concepto_id bigint NOT NULL REFERENCES contrato_conceptos ON DELETE CASCADE,
    periodo     date NOT NULL,             -- primer día del mes
    vencimiento date NOT NULL,
    importe     numeric(18, 2) NOT NULL,   -- sin IGV; el primer y el último mes pueden ser proporcionales
    estado      text NOT NULL DEFAULT 'pendiente' CHECK (estado IN ('pendiente', 'facturada', 'anulada')),
    cpe_id      bigint REFERENCES cpe ON DELETE SET NULL,  -- comprobante emitido (fase de facturación)
    UNIQUE (concepto_id, periodo)
);
CREATE INDEX contrato_cuotas_contrato ON contrato_cuotas (contrato_id, periodo);

-- Garantías y adelantos de renta recibidos por una empresa titular
CREATE TABLE contrato_garantias (
    id          bigserial PRIMARY KEY,
    licencia_id integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                REFERENCES licencias ON DELETE CASCADE,
    contrato_id bigint NOT NULL REFERENCES contratos ON DELETE CASCADE,
    tipo        text NOT NULL CHECK (tipo IN ('garantia', 'adelanto')),
    empresa_id  integer NOT NULL REFERENCES empresas,
    descripcion text NOT NULL DEFAULT '',
    importe     numeric(18, 2) NOT NULL CHECK (importe > 0),
    creado      timestamptz NOT NULL DEFAULT now()
);

-- recepción, aplicación (a daños o deuda, o a la renta) y devolución
CREATE TABLE garantia_movimientos (
    id             bigserial PRIMARY KEY,
    licencia_id    integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                   REFERENCES licencias ON DELETE CASCADE,
    garantia_id    bigint NOT NULL REFERENCES contrato_garantias ON DELETE CASCADE,
    fecha          date NOT NULL,
    tipo           text NOT NULL CHECK (tipo IN ('recepcion', 'aplicacion', 'devolucion')),
    importe        numeric(18, 2) NOT NULL CHECK (importe > 0),
    cuenta         text NOT NULL DEFAULT '',  -- caja o banco; en la aplicación, la cuenta que se cancela
    glosa          text NOT NULL DEFAULT '',
    comprobante_id bigint REFERENCES comprobantes ON DELETE SET NULL,
    usuario_id     integer REFERENCES usuarios ON DELETE SET NULL,
    creado         timestamptz NOT NULL DEFAULT now()
);

DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['alquileres_config', 'contratos', 'contrato_unidades', 'contrato_conceptos', 'contrato_cuotas',
                             'contrato_garantias', 'garantia_movimientos'] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
        EXECUTE format('CREATE POLICY licencia ON %I
            USING (licencia_id = NULLIF(current_setting(''app.licencia'', true), '''')::integer)
            WITH CHECK (licencia_id = NULLIF(current_setting(''app.licencia'', true), '''')::integer)', t);
    END LOOP;
END $$;

-- Activos fijos: tangibles (33), propiedades de inversión (31) e intangibles
-- (34) con dos libros por activo: financiero (NIIF, vida útil en meses) y
-- tributario (tasa anual). Los importes de cálculo van con 4 decimales; los
-- asientos, con 2. Cada mes calculado guarda el cargo de ambos libros y el
-- asiento de depreciación que lo contabiliza.

CREATE TABLE activos_config (
    empresa_id      integer PRIMARY KEY REFERENCES empresas ON DELETE CASCADE,
    licencia_id     integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                    REFERENCES licencias ON DELETE CASCADE,
    subdiario       text NOT NULL DEFAULT '',   -- asientos de depreciación y bajas
    cta_baja_venta  text NOT NULL DEFAULT '',   -- costo neto de enajenación (655)
    cta_baja_castigo text NOT NULL DEFAULT '',  -- retiro sin venta (castigo, desmedro)
    modificado      timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE activo_categorias (
    id               serial PRIMARY KEY,
    licencia_id      integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                     REFERENCES licencias ON DELETE CASCADE,
    empresa_id       integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    codigo           text NOT NULL,
    descripcion      text NOT NULL,
    naturaleza       text NOT NULL CHECK (naturaleza IN ('tangible', 'inversion', 'intangible')),
    cta_activo       text NOT NULL,
    cta_depreciacion text NOT NULL,             -- 39x
    cta_gasto        text NOT NULL,             -- 68x
    vida_util_meses  integer NOT NULL DEFAULT 0 CHECK (vida_util_meses >= 0),
    tasa_tributaria  numeric(6, 2) NOT NULL DEFAULT 0 CHECK (tasa_tributaria BETWEEN 0 AND 100),
    clase_tributaria text NOT NULL DEFAULT '',  -- clase del art. 22 RLIR / art. 39 LIR que fija la tasa máxima
    activo           boolean NOT NULL DEFAULT true,
    UNIQUE (empresa_id, codigo)
);

CREATE TABLE activos (
    id                bigserial PRIMARY KEY,
    licencia_id       integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                      REFERENCES licencias ON DELETE CASCADE,
    empresa_id        integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    categoria_id      integer NOT NULL REFERENCES activo_categorias,
    codigo            text NOT NULL,
    descripcion       text NOT NULL,
    naturaleza        text NOT NULL CHECK (naturaleza IN ('tangible', 'inversion', 'intangible')),
    marca             text NOT NULL DEFAULT '',
    modelo            text NOT NULL DEFAULT '',
    serie             text NOT NULL DEFAULT '',   -- número de serie o placa
    ubicacion         text NOT NULL DEFAULT '',
    centro_costo      text NOT NULL DEFAULT '',
    estado            text NOT NULL DEFAULT '9' CHECK (estado IN ('1', '2', '9')), -- PLE tabla 19
    catalogo          text NOT NULL DEFAULT '' CHECK (catalogo IN ('', '1', '3')), -- PLE tabla 13: UNSPSC o GTIN
    codigo_existencia text NOT NULL DEFAULT '',
    cta_activo        text NOT NULL,
    cta_depreciacion  text NOT NULL,
    cta_gasto         text NOT NULL,
    fecha_adquisicion date NOT NULL,
    fecha_inicio_uso  date NOT NULL,
    costo             numeric(18, 4) NOT NULL CHECK (costo > 0),
    valor_residual    numeric(18, 4) NOT NULL DEFAULT 0 CHECK (valor_residual >= 0),
    vida_indefinida   boolean NOT NULL DEFAULT false,
    vida_util_meses   integer NOT NULL DEFAULT 0 CHECK (vida_util_meses >= 0),
    tasa_tributaria   numeric(6, 2) NOT NULL DEFAULT 0 CHECK (tasa_tributaria BETWEEN 0 AND 100),
    -- intangibles (art. 44 g LIR): '' no aplica, 'unico' 100 % en el ejercicio, 'lineal' hasta en 10 años
    opcion_tributaria text NOT NULL DEFAULT '' CHECK (opcion_tributaria IN ('', 'unico', 'lineal')),
    -- depreciación acumulada antes del primer mes calculado en contabb
    dep_inicial_niif  numeric(18, 4) NOT NULL DEFAULT 0 CHECK (dep_inicial_niif >= 0),
    dep_inicial_trib  numeric(18, 4) NOT NULL DEFAULT 0 CHECK (dep_inicial_trib >= 0),
    comprobante_id    bigint REFERENCES comprobantes ON DELETE SET NULL, -- asiento de adquisición (CUO del PLE)
    creado            timestamptz NOT NULL DEFAULT now(),
    modificado        timestamptz NOT NULL DEFAULT now(),
    UNIQUE (empresa_id, codigo),
    CHECK (valor_residual < costo),
    CHECK (fecha_inicio_uso >= fecha_adquisicion),
    CHECK (dep_inicial_niif <= costo - valor_residual AND dep_inicial_trib <= costo)
);
CREATE INDEX activos_categoria ON activos (empresa_id, categoria_id);

-- Mes calculado: un asiento por empresa y mes
CREATE TABLE activos_calculos (
    licencia_id    integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                   REFERENCES licencias ON DELETE CASCADE,
    empresa_id     integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    anio           integer NOT NULL,
    mes            integer NOT NULL CHECK (mes BETWEEN 1 AND 12),
    comprobante_id bigint REFERENCES comprobantes ON DELETE SET NULL,
    usuario_id     integer REFERENCES usuarios ON DELETE SET NULL,
    creado         timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (empresa_id, anio, mes)
);

-- Cargo del mes por activo en ambos libros
CREATE TABLE activos_depreciacion (
    licencia_id  integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                 REFERENCES licencias ON DELETE CASCADE,
    empresa_id   integer NOT NULL,
    activo_id    bigint NOT NULL REFERENCES activos ON DELETE CASCADE,
    anio         integer NOT NULL,
    mes          integer NOT NULL,
    cargo_niif   numeric(18, 4) NOT NULL DEFAULT 0,
    cargo_trib   numeric(18, 4) NOT NULL DEFAULT 0,
    acum_niif    numeric(18, 4) NOT NULL DEFAULT 0, -- acumulada al cierre del mes, incluida la inicial
    acum_trib    numeric(18, 4) NOT NULL DEFAULT 0,
    PRIMARY KEY (activo_id, anio, mes),
    FOREIGN KEY (empresa_id, anio, mes) REFERENCES activos_calculos ON DELETE CASCADE
);
CREATE INDEX activos_depreciacion_periodo ON activos_depreciacion (empresa_id, anio, mes);

-- Retiro total del activo por venta o castigo
CREATE TABLE activos_bajas (
    activo_id      bigint PRIMARY KEY REFERENCES activos ON DELETE CASCADE,
    licencia_id    integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                   REFERENCES licencias ON DELETE CASCADE,
    empresa_id     integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    fecha          date NOT NULL,
    tipo           text NOT NULL CHECK (tipo IN ('venta', 'castigo')),
    precio_venta   numeric(18, 2) NOT NULL DEFAULT 0 CHECK (precio_venta >= 0),
    costo          numeric(18, 4) NOT NULL,
    dep_niif       numeric(18, 4) NOT NULL,
    dep_trib       numeric(18, 4) NOT NULL,
    glosa          text NOT NULL DEFAULT '',
    comprobante_id bigint REFERENCES comprobantes ON DELETE SET NULL,
    usuario_id     integer REFERENCES usuarios ON DELETE SET NULL,
    creado         timestamptz NOT NULL DEFAULT now()
);

DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['activos_config', 'activo_categorias', 'activos', 'activos_calculos',
                             'activos_depreciacion', 'activos_bajas'] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
        EXECUTE format('CREATE POLICY licencia ON %I
            USING (licencia_id = NULLIF(current_setting(''app.licencia'', true), '''')::integer)
            WITH CHECK (licencia_id = NULLIF(current_setting(''app.licencia'', true), '''')::integer)', t);
    END LOOP;
END $$;

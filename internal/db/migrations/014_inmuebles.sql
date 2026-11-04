-- Activos inmobiliarios por unidad: inmueble matriz -> nivel -> unidad
-- inmobiliaria (sección exclusiva, bien común o zona reservada). Los
-- componentes de cada unidad (terreno, edificación, equipos) son activos del
-- registro enlazados a ella. Las áreas van en m² con 6 decimales; las
-- alícuotas (Ley 27157), en porcentaje con 6 decimales.

CREATE TABLE inmuebles (
    id                serial PRIMARY KEY,
    licencia_id       integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                      REFERENCES licencias ON DELETE CASCADE,
    empresa_id        integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    codigo            text NOT NULL,
    nombre            text NOT NULL,
    direccion         text NOT NULL DEFAULT '',
    ubigeo            text NOT NULL DEFAULT '',
    partida_registral text NOT NULL DEFAULT '',  -- SUNARP
    activo            boolean NOT NULL DEFAULT true,
    UNIQUE (empresa_id, codigo)
);

-- Sótanos, pisos, azotea: orden fija la posición en la matriz
CREATE TABLE inmueble_niveles (
    id          serial PRIMARY KEY,
    licencia_id integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                REFERENCES licencias ON DELETE CASCADE,
    empresa_id  integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    inmueble_id integer NOT NULL REFERENCES inmuebles ON DELETE CASCADE,
    orden       integer NOT NULL DEFAULT 0,
    codigo      text NOT NULL,
    nombre      text NOT NULL,
    UNIQUE (inmueble_id, codigo)
);

CREATE TABLE unidades (
    id                bigserial PRIMARY KEY,
    licencia_id       integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                      REFERENCES licencias ON DELETE CASCADE,
    empresa_id        integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    inmueble_id       integer NOT NULL REFERENCES inmuebles,
    nivel_id          integer NOT NULL REFERENCES inmueble_niveles,
    numero            text NOT NULL,              -- numeración actual
    numero_anterior   text NOT NULL DEFAULT '',
    descripcion       text NOT NULL,
    seccion           text NOT NULL CHECK (seccion IN ('exclusiva', 'comun', 'reservada')),
    uso               text NOT NULL DEFAULT '',   -- tienda, oficina, pasaje, ascensor...
    partida_registral text NOT NULL DEFAULT '',
    area_inicial      numeric(12, 6) NOT NULL DEFAULT 0 CHECK (area_inicial >= 0),
    alicuota          numeric(12, 6) NOT NULL DEFAULT 0 CHECK (alicuota BETWEEN 0 AND 100),
    -- existencia (20/21, no se deprecia), inversión (31, NIC 40) o uso propio (33, NIC 16)
    clasificacion     text NOT NULL DEFAULT 'inversion' CHECK (clasificacion IN ('existencia', 'inversion', 'uso_propio')),
    creado            timestamptz NOT NULL DEFAULT now(),
    UNIQUE (inmueble_id, numero)
);
CREATE INDEX unidades_nivel ON unidades (nivel_id);

-- Venta de una unidad exclusiva: un asiento que retira sus componentes y,
-- si se absorbe, la parte de los bienes comunes que le corresponde
CREATE TABLE unidad_ventas (
    id             bigserial PRIMARY KEY,
    licencia_id    integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                   REFERENCES licencias ON DELETE CASCADE,
    empresa_id     integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    unidad_id      bigint NOT NULL REFERENCES unidades ON DELETE CASCADE,
    fecha          date NOT NULL,
    precio_venta   numeric(18, 2) NOT NULL DEFAULT 0 CHECK (precio_venta >= 0),
    absorbe        boolean NOT NULL DEFAULT true,
    glosa          text NOT NULL DEFAULT '',
    comprobante_id bigint REFERENCES comprobantes ON DELETE SET NULL,
    usuario_id     integer REFERENCES usuarios ON DELETE SET NULL,
    creado         timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE unidad_areas (
    id          bigserial PRIMARY KEY,
    licencia_id integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                REFERENCES licencias ON DELETE CASCADE,
    empresa_id  integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    unidad_id   bigint NOT NULL REFERENCES unidades ON DELETE CASCADE,
    fecha       date NOT NULL,
    tipo        text NOT NULL CHECK (tipo IN ('ampliacion', 'retiro', 'venta')),
    area        numeric(12, 6) NOT NULL CHECK (area > 0),
    glosa       text NOT NULL DEFAULT '',
    venta_id    bigint REFERENCES unidad_ventas ON DELETE CASCADE,
    creado      timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX unidad_areas_unidad ON unidad_areas (unidad_id, fecha);

-- Reclasificación de una unidad entre existencias (20/21), inversión (31) y
-- uso propio (33): sus componentes salen por transferencia y, si el destino
-- es un activo, siguen como activos nuevos con su costo y depreciación
CREATE TABLE unidad_reclasificaciones (
    id             bigserial PRIMARY KEY,
    licencia_id    integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                   REFERENCES licencias ON DELETE CASCADE,
    empresa_id     integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    unidad_id      bigint NOT NULL REFERENCES unidades ON DELETE CASCADE,
    fecha          date NOT NULL,
    desde          text NOT NULL,
    hacia          text NOT NULL,
    comprobante_id bigint REFERENCES comprobantes ON DELETE SET NULL,
    usuario_id     integer REFERENCES usuarios ON DELETE SET NULL,
    creado         timestamptz NOT NULL DEFAULT now()
);

ALTER TABLE activos
    ADD COLUMN unidad_id  bigint REFERENCES unidades ON DELETE SET NULL,
    ADD COLUMN componente text NOT NULL DEFAULT '' CHECK (componente IN ('', 'terreno', 'edificacion', 'equipos', 'otros')),
    -- alta por reclasificación: entra por transferencia en la fecha de esta
    ADD COLUMN reclasificacion_id bigint REFERENCES unidad_reclasificaciones ON DELETE CASCADE;
CREATE INDEX activos_unidad ON activos (unidad_id) WHERE unidad_id IS NOT NULL;

-- Retiro parcial: una fracción del costo, del valor residual y de la
-- depreciación acumulada; el resto sigue depreciándose
CREATE TABLE activos_retiros (
    id             bigserial PRIMARY KEY,
    licencia_id    integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                   REFERENCES licencias ON DELETE CASCADE,
    empresa_id     integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    activo_id      bigint NOT NULL REFERENCES activos ON DELETE CASCADE,
    fecha          date NOT NULL,
    tipo           text NOT NULL CHECK (tipo IN ('venta', 'castigo')),
    porcentaje     numeric(12, 6) NOT NULL CHECK (porcentaje > 0 AND porcentaje < 100), -- del saldo a la fecha
    costo          numeric(18, 4) NOT NULL,
    residual       numeric(18, 4) NOT NULL DEFAULT 0,
    dep_niif       numeric(18, 4) NOT NULL,
    dep_trib       numeric(18, 4) NOT NULL,
    glosa          text NOT NULL DEFAULT '',
    comprobante_id bigint REFERENCES comprobantes ON DELETE SET NULL,
    venta_id       bigint REFERENCES unidad_ventas ON DELETE CASCADE,
    area_id        bigint REFERENCES unidad_areas ON DELETE CASCADE,
    usuario_id     integer REFERENCES usuarios ON DELETE SET NULL,
    creado         timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX activos_retiros_activo ON activos_retiros (activo_id, fecha);

-- Bajas: la transferencia es la reclasificación (31 <-> 33, o a existencias)
ALTER TABLE activos_bajas DROP CONSTRAINT activos_bajas_tipo_check;
ALTER TABLE activos_bajas
    ADD CONSTRAINT activos_bajas_tipo_check CHECK (tipo IN ('venta', 'castigo', 'transferencia')),
    ADD COLUMN venta_id bigint REFERENCES unidad_ventas ON DELETE CASCADE,
    ADD COLUMN reclasificacion_id bigint REFERENCES unidad_reclasificaciones ON DELETE CASCADE;

-- Cuenta de existencias inmobiliarias (20/21) para reclasificar unidades
ALTER TABLE activos_config ADD COLUMN cta_existencias text NOT NULL DEFAULT '';

DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['inmuebles', 'inmueble_niveles', 'unidades', 'unidad_ventas', 'unidad_areas',
                             'unidad_reclasificaciones', 'activos_retiros'] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
        EXECUTE format('CREATE POLICY licencia ON %I
            USING (licencia_id = NULLIF(current_setting(''app.licencia'', true), '''')::integer)
            WITH CHECK (licencia_id = NULLIF(current_setting(''app.licencia'', true), '''')::integer)', t);
    END LOOP;
END $$;

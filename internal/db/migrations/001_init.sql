-- Esquema inicial de contabb.

CREATE TABLE usuarios (
    id            serial PRIMARY KEY,
    alias         text NOT NULL UNIQUE,
    nombre        text NOT NULL,
    password_hash text NOT NULL,
    rol           text NOT NULL DEFAULT 'contador' CHECK (rol IN ('admin', 'contador', 'consulta')),
    activo        boolean NOT NULL DEFAULT true,
    creado        timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE sesiones (
    token      text PRIMARY KEY,
    usuario_id integer NOT NULL REFERENCES usuarios ON DELETE CASCADE,
    empresa_id integer,
    anio       integer NOT NULL DEFAULT extract(year FROM now())::int,
    mes        integer NOT NULL DEFAULT extract(month FROM now())::int,
    csrf       text NOT NULL,
    expira     timestamptz NOT NULL,
    creado     timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE empresas (
    id     serial PRIMARY KEY,
    codigo text NOT NULL UNIQUE,
    nombre text NOT NULL,
    ruc    text NOT NULL DEFAULT '',
    activo boolean NOT NULL DEFAULT true
);

ALTER TABLE sesiones ADD FOREIGN KEY (empresa_id) REFERENCES empresas ON DELETE SET NULL;

-- Catálogos por empresa: subdiarios, monedas, centros_costo, tipos_documento,
-- tipos_anexo, tipos_cuenta, niveles_saldo, tipos_conversion… La tabla
-- "tablas" describe las demás.
CREATE TABLE tablas_generales (
    empresa_id    integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    tabla         text NOT NULL,
    clave         text NOT NULL,
    descripcion   text NOT NULL DEFAULT '',
    codigo_fiscal text NOT NULL DEFAULT '',  -- tipos_documento: código del comprobante ante la autoridad tributaria
    PRIMARY KEY (empresa_id, tabla, clave)
);

-- Plan de cuentas
CREATE TABLE cuentas (
    empresa_id    integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    codigo        text NOT NULL,
    descripcion   text NOT NULL,
    imputable     boolean NOT NULL,
    tipo_cuenta   text NOT NULL DEFAULT '',   -- tipos_cuenta: A activo, P pasivo, G resultados, O orden, X título
    nivel_saldo   text NOT NULL DEFAULT '1',  -- niveles_saldo: 1 cuenta, 2 cuenta+anexo, 3 cuenta+anexo+documento
    tipo_anexo    text NOT NULL DEFAULT '',   -- tipos_anexo
    requiere_cc   boolean NOT NULL DEFAULT false,
    requiere_venc boolean NOT NULL DEFAULT false,
    moneda_ref    text NOT NULL DEFAULT '',
    cta_cargo     text NOT NULL DEFAULT '',   -- cuenta automática de cargo (destino)
    cta_abono     text NOT NULL DEFAULT '',   -- cuenta automática de abono
    activo        boolean NOT NULL DEFAULT true,
    PRIMARY KEY (empresa_id, codigo),
    CHECK (codigo ~ '^[0-9]+$')
);

-- Clientes, proveedores, personal y demás auxiliares
CREATE TABLE anexos (
    empresa_id  integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    tipo        text NOT NULL,
    codigo      text NOT NULL,
    descripcion text NOT NULL,
    ruc         text NOT NULL DEFAULT '',
    moneda      text NOT NULL DEFAULT '',
    activo      boolean NOT NULL DEFAULT true,
    PRIMARY KEY (empresa_id, tipo, codigo)
);

-- Tipo de cambio diario, común a todas las empresas
CREATE TABLE tipos_cambio (
    moneda text NOT NULL,
    fecha  date NOT NULL,
    compra numeric(14, 6) NOT NULL CHECK (compra > 0),
    venta  numeric(14, 6) NOT NULL CHECK (venta > 0),
    PRIMARY KEY (moneda, fecha)
);

-- Cierre mensual (mes 0 = apertura)
CREATE TABLE periodos (
    empresa_id integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    anio       integer NOT NULL,
    mes        integer NOT NULL CHECK (mes BETWEEN 0 AND 12),
    cerrado    boolean NOT NULL DEFAULT false,
    PRIMARY KEY (empresa_id, anio, mes)
);

-- Último número por subdiario y mes
CREATE TABLE correlativos (
    empresa_id integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    subdiario  text NOT NULL,
    anio       integer NOT NULL,
    mes        integer NOT NULL,
    ultimo     integer NOT NULL DEFAULT 0,
    PRIMARY KEY (empresa_id, subdiario, anio, mes)
);

-- Asientos contables
CREATE TABLE comprobantes (
    id              bigserial PRIMARY KEY,
    empresa_id      integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    anio            integer NOT NULL,
    mes             integer NOT NULL CHECK (mes BETWEEN 0 AND 12),
    subdiario       text NOT NULL,
    numero          text NOT NULL,           -- MM + correlativo de 4 dígitos
    fecha           date NOT NULL,
    moneda          text NOT NULL CHECK (moneda IN ('MN', 'US')),
    tipo_conversion text NOT NULL DEFAULT 'venta' CHECK (tipo_conversion IN ('venta', 'compra', 'especial', 'fecha')),
    tipo_cambio     numeric(14, 6) NOT NULL CHECK (tipo_cambio > 0),
    glosa           text NOT NULL DEFAULT '',
    estado          text NOT NULL DEFAULT 'V' CHECK (estado IN ('V', 'A')),
    usuario_id      integer REFERENCES usuarios ON DELETE SET NULL,
    origen          text NOT NULL DEFAULT '',  -- '' registrado en contabb, 'importado' migrado de otro sistema
    usuario_origen  text NOT NULL DEFAULT '',  -- usuario que lo registró en el sistema de origen
    creado          timestamptz NOT NULL DEFAULT now(),
    modificado      timestamptz NOT NULL DEFAULT now(),
    UNIQUE (empresa_id, anio, subdiario, numero)
);

-- Líneas del asiento (debe / haber)
CREATE TABLE comprobante_lineas (
    comprobante_id bigint NOT NULL REFERENCES comprobantes ON DELETE CASCADE,
    secuencia      integer NOT NULL,
    empresa_id     integer NOT NULL,
    cuenta         text NOT NULL,
    anexo_tipo     text NOT NULL DEFAULT '',
    anexo_codigo   text NOT NULL DEFAULT '',
    centro_costo   text NOT NULL DEFAULT '',
    dh             char(1) NOT NULL CHECK (dh IN ('D', 'H')),
    importe        numeric(16, 2) NOT NULL,
    importe_mn     numeric(16, 2) NOT NULL,
    importe_us     numeric(16, 2) NOT NULL,
    tipo_doc       text NOT NULL DEFAULT '',
    num_doc        text NOT NULL DEFAULT '',
    fecha_doc      date,
    fecha_ven      date,
    glosa          text NOT NULL DEFAULT '',
    automatica     boolean NOT NULL DEFAULT false,
    PRIMARY KEY (comprobante_id, secuencia),
    -- una línea con importe 0 solo ajusta soles o dólares (redondeos)
    CONSTRAINT comprobante_lineas_importe_check
        CHECK (importe > 0 OR (importe = 0 AND (importe_mn <> 0 OR importe_us <> 0))),
    FOREIGN KEY (empresa_id, cuenta) REFERENCES cuentas (empresa_id, codigo)
);

CREATE INDEX comprobante_lineas_cuenta ON comprobante_lineas (empresa_id, cuenta);
CREATE INDEX comprobantes_periodo ON comprobantes (empresa_id, anio, mes);

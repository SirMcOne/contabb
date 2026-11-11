-- Sales and CRM: salespeople and their commissions, customers' credit
-- lines, leads, opportunities, activities, sales quotations, collection
-- follow-up and customer receipts.

-- The company's sales setup.
CREATE TABLE ventas_config (
    licencia_id      integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                     REFERENCES licencias ON DELETE CASCADE,
    empresa_id       integer PRIMARY KEY REFERENCES empresas ON DELETE CASCADE,
    subdiario_cobros text NOT NULL DEFAULT '',
    cta_retenciones  text NOT NULL DEFAULT '', -- IGV withheld by customers (40)
    cta_detracciones text NOT NULL DEFAULT '', -- the Banco de la Nación account of the SPOT deposits (10)
    bloquear_credito boolean NOT NULL DEFAULT true, -- orders over the credit line are refused, not only warned
    validez_cotizacion integer NOT NULL DEFAULT 15  -- days a quotation is valid by default
);

CREATE TABLE vendedores (
    licencia_id integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                REFERENCES licencias ON DELETE CASCADE,
    empresa_id  integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    codigo      text NOT NULL,
    nombre      text NOT NULL,
    email       text NOT NULL DEFAULT '',
    usuario_id  integer REFERENCES usuarios ON DELETE SET NULL,
    comision    numeric(5, 2) NOT NULL DEFAULT 0, -- % of the sales value
    meta        numeric(14, 2) NOT NULL DEFAULT 0, -- monthly sales target in soles
    activo      boolean NOT NULL DEFAULT true,
    PRIMARY KEY (empresa_id, codigo)
);

-- A customer's credit line and salesperson, by its identity document.
CREATE TABLE clientes_credito (
    licencia_id    integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                   REFERENCES licencias ON DELETE CASCADE,
    empresa_id     integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    cliente_doc    text NOT NULL,
    cliente_nombre text NOT NULL,
    limite         numeric(14, 2) NOT NULL DEFAULT 0, -- in soles; 0: no credit
    dias           integer NOT NULL DEFAULT 0,
    vendedor       text NOT NULL DEFAULT '',
    bloqueado      boolean NOT NULL DEFAULT false,
    observaciones  text NOT NULL DEFAULT '',
    modificado     timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (empresa_id, cliente_doc)
);

CREATE TABLE prospectos (
    licencia_id  integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                 REFERENCES licencias ON DELETE CASCADE,
    id           bigserial PRIMARY KEY,
    empresa_id   integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    contacto     text NOT NULL,
    razon_social text NOT NULL DEFAULT '',
    doc_tipo     text NOT NULL DEFAULT '6',
    doc          text NOT NULL DEFAULT '',
    email        text NOT NULL DEFAULT '',
    telefono     text NOT NULL DEFAULT '',
    origen       text NOT NULL DEFAULT '',
    estado       text NOT NULL DEFAULT 'nuevo' CHECK (estado IN ('nuevo', 'contactado', 'calificado', 'descartado', 'convertido')),
    vendedor     text NOT NULL DEFAULT '',
    notas        text NOT NULL DEFAULT '',
    usuario_id   integer REFERENCES usuarios ON DELETE SET NULL,
    creado       timestamptz NOT NULL DEFAULT now(),
    modificado   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX prospectos_empresa ON prospectos (empresa_id, estado);

CREATE TABLE oportunidades (
    licencia_id    integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                   REFERENCES licencias ON DELETE CASCADE,
    id             bigserial PRIMARY KEY,
    empresa_id     integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    numero         integer NOT NULL,
    titulo         text NOT NULL,
    prospecto_id   bigint REFERENCES prospectos ON DELETE SET NULL,
    cliente_doc    text NOT NULL DEFAULT '',
    cliente_nombre text NOT NULL,
    vendedor       text NOT NULL DEFAULT '',
    etapa          text NOT NULL DEFAULT 'prospeccion'
                   CHECK (etapa IN ('prospeccion', 'calificacion', 'propuesta', 'negociacion', 'ganada', 'perdida')),
    monto          numeric(14, 2) NOT NULL DEFAULT 0,
    moneda         text NOT NULL DEFAULT 'PEN',
    probabilidad   integer NOT NULL DEFAULT 10 CHECK (probabilidad BETWEEN 0 AND 100),
    cierre         date,  -- expected closing date
    cerrada        date,  -- when it was won or lost
    motivo_perdida text NOT NULL DEFAULT '',
    notas          text NOT NULL DEFAULT '',
    usuario_id     integer REFERENCES usuarios ON DELETE SET NULL,
    creado         timestamptz NOT NULL DEFAULT now(),
    modificado     timestamptz NOT NULL DEFAULT now(),
    UNIQUE (empresa_id, numero)
);
ALTER TABLE prospectos ADD COLUMN oportunidad_id bigint REFERENCES oportunidades ON DELETE SET NULL;

CREATE TABLE actividades (
    licencia_id    integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                   REFERENCES licencias ON DELETE CASCADE,
    id             bigserial PRIMARY KEY,
    empresa_id     integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    tipo           text NOT NULL CHECK (tipo IN ('llamada', 'reunion', 'correo', 'visita', 'tarea')),
    fecha          date NOT NULL,
    hora           text NOT NULL DEFAULT '', -- HH:MM
    asunto         text NOT NULL,
    notas          text NOT NULL DEFAULT '',
    vendedor       text NOT NULL DEFAULT '',
    prospecto_id   bigint REFERENCES prospectos ON DELETE CASCADE,
    oportunidad_id bigint REFERENCES oportunidades ON DELETE CASCADE,
    cliente_doc    text NOT NULL DEFAULT '',
    cliente_nombre text NOT NULL DEFAULT '',
    hecha          timestamptz,
    resultado      text NOT NULL DEFAULT '',
    usuario_id     integer REFERENCES usuarios ON DELETE SET NULL,
    creado         timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX actividades_fecha ON actividades (empresa_id, fecha);

-- Sales quotations: priced like a sales order, later turned into one.
CREATE TABLE cotizaciones_venta (
    licencia_id    integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                   REFERENCES licencias ON DELETE CASCADE,
    id             bigserial PRIMARY KEY,
    empresa_id     integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    numero         integer NOT NULL,
    fecha          date NOT NULL,
    validez        date NOT NULL,
    cliente_doc    text NOT NULL DEFAULT '',
    cliente_nombre text NOT NULL,
    moneda         text NOT NULL DEFAULT 'PEN',
    total          numeric(14, 2) NOT NULL DEFAULT 0,
    datos          jsonb NOT NULL,
    lista_precios  text NOT NULL DEFAULT '',
    condiciones    text NOT NULL DEFAULT '', -- payment and delivery terms
    vendedor       text NOT NULL DEFAULT '',
    oportunidad_id bigint REFERENCES oportunidades ON DELETE SET NULL,
    respuesta      text NOT NULL DEFAULT '' CHECK (respuesta IN ('', 'aceptada', 'rechazada')),
    motivo         text NOT NULL DEFAULT '',
    anulada        boolean NOT NULL DEFAULT false,
    usuario_id     integer REFERENCES usuarios ON DELETE SET NULL,
    creado         timestamptz NOT NULL DEFAULT now(),
    modificado     timestamptz NOT NULL DEFAULT now(),
    UNIQUE (empresa_id, numero)
);

ALTER TABLE ordenes_venta ADD COLUMN vendedor text NOT NULL DEFAULT '',
    ADD COLUMN cotizacion_id bigint REFERENCES cotizaciones_venta ON DELETE SET NULL;
ALTER TABLE cpe ADD COLUMN vendedor text NOT NULL DEFAULT '';

-- Collection follow-up: each call, visit or letter to a customer about
-- what it owes, with the payment it promised.
CREATE TABLE gestiones_cobranza (
    licencia_id        integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                       REFERENCES licencias ON DELETE CASCADE,
    id                 bigserial PRIMARY KEY,
    empresa_id         integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    fecha              date NOT NULL,
    cliente_doc        text NOT NULL,
    cliente_nombre     text NOT NULL DEFAULT '',
    documento          text NOT NULL DEFAULT '',
    medio              text NOT NULL CHECK (medio IN ('llamada', 'correo', 'whatsapp', 'visita', 'carta')),
    resultado          text NOT NULL,
    compromiso_fecha   date,
    compromiso_importe numeric(14, 2) NOT NULL DEFAULT 0,
    usuario_id         integer REFERENCES usuarios ON DELETE SET NULL,
    creado             timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX gestiones_cobranza_cliente ON gestiones_cobranza (empresa_id, cliente_doc);

-- Customer receipts: collected documents posted against cash or bank.
CREATE TABLE cobranzas (
    licencia_id    integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                   REFERENCES licencias ON DELETE CASCADE,
    id             bigserial PRIMARY KEY,
    empresa_id     integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    numero         integer NOT NULL,
    fecha          date NOT NULL,
    moneda         text NOT NULL CHECK (moneda IN ('MN', 'US')),
    cuenta_caja    text NOT NULL,
    anexo_caja     text NOT NULL DEFAULT '',
    referencia     text NOT NULL DEFAULT '',
    observaciones  text NOT NULL DEFAULT '',
    comprobante_id bigint REFERENCES comprobantes ON DELETE SET NULL,
    usuario_id     integer REFERENCES usuarios ON DELETE SET NULL,
    creado         timestamptz NOT NULL DEFAULT now(),
    UNIQUE (empresa_id, numero)
);
CREATE TABLE cobranzas_lineas (
    licencia_id  integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                 REFERENCES licencias ON DELETE CASCADE,
    cobranza_id  bigint NOT NULL REFERENCES cobranzas ON DELETE CASCADE,
    linea        integer NOT NULL,
    cuenta       text NOT NULL,
    anexo_codigo text NOT NULL DEFAULT '',
    cliente      text NOT NULL DEFAULT '',
    tipo_doc     text NOT NULL,
    num_doc      text NOT NULL,
    fecha_ven    date,
    importe      numeric(14, 2) NOT NULL,
    retencion    numeric(14, 2) NOT NULL DEFAULT 0,
    detraccion   numeric(14, 2) NOT NULL DEFAULT 0,
    PRIMARY KEY (cobranza_id, linea)
);

DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['ventas_config', 'vendedores', 'clientes_credito', 'prospectos', 'oportunidades', 'actividades',
                             'cotizaciones_venta', 'gestiones_cobranza', 'cobranzas', 'cobranzas_lineas'] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
        EXECUTE format($p$CREATE POLICY licencia ON %I
            USING (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer)
            WITH CHECK (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer)$p$, t);
    END LOOP;
END $$;

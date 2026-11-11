-- Compras, fase 2 (SRM): requerimientos internos, cotizaciones de proveedores
-- y su cuadro comparativo, aprobación de órdenes por monto, recepción de
-- bienes o conformidad de servicios, programación de pagos con detracciones
-- y retenciones, y evaluación de proveedores.

ALTER TABLE compras_config
    ADD COLUMN aprobacion_monto   numeric(14, 2) NOT NULL DEFAULT 0,   -- orders from this total (in soles) need approval; 0: none do
    ADD COLUMN exigir_recepcion   boolean NOT NULL DEFAULT false,      -- register only orders fully received
    ADD COLUMN subdiario_pagos    text NOT NULL DEFAULT '',
    ADD COLUMN cta_detracciones   text NOT NULL DEFAULT '',            -- cash or bank that pays the SPOT deposits; empty: the payment's
    ADD COLUMN agente_retencion   boolean NOT NULL DEFAULT false,      -- the company withholds 3% of the IGV regime
    ADD COLUMN cta_retenciones    text NOT NULL DEFAULT '';            -- 40113

-- Requerimientos internos: what an area needs bought.
CREATE TABLE requerimientos (
    licencia_id     integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                    REFERENCES licencias ON DELETE CASCADE,
    id              bigserial PRIMARY KEY,
    empresa_id      integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    numero          integer NOT NULL,
    fecha           date NOT NULL,
    solicitante     text NOT NULL,
    centro_costo    text NOT NULL DEFAULT '',
    motivo          text NOT NULL DEFAULT '',
    fecha_requerida date,
    estado          text NOT NULL DEFAULT 'pendiente' CHECK (estado IN ('pendiente', 'aprobado', 'rechazado', 'anulado')),
    revisado_por    integer,                       -- who approved or rejected it
    revisado        timestamptz,
    nota_revision   text NOT NULL DEFAULT '',
    usuario_id      integer,
    creado          timestamptz NOT NULL DEFAULT now(),
    modificado      timestamptz NOT NULL DEFAULT now(),
    UNIQUE (empresa_id, numero)
);

CREATE TABLE requerimientos_lineas (
    licencia_id      integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                     REFERENCES licencias ON DELETE CASCADE,
    requerimiento_id bigint NOT NULL REFERENCES requerimientos ON DELETE CASCADE,
    linea            integer NOT NULL,
    producto         text NOT NULL DEFAULT '',
    descripcion      text NOT NULL,
    unidad           text NOT NULL DEFAULT 'NIU',
    cantidad         numeric(22, 10) NOT NULL CHECK (cantidad > 0),
    PRIMARY KEY (requerimiento_id, linea)
);

-- Cotizaciones de proveedores for a requisition: one price per requisition line.
CREATE TABLE cotizaciones (
    licencia_id        integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                       REFERENCES licencias ON DELETE CASCADE,
    id                 bigserial PRIMARY KEY,
    empresa_id         integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    requerimiento_id   bigint NOT NULL REFERENCES requerimientos ON DELETE CASCADE,
    fecha              date NOT NULL,
    referencia         text NOT NULL DEFAULT '',   -- the supplier's quote number
    proveedor_tipo_doc text NOT NULL DEFAULT '6',
    proveedor_doc      text NOT NULL DEFAULT '',
    proveedor_nombre   text NOT NULL,
    proveedor_email    text NOT NULL DEFAULT '',
    moneda             text NOT NULL DEFAULT 'PEN',
    condicion_pago     text NOT NULL DEFAULT '',
    plazo_entrega      integer NOT NULL DEFAULT 0, -- days
    validez            date,
    observaciones      text NOT NULL DEFAULT '',
    gravada            numeric(14, 2) NOT NULL DEFAULT 0,
    no_gravada         numeric(14, 2) NOT NULL DEFAULT 0,
    igv                numeric(14, 2) NOT NULL DEFAULT 0,
    total              numeric(14, 2) NOT NULL DEFAULT 0,
    creado             timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX cotizaciones_requerimiento ON cotizaciones (requerimiento_id);

CREATE TABLE cotizaciones_lineas (
    licencia_id    integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                   REFERENCES licencias ON DELETE CASCADE,
    cotizacion_id  bigint NOT NULL REFERENCES cotizaciones ON DELETE CASCADE,
    linea          integer NOT NULL,              -- the requisition's line
    valor_unitario numeric(22, 10) NOT NULL CHECK (valor_unitario >= 0),
    tipo_igv       integer NOT NULL DEFAULT 1,
    subtotal       numeric(14, 2) NOT NULL,
    igv            numeric(14, 2) NOT NULL,
    total          numeric(14, 2) NOT NULL,
    PRIMARY KEY (cotizacion_id, linea)
);

ALTER TABLE ordenes_compra
    ADD COLUMN requerimiento_id    bigint REFERENCES requerimientos ON DELETE SET NULL,
    ADD COLUMN cotizacion_id       bigint REFERENCES cotizaciones ON DELETE SET NULL,
    ADD COLUMN requiere_aprobacion boolean NOT NULL DEFAULT false,
    ADD COLUMN aprobada_por        integer,
    ADD COLUMN aprobada            timestamptz;

-- Recepciones: goods received or services found conforming, against an order's lines.
CREATE TABLE recepciones (
    licencia_id   integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                  REFERENCES licencias ON DELETE CASCADE,
    id            bigserial PRIMARY KEY,
    empresa_id    integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    orden_id      bigint NOT NULL REFERENCES ordenes_compra ON DELETE CASCADE,
    numero        integer NOT NULL,
    fecha         date NOT NULL,
    guia          text NOT NULL DEFAULT '',        -- the supplier's dispatch guide
    observaciones text NOT NULL DEFAULT '',
    anulada       boolean NOT NULL DEFAULT false,
    usuario_id    integer,
    creado        timestamptz NOT NULL DEFAULT now(),
    UNIQUE (empresa_id, numero)
);

CREATE INDEX recepciones_orden ON recepciones (orden_id);

CREATE TABLE recepciones_lineas (
    licencia_id  integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                 REFERENCES licencias ON DELETE CASCADE,
    recepcion_id bigint NOT NULL REFERENCES recepciones ON DELETE CASCADE,
    linea        integer NOT NULL,                 -- the order's line
    cantidad     numeric(22, 10) NOT NULL CHECK (cantidad > 0),
    PRIMARY KEY (recepcion_id, linea)
);

-- Programaciones de pago: a batch of payables to pay from one cash or bank account.
CREATE TABLE programaciones_pago (
    licencia_id    integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                   REFERENCES licencias ON DELETE CASCADE,
    id             bigserial PRIMARY KEY,
    empresa_id     integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    numero         integer NOT NULL,
    fecha          date NOT NULL,                  -- planned payment date
    moneda         text NOT NULL CHECK (moneda IN ('MN', 'US')),
    cuenta_caja    text NOT NULL,
    anexo_caja     text NOT NULL DEFAULT '',
    referencia     text NOT NULL DEFAULT '',       -- transfer or cheque
    observaciones  text NOT NULL DEFAULT '',
    anulada        boolean NOT NULL DEFAULT false,
    aprobada_por   integer,
    aprobada       timestamptz,
    comprobante_id bigint REFERENCES comprobantes ON DELETE SET NULL,
    usuario_id     integer,
    creado         timestamptz NOT NULL DEFAULT now(),
    modificado     timestamptz NOT NULL DEFAULT now(),
    UNIQUE (empresa_id, numero)
);

CREATE TABLE programaciones_pago_lineas (
    licencia_id     integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                    REFERENCES licencias ON DELETE CASCADE,
    programacion_id bigint NOT NULL REFERENCES programaciones_pago ON DELETE CASCADE,
    linea           integer NOT NULL,
    cuenta          text NOT NULL,
    anexo_codigo    text NOT NULL DEFAULT '',
    proveedor       text NOT NULL DEFAULT '',
    tipo_doc        text NOT NULL DEFAULT '',
    num_doc         text NOT NULL,
    fecha_ven       date,
    importe         numeric(14, 2) NOT NULL CHECK (importe > 0), -- applied to the document
    detraccion      numeric(14, 2) NOT NULL DEFAULT 0 CHECK (detraccion >= 0),
    retencion       numeric(14, 2) NOT NULL DEFAULT 0 CHECK (retencion >= 0),
    constancia      text NOT NULL DEFAULT '',     -- the SPOT deposit's certificate
    PRIMARY KEY (programacion_id, linea),
    CHECK (detraccion + retencion <= importe)
);

-- Evaluaciones de proveedores, from 1 (poor) to 5 (excellent).
CREATE TABLE evaluaciones_proveedor (
    licencia_id      integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                     REFERENCES licencias ON DELETE CASCADE,
    id               bigserial PRIMARY KEY,
    empresa_id       integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    proveedor_doc    text NOT NULL,
    proveedor_nombre text NOT NULL,
    fecha            date NOT NULL,
    orden_id         bigint REFERENCES ordenes_compra ON DELETE SET NULL,
    calidad          smallint NOT NULL CHECK (calidad BETWEEN 1 AND 5),
    plazo            smallint NOT NULL CHECK (plazo BETWEEN 1 AND 5),
    precio           smallint NOT NULL CHECK (precio BETWEEN 1 AND 5),
    servicio         smallint NOT NULL CHECK (servicio BETWEEN 1 AND 5),
    comentario       text NOT NULL DEFAULT '',
    usuario_id       integer,
    creado           timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX evaluaciones_proveedor_doc ON evaluaciones_proveedor (empresa_id, proveedor_doc);

DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['requerimientos', 'requerimientos_lineas', 'cotizaciones', 'cotizaciones_lineas', 'recepciones',
                             'recepciones_lineas', 'programaciones_pago', 'programaciones_pago_lineas', 'evaluaciones_proveedor'] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
        EXECUTE format($p$CREATE POLICY licencia ON %I
            USING (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer)
            WITH CHECK (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer)$p$, t);
    END LOOP;
END $$;

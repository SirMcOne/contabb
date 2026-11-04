-- Letras de cambio por cobrar (12) y por pagar (42): canje de documentos
-- por un cronograma de letras, intereses diferidos (37 / 49) que se
-- devengan (67 / 77) conforme vencen, cobranza, descuento, renovación,
-- protesto y pago. Importes en moneda nacional, con 2 decimales.

CREATE TABLE letras_config (
    empresa_id         integer PRIMARY KEY REFERENCES empresas ON DELETE CASCADE,
    licencia_id        integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                       REFERENCES licencias ON DELETE CASCADE,
    subdiario          text NOT NULL DEFAULT '',
    tipo_documento     text NOT NULL DEFAULT 'LE',  -- tipo de documento de la letra en los asientos
    cta_cartera        text NOT NULL DEFAULT '',    -- 1231 letras por cobrar en cartera
    cta_cobranza       text NOT NULL DEFAULT '',    -- 1232 en cobranza (opcional: si falta, quedan en cartera)
    cta_descuento      text NOT NULL DEFAULT '',    -- 1233 en descuento (opcional)
    cta_financiamiento text NOT NULL DEFAULT '',    -- 45x obligación con el banco por letras descontadas
    cta_pagar          text NOT NULL DEFAULT '',    -- 4231 letras por pagar
    cta_int_dif_pagar  text NOT NULL DEFAULT '',    -- 373 intereses diferidos (activo)
    cta_int_dif_cobrar text NOT NULL DEFAULT '',    -- 493 intereses diferidos (pasivo)
    cta_gasto_interes  text NOT NULL DEFAULT '',    -- 67x
    cta_ingreso_interes text NOT NULL DEFAULT '',   -- 77x
    tasa_moratoria     numeric(9, 4) NOT NULL DEFAULT 0, -- TEA % para liquidar intereses moratorios
    modificado         timestamptz NOT NULL DEFAULT now()
);

-- Planilla de canje: los documentos de un anexo que se cambian por letras
CREATE TABLE letras_canjes (
    id              bigserial PRIMARY KEY,
    licencia_id     integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                    REFERENCES licencias ON DELETE CASCADE,
    empresa_id      integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    tipo            text NOT NULL CHECK (tipo IN ('cobrar', 'pagar')),
    fecha           date NOT NULL,
    anexo_codigo    text NOT NULL,
    anexo_nombre    text NOT NULL DEFAULT '',
    cta_origen      text NOT NULL,              -- 121x / 421x del documento canjeado
    doc_tipo        text NOT NULL,
    doc_numero      text NOT NULL,
    doc_vencimiento date NOT NULL,
    principal       numeric(18, 2) NOT NULL CHECK (principal > 0),
    tasa            numeric(9, 4) NOT NULL DEFAULT 0 CHECK (tasa >= 0), -- TEA %
    metodo          text NOT NULL DEFAULT 'constante' CHECK (metodo IN ('constante', 'cuota')),
    glosa           text NOT NULL DEFAULT '',
    comprobante_id  bigint REFERENCES comprobantes ON DELETE SET NULL,
    unidad_venta_id bigint REFERENCES unidad_ventas ON DELETE SET NULL, -- venta de una unidad inmobiliaria
    activo_id       bigint REFERENCES activos ON DELETE SET NULL,       -- compra de un activo fijo
    usuario_id      integer REFERENCES usuarios ON DELETE SET NULL,
    creado          timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX letras_canjes_empresa ON letras_canjes (empresa_id, fecha);

-- Devengo mensual de los intereses de las letras que vencen en el mes
CREATE TABLE letras_devengos (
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

CREATE TABLE letras (
    id             bigserial PRIMARY KEY,
    licencia_id    integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                   REFERENCES licencias ON DELETE CASCADE,
    empresa_id     integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    canje_id       bigint NOT NULL REFERENCES letras_canjes ON DELETE CASCADE,
    tipo           text NOT NULL CHECK (tipo IN ('cobrar', 'pagar')),
    numero         text NOT NULL,
    anexo_codigo   text NOT NULL,
    fecha_giro     date NOT NULL,
    vencimiento    date NOT NULL,
    principal      numeric(18, 2) NOT NULL CHECK (principal >= 0),
    interes        numeric(18, 2) NOT NULL DEFAULT 0 CHECK (interes >= 0),
    importe        numeric(18, 2) NOT NULL CHECK (importe > 0),
    -- cobrar: cartera, cobranza_libre, cobranza_garantia, descuento; pagar: aceptada;
    -- ambas: pagada, renovada, protestada
    estado         text NOT NULL,
    banco          text NOT NULL DEFAULT '',
    numero_unico   text NOT NULL DEFAULT '',     -- código del banco
    renovada_de    bigint REFERENCES letras ON DELETE SET NULL,
    -- interés devengado (a la 67 / 77): por el devengo del mes en que vence, o al renovarse
    devengo_anio   integer,
    devengo_mes    integer,
    devengo_comprobante_id bigint REFERENCES comprobantes ON DELETE SET NULL,
    creado         timestamptz NOT NULL DEFAULT now(),
    UNIQUE (empresa_id, tipo, numero),
    CHECK (importe = principal + interes)
);
CREATE INDEX letras_vencimiento ON letras (empresa_id, tipo, vencimiento);
CREATE INDEX letras_canje ON letras (canje_id);

-- Historia de cada letra: cada cambio de estado, con su asiento si lo tiene
CREATE TABLE letras_eventos (
    id              bigserial PRIMARY KEY,
    licencia_id     integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                    REFERENCES licencias ON DELETE CASCADE,
    empresa_id      integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    letra_id        bigint NOT NULL REFERENCES letras ON DELETE CASCADE,
    fecha           date NOT NULL,
    tipo            text NOT NULL CHECK (tipo IN ('cobranza_libre', 'cobranza_garantia', 'cartera', 'descuento', 'cancelacion_banco',
                                                  'devolucion_banco', 'pago', 'renovacion', 'protesto')),
    estado_anterior text NOT NULL,
    importe         numeric(18, 2) NOT NULL DEFAULT 0,  -- pago o amortización
    interes         numeric(18, 2) NOT NULL DEFAULT 0,  -- moratorio, de descuento o de la renovación
    cuenta          text NOT NULL DEFAULT '',           -- caja o banco
    banco           text NOT NULL DEFAULT '',
    numero_unico    text NOT NULL DEFAULT '',
    glosa           text NOT NULL DEFAULT '',
    nueva_letra_id  bigint REFERENCES letras ON DELETE SET NULL, -- renovación
    comprobante_id  bigint REFERENCES comprobantes ON DELETE SET NULL,
    usuario_id      integer REFERENCES usuarios ON DELETE SET NULL,
    creado          timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX letras_eventos_letra ON letras_eventos (letra_id, fecha);

DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['letras_config', 'letras_canjes', 'letras_devengos', 'letras', 'letras_eventos'] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
        EXECUTE format('CREATE POLICY licencia ON %I
            USING (licencia_id = NULLIF(current_setting(''app.licencia'', true), '''')::integer)
            WITH CHECK (licencia_id = NULLIF(current_setting(''app.licencia'', true), '''')::integer)', t);
    END LOOP;
END $$;

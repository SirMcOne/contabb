-- Registros de compras (PLE 8.1 / SIRE RCE) y ventas (PLE 14.1 / SIRE RVIE):
-- un documento por comprobante, con importes en moneda nacional.

CREATE TABLE registros (
    id                 bigserial PRIMARY KEY,
    empresa_id         integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    comprobante_id     bigint NOT NULL UNIQUE REFERENCES comprobantes ON DELETE CASCADE,
    libro              char(1) NOT NULL CHECK (libro IN ('C', 'V')),
    anio               integer NOT NULL,
    mes                integer NOT NULL CHECK (mes BETWEEN 1 AND 12),
    fecha_emision      date NOT NULL,
    fecha_venc         date,
    tipo_doc           text NOT NULL,             -- clave en tipos_documento, p. ej. FT
    serie              text NOT NULL DEFAULT '',
    numero             text NOT NULL,
    anexo_tipo         text NOT NULL DEFAULT '',
    anexo_codigo       text NOT NULL DEFAULT '',
    doc_identidad_tipo text NOT NULL DEFAULT '',  -- tabla 2 SUNAT: 6 RUC, 1 DNI, 0 otros
    doc_identidad      text NOT NULL DEFAULT '',
    razon_social       text NOT NULL DEFAULT '',
    columna            char(1) NOT NULL DEFAULT '1', -- compras: 1 gravada→gravada, 2 gravada→mixta, 3 gravada→no gravada
    moneda             text NOT NULL DEFAULT 'MN',
    tipo_cambio        numeric(14, 6) NOT NULL DEFAULT 1,
    exportacion        numeric(16, 2) NOT NULL DEFAULT 0,
    base               numeric(16, 2) NOT NULL DEFAULT 0,
    igv                numeric(16, 2) NOT NULL DEFAULT 0,
    no_gravado         numeric(16, 2) NOT NULL DEFAULT 0, -- inafecto / exonerado / no gravado
    isc                numeric(16, 2) NOT NULL DEFAULT 0,
    icbper             numeric(16, 2) NOT NULL DEFAULT 0,
    otros              numeric(16, 2) NOT NULL DEFAULT 0,
    total              numeric(16, 2) NOT NULL,
    ref_fecha          date,                      -- documento modificado (notas de crédito/débito)
    ref_tipo           text NOT NULL DEFAULT '',
    ref_serie          text NOT NULL DEFAULT '',
    ref_numero         text NOT NULL DEFAULT '',
    detraccion_numero  text NOT NULL DEFAULT '',
    detraccion_fecha   date,
    origen             text NOT NULL DEFAULT '',  -- auto (del asiento), manual, importado
    CHECK (total = exportacion + base + igv + no_gravado + isc + icbper + otros)
);

CREATE INDEX registros_periodo ON registros (empresa_id, libro, anio, mes);
CREATE INDEX registros_documento ON registros (empresa_id, libro, doc_identidad, tipo_doc, serie, numero);

-- Ticket del SIRE que SUNAT aún prepara, por empresa, libro y periodo:
-- se vuelve a consultar en lugar de pedir una propuesta nueva.
CREATE TABLE sire_tickets (
    licencia_id integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                REFERENCES licencias ON DELETE CASCADE,
    empresa_id  integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    libro       char(1) NOT NULL CHECK (libro IN ('C', 'V')),
    periodo     char(6) NOT NULL,
    ticket      text NOT NULL,
    estado      text NOT NULL DEFAULT '',      -- última descripción de SUNAT
    pedido      timestamptz NOT NULL DEFAULT now(),
    consultado  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (empresa_id, libro, periodo)
);

ALTER TABLE sire_tickets ENABLE ROW LEVEL SECURITY;
ALTER TABLE sire_tickets FORCE ROW LEVEL SECURITY;
CREATE POLICY licencia ON sire_tickets
    USING (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer)
    WITH CHECK (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer);

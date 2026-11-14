-- Hotel: check-out with its vouchers, deposits and the reception till.

-- the till where the front desk charges deposits and check-outs
ALTER TABLE hot_config ADD COLUMN caja_id integer REFERENCES pos_cajas;

-- A till sale may now be a deposit received before its voucher exists (a
-- hotel booking's): posted as the customer's advance (122) at the close and
-- applied to the voucher it is later charged with.
ALTER TABLE pos_ventas ADD COLUMN anticipo_doc text NOT NULL DEFAULT '';  -- what it is for: R-000001, E-000001
ALTER TABLE pos_ventas ADD COLUMN cliente_doc text NOT NULL DEFAULT '';
ALTER TABLE pos_ventas ADD COLUMN cliente_nombre text NOT NULL DEFAULT '';
ALTER TABLE pos_ventas ADD COLUMN aplica_cpe_id bigint REFERENCES cpe;    -- the voucher a deposit is applied to
ALTER TABLE pos_ventas DROP CONSTRAINT pos_ventas_documento;
ALTER TABLE pos_ventas ADD CONSTRAINT pos_ventas_documento
    CHECK ((cpe_id IS NOT NULL)::int + (orden_id IS NOT NULL)::int + (anticipo_doc <> '')::int = 1);
CREATE INDEX pos_ventas_aplica ON pos_ventas (aplica_cpe_id) WHERE aplica_cpe_id IS NOT NULL;

CREATE TABLE hot_adelantos (
    licencia_id integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                REFERENCES licencias ON DELETE CASCADE,
    id          bigserial PRIMARY KEY,
    empresa_id  integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    reserva_id  bigint REFERENCES hot_reservas,
    estadia_id  bigint REFERENCES hot_estadias,
    venta_id    bigint NOT NULL UNIQUE REFERENCES pos_ventas,
    importe     numeric(16, 2) NOT NULL CHECK (importe > 0),
    fecha       date NOT NULL,
    usuario_id  integer REFERENCES usuarios,
    creado      timestamptz NOT NULL DEFAULT now(),
    CHECK (reserva_id IS NOT NULL OR estadia_id IS NOT NULL)
);
CREATE INDEX hot_adelantos_reserva ON hot_adelantos (reserva_id);
CREATE INDEX hot_adelantos_estadia ON hot_adelantos (estadia_id);

ALTER TABLE hot_estadias ADD COLUMN checkout_usuario_id integer REFERENCES usuarios;

DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['hot_adelantos'] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
        EXECUTE format($p$CREATE POLICY licencia ON %I
            USING (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer)
            WITH CHECK (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer)$p$, t);
    END LOOP;
END $$;

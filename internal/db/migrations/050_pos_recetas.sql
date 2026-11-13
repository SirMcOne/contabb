-- Punto de venta multirrubro, fase 5: descargo de insumos por receta. Al
-- cerrar el turno, los platos vendidos (productos no inventariables con
-- receta) sacan sus insumos del almacén con una salida de inventario
-- (operación 10) por almacén.

ALTER TABLE pos_config ADD COLUMN descargo_recetas text NOT NULL DEFAULT 'no' CHECK (descargo_recetas IN ('no', 'cierre'));

-- the inventory movements of a shift's discharge, one per warehouse
CREATE TABLE pos_descargos (
    licencia_id   integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                  REFERENCES licencias ON DELETE CASCADE,
    turno_id      bigint NOT NULL REFERENCES pos_turnos ON DELETE CASCADE,
    movimiento_id bigint NOT NULL REFERENCES inventario_movimientos ON DELETE CASCADE,
    PRIMARY KEY (turno_id, movimiento_id)
);

DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['pos_descargos'] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
        EXECUTE format($p$CREATE POLICY licencia ON %I
            USING (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer)
            WITH CHECK (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer)$p$, t);
    END LOOP;
END $$;

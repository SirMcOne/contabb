-- Cumplimientos, fase 2: las obligaciones se enlazan con el proveedor que las
-- ejecuta, el activo fijo o la unidad inmobiliaria a la que se aplican y los
-- trabajadores que deben participar; las órdenes, con su orden de compra y un
-- enlace para que el contratista registre su trabajo.

ALTER TABLE cumplimiento_obligaciones
    ADD COLUMN proveedor_doc  text NOT NULL DEFAULT '',                       -- the contractor's RUC
    ADD COLUMN activo_id      bigint REFERENCES activos ON DELETE SET NULL,
    ADD COLUMN unidad_id      bigint REFERENCES unidades ON DELETE SET NULL,
    ADD COLUMN por_trabajador boolean NOT NULL DEFAULT false;                 -- its orders list the area's workers

ALTER TABLE cumplimiento_ordenes
    ADD COLUMN orden_compra_id bigint REFERENCES ordenes_compra ON DELETE SET NULL,
    ADD COLUMN enlace          text UNIQUE;                                    -- token of the contractor's link

-- The workers an order covers (a training, a medical exam) and whether
-- each took part. Frozen with the order.
CREATE TABLE cumplimiento_asistentes (
    licencia_id   integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                  REFERENCES licencias ON DELETE CASCADE,
    orden_id      bigint NOT NULL REFERENCES cumplimiento_ordenes ON DELETE CASCADE,
    trabajador_id bigint NOT NULL REFERENCES trabajadores ON DELETE CASCADE,
    asistio       boolean NOT NULL DEFAULT false,
    nota          text NOT NULL DEFAULT '',
    PRIMARY KEY (orden_id, trabajador_id)
);
CREATE INDEX cumplimiento_asistentes_trabajador ON cumplimiento_asistentes (trabajador_id);
CREATE TRIGGER cerrada BEFORE INSERT OR UPDATE OR DELETE ON cumplimiento_asistentes
    FOR EACH ROW EXECUTE FUNCTION cumplimiento_detalle_cerrado();

CREATE INDEX cumplimiento_obligaciones_activo ON cumplimiento_obligaciones (activo_id) WHERE activo_id IS NOT NULL;
CREATE INDEX cumplimiento_obligaciones_unidad ON cumplimiento_obligaciones (unidad_id) WHERE unidad_id IS NOT NULL;
CREATE INDEX cumplimiento_obligaciones_proveedor ON cumplimiento_obligaciones (empresa_id, proveedor_doc) WHERE proveedor_doc <> '';

ALTER TABLE cumplimiento_asistentes ENABLE ROW LEVEL SECURITY;
ALTER TABLE cumplimiento_asistentes FORCE ROW LEVEL SECURITY;
CREATE POLICY licencia ON cumplimiento_asistentes
    USING (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer)
    WITH CHECK (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer);

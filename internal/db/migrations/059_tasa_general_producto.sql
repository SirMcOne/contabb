-- Fase T1c: un producto ajeno a la actividad principal va siempre con la
-- tasa general del IGV (18 %), aunque la empresa tenga una tasa especial.
-- SUNAT exige una sola tasa por comprobante (validación 3462), así que esos
-- productos van en comprobantes aparte.

ALTER TABLE productos ADD COLUMN tasa_general boolean NOT NULL DEFAULT false;

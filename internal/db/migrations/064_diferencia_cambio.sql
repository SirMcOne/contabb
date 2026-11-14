-- Fase H9b: diferencia de cambio realizada. Un asiento en dólares admite
-- líneas con su importe en soles fijado (el valor histórico del documento
-- que cancelan) y la línea de cuadre va a las cuentas de diferencia de
-- cambio de la empresa (vacías: las de su localización, 776101 y 676101 en
-- el PCGE).

ALTER TABLE empresas
    ADD COLUMN cta_dif_cambio_ganancia text NOT NULL DEFAULT '',
    ADD COLUMN cta_dif_cambio_perdida  text NOT NULL DEFAULT '';

-- the line's soles were fixed, not converted at the voucher's rate
ALTER TABLE comprobante_lineas ADD COLUMN mn_fijo boolean NOT NULL DEFAULT false;

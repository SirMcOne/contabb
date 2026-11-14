-- Fase T1b: el adelanto de una reserva o estadía sale con su comprobante de
-- anticipo (en el hospedaje el IGV nace al cobrarlo). La venta del adelanto
-- lleva ese comprobante y su documento (R-000001, E-000001); el comprobante
-- del check-out lo deduce como anticipo.

-- the catalogue service a deposit is invoiced with (its sales account is the
-- advances account, 122)
ALTER TABLE hot_config ADD COLUMN producto_anticipo text NOT NULL DEFAULT '';

-- a deposit may now carry its own voucher
ALTER TABLE pos_ventas DROP CONSTRAINT pos_ventas_documento;
ALTER TABLE pos_ventas ADD CONSTRAINT pos_ventas_documento
    CHECK ((cpe_id IS NOT NULL)::int + (orden_id IS NOT NULL)::int + (anticipo_doc <> '' AND cpe_id IS NULL)::int = 1);

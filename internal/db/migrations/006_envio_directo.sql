-- Envío directo a SUNAT: datos del emisor que van en el XML, y el XML
-- firmado, el CDR y el hash de cada comprobante (SUNAT no guarda copia
-- para el contribuyente; contabb es el archivo).

ALTER TABLE facturacion_config ADD COLUMN nombre_comercial    text NOT NULL DEFAULT '';
ALTER TABLE facturacion_config ADD COLUMN ubigeo              text NOT NULL DEFAULT '';
ALTER TABLE facturacion_config ADD COLUMN direccion           text NOT NULL DEFAULT '';
ALTER TABLE facturacion_config ADD COLUMN urbanizacion        text NOT NULL DEFAULT '';
ALTER TABLE facturacion_config ADD COLUMN distrito            text NOT NULL DEFAULT '';
ALTER TABLE facturacion_config ADD COLUMN provincia           text NOT NULL DEFAULT '';
ALTER TABLE facturacion_config ADD COLUMN departamento        text NOT NULL DEFAULT '';
ALTER TABLE facturacion_config ADD COLUMN establecimiento     text NOT NULL DEFAULT '0000';
ALTER TABLE facturacion_config ADD COLUMN cuenta_detracciones text NOT NULL DEFAULT '';

ALTER TABLE cpe ADD COLUMN xml_firmado bytea;
ALTER TABLE cpe ADD COLUMN cdr         bytea;
ALTER TABLE cpe ADD COLUMN hash        text NOT NULL DEFAULT '';

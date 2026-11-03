-- Credenciales de la API de SUNAT (SIRE y validez de comprobantes), cuenta
-- de correo saliente por empresa, envío de comprobantes por correo y
-- validez en SUNAT de los documentos de los registros.

ALTER TABLE facturacion_config ADD COLUMN api_client_id     text NOT NULL DEFAULT '';
ALTER TABLE facturacion_config ADD COLUMN api_client_secret bytea;
ALTER TABLE facturacion_config ADD COLUMN smtp_servidor     text NOT NULL DEFAULT '';
ALTER TABLE facturacion_config ADD COLUMN smtp_puerto       integer NOT NULL DEFAULT 587;
ALTER TABLE facturacion_config ADD COLUMN smtp_usuario      text NOT NULL DEFAULT '';
ALTER TABLE facturacion_config ADD COLUMN smtp_clave        bytea;
ALTER TABLE facturacion_config ADD COLUMN smtp_remitente    text NOT NULL DEFAULT '';

ALTER TABLE cpe ADD COLUMN correo_enviado timestamptz;
ALTER TABLE cpe ADD COLUMN correo_destino text NOT NULL DEFAULT '';

ALTER TABLE registros ADD COLUMN validez         text NOT NULL DEFAULT ''; -- estadoCp de SUNAT; '' sin consultar
ALTER TABLE registros ADD COLUMN validez_detalle text NOT NULL DEFAULT '';
ALTER TABLE registros ADD COLUMN validado        timestamptz;

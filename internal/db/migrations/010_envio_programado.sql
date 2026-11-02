-- Environment each voucher was sent in (a test voucher can be deleted later
-- even if the company moves to production) and scheduled sending.
ALTER TABLE cpe ADD COLUMN ambiente text NOT NULL DEFAULT ''
    CHECK (ambiente IN ('', 'beta', 'produccion'));
ALTER TABLE cpe ADD COLUMN envio_programado timestamptz;
ALTER TABLE cpe ADD COLUMN programado_por integer;

UPDATE cpe c SET ambiente = f.ambiente
FROM facturacion_config f
WHERE f.empresa_id = c.empresa_id AND c.estado <> 'borrador';

CREATE INDEX cpe_programados ON cpe (envio_programado) WHERE envio_programado IS NOT NULL;

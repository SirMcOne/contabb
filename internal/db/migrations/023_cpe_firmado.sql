-- Envío directo a SUNAT: un comprobante puede firmarse (numerado, con su XML
-- y hash, listo para imprimir) y enviarse después, dentro del plazo.
ALTER TABLE cpe DROP CONSTRAINT cpe_estado_check;
ALTER TABLE cpe ADD CONSTRAINT cpe_estado_check
    CHECK (estado IN ('borrador', 'firmado', 'pendiente', 'aceptado', 'rechazado', 'baja_pendiente', 'anulado'));
CREATE INDEX cpe_firmados ON cpe (empresa_id, fecha_emision) WHERE estado = 'firmado';

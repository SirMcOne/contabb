-- Punto de venta: cómo sale el comprobante de cada caja con el envío directo
-- a SUNAT. «firmar» (por defecto) lo numera y firma al cobrar, listo para
-- imprimir, y se envía al cerrar el turno o desde Pendientes de envío;
-- «enviar» lo firma y envía al momento. Con un OSE siempre se envía.

ALTER TABLE pos_cajas ADD COLUMN envio text NOT NULL DEFAULT 'firmar' CHECK (envio IN ('firmar', 'enviar'));

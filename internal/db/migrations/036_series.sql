-- Números de serie de los bienes inventariables que se controlan por unidad.
-- Las series viajan en los documentos que mueven el bien: las recepciones y
-- los movimientos a mano (aquí) y los comprobantes y guías (en sus ítems,
-- dentro de datos). El estado de cada serie se calcula de esos documentos.

ALTER TABLE productos ADD COLUMN series boolean NOT NULL DEFAULT false;
ALTER TABLE recepciones_lineas ADD COLUMN series text[] NOT NULL DEFAULT '{}';
ALTER TABLE inventario_movimientos_lineas ADD COLUMN series text[] NOT NULL DEFAULT '{}';

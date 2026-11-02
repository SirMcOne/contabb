-- País de cada empresa: elige su localización (reglas tributarias, hoja de
-- trabajo del balance, tablas iniciales). Código ISO 3166 de dos letras.
ALTER TABLE empresas ADD COLUMN pais text NOT NULL DEFAULT 'PE' CHECK (pais ~ '^[A-Z]{2}$');

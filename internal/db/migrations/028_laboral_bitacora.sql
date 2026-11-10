-- Change log of the labour legislation: who changed what from the
-- platform console, with the row before and after (jsonb, without pais).
CREATE TABLE laboral_bitacora (
    id         bigserial PRIMARY KEY,
    pais       text NOT NULL,
    momento    timestamptz NOT NULL DEFAULT now(),
    usuario_id integer REFERENCES plataforma_usuarios ON DELETE SET NULL,
    usuario    text NOT NULL,           -- name and e-mail when the change was made
    objeto     text NOT NULL CHECK (objeto IN ('parametro', 'afp', 'regimen', 'feriado')),
    clave      text NOT NULL,           -- what changed, in words
    accion     text NOT NULL CHECK (accion IN ('alta', 'cambio', 'baja')),
    anterior   jsonb,
    nuevo      jsonb
);
CREATE INDEX laboral_bitacora_pais ON laboral_bitacora (pais, momento DESC);

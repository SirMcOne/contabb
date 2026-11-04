-- Copropiedad: el inmueble y sus unidades existen una sola vez en la
-- licencia (el grupo económico); cada unidad tiene sus cuotas por empresa
-- (porcentaje y rol: propietaria o administradora) y cada propietaria
-- clasifica, vende y reclasifica su parte. Los activos siguen siendo de
-- cada empresa: cada copropietaria deprecia y declara solo lo suyo.

ALTER TABLE inmuebles ALTER COLUMN empresa_id DROP NOT NULL;      -- empresa que lo registró
ALTER TABLE inmuebles DROP CONSTRAINT inmuebles_empresa_id_codigo_key;
UPDATE inmuebles i SET codigo = i.codigo || '-' || e.codigo
FROM empresas e
WHERE e.id = i.empresa_id
  AND EXISTS (SELECT 1 FROM inmuebles j WHERE j.licencia_id = i.licencia_id AND j.codigo = i.codigo AND j.id <> i.id);
ALTER TABLE inmuebles ADD CONSTRAINT inmuebles_licencia_codigo_key UNIQUE (licencia_id, codigo);
ALTER TABLE inmueble_niveles ALTER COLUMN empresa_id DROP NOT NULL;
ALTER TABLE unidades ALTER COLUMN empresa_id DROP NOT NULL;
ALTER TABLE unidad_areas ALTER COLUMN empresa_id DROP NOT NULL;

-- Cuotas por defecto del inmueble: se copian a cada unidad nueva
CREATE TABLE inmueble_cuotas (
    licencia_id integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                REFERENCES licencias ON DELETE CASCADE,
    inmueble_id integer NOT NULL REFERENCES inmuebles ON DELETE CASCADE,
    empresa_id  integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    porcentaje  numeric(9, 6) NOT NULL CHECK (porcentaje BETWEEN 0 AND 100),
    rol         text NOT NULL CHECK (rol IN ('propietaria', 'administradora')),
    PRIMARY KEY (inmueble_id, empresa_id)
);

CREATE TABLE unidad_cuotas (
    licencia_id   integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                  REFERENCES licencias ON DELETE CASCADE,
    unidad_id     bigint NOT NULL REFERENCES unidades ON DELETE CASCADE,
    empresa_id    integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    porcentaje    numeric(9, 6) NOT NULL CHECK (porcentaje BETWEEN 0 AND 100),
    rol           text NOT NULL CHECK (rol IN ('propietaria', 'administradora')),
    clasificacion text NOT NULL DEFAULT 'inversion' CHECK (clasificacion IN ('existencia', 'inversion', 'uso_propio')),
    PRIMARY KEY (unidad_id, empresa_id)
);

INSERT INTO inmueble_cuotas (licencia_id, inmueble_id, empresa_id, porcentaje, rol)
SELECT licencia_id, id, empresa_id, 100, 'propietaria' FROM inmuebles WHERE empresa_id IS NOT NULL;
INSERT INTO unidad_cuotas (licencia_id, unidad_id, empresa_id, porcentaje, rol, clasificacion)
SELECT licencia_id, id, empresa_id, 100, 'propietaria', clasificacion FROM unidades WHERE empresa_id IS NOT NULL;
ALTER TABLE unidades DROP COLUMN clasificacion;

-- Transferencia de cuota entre empresas del grupo: la vendedora retira la
-- parte de sus componentes (con su asiento) y la compradora la registra
-- como activos propios al precio pactado
CREATE TABLE unidad_transferencias (
    id             bigserial PRIMARY KEY,
    licencia_id    integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                   REFERENCES licencias ON DELETE CASCADE,
    unidad_id      bigint NOT NULL REFERENCES unidades ON DELETE CASCADE,
    desde_empresa  integer NOT NULL REFERENCES empresas,
    hacia_empresa  integer NOT NULL REFERENCES empresas,
    porcentaje     numeric(9, 6) NOT NULL CHECK (porcentaje > 0 AND porcentaje <= 100),
    desde_antes    numeric(9, 6) NOT NULL,   -- cuotas antes de la transferencia, para anularla
    hacia_antes    numeric(9, 6) NOT NULL,
    hacia_rol_antes text NOT NULL DEFAULT '',
    fecha          date NOT NULL,
    precio         numeric(18, 2) NOT NULL CHECK (precio >= 0),
    comprobante_id bigint REFERENCES comprobantes ON DELETE SET NULL, -- asiento de la vendedora
    usuario_id     integer REFERENCES usuarios ON DELETE SET NULL,
    creado         timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE activos_retiros ADD COLUMN transferencia_id bigint REFERENCES unidad_transferencias ON DELETE CASCADE;
ALTER TABLE activos_bajas ADD COLUMN transferencia_id bigint REFERENCES unidad_transferencias ON DELETE CASCADE;
ALTER TABLE activos ADD COLUMN transferencia_id bigint REFERENCES unidad_transferencias ON DELETE CASCADE;

DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['inmueble_cuotas', 'unidad_cuotas', 'unidad_transferencias'] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
        EXECUTE format('CREATE POLICY licencia ON %I
            USING (licencia_id = NULLIF(current_setting(''app.licencia'', true), '''')::integer)
            WITH CHECK (licencia_id = NULLIF(current_setting(''app.licencia'', true), '''')::integer)', t);
    END LOOP;
END $$;

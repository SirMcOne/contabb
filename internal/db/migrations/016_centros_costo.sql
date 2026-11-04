-- Destino por centro de costo: el amarre a la clase 9 (9x contra 79) de una
-- línea sale de su centro de costo cuando la cuenta lo indica (gastos por
-- naturaleza que se trasladan a destino), y del plan de cuentas en los
-- demás casos. La jerarquía de centros sale del propio código (1 -> 101 ->
-- 10101): un centro sin destino propio usa el de su padre.

ALTER TABLE cuentas ADD COLUMN destino_cc boolean NOT NULL DEFAULT false;
-- por defecto, los gastos por naturaleza 62 a 66 y 68; la 67 (financieros)
-- y la 69 siguen con el amarre de la cuenta
UPDATE cuentas SET destino_cc = true WHERE codigo ~ '^(62|63|64|65|66|68)';

CREATE TABLE centro_costo_destinos (
    licencia_id integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                REFERENCES licencias ON DELETE CASCADE,
    empresa_id  integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    centro      text NOT NULL,
    cta_cargo   text NOT NULL,   -- 9x
    cta_abono   text NOT NULL,   -- 79x
    PRIMARY KEY (empresa_id, centro)
);

-- Cuentas de baja propias de la categoría; vacías usan las de la empresa
ALTER TABLE activo_categorias
    ADD COLUMN cta_baja_venta   text NOT NULL DEFAULT '',
    ADD COLUMN cta_baja_castigo text NOT NULL DEFAULT '';

-- Reparto del gasto de un activo entre centros de costo (suma 100 %); sin
-- reparto, va entero al centro de costo del activo
CREATE TABLE activo_centros (
    licencia_id integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                REFERENCES licencias ON DELETE CASCADE,
    empresa_id  integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    activo_id   bigint NOT NULL REFERENCES activos ON DELETE CASCADE,
    centro      text NOT NULL,
    porcentaje  numeric(12, 6) NOT NULL CHECK (porcentaje > 0 AND porcentaje <= 100),
    PRIMARY KEY (activo_id, centro)
);

-- Gasto de depreciación contabilizado por activo, mes, centro y cuenta: el
-- estado de gastos de depreciación lee de aquí y coincide con el mayor
CREATE TABLE activos_depreciacion_cc (
    licencia_id integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                REFERENCES licencias ON DELETE CASCADE,
    empresa_id  integer NOT NULL,
    activo_id   bigint NOT NULL,
    anio        integer NOT NULL,
    mes         integer NOT NULL,
    centro      text NOT NULL DEFAULT '',
    cuenta      text NOT NULL,
    importe     numeric(18, 2) NOT NULL,
    PRIMARY KEY (activo_id, anio, mes, centro),
    FOREIGN KEY (activo_id, anio, mes) REFERENCES activos_depreciacion ON DELETE CASCADE
);
CREATE INDEX activos_depreciacion_cc_periodo ON activos_depreciacion_cc (empresa_id, anio, mes);

-- meses ya calculados: su gasto, al centro de costo del activo
INSERT INTO activos_depreciacion_cc (licencia_id, empresa_id, activo_id, anio, mes, centro, cuenta, importe)
SELECT d.licencia_id, d.empresa_id, d.activo_id, d.anio, d.mes, a.centro_costo, a.cta_gasto,
       round(d.acum_niif, 2) - round(d.acum_niif - d.cargo_niif, 2)
FROM activos_depreciacion d JOIN activos a ON a.id = d.activo_id
WHERE d.cargo_niif <> 0;

DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['centro_costo_destinos', 'activo_centros', 'activos_depreciacion_cc'] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
        EXECUTE format('CREATE POLICY licencia ON %I
            USING (licencia_id = NULLIF(current_setting(''app.licencia'', true), '''')::integer)
            WITH CHECK (licencia_id = NULLIF(current_setting(''app.licencia'', true), '''')::integer)', t);
    END LOOP;
END $$;

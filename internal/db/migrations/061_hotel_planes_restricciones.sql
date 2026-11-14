-- Hotel, fase H7: planes tarifarios derivados del rack con su política de
-- cancelación y adelanto, temporadas por plan y con precios de adicionales,
-- y restricciones de venta por tipo y día.

-- the rack rate's policy: free cancellation until dias_cancelacion days
-- before the arrival, then the penalty (a percentage of the stay or nights)
ALTER TABLE hot_config
    ADD COLUMN dias_cancelacion    integer NOT NULL DEFAULT 0 CHECK (dias_cancelacion >= 0),
    ADD COLUMN penalidad_tipo      text NOT NULL DEFAULT 'noches' CHECK (penalidad_tipo IN ('porcentaje', 'noches')),
    ADD COLUMN penalidad           numeric(7, 2) NOT NULL DEFAULT 1 CHECK (penalidad >= 0),
    ADD COLUMN adelanto_porcentaje numeric(5, 2) NOT NULL DEFAULT 0 CHECK (adelanto_porcentaje BETWEEN 0 AND 100);

CREATE TABLE hot_planes (
    licencia_id         integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                        REFERENCES licencias ON DELETE CASCADE,
    id                  serial PRIMARY KEY,
    empresa_id          integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    codigo              text NOT NULL,
    nombre              text NOT NULL,
    -- derived from the rack night (base and extras, with IGV): + or - a percentage and an amount
    ajuste_porcentaje   numeric(7, 2) NOT NULL DEFAULT 0 CHECK (ajuste_porcentaje >= -100),
    ajuste_importe      numeric(12, 2) NOT NULL DEFAULT 0,
    incluye             text NOT NULL DEFAULT '',  -- what it includes (breakfast…), printed on the booking
    dias_cancelacion    integer NOT NULL DEFAULT 0 CHECK (dias_cancelacion >= 0),
    no_reembolsable     boolean NOT NULL DEFAULT false,
    penalidad_tipo      text NOT NULL DEFAULT 'noches' CHECK (penalidad_tipo IN ('porcentaje', 'noches')),
    penalidad           numeric(7, 2) NOT NULL DEFAULT 1 CHECK (penalidad >= 0),
    adelanto_porcentaje numeric(5, 2) NOT NULL DEFAULT 0 CHECK (adelanto_porcentaje BETWEEN 0 AND 100),
    activo              boolean NOT NULL DEFAULT true,
    UNIQUE (empresa_id, codigo)
);
ALTER TABLE hot_planes ENABLE ROW LEVEL SECURITY;
ALTER TABLE hot_planes FORCE ROW LEVEL SECURITY;
CREATE POLICY licencia ON hot_planes
    USING (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer)
    WITH CHECK (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer);

-- a season of a plan is that plan's own calendar (not derived); the extras'
-- prices of a season replace the type's (NULL: the type's)
ALTER TABLE hot_tarifas
    ADD COLUMN plan_id                 integer REFERENCES hot_planes ON DELETE CASCADE,
    ADD COLUMN precio_adulto_adicional numeric(12, 2) CHECK (precio_adulto_adicional >= 0),
    ADD COLUMN precio_nino_adicional   numeric(12, 2) CHECK (precio_nino_adicional >= 0),
    ADD COLUMN precio_infante          numeric(12, 2) CHECK (precio_infante >= 0);

-- restrictions by room type (NULL: all) and day; they hold for the
-- reception, the web booking engine and the channels
CREATE TABLE hot_restricciones (
    licencia_id     integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer
                    REFERENCES licencias ON DELETE CASCADE,
    id              serial PRIMARY KEY,
    empresa_id      integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    tipo_id         integer REFERENCES hot_tipos ON DELETE CASCADE,
    desde           date NOT NULL,
    hasta           date NOT NULL,
    cerrado         boolean NOT NULL DEFAULT false, -- stop sell: no night of these days is sold
    cerrado_llegada boolean NOT NULL DEFAULT false, -- CTA: no arrival on these days
    cerrado_salida  boolean NOT NULL DEFAULT false, -- CTD: no departure on these days
    estancia_minima integer NOT NULL DEFAULT 0 CHECK (estancia_minima >= 0), -- for an arrival on these days; 0 none
    estancia_maxima integer NOT NULL DEFAULT 0 CHECK (estancia_maxima >= 0),
    motivo          text NOT NULL DEFAULT '',
    CHECK (desde <= hasta)
);
ALTER TABLE hot_restricciones ENABLE ROW LEVEL SECURITY;
ALTER TABLE hot_restricciones FORCE ROW LEVEL SECURITY;
CREATE POLICY licencia ON hot_restricciones
    USING (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer)
    WITH CHECK (licencia_id = NULLIF(current_setting('app.licencia', true), '')::integer);

-- each room of a booking keeps its plan and the policy it was sold with
ALTER TABLE hot_reserva_habitaciones
    ADD COLUMN plan_id             integer REFERENCES hot_planes ON DELETE SET NULL,
    ADD COLUMN plan                text NOT NULL DEFAULT '',
    ADD COLUMN dias_cancelacion    integer NOT NULL DEFAULT 0,
    ADD COLUMN no_reembolsable     boolean NOT NULL DEFAULT false,
    ADD COLUMN penalidad_tipo      text NOT NULL DEFAULT 'noches',
    ADD COLUMN penalidad           numeric(7, 2) NOT NULL DEFAULT 0,
    ADD COLUMN adelanto_porcentaje numeric(5, 2) NOT NULL DEFAULT 0;

-- the plan's adjustment of the night, with IGV
ALTER TABLE hot_reserva_noches ADD COLUMN ajuste numeric(12, 2) NOT NULL DEFAULT 0;

-- the penalty the policy gives when the booking is cancelled or not shown
ALTER TABLE hot_reservas ADD COLUMN penalidad numeric(12, 2) NOT NULL DEFAULT 0;

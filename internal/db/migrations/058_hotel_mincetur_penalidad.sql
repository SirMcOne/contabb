-- Hotel: la estadística mensual de MINCETUR (formulario T-1) agrupa las
-- habitaciones por clase (simple, doble y matrimonial, suite, triple,
-- bungaló, otra), con o sin baño, y cuenta las plazas-cama; y la
-- cancelación de una reserva puede retener parte de los adelantos como
-- penalidad, facturada con su propio servicio.

ALTER TABLE hot_tipos
    ADD COLUMN categoria text NOT NULL DEFAULT 'doble'
        CHECK (categoria IN ('simple', 'doble', 'suite', 'triple', 'bungalo', 'otra')),
    ADD COLUMN con_bano  boolean NOT NULL DEFAULT true,
    ADD COLUMN plazas    integer NOT NULL DEFAULT 0 CHECK (plazas >= 0); -- beds for one (a double bed counts two); 0: adults + children

UPDATE hot_tipos SET plazas = adultos + ninos;

-- the service a penalty for a cancelled booking is invoiced with
ALTER TABLE hot_config ADD COLUMN producto_penalidad text NOT NULL DEFAULT '';

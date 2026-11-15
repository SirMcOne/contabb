-- A withdrawal that gives back a credit note out of the till (H9d2): the
-- note it pays back, in the note's currency, and the entry that posted it
-- against the note's receivable at the shift's close.
ALTER TABLE pos_movimientos
    ADD COLUMN cpe_id         bigint REFERENCES cpe ON DELETE SET NULL,
    ADD COLUMN comprobante_id bigint REFERENCES comprobantes ON DELETE SET NULL;

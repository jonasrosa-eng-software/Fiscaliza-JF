DROP INDEX IF EXISTS contratos_compra_idx;
ALTER TABLE contratos DROP COLUMN IF EXISTS compra_numero_controle;
DROP TABLE IF EXISTS compras_pncp;

-- Compra (contratação) associada ao contrato: traz a modalidade, que define o prazo de
-- divulgação no PNCP (art. 94 da Lei 14.133/2021). O JSON bruto é guardado já sem dados
-- pessoais (CPF mascarado, nome do usuário removido).
CREATE TABLE compras_pncp (
  numero_controle_pncp TEXT PRIMARY KEY,
  orgao_cnpj           TEXT        NOT NULL,
  ano_compra           INT         NOT NULL,
  sequencial_compra    INT         NOT NULL,
  modalidade_id        INT         NOT NULL,
  modalidade_nome      TEXT        NOT NULL DEFAULT '',
  payload              JSONB       NOT NULL,
  hash_payload         TEXT        NOT NULL,
  coletado_em          TIMESTAMPTZ NOT NULL DEFAULT now(),
  atualizado_em        TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Sem FK de propósito: o contrato é gravado mesmo que a compra ainda não tenha sido coletada.
ALTER TABLE contratos ADD COLUMN compra_numero_controle TEXT;
CREATE INDEX contratos_compra_idx ON contratos (compra_numero_controle);

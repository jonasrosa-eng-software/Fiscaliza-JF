-- Base da Fase 1: dados brutos do PNCP, contratos normalizados e alertas.
CREATE EXTENSION IF NOT EXISTS vector;

-- JSON bruto do PNCP. O CPF de fornecedor pessoa física já vem MASCARADO
-- (LGPD): o banco nunca recebe o CPF completo.
CREATE TABLE pncp_contratos_raw (
  numero_controle_pncp TEXT PRIMARY KEY,
  payload              JSONB       NOT NULL,
  hash_payload         TEXT        NOT NULL,
  coletado_em          TIMESTAMPTZ NOT NULL DEFAULT now(),
  atualizado_em        TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE contratos (
  numero_controle_pncp TEXT PRIMARY KEY REFERENCES pncp_contratos_raw(numero_controle_pncp),
  orgao_cnpj           TEXT        NOT NULL,
  ano_contrato         INT         NOT NULL,
  sequencial_contrato  INT         NOT NULL,
  numero_contrato      TEXT,
  objeto               TEXT        NOT NULL DEFAULT '',
  fornecedor_tipo      TEXT        NOT NULL CHECK (fornecedor_tipo IN ('PJ','PF','PE','')),
  fornecedor_ni        TEXT        NOT NULL DEFAULT '',  -- CNPJ completo (PJ) ou CPF mascarado (PF)
  fornecedor_nome      TEXT        NOT NULL DEFAULT '',
  valor_inicial        NUMERIC(18,2),
  valor_global         NUMERIC(18,2),
  data_assinatura      DATE,
  vigencia_inicio      DATE,
  vigencia_fim         DATE,
  data_publicacao_pncp TIMESTAMPTZ,
  data_atualizacao     TIMESTAMPTZ,
  url_fonte            TEXT        NOT NULL,
  atualizado_em        TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX contratos_fornecedor_idx ON contratos (fornecedor_ni);
CREATE INDEX contratos_ano_idx ON contratos (ano_contrato);

-- Alertas são INDÍCIOS que merecem verificação, nunca acusações.
CREATE TABLE alertas (
  id                   BIGSERIAL PRIMARY KEY,
  numero_controle_pncp TEXT        NOT NULL REFERENCES contratos(numero_controle_pncp) ON DELETE CASCADE,
  regra                TEXT        NOT NULL,
  versao_regra         INT         NOT NULL,
  titulo               TEXT        NOT NULL,
  descricao            TEXT        NOT NULL,
  evidencias           JSONB       NOT NULL,
  url_fonte            TEXT        NOT NULL CHECK (url_fonte <> ''),
  gerado_em            TIMESTAMPTZ NOT NULL DEFAULT now(),
  UNIQUE (numero_controle_pncp, regra)
);

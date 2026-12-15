-- RAG (Fase 2, etapas 1-3): documentos, trechos e embeddings. Só texto JÁ MASCARADO (LGPD).
-- O RAG nunca escreve em contratos/alertas; só lê.
CREATE EXTENSION IF NOT EXISTS vector;
CREATE EXTENSION IF NOT EXISTS unaccent;

-- Busca textual em português, sem acento.
CREATE TEXT SEARCH CONFIGURATION rag_pt (COPY = portuguese);
ALTER TEXT SEARCH CONFIGURATION rag_pt
  ALTER MAPPING FOR hword, hword_part, word WITH unaccent, portuguese_stem;

-- Um documento = um arquivo do PNCP (contrato, termo aditivo, ata...).
-- O arquivo bruto NÃO é guardado: só o hash. Sem cópia do original, sem PII bruta.
CREATE TABLE rag_documentos (
  id                   BIGSERIAL PRIMARY KEY,
  numero_controle_pncp TEXT NOT NULL REFERENCES contratos(numero_controle_pncp) ON DELETE CASCADE,
  tipo                 TEXT NOT NULL CHECK (tipo IN ('edital','contrato','aditivo','ata','termo_referencia','outro')),
  fonte                TEXT NOT NULL DEFAULT 'pncp',
  id_externo           TEXT NOT NULL,            -- numeroControlePNCP/sequencialDocumento
  url_fonte            TEXT NOT NULL CHECK (url_fonte <> ''),
  titulo               TEXT NOT NULL DEFAULT '',
  hash_conteudo        TEXT NOT NULL,            -- sha256 do arquivo bruto (idempotência)
  versao_pipeline      INT  NOT NULL,            -- versão de extração+máscara+chunking
  num_paginas          INT,
  status               TEXT NOT NULL DEFAULT 'pendente'
                       CHECK (status IN ('pendente','indexado','falha','sem_texto')),
  erro                 TEXT NOT NULL DEFAULT '',  -- mensagem genérica, nunca texto do documento
  pii_mascarada        INT  NOT NULL DEFAULT 0,   -- nº de substituições (auditoria)
  atualizado_em        TIMESTAMPTZ NOT NULL DEFAULT now(),
  indexado_em          TIMESTAMPTZ,
  UNIQUE (fonte, id_externo)
);
CREATE INDEX rag_documentos_contrato_idx ON rag_documentos (numero_controle_pncp);
CREATE INDEX rag_documentos_status_idx ON rag_documentos (status);

CREATE TABLE rag_trechos (
  id                   BIGSERIAL PRIMARY KEY,
  documento_id         BIGINT NOT NULL REFERENCES rag_documentos(id) ON DELETE CASCADE,
  numero_controle_pncp TEXT   NOT NULL,           -- denormalizado p/ filtro rápido
  ordem                INT    NOT NULL,
  pagina_ini           INT,
  pagina_fim           INT,
  secao                TEXT   NOT NULL DEFAULT '',
  tipo_trecho          TEXT   NOT NULL DEFAULT 'texto' CHECK (tipo_trecho IN ('texto','tabela','cabecalho')),
  texto                TEXT   NOT NULL,           -- SEMPRE já mascarado
  texto_hash           TEXT   NOT NULL,
  n_tokens             INT    NOT NULL,
  tsv                  TSVECTOR GENERATED ALWAYS AS (to_tsvector('rag_pt', texto)) STORED,
  UNIQUE (documento_id, ordem)
);
CREATE INDEX rag_trechos_tsv_idx ON rag_trechos USING gin (tsv);
CREATE INDEX rag_trechos_contrato_idx ON rag_trechos (numero_controle_pncp);

-- Tabela separada: trocar de modelo = reindexar embeddings sem tocar nos trechos.
-- Dimensão FIXA em 1024 (ver docs/rag-decisoes.md); um provedor que devolva outra dimensão é rejeitado.
CREATE TABLE rag_embeddings (
  trecho_id BIGINT NOT NULL REFERENCES rag_trechos(id) ON DELETE CASCADE,
  modelo    TEXT   NOT NULL,
  embedding vector(1024) NOT NULL,
  PRIMARY KEY (trecho_id, modelo)
);
CREATE INDEX rag_embeddings_hnsw_idx ON rag_embeddings USING hnsw (embedding vector_cosine_ops)
  WITH (m = 16, ef_construction = 64);

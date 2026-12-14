# Fiscaliza-JF
Plataforma de controle social que reúne os contratos da Prefeitura de Juiz de Fora, aponta indícios que merecem verificação e responde perguntas em linguagem natural, citando a fonte oficial.

## Desenvolvimento (Fase 1: backend)

Monólito modular em Go + PostgreSQL (pgvector). Veja `docs/` para o desenho do RAG, as regras de alerta e o estado da validação do PNCP.

```bash
cp .env.example .env            # defina POSTGRES_PASSWORD
docker compose up -d db api     # API em http://127.0.0.1:8080/saude
docker compose run --rm coletor -de 2024   # coleta (veja docs/pncp.md antes)
make test                       # testes unitários
TEST_DATABASE_URL=postgres://... make test-integracao   # com Postgres real (apaga o schema public!)
```

Endpoints (somente leitura): `GET /saude`, `/api/v1/contratos?busca=&limite=&offset=`, `/api/v1/contratos/{numeroControlePNCP}` (URL-encode a `/`), `/api/v1/alertas?contrato=`.


## Próximas fases

- [Fase 2 — Quem são os fornecedores](docs/fase-2-fornecedores.md): abertura da empresa, sócios e doações eleitorais (proposta).

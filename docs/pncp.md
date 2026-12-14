# Coleta do PNCP: o que foi e o que NÃO foi validado

**Estado:** o coletor foi validado contra o PNCP real em 2026-12-13 (CNPJ 18.338.178/0001-02, Prefeitura de Juiz de Fora). Resumo do que foi conferido:

- Campos: todos os nomes listados abaixo batem com o JSON real; 1.512 contratos lidos (2021–2026), 0 rejeitados. Só há contratos de 2023 em diante no PNCP para este órgão.
- Paginação: `tamanhoPagina` 100 e 500 aceitos; `totalRegistros` (524 em 2024) igual ao total lido.
- Filtro por data de **publicação**: confirmado (contratos numerados 2023 aparecem em 2024; 2024 passa de 524 para 554 ao incluir 2025).
- LGPD: fornecedores PF (18) saem como `***.***.***-**`; nenhum CPF no banco (colunas, JSON bruto) nem na API; mensagens de log sem CPF.
- Idempotência: reexecutar dá `gravados=0, inalterados=N`, sem duplicar.
- Link `https://pncp.gov.br/app/contratos/{cnpj}/{ano}/{sequencial}` abre o contrato correto no portal.
- `valorGlobal` pode vir `0` na fonte (ex.: registro de preços); é guardado como veio.
- Divergência corrigida: `docker compose run --rm coletor -de 2024` falhava (`command:` era substituído); agora os serviços usam `entrypoint:`.

Ainda vale: a regra `PUBLICACAO_PNCP_TARDIA` marca mais da metade dos contratos de 2024 (sem calendário de feriados e com o prazo de 10 dias úteis); tratar como indício fraco até calibrar.

## Antes de confiar nos dados, validar (checklist)

1. Rodar `go run ./cmd/coletor -de 2024 -ate 2024` com `DATABASE_URL` apontando para um banco descartável.
2. Conferir se os nomes dos campos batem com o JSON real: `numeroControlePNCP`, `anoContrato`, `sequencialContrato`, `niFornecedor`, `tipoPessoa`, `valorInicial`, `valorGlobal`, `dataAssinatura`, `dataVigenciaInicio`, `dataVigenciaFim`, `dataPublicacaoPncp`, `orgaoEntidade.cnpj`. Registros sem identificação são **rejeitados e contados** (veja `rejeitados` no log); se esse número for alto, o formato difere.
3. Conferir `tamanhoPagina` aceito (padrão usado: 100), paginação (`totalPaginas`) e se o filtro é por data de **publicação** (é o que o coletor assume; contratos assinados num ano e publicados no seguinte caem na janela da publicação).
4. Conferir o link gerado (`https://pncp.gov.br/app/contratos/{cnpj}/{ano}/{sequencial}`) abrindo alguns contratos.
5. Conferir limites de uso: o cliente usa 2 req/s e repete com espera crescente em 429/5xx.

## Garantias do coletor (cobertas por testes)

- **Idempotente**: a chave é `numeroControlePNCP`; o hash do JSON mascarado decide se há mudança. Reexecutar não duplica nem regrava o que não mudou.
- **LGPD antes de gravar**: o NI de fornecedor pessoa física vira `***.***.***-**` e qualquer CPF válido em texto livre é mascarado **antes** de qualquer escrita; um gate rejeita o registro se sobrar CPF. O banco, os logs e a API nunca veem o CPF. Consequência: o JSON "bruto" guardado é o bruto **já mascarado**.
- **Falha de página aborta** com erro; registro individual inválido é rejeitado e contado, sem logar seu conteúdo.
- Datas que não puderem ser interpretadas viram nulas (o contrato é gravado, a regra correspondente não dispara).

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

Atualização: a regra `PUBLICACAO_PNCP_TARDIA` foi calibrada na v2 (prazo do art. 94 e calendário de feriados); ver `docs/regras-alerta.md`.

## Antes de confiar nos dados, validar (checklist)

1. Rodar `go run ./cmd/coletor -de 2024 -ate 2024` com `DATABASE_URL` apontando para um banco descartável.
2. Conferir se os nomes dos campos batem com o JSON real: `numeroControlePNCP`, `anoContrato`, `sequencialContrato`, `niFornecedor`, `tipoPessoa`, `valorInicial`, `valorGlobal`, `dataAssinatura`, `dataVigenciaInicio`, `dataVigenciaFim`, `dataPublicacaoPncp`, `orgaoEntidade.cnpj`. Registros sem identificação são **rejeitados e contados** (veja `rejeitados` no log); se esse número for alto, o formato difere.
3. Conferir `tamanhoPagina` aceito (padrão usado: 100), paginação (`totalPaginas`) e se o filtro é por data de **publicação** (é o que o coletor assume; contratos assinados num ano e publicados no seguinte caem na janela da publicação).
4. Conferir o link gerado (`https://pncp.gov.br/app/contratos/{cnpj}/{ano}/{sequencial}`) abrindo alguns contratos.
5. Conferir limites de uso: o cliente usa 0,5 req/s (`PNCP_REQ_POR_SEG`) e repete até 7 vezes com espera crescente (2 a 60 s, respeitando `Retry-After`) em 429/5xx. Em 2 req/s o PNCP devolveu 429 em 60 de 725 buscas de compra.

## Garantias do coletor (cobertas por testes)

- **Idempotente**: a chave é `numeroControlePNCP`; o hash do JSON mascarado decide se há mudança. Reexecutar não duplica nem regrava o que não mudou.
- **LGPD antes de gravar**: o NI de fornecedor pessoa física vira `***.***.***-**` e qualquer CPF válido em texto livre é mascarado **antes** de qualquer escrita; um gate rejeita o registro se sobrar CPF. O banco, os logs e a API nunca veem o CPF. Consequência: o JSON "bruto" guardado é o bruto **já mascarado**.
- **Falha de página aborta** com erro; registro individual inválido é rejeitado e contado, sem logar seu conteúdo.
- Datas que não puderem ser interpretadas viram nulas (o contrato é gravado, a regra correspondente não dispara).

## Compra associada e modalidade (validado em 2026-12-14)

O contrato traz `numeroControlePncpCompra` (formato `{cnpj}-{esfera}-{sequencial}/{ano}`; os 1.512 contratos têm e todos casam com o formato). O coletor busca a compra em `GET /api/consulta/v1/orgaos/{cnpj}/compras/{ano}/{sequencial}` e grava `modalidadeId`/`modalidadeNome` na tabela `compras_pncp` (migração 0002). Contratos ligam à compra por `contratos.compra_numero_controle`, sem FK: o contrato é gravado mesmo que a compra falhe.

- **Mapeamento** (`contrato.ContratacaoDaModalidade`): 8 dispensa e 9 inexigibilidade = contratação direta (10 dias úteis); 1 a 7 e 13 = licitação (20); qualquer outro código (10, 11, 12 credenciamento etc.) = desconhecido, e a regra usa 20. Na coleta real apareceram os códigos 4, 5, 6, 8, 9 e 12 (credenciamento: 42 contratos, desconhecido de propósito).
- **Resultado da validação:** 712 compras para 1.512 contratos, 0 não encontradas, 0 inválidas, 0 contratos sem compra. A primeira passada teve 60 falhas de 429 (47 compras) em 2 req/s; reexecutando a 0,5 req/s as 47 foram buscadas em cerca de 2 min, sem nenhum 429. Terceira execução: `compras_buscadas=0`, `gravados=0`, contagens de contratos, compras e alertas idênticas.
- **Idempotência:** cada compra é buscada uma vez (memo na execução e reaproveitamento do banco); o hash do JSON decide se há mudança. Compras já gravadas não são rebuscadas (se a modalidade mudar na fonte, é preciso apagar a linha de `compras_pncp`; não há recarga automática).
- **Falha não derruba:** 404, JSON inválido ou falha de rede deixam a modalidade desconhecida (prazo maior) e são contados no log final (`compras_nao_encontradas`, `compras_invalidas`, `compras_falhas`). Depois de 5 falhas seguidas a execução para de buscar compras; basta reexecutar o coletor.
- **LGPD:** o JSON da compra é guardado sem `usuarioNome` (nome de pessoa) e com CPF mascarado em qualquer texto, com o mesmo gate do contrato. Verificado no banco real: 0 padrões de CPF/11 dígitos em `compras_pncp` e em `pncp_contratos_raw`; o payload real não tem `usuarioNome`. Os objetos aninhados de órgão/unidade não foram inspecionados por dentro (o gate de CPF cobre todo o JSON).
- Chaves de nível superior vistas na compra real: amparoLegal, anoCompra, modalidadeId, modalidadeNome, numeroControlePNCP, objetoCompra, orgaoEntidade, sequencialCompra, situacaoCompraNome, unidadeOrgao, valorTotalEstimado, valorTotalHomologado, entre outras.

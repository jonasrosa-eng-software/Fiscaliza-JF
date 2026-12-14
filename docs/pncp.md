# Coleta do PNCP: o que foi e o que NÃO foi validado

**Estado honesto:** o coletor foi escrito a partir da documentação pública da API de consulta do PNCP (`/api/consulta/v1/contratos`) e testado com **fixtures e servidor simulado**. Ele **ainda não foi executado contra o PNCP real**: o ambiente em que foi desenvolvido bloqueia `pncp.gov.br`.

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

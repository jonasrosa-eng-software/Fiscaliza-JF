# Regras de alerta (Fase 1)

Alerta é **indício que merece verificação**, nunca acusação. Toda regra é uma função pura em `internal/regras`, com testes, e todo alerta carrega link para a fonte (`url_fonte`) e o aviso padrão. Mudar a lógica de uma regra exige subir `Versao`; os alertas são reavaliados a cada coleta.

## Implementadas (3)

| Código | O que indica | Base | Limitações conhecidas |
|---|---|---|---|
| `ACRESCIMO_VALOR_ACIMA_25` | Valor global > 125% do valor inicial | Lei 14.133/2021, art. 125 (limite de 25% para acréscimos; 50% em reforma) | Pode haver justificativa legal (reforma, outros fatores). O campo `valorGlobal` do PNCP deve ser confirmado na API real. |
| `PUBLICACAO_PNCP_TARDIA` | Mais dias úteis entre assinatura e publicação no PNCP do que o prazo do art. 94 (v3: 20 para licitação, 10 para dispensa e inexigibilidade; 20 quando a modalidade é desconhecida) | Lei 14.133/2021, art. 94, I e II | Ver seção abaixo. |
| `VIGENCIA_INCONSISTENTE` | Vigência termina antes de começar | Qualidade do dado | Provável erro de cadastro, não conduta. |

## PUBLICACAO_PNCP_TARDIA: calibragem (v1 para v2)

**Problema.** Na validação com o PNCP real (Prefeitura de Juiz de Fora, contratos publicados em 2024), a v1 marcou 284 de 524 contratos (54%), o que é alto demais para ser útil.

**Prazo legal (art. 94 da Lei 14.133/2021),** conforme o texto no [site do TCU](https://licitacoesecontratos.tcu.gov.br/5-11-7-divulgacao): a divulgação no PNCP é condição de eficácia do contrato e deve ocorrer em até **20 dias úteis, no caso de licitação** (inciso I), ou **10 dias úteis, no caso de contratação direta** (inciso II), contados da **data de assinatura**. A v1 aplicava 10 dias a todos os contratos. Esta foi a causa principal.

**Como contamos.** Da data de assinatura (excluída) até a data de publicação no PNCP (incluída), só dias úteis (art. 183: dia útil é o de expediente). `internal/calendario` desconta sábados, domingos, feriados nacionais (inclui 20/11 a partir de 2024), Sexta-feira Santa, Santo Antônio (13/06) e Corpus Christi (feriados municipais de Juiz de Fora) e, como pontos facultativos recorrentes, segunda e terça de Carnaval, 28/10, 24/12 e 31/12. Os feriados municipais e pontos facultativos foram conferidos em notícias sobre os calendários de 2023 e 2026 da Prefeitura, não em decreto; decretos pontuais de cada ano (por exemplo, pontes) **não** estão cobertos. O critério é conservador: na dúvida o dia conta como não útil, o que alonga o prazo e evita falso positivo.

**Modalidade (v3).** O contrato do PNCP não traz a modalidade; ela vem da compra associada (`numeroControlePncpCompra`). Desde a v3 o coletor busca a compra de cada contrato e grava `modalidadeId`/`modalidadeNome` (ver `docs/pncp.md`). Dispensa (8) e inexigibilidade (9) usam o prazo de **10** dias úteis; modalidades de licitação (1 a 7 e 13), **20**. Qualquer outra (por exemplo credenciamento, 12) ou compra não coletada fica como desconhecida e usa **20**, o prazo maior, para não gerar alerta onde pode estar no prazo. A evidência do alerta registra `modalidade_id` e `modalidade_nome`. **Decisão (Jonas, 2026-12-14): credenciamento (12) mantém o prazo de 20 dias úteis**, porque o enquadramento depende do caso (art. 79); 42 contratos estão nessa situação.

**Medição (dados reais, contratos publicados em 2024, n=524; `go run ./cmd/medir-tardia -ano 2024`).**

| Critério | Alertas |
|---|---|
| v1: seg–sex, 10 dias úteis | 284 (54%) |
| só calendário de feriados, 10 dias úteis | 279 (53%) |
| v2: calendário, 20 dias úteis (tipo desconhecido) | 144 (27%) |

Para todos os 1.512 contratos coletados (2023–2026): 831, 809 e 465.

**Com a modalidade gravada (coleta real de 2026-12-14, mesmos 1.512 contratos).**

| Critério | 2024 (n=524) | Total (n=1.512) |
|---|---|---|
| v2: 20 dias úteis para todos | 144 | 465 |
| v3: prazo por modalidade | 170 | 554 |

Tipo em 2024: 364 licitações (363 pregão eletrônico, 1 concorrência eletrônica) e 160 diretas (107 dispensas, 53 inexigibilidades). No total: 984 licitações, 486 diretas e 42 de credenciamento (desconhecidos, prazo 20). Alertas por prazo no total: prazo 10 = 126 dispensas + 71 inexigibilidades; prazo 20 = 333 pregões, 5 concorrências eletrônicas e 19 credenciamentos; mais 10 de `ACRESCIMO_VALOR_ACIMA_25` (564 alertas no banco). Ou seja, a v3 recupera os 26 alertas de 2024 que a v2 perdia (contratações diretas entre 11 e 20 dias úteis) e mantém a taxa em 32% (170/524) em 2024, longe dos 54% da v1. As medições vêm de `go run ./cmd/medir-tardia` (a estimativa anterior, de 60 diretas acima de 10 dias, vinha de script temporário e não bate com estas; vale a medição do repositório).

Os feriados sozinhos mudam pouco (5 contratos); a maior parte da redução vem do prazo de 20 dias para licitação. Pela consulta à API do PNCP (compras associadas), em 2024 há 363 contratos de pregão eletrônico, 1 de concorrência eletrônica, 107 de dispensa e 53 de inexigibilidade. Dos 160 contratos de contratação direta, 60 passam de 10 dias úteis. Ou seja, com a modalidade conhecida a regra ideal marcaria 60 contratos diretos mais as licitações acima de 20 dias úteis (no máximo 144 menos os diretos acima de 20; esse corte exato **não foi medido**). Essa medição da modalidade foi feita em script temporário e não está no repositório.

**Limitações e próximos passos.**
- Modalidade já enriquecida pelo coletor (feito). O PNCP devolve 429 em 2 req/s (60 de 725 buscas falharam); o ritmo padrão agora é 0,5 req/s e a coleta de ~700 compras leva cerca de 25 min. A primeira coleta completa levou cerca de 1 h. Compras já gravadas não são rebuscadas; se a modalidade mudar na fonte, é preciso apagar a linha em `compras_pncp`.
- Credenciamento (12) fica com 20 dias úteis por decisão do Jonas (2026-12-14); reavaliar só se houver base para separar os casos.
- 90 contratos de 2024 são `Empenho` (tipoContrato 7). Não separamos nada por tipo de documento; avaliar se o prazo se aplica da mesma forma.
- O prazo vale também para aditamentos, que esta regra não avalia.
- 1 contrato de 2024 tem assinatura posterior à publicação; a regra não dispara, e vale uma regra de qualidade de dado.
- Alerta é indício: a data de assinatura registrada pode estar errada, ou o contrato pode ter sido publicado antes da eficácia por outro motivo.

## Candidatas (não implementadas; aguardam decisão e dados)

- **Fornecedor concentrado**: parcela alta do valor anual com um só fornecedor. Precisa definir limiar e base de comparação (por objeto/categoria), senão gera ruído.
- **Contrato vencido ainda sem encerramento / sem aditivo**: depende de dados de aditivos e termos do PNCP (endpoint de termos), ainda não coletados.
- **Fracionamento de despesa**: vários contratos pequenos, mesmo fornecedor/objeto, em curto prazo. Exige texto/categoria do objeto; fica melhor com apoio do RAG, mas a decisão de alertar continua sendo de regra em código.
- **Fornecedor sancionado (CEIS/CNEP)**: depende de integrar a base de sanções (Portal da Transparência).

Critério para virar regra: base legal ou metodológica citável, dados disponíveis e confiáveis, taxa de falso positivo estimada, texto neutro e teste com casos limite.

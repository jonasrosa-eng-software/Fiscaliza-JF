# Regras de alerta (Fase 1)

Alerta é **indício que merece verificação**, nunca acusação. Toda regra é uma função pura em `internal/regras`, com testes, e todo alerta carrega link para a fonte (`url_fonte`) e o aviso padrão. Mudar a lógica de uma regra exige subir `Versao`; os alertas são reavaliados a cada coleta.

## Implementadas (3)

| Código | O que indica | Base | Limitações conhecidas |
|---|---|---|---|
| `ACRESCIMO_VALOR_ACIMA_25` | Valor global > 125% do valor inicial | Lei 14.133/2021, art. 125 (limite de 25% para acréscimos; 50% em reforma) | Pode haver justificativa legal (reforma, outros fatores). O campo `valorGlobal` do PNCP deve ser confirmado na API real. |
| `PUBLICACAO_PNCP_TARDIA` | Mais dias úteis entre assinatura e publicação no PNCP do que o prazo do art. 94 (v2: 20 para licitação, 10 para contratação direta; 20 quando o tipo é desconhecido) | Lei 14.133/2021, art. 94, I e II | Ver seção abaixo. |
| `VIGENCIA_INCONSISTENTE` | Vigência termina antes de começar | Qualidade do dado | Provável erro de cadastro, não conduta. |

## PUBLICACAO_PNCP_TARDIA: calibragem (v1 para v2)

**Problema.** Na validação com o PNCP real (Prefeitura de Juiz de Fora, contratos publicados em 2024), a v1 marcou 284 de 524 contratos (54%), o que é alto demais para ser útil.

**Prazo legal (art. 94 da Lei 14.133/2021),** conforme o texto no [site do TCU](https://licitacoesecontratos.tcu.gov.br/5-11-7-divulgacao): a divulgação no PNCP é condição de eficácia do contrato e deve ocorrer em até **20 dias úteis, no caso de licitação** (inciso I), ou **10 dias úteis, no caso de contratação direta** (inciso II), contados da **data de assinatura**. A v1 aplicava 10 dias a todos os contratos. Esta foi a causa principal.

**Como contamos.** Da data de assinatura (excluída) até a data de publicação no PNCP (incluída), só dias úteis (art. 183: dia útil é o de expediente). `internal/calendario` desconta sábados, domingos, feriados nacionais (inclui 20/11 a partir de 2024), Sexta-feira Santa, Santo Antônio (13/06) e Corpus Christi (feriados municipais de Juiz de Fora) e, como pontos facultativos recorrentes, segunda e terça de Carnaval, 28/10, 24/12 e 31/12. Os feriados municipais e pontos facultativos foram conferidos em notícias sobre os calendários de 2023 e 2026 da Prefeitura, não em decreto; decretos pontuais de cada ano (por exemplo, pontes) **não** estão cobertos. O critério é conservador: na dúvida o dia conta como não útil, o que alonga o prazo e evita falso positivo.

**Tipo de contratação desconhecido.** O contrato do PNCP não traz a modalidade; ela está na compra associada (`numeroControlePncpCompra`). Enquanto o coletor não busca essa informação, `Contratacao` fica vazio e a regra usa o prazo **maior (20)**. Isso significa que contratações diretas publicadas entre 11 e 20 dias úteis **não são sinalizadas por enquanto**: é a perda de sensibilidade assumida pela v2 até o coletor enriquecer o dado. Quando `Contratacao` vem como `direta`, vale o prazo de 10.

**Medição (dados reais, contratos publicados em 2024, n=524; `go run ./cmd/medir-tardia -ano 2024`).**

| Critério | Alertas |
|---|---|
| v1: seg–sex, 10 dias úteis | 284 (54%) |
| só calendário de feriados, 10 dias úteis | 279 (53%) |
| v2: calendário, 20 dias úteis (tipo desconhecido) | 144 (27%) |

Para todos os 1.512 contratos coletados (2023–2026): 831, 809 e 465.

Os feriados sozinhos mudam pouco (5 contratos); a maior parte da redução vem do prazo de 20 dias para licitação. Pela consulta à API do PNCP (compras associadas), em 2024 há 363 contratos de pregão eletrônico, 1 de concorrência eletrônica, 107 de dispensa e 53 de inexigibilidade. Dos 160 contratos de contratação direta, 60 passam de 10 dias úteis. Ou seja, com a modalidade conhecida a regra ideal marcaria 60 contratos diretos mais as licitações acima de 20 dias úteis (no máximo 144 menos os diretos acima de 20; esse corte exato **não foi medido**). Essa medição da modalidade foi feita em script temporário e não está no repositório.

**Limitações e próximos passos.**
- Enriquecer o coletor com a modalidade da compra (endpoint `https://pncp.gov.br/api/consulta/v1/orgaos/{cnpj}/compras/{ano}/{seq}`; o `/api/pncp/v1/...` retorna 301; o PNCP respondeu 429 após cerca de 6 requisições seguidas, então é preciso ritmo lento e repetição com espera). Modalidades 8 (dispensa) e 9 (inexigibilidade) são contratação direta.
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

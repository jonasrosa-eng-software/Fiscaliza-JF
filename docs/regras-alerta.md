# Regras de alerta (Fase 1)

Alerta é **indício que merece verificação**, nunca acusação. Toda regra é uma função pura em `internal/regras`, com testes, e todo alerta carrega link para a fonte (`url_fonte`) e o aviso padrão. Mudar a lógica de uma regra exige subir `Versao`; os alertas são reavaliados a cada coleta.

## Implementadas (3)

| Código | O que indica | Base | Limitações conhecidas |
|---|---|---|---|
| `ACRESCIMO_VALOR_ACIMA_25` | Valor global > 125% do valor inicial | Lei 14.133/2021, art. 125 (limite de 25% para acréscimos; 50% em reforma) | Pode haver justificativa legal (reforma, outros fatores). O campo `valorGlobal` do PNCP deve ser confirmado na API real. |
| `PUBLICACAO_PNCP_TARDIA` | Mais de 10 dias úteis entre assinatura e publicação no PNCP | Lei 14.133/2021, art. 94, II | Conta seg–sex **sem feriados**: pode apontar caso que está no prazo (falso positivo), não deixa de apontar caso fora do prazo. Contratações diretas podem ter regras próprias. |
| `VIGENCIA_INCONSISTENTE` | Vigência termina antes de começar | Qualidade do dado | Provável erro de cadastro, não conduta. |

## Candidatas (não implementadas; aguardam decisão e dados)

- **Fornecedor concentrado**: parcela alta do valor anual com um só fornecedor. Precisa definir limiar e base de comparação (por objeto/categoria), senão gera ruído.
- **Contrato vencido ainda sem encerramento / sem aditivo**: depende de dados de aditivos e termos do PNCP (endpoint de termos), ainda não coletados.
- **Fracionamento de despesa**: vários contratos pequenos, mesmo fornecedor/objeto, em curto prazo. Exige texto/categoria do objeto; fica melhor com apoio do RAG, mas a decisão de alertar continua sendo de regra em código.
- **Fornecedor sancionado (CEIS/CNEP)**: depende de integrar a base de sanções (Portal da Transparência).

Critério para virar regra: base legal ou metodológica citável, dados disponíveis e confiáveis, taxa de falso positivo estimada, texto neutro e teste com casos limite.

# Fase 2 — Quem são os fornecedores

Status: **proposta, sem implementação**. Começa depois da fase atual (ver `rag-design.md`).

## Objetivo

Para cada fornecedor com contrato, mostrar:

1. Data de abertura da empresa.
2. Sócios e administradores atuais (QSA).
3. Doações eleitorais registradas no TSE em nome dos sócios.

## Fontes

| Dado | Fonte | Observação |
|---|---|---|
| Data de abertura e QSA | Dados abertos do CNPJ (Receita Federal) | QSA atual; CPF do sócio vem mascarado |
| Doações a campanhas | Portal de Dados Abertos do TSE (dadosabertos.tse.jus.br) | [CONFIRMAR] layout e como o CPF do doador é publicado |
| Doações anuais a partidos | DivulgaSPCA (TSE) | [CONFIRMAR] se há arquivo para download |

Empresas não podem doar para campanhas desde 2015, então o cruzamento é pelas pessoas físicas dos sócios.

## Cruzamento

- Chave: nome normalizado **e** os dígitos visíveis do CPF. Só o nome não basta (homônimos).
- Resultado é "possível correspondência", com os dois links de origem. Nunca afirmar identidade além do que os dados sustentam.
- Comparar a data da doação e a data de entrada do sócio com a data do contrato.

## Regras de alerta (código Go testável)

- Empresa aberta há pouco tempo em relação à assinatura do contrato (limite a definir).
- Doação **não gera alerta sozinha**: doar dentro das regras é legal. É exibida como informação, sem pontuação e sem ranking por partido.

## Privacidade e risco (decidir antes de publicar)

- A LGPD trata opinião política e filiação a organização política como **dado pessoal sensível**, mesmo quando a origem é pública. Publicar um perfil de doações por pessoa exige revisão jurídica (finalidade, base legal, necessidade).
- Não armazenar nem exibir CPF completo.
- Canal para correção e contestação.
- Aviso em toda tela: indício ou informação pública, não acusação.
- A IA não cria nem pontua alertas e não comenta preferência política.
- O repositório é público: nenhum arquivo com dados pessoais entra no Git.

## Entregas

1. Importar abertura e QSA dos fornecedores já coletados; mostrar no painel.
2. Regra de empresa recém-aberta, com testes.
3. Parecer jurídico sobre a exibição de doações.
4. Se aprovado: importação do TSE, cruzamento e exibição.

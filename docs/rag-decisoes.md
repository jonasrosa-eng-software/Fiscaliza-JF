# RAG — decisões da Fase 2 (etapas 1 a 3) e como usar

Resolve as "decisões em aberto" do §11 de `docs/rag-design.md`, sempre pela opção **mais segura e simples**.
Escopo entregue: esquema `rag_*`, ingestão de arquivos do PNCP, mascaramento antes de indexar (com gate),
chunking, embeddings atrás de interface, busca híbrida e `GET /api/v1/busca`. **Não há assistente generativo ainda**:
a busca devolve trechos, nunca texto gerado por modelo.

## Decisões do §11

| Decisão | Escolha | Por quê |
|---|---|---|
| Modelo de embedding | Interface `rag.Embedder`; provedor `openai` (API compatível: OpenAI, Ollama `/v1`, vLLM) ou `fake`. Dimensão **fixa 1024**. Recomendação: **modelo local multilíngue de 1024 dimensões (ex.: `bge-m3` via Ollama)**. | Local = o texto não sai da máquina. 1024 casa com bge-m3 e multilingual-e5-large. Trocar de modelo = reindexar (`-reindexar`), sem mexer nos trechos. Provedor com outra dimensão é **rejeitado** (sem truncar). Sem provedor padrão: é preciso escolher (`EMBEDDING_PROVIDER`). |
| Modelo de resposta (LLM) | **Adiado** para a etapa do assistente (E6). | Fora do escopo desta etapa. |
| Política de PII | CPF (dígitos verificadores válidos, também com separadores soltos/quebra de linha) → `***.***.***-**` **total**; e-mail → `[E-MAIL MASCARADO]` (todos: não dá para saber se é pessoal); telefone e RG por padrão/contexto; **CNPJ, nomes e valores são mantidos**. | Erro seguro = esconder demais. Nomes de contratados são informação pública de contratação. Endereço residencial **não** é detectado (limitação conhecida; ver abaixo). |
| PDFs têm texto ou precisam de OCR? | Extração por `pdftotext` (poppler). Sem camada de texto → status `sem_texto` (contado, não indexado). **OCR fora desta etapa.** | A proporção real de PDFs digitalizados em Juiz de Fora só se mede rodando o ingestor (ver "Não verificado"). |
| Ferramenta de migração / testes | Mantida a da Fase 1: migrações `NNNN_nome.up.sql` aplicadas por `store.Migrar`, só para frente; testes de integração com Postgres+pgvector reais via `TEST_DATABASE_URL`. | Consistência; nenhuma dependência nova. |

Outras escolhas: o **arquivo bruto não é guardado** (só o hash; o PDF pode ter PII); tabelas não são tratadas
como unidade própria (`pdftotext -layout` as entrega como texto; `tipo_trecho` é sempre `texto`); tokens são
**estimados** (≈3 caracteres/token), independentes do modelo; `modalidade` não é filtro ainda (o contrato do PNCP
não a traz; outra tarefa cuida disso).

## Pipeline

`PNCP lista arquivos → download (≤50 MB, só no host do PNCP) → sha256 → (se ZIP, abre os PDFs de dentro) → pdftotext → sanitizar → MASCARAR → gate → chunk → embedding → gravar (1 transação)`

- **ZIP**: no PNCP real (validado em 4 contratos) a maioria dos arquivos é ZIP com vários PDFs (contrato, extrato, e-Atos). `PDFouZIP` lê só entradas que começam com `%PDF-`, em memória, ignora nomes/caminhos, e limita entradas (100), tamanho por PDF (50 MB) e total descompactado (120 MB) contra zip bomb. As páginas dos PDFs de um ZIP são numeradas em sequência (ordem alfabética dos nomes); a citação aponta o contrato no portal, não o PDF interno.
- **Falhas tratadas por documento**: arquivo vazio no PNCP (0 bytes ou ZIP vazio, vistos em 3 de 128 contratos de 2024) vira `sem_texto` com erro "arquivo vazio no PNCP"; recusa do provedor de embeddings (HTTP 400/413/422) vira `falha` só daquele documento, com a mensagem do provedor (curta e mascarada) no log, e a ingestão segue. Falha de rede/5xx continua abortando a execução para não marcar tudo como falha.
- **Sanitizar**: UTF-8 válido, remove controle e caracteres invisíveis (zero-width, bidi), normaliza espaços. Documento é **dado não confiável**.
- **Gate**: relê o texto já mascarado (com `\f` entre páginas, para pegar CPF cortado na virada); se achar CPF válido ou e-mail, o documento vira `falha` e **nada é indexado**.
- **Idempotência**: `UNIQUE(fonte,id_externo)`; mesmo hash e `VersaoPipeline` → "inalterado". Hash novo → trechos e vetores são **substituídos** na mesma transação. Falha de **rede** no download não apaga o que já está indexado.
- **Logs**: só contagens e identificadores; nunca texto de documento ou valor casado.
- Texto enviado ao provedor de embeddings é o já mascarado (+ rótulo `[Contrato X · seção · p. N]`, que não faz parte da citação). `EMBEDDING_URL` exige `https` (exceto localhost).

## Chunking (`internal/rag/chunk.go`)

Alvo 400 / máx. 700 / mín. 80 tokens estimados; sobreposição ≈50 só quando um parágrafo grande é dividido; divide por
cabeçalho (`CLÁUSULA`, `Art.`, `1.1 TÍTULO`) → parágrafo → sentença (respeitando `Art.`, `nº`, numeração) → palavras
(mantendo `R$`, `nº`, `Art.`… junto da palavra seguinte). Trechos pequenos fundem-se ao vizinho. Cada trecho guarda
`pagina_ini/fim` e `secao`. Testes cobrem limites, valores monetários, conteúdo não perdido e determinismo.

## Busca (`internal/rag/busca.go`, `internal/store/rag.go`)

Duas pernas (40 candidatos cada): vetorial (cosseno, HNSW) e texto (`websearch_to_tsquery('rag_pt')`, sem acento),
fundidas por **RRF** (k=60). Filtros: `contrato`, `tipo`, `ano`, `fornecedor` (**só CNPJ**). **Com filtro, a perna
vetorial usa varredura exata** (o HNSW filtra depois e poderia devolver menos resultados); um teste confirma que exato e
aproximado concordam. A perna de texto tenta primeiro "todos os termos" (E); se não achar nada, tenta "qualquer termo" (OU, ranqueado por `ts_rank_cd`), mas só se a pergunta é do assunto (há vizinho vetorial acima do limiar) — sem isso, uma pergunta natural longa nunca casava e o texto não contribuía (recall 0 na primeira medição com bge-m3). Sem resultado → `encontrado:false` + "Não encontrei essa informação nos documentos disponíveis. Só consigo responder sobre licitações e contratos da Prefeitura de Juiz de Fora.".
`RAG_MIN_SIMILARIDADE` (0–1) descarta vizinhos fracos. **Provisório: 0,5 no compose.** Medição (14/12, bge-m3 real, 22 contratos, consulta = objeto do contrato; `cmd/avaliar-busca`): vetorial recall@1/3/8 = 0,41/0,59/0,68 (MRR 0,54); texto 0,32/0,36/0,36 (MRR 0,37); **híbrida 0,36/0,55/0,77 (MRR 0,50)** — a híbrida acha mais no top-8, mas ordena pior no topo (candidato a calibrar o peso das pernas no E5). Similaridade top-1: positivos mín. 0,62; negativos (15 perguntas fora do domínio) máx. 0,52. Mas perguntas **curtas reais** ficaram em 0,54–0,65, e "preço do bitcoin" passou do 0,5: **o limiar sozinho não garante a recusa**; a garantia final é a validação de citação do assistente (E6). Amostra pequena, índice parcial (só ~26 contratos com vetor real) e consulta auto-supervisionada: não substitui o conjunto ouro. **Com o modelo `fake` use 0.** No código o padrão continua 0 (desligado).

### API

`GET /api/v1/busca?q=...&contrato=&tipo=&ano=&fornecedor=&limite=` (só existe se `EMBEDDING_PROVIDER` estiver definido).
Resposta: `encontrado`, `aviso`, e `itens[]` com `trecho_id`, `documento`, `tipo_documento`, `pagina_ini/fim`, `secao`,
`texto`, `url_fonte` (link oficial do PNCP), `score`, posições nas pernas e `similaridade_vetorial`. Limites: `q` ≤ 300
caracteres, `limite` ≤ 20, rate limit por IP (30/min, rajada 10; `X-Forwarded-For` **não** é confiado). A pergunta também
passa pelo mascaramento antes de ir ao provedor, e o texto devolvido é mascarado de novo na saída.

## Como rodar

```bash
cp .env.example .env   # defina POSTGRES_PASSWORD e as variáveis EMBEDDING_*
# modelo local (exemplo): ollama pull bge-m3 ; EMBEDDING_URL=http://host.docker.internal:11434/v1 EMBEDDING_MODEL=bge-m3
docker compose up -d db
docker compose run --rm coletor -de 2024          # contratos (Fase 1)
docker compose run --rm ingestor -ano 2024 -limite 50
docker compose up -d api
curl 'http://127.0.0.1:8080/api/v1/busca?q=prazo+de+vigencia'
```

## Segurança (resumo)

Download só no host configurado (a `url` devolvida pelo PNCP é **ignorada**; redirecionamento só no mesmo host; limite de
tamanho; confere `%PDF-`). `pdftotext` roda sem shell, sem ambiente, com PDF por stdin, tempo e saída limitados — **não é
um sandbox**: para endurecer, rodar o ingestor em contêiner sem rede além do PNCP. Consultas são parametrizadas; a
entrada do usuário nunca vira SQL. Conteúdo de documento é entregue como dado JSON com `aviso`; a defesa de injeção de
prompt completa (prompt, validação de citação) pertence ao assistente (E6).

## O que NÃO foi verificado (honestidade)

- (Validado em 14/12 no PNCP real, 4 contratos: listagem e download conferem com o código; campos reais: uri, anoCompra, cnpj, dataPublicacaoPncp, sequencialCompra, sequencialDocumento, tipoDocumentoNome, titulo, url; sem `ativo`.) **Os endpoints de arquivos do PNCP** (`/pncp-api/v1/orgaos/{cnpj}/contratos/{ano}/{seq}/arquivos[/{n}]`) seguem o manual
  do PNCP, mas só a listagem de *compras* foi confirmada na documentação; a de *contratos* e o download dependem de teste real.
- Qualidade de **embedding real** (só o fake determinístico foi usado nos testes) e limiares de recusa.
- Mascaramento de **telefone/RG** é heurístico (por rótulo/formato); endereço e nomes de pessoas físicas não são tratados.
- OCR, tabelas como unidade e proporção de PDFs sem texto.
- Desempenho do HNSW em volume (testes usam poucas linhas).

## Conjunto ouro e validação de citação (E5/E6, parte determinística)

- `eval/rag/gold.json`: conjunto **sintético e congelado** (4 contratos inventados, 13 perguntas respondíveis com âncora de texto, 8 sem resposta, 1 documento com instrução maliciosa). Roda em CI sem rede, com o fake: exige só **recuperação** (recall@8 ≥ 0,85; hoje 1,00, recall@1 0,85, MRR 0,91). Com o fake a **recusa não é exigida** porque ele não separa assunto de fora do assunto (medido: limiar que recusa o fora-do-assunto também recusa perguntas legítimas). Para exigir a recusa, rode o mesmo teste com modelo real num banco descartável: `EMBEDDING_PROVIDER=openai EMBEDDING_URL=... EMBEDDING_MODEL=... TEST_DATABASE_URL=... go test -run Ouro -v ./internal/rag` (modo estrito: recusa correta ≥ 0,85 e recusa indevida ≤ 0,15, limiar 0,5). **Esse modo estrito ainda não foi executado.** O ouro REAL (feito à mão sobre documentos indexados) continua pendente: exige um humano escolher perguntas e âncoras.
- `internal/rag/citacao.go`: `ValidarResposta` aplica, no servidor, as regras do §5: recusa não traz afirmações; toda afirmação tem citação; toda citação existe entre os trechos enviados; todo número/valor aparece literalmente num trecho citado; sem CPF/e-mail; sem termos de acusação. `ResolverCitacoes` monta documento, página, seção, trecho e link a partir do banco (o modelo só devolve `[T123]`). O assistente (prompt + chamada ao LLM) ainda **não existe**; este módulo é a rede de segurança que ele vai usar.

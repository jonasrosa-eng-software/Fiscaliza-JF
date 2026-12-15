package store

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// DocumentoRAG é o registro de um arquivo do PNCP no índice.
type DocumentoRAG struct {
	ID           int64
	Numero       string // numero_controle_pncp do contrato
	Tipo         string
	Fonte        string
	IDExterno    string
	URLFonte     string
	Titulo       string
	Hash         string
	Versao       int
	NumPaginas   int
	Status       string // pendente, indexado, falha, sem_texto
	Erro         string // mensagem genérica; nunca texto do documento
	PIIMascarada int
}

// TrechoGravar é um trecho (texto JÁ MASCARADO) com seu vetor.
type TrechoGravar struct {
	Ordem, PaginaIni, PaginaFim, NTokens int
	Secao, Tipo, Texto, TextoHash        string
	Vetor                                []float32
}

// DocumentoRAGPorExterno devolve ErrNaoEncontrado se o documento ainda não existe.
func (s *Store) DocumentoRAGPorExterno(ctx context.Context, fonte, idExterno string) (*DocumentoRAG, error) {
	var d DocumentoRAG
	var np *int
	err := s.pool.QueryRow(ctx, `SELECT id, numero_controle_pncp, tipo, fonte, id_externo, url_fonte, titulo,
		hash_conteudo, versao_pipeline, num_paginas, status, erro, pii_mascarada
		FROM rag_documentos WHERE fonte=$1 AND id_externo=$2`, fonte, idExterno).
		Scan(&d.ID, &d.Numero, &d.Tipo, &d.Fonte, &d.IDExterno, &d.URLFonte, &d.Titulo, &d.Hash, &d.Versao, &np, &d.Status, &d.Erro, &d.PIIMascarada)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNaoEncontrado
	}
	if np != nil {
		d.NumPaginas = *np
	}
	return &d, err
}

const sqlUpsertDoc = `INSERT INTO rag_documentos (numero_controle_pncp, tipo, fonte, id_externo, url_fonte, titulo,
		hash_conteudo, versao_pipeline, num_paginas, status, erro, pii_mascarada, indexado_em)
	VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12, CASE WHEN $10='indexado' THEN now() END)
	ON CONFLICT (fonte, id_externo) DO UPDATE SET
		numero_controle_pncp=EXCLUDED.numero_controle_pncp, tipo=EXCLUDED.tipo, url_fonte=EXCLUDED.url_fonte,
		titulo=EXCLUDED.titulo, hash_conteudo=EXCLUDED.hash_conteudo, versao_pipeline=EXCLUDED.versao_pipeline,
		num_paginas=EXCLUDED.num_paginas, status=EXCLUDED.status, erro=EXCLUDED.erro,
		pii_mascarada=EXCLUDED.pii_mascarada, indexado_em=EXCLUDED.indexado_em, atualizado_em=now()
	RETURNING id`

// SalvarDocumentoRAG grava o documento com status falha/sem_texto/pendente e REMOVE seus
// trechos antigos (um documento que falhou não pode continuar buscável).
func (s *Store) SalvarDocumentoRAG(ctx context.Context, d DocumentoRAG) error {
	if d.Status == "indexado" {
		return errors.New("use SalvarDocumentoIndexado para status indexado")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	id, err := upsertDoc(ctx, tx, d)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "DELETE FROM rag_trechos WHERE documento_id=$1", id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func upsertDoc(ctx context.Context, tx pgx.Tx, d DocumentoRAG) (int64, error) {
	var id int64
	err := tx.QueryRow(ctx, sqlUpsertDoc, d.Numero, d.Tipo, d.Fonte, d.IDExterno, d.URLFonte, d.Titulo, d.Hash,
		d.Versao, d.NumPaginas, d.Status, d.Erro, d.PIIMascarada).Scan(&id)
	return id, err
}

// SalvarDocumentoIndexado substitui, em UMA transação, os trechos e vetores do documento e
// só então o marca como indexado. Se qualquer passo falhar, nada muda.
func (s *Store) SalvarDocumentoIndexado(ctx context.Context, d DocumentoRAG, modelo string, ts []TrechoGravar) error {
	d.Status, d.Erro = "indexado", ""
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	id, err := upsertDoc(ctx, tx, d)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "DELETE FROM rag_trechos WHERE documento_id=$1", id); err != nil {
		return err
	}
	for _, t := range ts {
		var tid int64
		err := tx.QueryRow(ctx, `INSERT INTO rag_trechos (documento_id, numero_controle_pncp, ordem, pagina_ini, pagina_fim,
			secao, tipo_trecho, texto, texto_hash, n_tokens) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) RETURNING id`,
			id, d.Numero, t.Ordem, t.PaginaIni, t.PaginaFim, t.Secao, t.Tipo, t.Texto, t.TextoHash, t.NTokens).Scan(&tid)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO rag_embeddings (trecho_id, modelo, embedding) VALUES ($1,$2,$3::vector)",
			tid, modelo, LiteralVetor(t.Vetor)); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// LiteralVetor formata um vetor no literal do pgvector ("[0.1,0.2]").
func LiteralVetor(v []float32) string {
	var b strings.Builder
	b.WriteByte('[')
	for i, x := range v {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.FormatFloat(float64(x), 'g', -1, 32))
	}
	b.WriteByte(']')
	return b.String()
}

// ContratoParaIngestao é o mínimo que a ingestão precisa de um contrato.
type ContratoParaIngestao struct {
	Numero     string
	OrgaoCNPJ  string
	Ano        int
	Sequencial int
	Rotulo     string // ex.: "Contrato 45/2024"
}

// ContratosParaIngestao lista contratos (ano 0 = todos), do mais recente ao mais antigo.
func (s *Store) ContratosParaIngestao(ctx context.Context, ano, limite int) ([]ContratoParaIngestao, error) {
	rows, err := s.pool.Query(ctx, `SELECT numero_controle_pncp, orgao_cnpj, ano_contrato, sequencial_contrato,
		COALESCE(NULLIF(numero_contrato,''), sequencial_contrato::text)
		FROM contratos WHERE ($1=0 OR ano_contrato=$1)
		ORDER BY ano_contrato DESC, sequencial_contrato DESC LIMIT $2`, ano, limite)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ContratoParaIngestao
	for rows.Next() {
		var c ContratoParaIngestao
		var num string
		if err := rows.Scan(&c.Numero, &c.OrgaoCNPJ, &c.Ano, &c.Sequencial, &num); err != nil {
			return nil, err
		}
		c.Rotulo = fmt.Sprintf("Contrato %s/%d", num, c.Ano)
		out = append(out, c)
	}
	return out, rows.Err()
}

// ---- Busca ----

// FiltrosBusca restringe as duas pernas da busca. Campos vazios não filtram.
type FiltrosBusca struct {
	Contrato   string // numero_controle_pncp
	Tipo       string // tipo do documento
	Ano        int    // ano_contrato
	Fornecedor string // fornecedor_ni (CNPJ)
}

func (f FiltrosBusca) vazio() bool { return f == FiltrosBusca{} }

// clausula acrescenta as condições a partir do parâmetro de posição n (próximo livre).
func (f FiltrosBusca) clausula(n int) (string, []any) {
	var cs []string
	var args []any
	add := func(sql string, v any) {
		args = append(args, v)
		cs = append(cs, fmt.Sprintf(sql, n+len(args)-1))
	}
	if f.Contrato != "" {
		add("t.numero_controle_pncp = $%d", f.Contrato)
	}
	if f.Tipo != "" {
		add("d.tipo = $%d", f.Tipo)
	}
	if f.Ano != 0 {
		add("c.ano_contrato = $%d", f.Ano)
	}
	if f.Fornecedor != "" {
		add("c.fornecedor_ni = $%d", f.Fornecedor)
	}
	if len(cs) == 0 {
		return "", nil
	}
	return " AND " + strings.Join(cs, " AND "), args
}

const juncoes = ` JOIN rag_documentos d ON d.id = t.documento_id AND d.status = 'indexado'
	JOIN contratos c ON c.numero_controle_pncp = t.numero_controle_pncp`

// Candidato é um trecho achado por uma das pernas, com a nota bruta da perna.
type Candidato struct {
	TrechoID int64
	Nota     float64 // vetorial: similaridade de cosseno (1 = idêntico); texto: ts_rank_cd
}

// BuscarVetorial devolve os n trechos mais próximos do vetor, só do modelo informado.
// Sem filtros usa o índice HNSW (aproximado); COM filtros força varredura exata (o HNSW
// filtraria depois de buscar e poderia devolver menos que n resultados).
func (s *Store) BuscarVetorial(ctx context.Context, vetor []float32, modelo string, f FiltrosBusca, n int) ([]Candidato, error) {
	cl, extra := f.clausula(4)
	ordem := "e.embedding <=> $1::vector"
	if !f.vazio() {
		ordem = "(e.embedding <=> $1::vector) + 0" // impede o uso do índice aproximado
	}
	q := `SELECT t.id, 1 - (e.embedding <=> $1::vector) FROM rag_embeddings e
		JOIN rag_trechos t ON t.id = e.trecho_id` + juncoes + `
		WHERE e.modelo = $2` + cl + ` ORDER BY ` + ordem + `, t.id LIMIT $3`
	args := append([]any{LiteralVetor(vetor), modelo, n}, extra...)
	return s.candidatos(ctx, q, args)
}

// BuscarTexto usa websearch_to_tsquery (sintaxe tolerante; entrada do usuário nunca vira SQL).
// Com qualquer=false todos os termos precisam aparecer (E); com qualquer=true basta um (OU),
// e o ts_rank_cd ordena por quantos termos casam — útil para perguntas em linguagem natural,
// em que um único termo ausente derrubaria o resultado inteiro.
func (s *Store) BuscarTexto(ctx context.Context, consulta string, f FiltrosBusca, n int, qualquer bool) ([]Candidato, error) {
	cl, extra := f.clausula(3)
	tsq := "websearch_to_tsquery('rag_pt', $1)"
	if qualquer {
		// o texto de um tsquery já vem normalizado (lexemas entre aspas); trocar ' & ' por ' | ' é seguro
		tsq = "replace(websearch_to_tsquery('rag_pt', $1)::text, ' & ', ' | ')::tsquery"
	}
	q := `SELECT t.id, ts_rank_cd(t.tsv, q.q)::float8 FROM rag_trechos t` + juncoes + `,
		(SELECT ` + tsq + `) q(q)
		WHERE t.tsv @@ q.q` + cl + ` ORDER BY 2 DESC, t.id LIMIT $2`
	args := append([]any{consulta, n}, extra...)
	return s.candidatos(ctx, q, args)
}

func (s *Store) candidatos(ctx context.Context, q string, args []any) ([]Candidato, error) {
	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Candidato
	for rows.Next() {
		var c Candidato
		if err := rows.Scan(&c.TrechoID, &c.Nota); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// TrechoCitavel traz tudo o que a citação precisa: documento, página, seção, texto e link.
type TrechoCitavel struct {
	TrechoID   int64     `json:"trecho_id"`
	Contrato   string    `json:"numero_controle_pncp"`
	Documento  string    `json:"documento"`
	Tipo       string    `json:"tipo_documento"`
	PaginaIni  int       `json:"pagina_ini"`
	PaginaFim  int       `json:"pagina_fim"`
	Secao      string    `json:"secao"`
	Texto      string    `json:"texto"`
	URLFonte   string    `json:"url_fonte"`
	IndexadoEm time.Time `json:"indexado_em"`
}

// TrechosPorID devolve os trechos pedidos (ordem não garantida).
func (s *Store) TrechosPorID(ctx context.Context, ids []int64) (map[int64]TrechoCitavel, error) {
	rows, err := s.pool.Query(ctx, `SELECT t.id, t.numero_controle_pncp, d.titulo, d.tipo, COALESCE(t.pagina_ini,0),
		COALESCE(t.pagina_fim,0), t.secao, t.texto, d.url_fonte, COALESCE(d.indexado_em, d.atualizado_em)
		FROM rag_trechos t JOIN rag_documentos d ON d.id = t.documento_id WHERE t.id = ANY($1)`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]TrechoCitavel{}
	for rows.Next() {
		var t TrechoCitavel
		if err := rows.Scan(&t.TrechoID, &t.Contrato, &t.Documento, &t.Tipo, &t.PaginaIni, &t.PaginaFim, &t.Secao, &t.Texto, &t.URLFonte, &t.IndexadoEm); err != nil {
			return nil, err
		}
		out[t.TrechoID] = t
	}
	return out, rows.Err()
}

// ContratoComObjeto é usado só na avaliação da busca.
type ContratoComObjeto struct{ Numero, Objeto string }

// ObjetosIndexados devolve até n contratos com documento indexado, em ordem determinística
// (por hash do número), para avaliação reprodutível.
func (s *Store) ObjetosIndexados(ctx context.Context, modelo string, n int) ([]ContratoComObjeto, error) {
	rows, err := s.pool.Query(ctx, `SELECT c.numero_controle_pncp, c.objeto FROM contratos c
		WHERE length(c.objeto) >= 30 AND EXISTS (SELECT 1 FROM rag_documentos d
			JOIN rag_trechos t ON t.documento_id = d.id JOIN rag_embeddings e ON e.trecho_id = t.id AND e.modelo = $2
			WHERE d.numero_controle_pncp = c.numero_controle_pncp AND d.status='indexado')
		ORDER BY md5(c.numero_controle_pncp) LIMIT $1`, n, modelo)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ContratoComObjeto
	for rows.Next() {
		var c ContratoComObjeto
		if err := rows.Scan(&c.Numero, &c.Objeto); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

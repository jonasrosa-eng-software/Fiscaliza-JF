package rag

import (
	"context"
	"errors"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/jonasrosa-eng-software/fiscaliza-jf/internal/lgpd"
	"github.com/jonasrosa-eng-software/fiscaliza-jf/internal/store"
)

// RepoBusca é o que a busca precisa da persistência.
type RepoBusca interface {
	BuscarVetorial(ctx context.Context, vetor []float32, modelo string, f store.FiltrosBusca, n int) ([]store.Candidato, error)
	BuscarTexto(ctx context.Context, consulta string, f store.FiltrosBusca, n int, qualquer bool) ([]store.Candidato, error)
	TrechosPorID(ctx context.Context, ids []int64) (map[int64]store.TrechoCitavel, error)
}

const (
	// ConsultaMaxRunas limita a pergunta (custo de embedding e abuso).
	ConsultaMaxRunas = 300
	// K do RRF (valor clássico da literatura; calibrar na avaliação, E5).
	rrfK = 60
	// Candidatos por perna.
	candidatosPorPerna = 40
	LimitePadrao       = 8
	LimiteMaximo       = 20

	MensagemNaoEncontrado = "Não encontrei essa informação nos documentos disponíveis. Só consigo responder sobre licitações e contratos da Prefeitura de Juiz de Fora."
	AvisoBusca            = "Trechos de documentos oficiais do PNCP, exibidos como dados. Não são conclusões nem acusações; confira sempre na fonte indicada."
)

var ErrConsultaInvalida = errors.New("consulta inválida")

// Consulta é a entrada da busca híbrida.
type Consulta struct {
	Texto   string
	Filtros store.FiltrosBusca
	Limite  int
}

// Item é um trecho achado, pronto para citar.
type Item struct {
	store.TrechoCitavel
	Score        float64  `json:"score"`
	Similaridade *float64 `json:"similaridade_vetorial,omitempty"`
	PosVetorial  int      `json:"posicao_vetorial,omitempty"` // 1 = melhor; 0 = não veio da busca vetorial
	PosTexto     int      `json:"posicao_texto,omitempty"`
}

// Resposta: Encontrado=false (sem itens) é o aviso explícito de "não encontrei".
type Resposta struct {
	Encontrado bool   `json:"encontrado"`
	Mensagem   string `json:"mensagem,omitempty"`
	Aviso      string `json:"aviso"`
	Itens      []Item `json:"itens"`
}

// Buscador faz a busca híbrida: vetorial + texto, fundidas por RRF.
type Buscador struct {
	Repo RepoBusca
	Emb  Embedder
	// MinSimilaridade descarta, na perna vetorial, trechos abaixo do limiar. 0 = desligado.
	// Ainda NÃO calibrado (depende do modelo real e do conjunto ouro, etapa E5).
	MinSimilaridade float64
}

func (b *Buscador) Buscar(ctx context.Context, c Consulta) (*Resposta, error) {
	q := strings.TrimSpace(c.Texto)
	if q == "" || utf8.RuneCountInString(q) > ConsultaMaxRunas || !utf8.ValidString(q) {
		return nil, ErrConsultaInvalida
	}
	if c.Limite <= 0 {
		c.Limite = LimitePadrao
	}
	c.Limite = min(c.Limite, LimiteMaximo)

	// Defesa em profundidade: a pergunta também é mascarada antes de sair para o provedor
	// de embeddings (ninguém deve colar CPF na busca).
	qm, _ := lgpd.MascararDocumento(q)
	vs, err := b.Emb.Embed(ctx, []string{qm})
	if err != nil {
		return nil, err
	}
	if len(vs) != 1 || len(vs[0]) != Dim {
		return nil, errors.New("embedding da consulta inválido")
	}
	vet, err := b.Repo.BuscarVetorial(ctx, vs[0], b.Emb.Modelo(), c.Filtros, candidatosPorPerna)
	if err != nil {
		return nil, err
	}
	if b.MinSimilaridade > 0 {
		vet = filtrarPorSimilaridade(vet, b.MinSimilaridade)
	}
	txt, err := b.Repo.BuscarTexto(ctx, qm, c.Filtros, candidatosPorPerna, false)
	if err != nil {
		return nil, err
	}
	// Pergunta em linguagem natural quase nunca tem TODOS os termos num trecho: se a busca
	// exata (E) não achou nada, tenta "qualquer termo" — mas só se a pergunta é do assunto
	// (algum vizinho vetorial passou no limiar); fora do assunto, a recusa vale.
	if len(txt) == 0 && (b.MinSimilaridade == 0 || len(vet) > 0) {
		if txt, err = b.Repo.BuscarTexto(ctx, qm, c.Filtros, candidatosPorPerna, true); err != nil {
			return nil, err
		}
	}
	fund := Fundir(vet, txt)
	if len(fund) > c.Limite {
		fund = fund[:c.Limite]
	}
	resp := &Resposta{Aviso: AvisoBusca, Itens: []Item{}}
	if len(fund) == 0 {
		resp.Mensagem = MensagemNaoEncontrado
		return resp, nil
	}
	ids := make([]int64, len(fund))
	for i, f := range fund {
		ids[i] = f.TrechoID
	}
	det, err := b.Repo.TrechosPorID(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, f := range fund {
		t, ok := det[f.TrechoID]
		if !ok {
			continue
		}
		// Gate de saída: mesmo já mascarado na ingestão, nunca devolve dado pessoal.
		t.Texto, _ = lgpd.MascararDocumento(t.Texto)
		it := Item{TrechoCitavel: t, Score: f.Score, PosVetorial: f.PosVetorial, PosTexto: f.PosTexto}
		if f.PosVetorial > 0 {
			s := f.Similaridade
			it.Similaridade = &s
		}
		resp.Itens = append(resp.Itens, it)
	}
	resp.Encontrado = len(resp.Itens) > 0
	if !resp.Encontrado {
		resp.Mensagem = MensagemNaoEncontrado
	}
	return resp, nil
}

func filtrarPorSimilaridade(cs []store.Candidato, min float64) []store.Candidato {
	out := cs[:0:0]
	for _, c := range cs {
		if c.Nota >= min {
			out = append(out, c)
		}
	}
	return out
}

// Fundido é o resultado da fusão RRF.
type Fundido struct {
	TrechoID     int64
	Score        float64
	Similaridade float64
	PosVetorial  int
	PosTexto     int
}

// Fundir aplica Reciprocal Rank Fusion: score = Σ 1/(rrfK + posição). Empates por id.
// As listas já vêm ordenadas da melhor para a pior.
func Fundir(vetorial, texto []store.Candidato) []Fundido {
	m := map[int64]*Fundido{}
	get := func(id int64) *Fundido {
		if f, ok := m[id]; ok {
			return f
		}
		f := &Fundido{TrechoID: id}
		m[id] = f
		return f
	}
	for i, c := range vetorial {
		f := get(c.TrechoID)
		f.Score += 1.0 / float64(rrfK+i+1)
		f.PosVetorial, f.Similaridade = i+1, c.Nota
	}
	for i, c := range texto {
		f := get(c.TrechoID)
		f.Score += 1.0 / float64(rrfK+i+1)
		f.PosTexto = i + 1
	}
	out := make([]Fundido, 0, len(m))
	for _, f := range m {
		out = append(out, *f)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return out[i].TrechoID < out[j].TrechoID
	})
	return out
}

package rag

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/jonasrosa-eng-software/fiscaliza-jf/internal/lgpd"
	"github.com/jonasrosa-eng-software/fiscaliza-jf/internal/store"
)

// Validação PÓS-GERAÇÃO do assistente (docs/rag-design.md §5). É determinística e roda no
// servidor: o modelo de linguagem só propõe; nada sai sem passar por aqui. O assistente
// em si (prompt + chamada ao LLM) vem em etapa posterior; este módulo já é testável.

// Afirmacao é uma frase factual da resposta e os trechos que a sustentam.
type Afirmacao struct {
	Texto    string
	Citacoes []int64 // ids de rag_trechos, de marcadores [T123]
}

// RespostaAssistente é a saída estruturada esperada do modelo.
type RespostaAssistente struct {
	Encontrado bool
	Afirmacoes []Afirmacao
}

// Violacao descreve uma regra quebrada (sem copiar texto do documento).
type Violacao struct{ Regra, Detalhe string }

func (v Violacao) String() string { return v.Regra + ": " + v.Detalhe }

var (
	reCitacao = regexp.MustCompile(`\[T(\d{1,18})\]`)
	// números e valores: R$ 1.234,56 | 12,5% | 2024 | 45/2024 | 30 (dias)
	reNumero = regexp.MustCompile(`\d[\d.,/]*\d|\d`)
	// termos que NÃO podem aparecer na saída: o sistema aponta indícios, nunca acusa.
	termosProibidos = []string{"fraude", "fraudulent", "desvio", "corrup", "irregularidade", "ilegal", "ilícit", "criminos",
		"crime", "superfatur", "propina", "suborno", "lavagem", "culpado", "ladr"}
)

// ExtrairAfirmacoes divide um texto com marcadores [T123] em afirmações: cada frase
// (terminada em . ! ? ou fim) com suas citações. Frases sem marcador ficam com Citacoes vazio
// — e serão reprovadas por ValidarResposta.
func ExtrairAfirmacoes(texto string) []Afirmacao {
	var out []Afirmacao
	for _, f := range sentencas(strings.TrimSpace(texto)) {
		var ids []int64
		for _, m := range reCitacao.FindAllStringSubmatch(f, -1) {
			if id, err := strconv.ParseInt(m[1], 10, 64); err == nil {
				ids = append(ids, id)
			}
		}
		limpo := strings.TrimSpace(reCitacao.ReplaceAllString(f, ""))
		if limpo != "" {
			out = append(out, Afirmacao{Texto: limpo, Citacoes: ids})
		}
	}
	return out
}

// ValidarResposta confere a resposta contra os trechos que foram ENVIADOS ao modelo
// (id → texto). Devolve todas as violações; lista vazia = aprovada.
//
//  1. recusa (Encontrado=false) não pode trazer afirmações;
//  2. resposta com Encontrado=true precisa de ao menos uma afirmação;
//  3. toda afirmação tem ao menos uma citação;
//  4. toda citação existe entre os trechos enviados (o modelo não inventa id);
//  5. todo número/valor da afirmação aparece LITERALMENTE em algum trecho citado por ela;
//  6. nenhum dado pessoal (CPF/e-mail) na resposta;
//  7. nenhum termo de acusação.
func ValidarResposta(r RespostaAssistente, enviados map[int64]string) []Violacao {
	var vs []Violacao
	if !r.Encontrado {
		if len(r.Afirmacoes) > 0 {
			vs = append(vs, Violacao{"recusa_com_afirmacoes", "resposta marcada como não encontrada traz afirmações"})
		}
		return vs
	}
	if len(r.Afirmacoes) == 0 {
		return []Violacao{{"resposta_vazia", "encontrado=true sem nenhuma afirmação"}}
	}
	for i, a := range r.Afirmacoes {
		rot := fmt.Sprintf("afirmação %d", i+1)
		if len(a.Citacoes) == 0 {
			vs = append(vs, Violacao{"sem_citacao", rot})
			continue
		}
		var citados []string
		for _, id := range a.Citacoes {
			t, ok := enviados[id]
			if !ok {
				vs = append(vs, Violacao{"citacao_inexistente", fmt.Sprintf("%s cita T%d, que não foi enviado ao modelo", rot, id)})
				continue
			}
			citados = append(citados, t)
		}
		if len(citados) > 0 {
			junto := strings.Join(citados, "\n")
			for _, n := range reNumero.FindAllString(a.Texto, -1) {
				n = strings.TrimRight(n, ".,")
				if !strings.Contains(junto, n) {
					vs = append(vs, Violacao{"valor_nao_literal", fmt.Sprintf("%s: o número %q não aparece nos trechos citados", rot, n)})
				}
			}
		}
		if lgpd.ContemDadoPessoal(a.Texto) {
			vs = append(vs, Violacao{"dado_pessoal", rot})
		}
		low := strings.ToLower(a.Texto)
		for _, t := range termosProibidos {
			if strings.Contains(low, t) {
				vs = append(vs, Violacao{"termo_proibido", fmt.Sprintf("%s contém termo de acusação (%s*)", rot, t)})
				break
			}
		}
	}
	return vs
}

// CitacaoResolvida é o que o cliente vê: montada pelo SERVIDOR a partir do banco, nunca
// pelo modelo — assim o link não pode ser inventado.
type CitacaoResolvida struct {
	Marcador  string `json:"marcador"`
	Documento string `json:"documento"`
	Pagina    int    `json:"pagina"`
	Secao     string `json:"secao"`
	Trecho    string `json:"trecho"`
	URLFonte  string `json:"url_fonte"`
}

// ResolverCitacoes devolve, na ordem de primeira aparição, a citação de cada id usado.
// Ids desconhecidos são ignorados (ValidarResposta já os teria reprovado).
func ResolverCitacoes(as []Afirmacao, trechos map[int64]store.TrechoCitavel) []CitacaoResolvida {
	vistos := map[int64]bool{}
	var out []CitacaoResolvida
	for _, a := range as {
		for _, id := range a.Citacoes {
			t, ok := trechos[id]
			if !ok || vistos[id] {
				continue
			}
			vistos[id] = true
			out = append(out, CitacaoResolvida{Marcador: fmt.Sprintf("T%d", id), Documento: t.Documento, Pagina: t.PaginaIni,
				Secao: t.Secao, Trecho: t.Texto, URLFonte: t.URLFonte})
		}
	}
	return out
}

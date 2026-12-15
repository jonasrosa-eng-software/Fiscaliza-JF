// Programa avaliar-busca mede a busca do RAG de forma reprodutível e SEM imprimir texto
// de documento: só agregados.
//
// Conjunto de positivos (auto-supervisionado): a consulta é o "objeto" de um contrato e o
// esperado é qualquer trecho de documento desse mesmo contrato. É um teste de sanidade do
// recall (vetor x texto x híbrido), NÃO substitui o conjunto ouro manual (docs/rag-design.md §7).
// Negativos: perguntas fora do domínio, para escolher o limiar de recusa.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/jonasrosa-eng-software/fiscaliza-jf/internal/config"
	"github.com/jonasrosa-eng-software/fiscaliza-jf/internal/rag"
	"github.com/jonasrosa-eng-software/fiscaliza-jf/internal/store"
)

var negativas = []string{
	"receita de bolo de chocolate com cobertura", "resultado do campeonato brasileiro de futebol",
	"como instalar o sistema operacional linux", "previsão do tempo para o fim de semana em Paris",
	"história do império romano", "tratamento de gripe e resfriado em crianças",
	"preço do bitcoin hoje", "preço do bitcoin", "valor do dólar hoje", "cotação do ouro", "letra de música sertaneja", "como plantar tomate em vaso",
	"melhores filmes de ficção científica", "regras do jogo de xadrez", "horário de voos para Lisboa",
}

func main() {
	n := flag.Int("n", 60, "quantidade de contratos positivos")
	flag.Parse()
	if err := run(*n); err != nil {
		fmt.Fprintln(os.Stderr, "falha:", err)
		os.Exit(1)
	}
}

func run(n int) error {
	cfg, err := config.Carregar()
	if err != nil {
		return err
	}
	emb, err := rag.EmbedderDoAmbiente()
	if err != nil {
		return err
	}
	ctx := context.Background()
	st, err := store.Abrir(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer st.Fechar()
	cs, err := st.ObjetosIndexados(ctx, emb.Modelo(), n)
	if err != nil {
		return err
	}
	fmt.Printf("modelo=%s positivos=%d negativos=%d\n", emb.Modelo(), len(cs), len(negativas))

	type metr struct {
		hit1, hit3, hit8 int
		mrr              float64
	}
	var vet, txt, hib metr
	var simPos, simNeg []float64
	registrar := func(m *metr, ids []int64, esperados map[int64]bool) {
		for i, id := range ids {
			if esperados[id] {
				if i < 1 {
					m.hit1++
				}
				if i < 3 {
					m.hit3++
				}
				if i < 8 {
					m.hit8++
				}
				m.mrr += 1 / float64(i+1)
				return
			}
		}
	}
	for _, c := range cs {
		q := strings.TrimSpace(c.Objeto)
		if utf8.RuneCountInString(q) > rag.ConsultaMaxRunas {
			q = string([]rune(q)[:rag.ConsultaMaxRunas])
		}
		v, err := emb.Embed(ctx, []string{q})
		if err != nil {
			return err
		}
		cv, err := st.BuscarVetorial(ctx, v[0], emb.Modelo(), store.FiltrosBusca{}, 40)
		if err != nil {
			return err
		}
		// mesma lógica do Buscador: exato (E) e, se vazio, qualquer termo (OU)
		ct, err := st.BuscarTexto(ctx, q, store.FiltrosBusca{}, 40, false)
		if err == nil && len(ct) == 0 {
			ct, err = st.BuscarTexto(ctx, q, store.FiltrosBusca{}, 40, true)
		}
		if err != nil {
			return err
		}
		fund := rag.Fundir(cv, ct)
		// esperado: trechos do contrato c
		todos := map[int64]bool{}
		for _, x := range append(append([]store.Candidato{}, cv...), ct...) {
			todos[x.TrechoID] = true
		}
		ids := make([]int64, 0, len(todos))
		for id := range todos {
			ids = append(ids, id)
		}
		det, err := st.TrechosPorID(ctx, ids)
		if err != nil {
			return err
		}
		esp := map[int64]bool{}
		for id, t := range det {
			if t.Contrato == c.Numero {
				esp[id] = true
			}
		}
		registrar(&vet, idsDe(cv), esp)
		registrar(&txt, idsDe(ct), esp)
		var fi []int64
		for _, f := range fund {
			fi = append(fi, f.TrechoID)
		}
		registrar(&hib, fi, esp)
		if len(cv) > 0 {
			simPos = append(simPos, cv[0].Nota)
		}
	}
	for _, q := range negativas {
		v, err := emb.Embed(ctx, []string{q})
		if err != nil {
			return err
		}
		cv, err := st.BuscarVetorial(ctx, v[0], emb.Modelo(), store.FiltrosBusca{}, 5)
		if err != nil {
			return err
		}
		if len(cv) > 0 {
			simNeg = append(simNeg, cv[0].Nota)
		}
	}
	tot := float64(len(cs))
	for _, p := range []struct {
		nome string
		m    metr
	}{{"vetorial", vet}, {"texto", txt}, {"hibrida", hib}} {
		fmt.Printf("%-9s recall@1=%.2f recall@3=%.2f recall@8=%.2f MRR=%.3f\n", p.nome,
			float64(p.m.hit1)/tot, float64(p.m.hit3)/tot, float64(p.m.hit8)/tot, p.m.mrr/tot)
	}
	fmt.Println("similaridade top-1 (cosseno) -- positivos:", resumo(simPos))
	fmt.Println("similaridade top-1 (cosseno) -- negativos:", resumo(simNeg))
	return nil
}

func idsDe(cs []store.Candidato) []int64 {
	out := make([]int64, len(cs))
	for i, c := range cs {
		out[i] = c.TrechoID
	}
	return out
}

func resumo(v []float64) string {
	if len(v) == 0 {
		return "sem dados"
	}
	s := append([]float64(nil), v...)
	sort.Float64s(s)
	p := func(q float64) float64 { return s[int(q*float64(len(s)-1))] }
	return fmt.Sprintf("n=%d min=%.3f p10=%.3f p50=%.3f p90=%.3f max=%.3f", len(s), s[0], p(.1), p(.5), p(.9), s[len(s)-1])
}

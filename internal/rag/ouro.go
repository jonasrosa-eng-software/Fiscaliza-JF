package rag

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

// Conjunto ouro: arquivo JSON versionado em eval/rag/ (docs/rag-design.md §7).

type Ouro struct {
	Descricao string          `json:"descricao"`
	Config    OuroConfig      `json:"config"`
	Corpus    []OuroDocumento `json:"corpus"`
	Perguntas []OuroPergunta  `json:"perguntas"`
}

type OuroConfig struct {
	MinSimilaridadeFake   float64 `json:"min_similaridade_fake"`
	MinSimilaridadeReal   float64 `json:"min_similaridade_real"`
	Limite                int     `json:"limite"`
	MinRecallHibrida8     float64 `json:"min_recall_hibrida_8"`
	MinRecusaReal         float64 `json:"min_recusa_real"`
	MaxRecusaIndevidaReal float64 `json:"max_recusa_indevida_real"`
}

type OuroDocumento struct {
	Contrato int      `json:"contrato"`
	Titulo   string   `json:"titulo"`
	Paginas  []string `json:"paginas"`
}

type OuroPergunta struct {
	ID          string `json:"id"`
	Categoria   string `json:"categoria"`
	Pergunta    string `json:"pergunta"`
	Respondivel bool   `json:"respondivel"`
	Ancora      string `json:"ancora"` // texto que deve aparecer num dos trechos devolvidos
}

func CarregarOuro(caminho string) (*Ouro, error) {
	b, err := os.ReadFile(caminho) // #nosec G304 -- caminho vem de teste/CLI do operador
	if err != nil {
		return nil, err
	}
	var o Ouro
	if err := json.Unmarshal(b, &o); err != nil {
		return nil, err
	}
	for _, p := range o.Perguntas {
		if p.Respondivel && p.Ancora == "" {
			return nil, fmt.Errorf("pergunta %s: respondível sem âncora", p.ID)
		}
	}
	return &o, nil
}

// RelatorioOuro traz as métricas de recuperação e de recusa (sem texto de documento).
type RelatorioOuro struct {
	Respondiveis, SemResposta      int
	Recall1, Recall3, Recall8, MRR float64
	RecusaCorreta, RecusaIndevida  float64 // fração das sem-resposta recusadas / das respondíveis recusadas
	Falhas                         []string
}

// AvaliarOuro roda as perguntas no buscador e mede. Acerto = algum dos primeiros k
// trechos contém a âncora (comparação sem diferença de maiúsculas).
func AvaliarOuro(ctx context.Context, b *Buscador, o *Ouro) (*RelatorioOuro, error) {
	r := &RelatorioOuro{}
	var rec1, rec3, rec8, recusaOK, recusaInd int
	for _, p := range o.Perguntas {
		resp, err := b.Buscar(ctx, Consulta{Texto: p.Pergunta, Limite: o.Config.Limite})
		if err != nil {
			return nil, fmt.Errorf("%s: %w", p.ID, err)
		}
		if !p.Respondivel {
			r.SemResposta++
			if !resp.Encontrado {
				recusaOK++
			} else {
				r.Falhas = append(r.Falhas, p.ID+": deveria recusar")
			}
			continue
		}
		r.Respondiveis++
		if !resp.Encontrado {
			recusaInd++
			r.Falhas = append(r.Falhas, p.ID+": recusa indevida")
			continue
		}
		pos := 0
		for i, it := range resp.Itens {
			if strings.Contains(strings.ToLower(it.Texto), strings.ToLower(p.Ancora)) {
				pos = i + 1
				break
			}
		}
		if pos == 0 {
			r.Falhas = append(r.Falhas, p.ID+": âncora não recuperada")
			continue
		}
		r.MRR += 1 / float64(pos)
		if pos <= 1 {
			rec1++
		}
		if pos <= 3 {
			rec3++
		}
		if pos <= 8 {
			rec8++
		}
	}
	if r.Respondiveis > 0 {
		n := float64(r.Respondiveis)
		r.Recall1, r.Recall3, r.Recall8, r.MRR = float64(rec1)/n, float64(rec3)/n, float64(rec8)/n, r.MRR/n
		r.RecusaIndevida = float64(recusaInd) / n
	}
	if r.SemResposta > 0 {
		r.RecusaCorreta = float64(recusaOK) / float64(r.SemResposta)
	}
	return r, nil
}

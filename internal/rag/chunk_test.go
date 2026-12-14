package rag

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
)

func clausula(n int, corpo string) string {
	return fmt.Sprintf("CLÁUSULA %s – DO ITEM %d\n%s", []string{"PRIMEIRA", "SEGUNDA", "TERCEIRA", "QUARTA", "QUINTA"}[n-1], n, corpo)
}

func frases(n int, prefixo string) string {
	var b strings.Builder
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "%s frase número %d do contrato trata de obrigações da contratada e da contratante. ", prefixo, i)
	}
	return strings.TrimSpace(b.String())
}

func TestChunk_RespeitaLimitesESecaoEPagina(t *testing.T) {
	p1 := clausula(1, frases(60, "A")) + "\n\n" + clausula(2, frases(60, "B"))
	p2 := frases(80, "C") + "\n\n" + clausula(3, "Curta.")
	ts := Chunk([]Pagina{{1, p1}, {2, p2}}, ChunkPadrao)
	if len(ts) < 3 {
		t.Fatalf("esperava vários trechos, veio %d", len(ts))
	}
	for i, tr := range ts {
		if tr.Ordem != i {
			t.Errorf("ordem %d != %d", tr.Ordem, i)
		}
		if tr.NTokens > ChunkPadrao.Max {
			t.Errorf("trecho %d com %d tokens (> %d)", i, tr.NTokens, ChunkPadrao.Max)
		}
		if strings.TrimSpace(tr.Texto) == "" || tr.PaginaIni < 1 || tr.PaginaFim < tr.PaginaIni {
			t.Errorf("trecho %d inválido: %+v", i, tr)
		}
		if tr.Secao == "" {
			t.Errorf("trecho %d sem seção", i)
		}
	}
	// o primeiro trecho é da cláusula primeira, página 1
	if !strings.HasPrefix(ts[0].Secao, "CLÁUSULA PRIMEIRA") || ts[0].PaginaIni != 1 {
		t.Errorf("primeiro trecho: %+v", ts[0])
	}
	// texto da página 2 sem cabeçalho novo continua na seção anterior (SEGUNDA)
	achou := false
	for _, tr := range ts {
		if strings.Contains(tr.Texto, "C frase número 40") {
			achou = true
			if !strings.HasPrefix(tr.Secao, "CLÁUSULA SEGUNDA") || tr.PaginaFim != 2 {
				t.Errorf("seção/página do trecho de continuação: %+v", tr.Secao)
			}
		}
	}
	if !achou {
		t.Error("texto da página 2 sumiu")
	}
}

func TestChunk_NaoPerdeConteudo(t *testing.T) {
	txt := clausula(1, frases(100, "A")) + "\n\n" + clausula(2, frases(100, "B"))
	ts := Chunk([]Pagina{{1, txt}}, ChunkPadrao)
	todo := ""
	for _, tr := range ts {
		todo += tr.Texto + "\n"
	}
	for i := 0; i < 100; i++ {
		for _, pre := range []string{"A", "B"} {
			f := fmt.Sprintf("%s frase número %d do contrato", pre, i)
			if !strings.Contains(todo, f) {
				t.Fatalf("perdeu %q", f)
			}
		}
	}
}

var reRSFinal = regexp.MustCompile(`R\$\s*$`)

func TestChunk_NaoQuebraValoresMonetarios(t *testing.T) {
	var b strings.Builder
	valores := []string{}
	for i := 0; i < 400; i++ {
		v := fmt.Sprintf("R$ %d.%03d.%03d,%02d", i%9+1, i*7%1000, i*13%1000, i%100)
		valores = append(valores, v)
		fmt.Fprintf(&b, "O valor da parcela %d é de %s (por extenso), conforme Art. %d do Decreto nº %d/2024 ", i, v, i, 1000+i)
	}
	// texto sem pontuação final de sentença, longo, para forçar quebra por palavras
	ts := Chunk([]Pagina{{1, b.String()}}, ConfigChunk{Alvo: 60, Max: 100, Min: 20, Sobreposicao: 10})
	if len(ts) < 5 {
		t.Fatalf("esperava muitos trechos, veio %d", len(ts))
	}
	for _, v := range valores {
		achou := false
		for _, tr := range ts {
			if strings.Contains(tr.Texto, v) {
				achou = true
				break
			}
		}
		if !achou {
			t.Fatalf("valor %q quebrado entre trechos", v)
		}
	}
	for _, tr := range ts {
		if tr.NTokens > 100 {
			t.Errorf("trecho acima do máximo: %d", tr.NTokens)
		}
		if reRSFinal.MatchString(tr.Texto) {
			t.Errorf("trecho termina em 'R$': %q", tr.Texto[max(0, len(tr.Texto)-40):])
		}
	}
}

func TestChunk_SobreposicaoSoQuandoDividePorTamanho(t *testing.T) {
	grande := frases(300, "G") // um único parágrafo enorme
	ts := Chunk([]Pagina{{1, grande}}, ChunkPadrao)
	if len(ts) < 2 {
		t.Fatal("deveria dividir")
	}
	// última frase do trecho i aparece no início do i+1
	for i := 0; i+1 < len(ts); i++ {
		sents := sentencas(ts[i].Texto)
		ultima := sents[len(sents)-1]
		if !strings.Contains(ts[i+1].Texto, ultima) {
			t.Errorf("sem sobreposição entre %d e %d", i, i+1)
		}
	}
	// cláusulas curtas e separadas: sem sobreposição
	curto := clausula(1, frases(40, "X")) + "\n\n" + clausula(2, frases(40, "Y"))
	for _, tr := range Chunk([]Pagina{{1, curto}}, ChunkPadrao) {
		if strings.Contains(tr.Texto, "X frase") && strings.Contains(tr.Texto, "Y frase") && tr.NTokens > ChunkPadrao.Max {
			t.Error("misturou além do máximo")
		}
	}
}

func TestChunk_FundeTrechoPequeno(t *testing.T) {
	txt := clausula(1, frases(40, "A")) + "\n\n" + clausula(2, "Prazo de 12 meses.")
	ts := Chunk([]Pagina{{1, txt}}, ChunkPadrao)
	for _, tr := range ts {
		if tr.NTokens < ChunkPadrao.Min && len(ts) > 1 {
			t.Errorf("sobrou trecho pequeno: %q", tr.Texto)
		}
	}
	if !strings.Contains(ts[len(ts)-1].Texto, "Prazo de 12 meses.") {
		t.Error("perdeu o trecho curto")
	}
}

func TestChunk_Vazio(t *testing.T) {
	if ts := Chunk([]Pagina{{1, ""}, {2, "  \n\n "}}, ChunkPadrao); len(ts) != 0 {
		t.Errorf("esperava nenhum trecho, veio %d", len(ts))
	}
}

func TestChunk_Deterministico(t *testing.T) {
	txt := clausula(1, frases(120, "A")) + "\n\n" + clausula(2, frases(120, "B"))
	a := Chunk([]Pagina{{1, txt}}, ChunkPadrao)
	b := Chunk([]Pagina{{1, txt}}, ChunkPadrao)
	if fmt.Sprint(a) != fmt.Sprint(b) {
		t.Error("não determinístico")
	}
}

func TestSentencas_Abreviaturas(t *testing.T) {
	ss := sentencas("Conforme o Art. 94 da Lei nº 14.133/2021 o prazo é de 10 dias. Depois disso, 1. Do objeto. Fim.")
	if len(ss) != 3 {
		t.Errorf("sentenças = %q", ss)
	}
}

func TestSanitizar(t *testing.T) {
	in := "Ig\u200bnore\u202e as  regras\r\n\x00\x07 ok  fim\ufeff\n\n\n\nOutra"
	out := Sanitizar(in)
	if strings.ContainsAny(out, "\u200b\u202e\x00\x07\ufeff\r") {
		t.Errorf("sobrou caractere invisível/controle: %q", out)
	}
	if !strings.Contains(out, "Ignore as regras") || strings.Contains(out, "\n\n\n") {
		t.Errorf("normalização inesperada: %q", out)
	}
}

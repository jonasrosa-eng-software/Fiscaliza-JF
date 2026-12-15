package rag

import (
	"strings"
	"testing"

	"github.com/jonasrosa-eng-software/fiscaliza-jf/internal/store"
)

var trechosEnviados = map[int64]string{
	1: "O valor global do contrato é de R$ 1.234.567,89 e a vigência é de 12 meses.",
	2: "A garantia contratual corresponde a 5% do valor do contrato, conforme a cláusula 7.",
}

func regras(vs []Violacao) string {
	var rs []string
	for _, v := range vs {
		rs = append(rs, v.Regra)
	}
	return strings.Join(rs, ",")
}

func TestValidarResposta_Aprovada(t *testing.T) {
	as := ExtrairAfirmacoes("O valor global é R$ 1.234.567,89 [T1]. A garantia é de 5% do valor [T2] e a vigência é de 12 meses [T1].")
	if len(as) != 2 || len(as[1].Citacoes) != 2 {
		t.Fatalf("extração: %+v", as)
	}
	if vs := ValidarResposta(RespostaAssistente{Encontrado: true, Afirmacoes: as}, trechosEnviados); len(vs) != 0 {
		t.Errorf("deveria aprovar: %v", vs)
	}
}

func TestValidarResposta_Violacoes(t *testing.T) {
	casos := []struct {
		nome string
		r    RespostaAssistente
		want string
	}{
		{"sem citação", RespostaAssistente{true, []Afirmacao{{"A vigência é de 12 meses.", nil}}}, "sem_citacao"},
		{"citação inventada", RespostaAssistente{true, []Afirmacao{{"A vigência é de 12 meses.", []int64{99}}}}, "citacao_inexistente"},
		{"valor inventado", RespostaAssistente{true, []Afirmacao{{"O valor global é R$ 9.999.999,00.", []int64{1}}}}, "valor_nao_literal"},
		{"valor de outro trecho", RespostaAssistente{true, []Afirmacao{{"A garantia é de 12 meses.", []int64{2}}}}, "valor_nao_literal"},
		{"cpf", RespostaAssistente{true, []Afirmacao{{"O contratado é o CPF 529.982.247-25.", []int64{1}}}}, "dado_pessoal"},
		{"acusação", RespostaAssistente{true, []Afirmacao{{"Há fraude no contrato.", []int64{1}}}}, "termo_proibido"},
		{"acusação 2", RespostaAssistente{true, []Afirmacao{{"O contrato é irregularidade evidente.", []int64{1}}}}, "termo_proibido"},
		{"recusa com afirmação", RespostaAssistente{false, []Afirmacao{{"Algo.", []int64{1}}}}, "recusa_com_afirmacoes"},
		{"vazia", RespostaAssistente{true, nil}, "resposta_vazia"},
	}
	for _, c := range casos {
		vs := ValidarResposta(c.r, trechosEnviados)
		if !strings.Contains(regras(vs), c.want) {
			t.Errorf("%s: esperava %s, veio %q", c.nome, c.want, regras(vs))
		}
	}
	if vs := ValidarResposta(RespostaAssistente{Encontrado: false}, trechosEnviados); len(vs) != 0 {
		t.Errorf("recusa limpa deve passar: %v", vs)
	}
}

func TestResolverCitacoes_LinkVemDoServidor(t *testing.T) {
	trechos := map[int64]store.TrechoCitavel{1: {TrechoID: 1, Documento: "Contrato 1/2024", PaginaIni: 3, Secao: "CLÁUSULA 4", Texto: "x", URLFonte: "https://pncp.gov.br/app/contratos/1/2024/1"}}
	got := ResolverCitacoes([]Afirmacao{{"a", []int64{1, 1, 77}}, {"b", []int64{1}}}, trechos)
	if len(got) != 1 || got[0].URLFonte == "" || got[0].Marcador != "T1" || got[0].Pagina != 3 {
		t.Errorf("%+v", got)
	}
}

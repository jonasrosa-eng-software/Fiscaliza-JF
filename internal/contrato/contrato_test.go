package contrato

import "testing"

func TestContratacaoDaModalidade(t *testing.T) {
	casos := map[int]string{
		8: ContratacaoDireta, 9: ContratacaoDireta,
		1: ContratacaoLicitacao, 2: ContratacaoLicitacao, 3: ContratacaoLicitacao, 4: ContratacaoLicitacao,
		5: ContratacaoLicitacao, 6: ContratacaoLicitacao, 7: ContratacaoLicitacao, 13: ContratacaoLicitacao,
		0: "", 10: "", 11: "", 12: "", 14: "", -1: "", 99: "",
	}
	for id, want := range casos {
		if got := ContratacaoDaModalidade(id); got != want {
			t.Errorf("modalidade %d: %q, esperado %q", id, got, want)
		}
	}
}

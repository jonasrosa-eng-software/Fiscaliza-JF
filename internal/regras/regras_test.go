package regras

import (
	"strings"
	"testing"
	"time"

	"github.com/jonasrosa-eng-software/fiscaliza-jf/internal/contrato"
)

func f(v float64) *float64 { return &v }
func d(s string) *time.Time {
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		panic(err)
	}
	return &t
}

func base() contrato.Contrato {
	return contrato.Contrato{NumeroControlePNCP: "X-1", URLFonte: "https://pncp.gov.br/app/contratos/1/2024/1"}
}

func codigos(as []Alerta) []string {
	var o []string
	for _, a := range as {
		o = append(o, a.Regra)
	}
	return o
}

func TestAcrescimoValor(t *testing.T) {
	casos := []struct {
		nome     string
		ini, glo *float64
		alerta   bool
	}{
		{"sem acréscimo", f(100), f(100), false},
		{"exatamente 25%", f(100), f(125), false},
		{"25,05% dentro da tolerância", f(100), f(125.05), false},
		{"26%", f(100), f(126), true},
		{"dobrou", f(100), f(200), true},
		{"redução", f(100), f(50), false},
		{"inicial zero", f(0), f(100), false},
		{"inicial ausente", nil, f(100), false},
		{"global ausente", f(100), nil, false},
	}
	for _, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			k := base()
			k.ValorInicial, k.ValorGlobal = c.ini, c.glo
			got := AcrescimoValor.Avalia(k) != nil
			if got != c.alerta {
				t.Errorf("alerta=%v, quer %v", got, c.alerta)
			}
		})
	}
}

func TestPrazoPara(t *testing.T) {
	k := base()
	if dias, _ := PrazoPara(k); dias != 20 {
		t.Errorf("tipo desconhecido deve usar o prazo maior (20), veio %d", dias)
	}
	k.Contratacao = contrato.ContratacaoDireta
	if dias, _ := PrazoPara(k); dias != 10 {
		t.Errorf("contratação direta: 10, veio %d", dias)
	}
	k.Contratacao = contrato.ContratacaoLicitacao
	if dias, _ := PrazoPara(k); dias != 20 {
		t.Errorf("licitação: 20, veio %d", dias)
	}
}

func TestPublicacaoTardia(t *testing.T) {
	k := base()
	// 2024-03-01 + 20 dias úteis = 2024-04-01 (a Sexta-feira Santa, 29/03, não conta).
	k.DataAssinatura, k.DataPublicacaoPNCP = d("2024-03-01"), d("2024-04-01")
	if PublicacaoTardia.Avalia(k) != nil {
		t.Error("20 dias úteis está no prazo de licitação")
	}
	k.DataPublicacaoPNCP = d("2024-04-02") // 21º dia útil
	a := PublicacaoTardia.Avalia(k)
	if a == nil || a.Evidencias["dias_uteis"] != 21 || a.Evidencias["prazo_dias_uteis"] != 20 {
		t.Fatalf("esperava alerta com 21 dias: %+v", a)
	}
	// com 15 dias úteis (tipo
	// desconhecido) não pode haver alerta, mas contratação direta sim.
	k.DataPublicacaoPNCP = d("2024-03-22")
	if PublicacaoTardia.Avalia(k) != nil {
		t.Error("15 dias úteis, tipo desconhecido: sem alerta")
	}
	k.Contratacao = contrato.ContratacaoDireta
	if PublicacaoTardia.Avalia(k) == nil {
		t.Error("15 dias úteis em contratação direta (prazo 10): esperava alerta")
	}
	k.DataAssinatura = nil
	if PublicacaoTardia.Avalia(k) != nil {
		t.Error("sem data de assinatura não há indício")
	}
}

func TestPublicacaoTardiaFeriadosEvitamFalsoPositivo(t *testing.T) {
	// Direta, assinada 2024-02-08 (qui), publicada 2024-02-23 (sex): por seg–sex seriam
	// 11 dias úteis (alerta na v1); sem o Carnaval (12 e 13/02) são 9: no prazo.
	k := base()
	k.Contratacao = contrato.ContratacaoDireta
	k.DataAssinatura, k.DataPublicacaoPNCP = d("2024-02-08"), d("2024-02-23")
	if a := PublicacaoTardia.Avalia(k); a != nil {
		t.Errorf("Carnaval deveria evitar o alerta: %+v", a)
	}
}

func TestVigenciaInconsistente(t *testing.T) {
	k := base()
	k.VigenciaInicio, k.VigenciaFim = d("2024-05-01"), d("2024-04-01")
	if VigenciaInconsistente.Avalia(k) == nil {
		t.Error("esperava alerta")
	}
	k.VigenciaFim = d("2024-05-01")
	if VigenciaInconsistente.Avalia(k) != nil {
		t.Error("datas iguais são válidas")
	}
	k.VigenciaFim = nil
	if VigenciaInconsistente.Avalia(k) != nil {
		t.Error("vigência aberta não é indício")
	}
}

func TestAvaliarPreencheLinkEAviso(t *testing.T) {
	k := base()
	k.ValorInicial, k.ValorGlobal = f(100), f(300)
	k.VigenciaInicio, k.VigenciaFim = d("2024-05-01"), d("2024-04-01")
	as := Avaliar(k)
	if len(as) != 2 {
		t.Fatalf("esperava 2 alertas, veio %v", codigos(as))
	}
	for _, a := range as {
		if a.URLFonte != k.URLFonte || a.Aviso != Aviso || a.NumeroControlePNCP != "X-1" || a.Versao < 1 {
			t.Errorf("alerta incompleto: %+v", a)
		}
	}
}

func TestSemLinkNaoGeraAlerta(t *testing.T) {
	k := base()
	k.URLFonte = ""
	k.ValorInicial, k.ValorGlobal = f(100), f(300)
	if len(Avaliar(k)) != 0 {
		t.Error("alerta sem link para a fonte não pode existir")
	}
}

func TestDeterministico(t *testing.T) {
	k := base()
	k.ValorInicial, k.ValorGlobal = f(100), f(300)
	a, b := Avaliar(k), Avaliar(k)
	if len(a) != len(b) || a[0].Descricao != b[0].Descricao {
		t.Error("regras devem ser determinísticas")
	}
}

// Linguagem: nenhuma regra pode acusar.
func TestLinguagemNaoAcusatoria(t *testing.T) {
	proibidas := []string{"fraude", "fraudulent", "corrup", "desvio", "ilegal", "criminos", "propina", "superfatur"}
	k := base()
	k.ValorInicial, k.ValorGlobal = f(100), f(300)
	k.VigenciaInicio, k.VigenciaFim = d("2024-05-01"), d("2024-04-01")
	k.DataAssinatura, k.DataPublicacaoPNCP = d("2024-03-01"), d("2024-06-01")
	as := Avaliar(k)
	if len(as) != 3 {
		t.Fatalf("esperava 3, veio %v", codigos(as))
	}
	for _, a := range as {
		txt := strings.ToLower(a.Titulo + " " + a.Descricao + " " + a.Aviso)
		for _, p := range proibidas {
			if strings.Contains(txt, p) {
				t.Errorf("%s usa termo acusatório %q", a.Regra, p)
			}
		}
	}
}

// Fronteira do art. 94 com a modalidade gravada: assinatura 2024-03-04 (seg); 10º dia útil
// = 2024-03-18, 11º = 2024-03-19, 20º = 2024-04-02 (Sexta-feira Santa, 29/03, não conta).
func TestPublicacaoTardiaPorModalidade(t *testing.T) {
	casos := []struct {
		nome   string
		modal  int
		pub    string
		alerta bool
	}{
		{"dispensa no 10º dia útil", 8, "2024-03-18", false},
		{"dispensa no 11º dia útil", 8, "2024-03-19", true},
		{"inexigibilidade no 11º dia útil", 9, "2024-03-19", true},
		{"pregão no 11º dia útil", 6, "2024-03-19", false},
		{"pregão no 20º dia útil", 6, "2024-04-02", false},
		{"pregão no 21º dia útil", 6, "2024-04-03", true},
		{"credenciamento (ambíguo) no 11º dia útil usa 20", 12, "2024-03-19", false},
		{"modalidade desconhecida no 11º dia útil usa 20", 0, "2024-03-19", false},
	}
	for _, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			k := base()
			k.DataAssinatura, k.DataPublicacaoPNCP = d("2024-03-04"), d(c.pub)
			k.ModalidadeID, k.ModalidadeNome = c.modal, "x"
			k.Contratacao = contrato.ContratacaoDaModalidade(c.modal)
			a := PublicacaoTardia.Avalia(k)
			if (a != nil) != c.alerta {
				t.Fatalf("alerta=%v, esperado %v: %+v", a != nil, c.alerta, a)
			}
			if a != nil && c.modal > 0 && a.Evidencias["modalidade_id"] != c.modal {
				t.Errorf("evidência deve registrar a modalidade: %+v", a.Evidencias)
			}
		})
	}
}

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

func TestDiasUteis(t *testing.T) {
	casos := []struct {
		de, ate string
		want    int
	}{
		{"2024-03-01", "2024-03-01", 0},
		{"2024-03-01", "2024-03-04", 1}, // sex -> seg
		{"2024-03-01", "2024-03-15", 10},
		{"2024-03-01", "2024-03-16", 10}, // sábado
		{"2024-03-01", "2024-03-18", 11},
		{"2024-03-10", "2024-03-01", 0}, // invertido
	}
	for _, c := range casos {
		if got := DiasUteis(*d(c.de), *d(c.ate)); got != c.want {
			t.Errorf("DiasUteis(%s,%s)=%d, quer %d", c.de, c.ate, got, c.want)
		}
	}
}

func TestPublicacaoTardia(t *testing.T) {
	k := base()
	k.DataAssinatura, k.DataPublicacaoPNCP = d("2024-03-01"), d("2024-03-15")
	if PublicacaoTardia.Avalia(k) != nil {
		t.Error("10 dias úteis está no prazo")
	}
	k.DataPublicacaoPNCP = d("2024-03-18")
	a := PublicacaoTardia.Avalia(k)
	if a == nil || a.Evidencias["dias_uteis_sem_feriado"] != 11 {
		t.Errorf("esperava alerta com 11 dias: %+v", a)
	}
	k.DataAssinatura = nil
	if PublicacaoTardia.Avalia(k) != nil {
		t.Error("sem data de assinatura não há indício")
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

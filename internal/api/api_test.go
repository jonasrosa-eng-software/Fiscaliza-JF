package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/jonasrosa-eng-software/fiscaliza-jf/internal/contrato"
	"github.com/jonasrosa-eng-software/fiscaliza-jf/internal/regras"
	"github.com/jonasrosa-eng-software/fiscaliza-jf/internal/store"
)

type fake struct {
	pingErr, listErr error
	limite, offset   int
	busca            string
}

func (f *fake) Ping(context.Context) error { return f.pingErr }
func (f *fake) ObterContrato(_ context.Context, n string) (*contrato.Contrato, error) {
	if n == "18338178000102-2-000012/2024" {
		return &contrato.Contrato{NumeroControlePNCP: n, FornecedorNI: "***.***.***-**", URLFonte: "https://pncp.gov.br/x"}, nil
	}
	return nil, store.ErrNaoEncontrado
}
func (f *fake) ListarContratos(_ context.Context, b string, l, o int) ([]contrato.Contrato, int, error) {
	f.busca, f.limite, f.offset = b, l, o
	if f.listErr != nil {
		return nil, 0, f.listErr
	}
	return []contrato.Contrato{{NumeroControlePNCP: "a"}}, 1, nil
}
func (f *fake) ListarAlertas(context.Context, string, int, int) ([]store.AlertaSalvo, error) {
	return []store.AlertaSalvo{{Alerta: regras.Alerta{Regra: "R", URLFonte: "https://pncp.gov.br/x", Aviso: regras.Aviso}}}, nil
}

func chamar(t *testing.T, f *fake, metodo, alvo string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	(&Servidor{Dados: f}).Handler().ServeHTTP(w, httptest.NewRequest(metodo, alvo, nil))
	return w
}

func TestSaude(t *testing.T) {
	if w := chamar(t, &fake{}, "GET", "/saude"); w.Code != 200 {
		t.Error(w.Code)
	}
	if w := chamar(t, &fake{pingErr: errors.New("x")}, "GET", "/saude"); w.Code != 503 {
		t.Error(w.Code)
	}
}

func TestListarContratosPaginacao(t *testing.T) {
	f := &fake{}
	w := chamar(t, f, "GET", "/api/v1/contratos?limite=10&offset=20&busca=merenda")
	if w.Code != 200 || f.limite != 10 || f.offset != 20 || f.busca != "merenda" {
		t.Fatalf("%d %+v", w.Code, f)
	}
	chamar(t, f, "GET", "/api/v1/contratos")
	if f.limite != limitePadrao {
		t.Errorf("limite padrão=%d", f.limite)
	}
	for _, q := range []string{"limite=0", "limite=201", "limite=abc", "offset=-1", "busca=" + strings.Repeat("a", 101)} {
		if w := chamar(t, &fake{}, "GET", "/api/v1/contratos?"+q); w.Code != 400 {
			t.Errorf("%s => %d, quer 400", q, w.Code)
		}
	}
}

func TestErroInternoNaoVazaDetalhe(t *testing.T) {
	w := chamar(t, &fake{listErr: errors.New("senha=segredo host=db")}, "GET", "/api/v1/contratos")
	if w.Code != 500 || strings.Contains(w.Body.String(), "segredo") {
		t.Errorf("%d %s", w.Code, w.Body)
	}
}

func TestObterContratoComBarraNoID(t *testing.T) {
	alvo := "/api/v1/contratos/" + url.PathEscape("18338178000102-2-000012/2024")
	w := chamar(t, &fake{}, "GET", alvo)
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	if out["fornecedor_ni"] != "***.***.***-**" || len(out["alertas"].([]any)) != 1 {
		t.Errorf("%v", out)
	}
	if w := chamar(t, &fake{}, "GET", "/api/v1/contratos/nao-existe"); w.Code != 404 {
		t.Errorf("%d", w.Code)
	}
}

func TestAlertasTrazAvisoELink(t *testing.T) {
	w := chamar(t, &fake{}, "GET", "/api/v1/alertas")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Indício que merece verificação") || !strings.Contains(w.Body.String(), "https://pncp.gov.br/x") {
		t.Errorf("%d %s", w.Code, w.Body)
	}
}

func TestSomenteLeituraEHeaders(t *testing.T) {
	for _, m := range []string{"POST", "PUT", "DELETE", "PATCH"} {
		if w := chamar(t, &fake{}, m, "/api/v1/contratos"); w.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s => %d", m, w.Code)
		}
	}
	w := chamar(t, &fake{}, "GET", "/saude")
	if w.Header().Get("X-Content-Type-Options") != "nosniff" || w.Header().Get("Content-Security-Policy") == "" {
		t.Error("faltam cabeçalhos de segurança")
	}
}

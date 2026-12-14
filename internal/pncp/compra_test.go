package pncp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jonasrosa-eng-software/fiscaliza-jf/internal/lgpd"
)

func TestParseControleCompra(t *testing.T) {
	id, ok := ParseControleCompra("18338178000102-1-000123/2024")
	if !ok || id.CNPJ != "18338178000102" || id.Sequencial != 123 || id.Ano != 2024 {
		t.Fatalf("%+v %v", id, ok)
	}
	for _, ruim := range []string{"", "x", "18338178000102-1-/2024", "1833817800010-1-1/2024", "18338178000102-1-0/2024",
		"18338178000102-1-1/24", "18338178000102-1-1/2024; DROP", "../18338178000102-1-1/2024"} {
		if _, ok := ParseControleCompra(ruim); ok {
			t.Errorf("%q não deveria ser aceito", ruim)
		}
	}
}

func TestNormalizarContratoLeCompra(t *testing.T) {
	m := json.RawMessage(`{"numeroControlePNCP":"18338178000102-2-000001/2024","anoContrato":2024,"sequencialContrato":1,
		"numeroControlePncpCompra":"18338178000102-1-000050/2024","orgaoEntidade":{"cnpj":"18338178000102"}}`)
	c, err := Normalizar(m)
	if err != nil || c.CompraNumeroControle != "18338178000102-1-000050/2024" {
		t.Fatalf("%+v %v", c, err)
	}
}

func TestNormalizarCompra(t *testing.T) {
	c, err := NormalizarCompra(json.RawMessage(`{"modalidadeId":8,"modalidadeNome":"Dispensa"}`))
	if err != nil || c.ModalidadeID != 8 || c.ModalidadeNome != "Dispensa" {
		t.Fatalf("%+v %v", c, err)
	}
	for _, ruim := range []string{`{}`, `{"modalidadeId":0}`, `{"modalidadeId":"x"}`, `não`} {
		if _, err := NormalizarCompra(json.RawMessage(ruim)); err == nil {
			t.Errorf("%s deveria falhar", ruim)
		}
	}
}

func TestMascararBrutoCompra(t *testing.T) {
	raw := json.RawMessage(`{"numeroControlePNCP":"18338178000102-1-000050/2024","modalidadeId":8,"valorTotalEstimado":1500.50,
		"usuarioNome":"Fulano de Tal","objetoCompra":"Compra. Contato CPF 529.982.247-25 e 52998224725.",
		"orgaoEntidade":{"cnpj":"18338178000102"}}`)
	m, err := MascararBrutoCompra(raw)
	if err != nil {
		t.Fatal(err)
	}
	s := string(m)
	if lgpd.ContemCPF(s) || strings.Contains(s, "52998224725") || strings.Contains(s, "529.982.247-25") {
		t.Errorf("CPF vazou: %s", s)
	}
	if strings.Contains(s, "usuarioNome") || strings.Contains(s, "Fulano") {
		t.Errorf("nome de pessoa deveria ser removido: %s", s)
	}
	if !strings.Contains(s, "1500.50") || !strings.Contains(s, "18338178000102-1-000050/2024") || !strings.Contains(s, "18338178000102") {
		t.Errorf("dados não pessoais devem ser preservados: %s", s)
	}
	a, _ := MascararBrutoCompra(raw)
	if string(a) != s {
		t.Error("saída deve ser determinística")
	}
	if _, err := MascararBrutoCompra(json.RawMessage(`[1]`)); err == nil {
		t.Error("JSON que não é objeto deve falhar")
	}
}

func TestClienteCompra(t *testing.T) {
	var caminho string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		caminho = r.URL.Path
		_, _ = w.Write([]byte(`{"modalidadeId":9,"modalidadeNome":"Inexigibilidade"}`))
	}))
	defer srv.Close()
	raw, err := clienteTeste(srv.URL).Compra(context.Background(), "18338178000102", 2024, 50)
	if err != nil || caminho != "/orgaos/18338178000102/compras/2024/50" {
		t.Fatalf("caminho=%q err=%v", caminho, err)
	}
	if c, err := NormalizarCompra(raw); err != nil || c.ModalidadeID != 9 {
		t.Fatalf("%+v %v", c, err)
	}
}

func TestClienteCompraNaoEncontrada(t *testing.T) {
	for _, status := range []int{404, 204} {
		var n int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			atomic.AddInt32(&n, 1)
			w.WriteHeader(status)
		}))
		_, err := clienteTeste(srv.URL).Compra(context.Background(), "18338178000102", 2024, 1)
		srv.Close()
		if !errors.Is(err, ErrNaoEncontrado) || n != 1 {
			t.Errorf("status %d: err=%v tentativas=%d (404/204 não se repetem)", status, err, n)
		}
	}
}

func TestClienteCompraRepete429RespeitandoRetryAfter(t *testing.T) {
	var n int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&n, 1) <= 2 {
			w.Header().Set("Retry-After", "30")
			w.WriteHeader(429)
			return
		}
		_, _ = w.Write([]byte(`{"modalidadeId":8}`))
	}))
	defer srv.Close()
	c := clienteTeste(srv.URL)
	var esperas []time.Duration
	c.Espera = func(_ context.Context, d time.Duration) error { esperas = append(esperas, d); return nil }
	if _, err := c.Compra(context.Background(), "18338178000102", 2024, 1); err != nil || n != 3 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	if len(esperas) != 2 || esperas[0] != 30*time.Second || esperas[1] != 30*time.Second {
		t.Errorf("deveria esperar o Retry-After (30s) entre tentativas: %v", esperas)
	}
}

func TestClienteCompraJSONInvalidoEIdInvalido(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("<html>")) }))
	defer srv.Close()
	c := clienteTeste(srv.URL)
	if _, err := c.Compra(context.Background(), "18338178000102", 2024, 1); err == nil {
		t.Error("corpo não-JSON deve falhar")
	}
	if _, err := c.Compra(context.Background(), "../x", 2024, 1); err == nil {
		t.Error("cnpj inválido deve falhar sem chamar a rede")
	}
}

func TestRetryAfter(t *testing.T) {
	for in, want := range map[string]time.Duration{"": 0, "abc": 0, "-3": 0, "5": 5 * time.Second, "9999": 60 * time.Second} {
		if got := retryAfter(in); got != want {
			t.Errorf("%q: %v, esperado %v", in, got, want)
		}
	}
}

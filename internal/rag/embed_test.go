package rag

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func cos(a, b []float32) float64 {
	var s float64
	for i := range a {
		s += float64(a[i]) * float64(b[i])
	}
	return s
}

func TestFake_DeterministicoNormalizadoEProximidade(t *testing.T) {
	vs, _ := Fake{}.Embed(context.Background(), []string{
		"prazo de vigência do contrato de merenda escolar",
		"prazo de vigência do contrato de merenda escolar",
		"vigência do contrato de merenda",
		"aquisição de pneus para a frota de ambulâncias",
	})
	if len(vs[0]) != Dim {
		t.Fatalf("dimensão %d", len(vs[0]))
	}
	if cos(vs[0], vs[1]) < 0.9999 {
		t.Error("não determinístico")
	}
	if n := cos(vs[0], vs[0]); math.Abs(n-1) > 1e-5 {
		t.Errorf("norma %v", n)
	}
	if cos(vs[0], vs[2]) <= cos(vs[0], vs[3]) {
		t.Error("texto parecido deveria ficar mais perto que texto diferente")
	}
}

func servidorEmb(t *testing.T, dim int, falhas *atomic.Int32) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/embeddings" || r.Header.Get("Authorization") != "Bearer segredo" {
			http.Error(w, "x", http.StatusUnauthorized)
			return
		}
		if falhas != nil && falhas.Add(-1) >= 0 {
			http.Error(w, "x", http.StatusTooManyRequests)
			return
		}
		var req reqEmb
		_ = json.NewDecoder(r.Body).Decode(&req)
		var resp respEmb
		// devolve fora de ordem para provar que o índice é respeitado
		for i := len(req.Input) - 1; i >= 0; i-- {
			v := make([]float32, dim)
			if dim > 0 {
				v[0] = float32(i + 1)
			}
			resp.Data = append(resp.Data, struct {
				Index     int       `json:"index"`
				Embedding []float32 `json:"embedding"`
			}{i, v})
		}
		_ = json.NewEncoder(w).Encode(resp)
	}))
}

func TestHTTPEmbedder_LotesOrdemERetry(t *testing.T) {
	var falhas atomic.Int32
	falhas.Store(2)
	srv := servidorEmb(t, Dim, &falhas)
	defer srv.Close()
	h := &HTTPEmbedder{Base: srv.URL + "/v1", Nome: "m", APIKey: "segredo", Lote: 2,
		Espera: func(context.Context, time.Duration) error { return nil }}
	vs, err := h.Embed(context.Background(), []string{"a", "b", "c", "d", "e"})
	if err != nil || len(vs) != 5 {
		t.Fatalf("err=%v n=%d", err, len(vs))
	}
	for i, v := range vs { // dentro de cada lote de 2: índice local+1
		if want := float32(i%2 + 1); v[0] != want {
			t.Errorf("vetor %d fora de ordem: %v != %v", i, v[0], want)
		}
	}
}

func TestHTTPEmbedder_RejeitaDimensaoErradaESemChave(t *testing.T) {
	srv := servidorEmb(t, 768, nil)
	defer srv.Close()
	h := &HTTPEmbedder{Base: srv.URL + "/v1", Nome: "m", APIKey: "segredo"}
	if _, err := h.Embed(context.Background(), []string{"a"}); err == nil || !strings.Contains(err.Error(), "dimensão 768") {
		t.Errorf("deveria rejeitar dimensão: %v", err)
	}
	h = &HTTPEmbedder{Base: srv.URL + "/v1", Nome: "m", APIKey: "errada"}
	if _, err := h.Embed(context.Background(), []string{"a"}); err == nil {
		t.Error("deveria falhar com 401")
	}
}

func TestValidarURLEmbedding(t *testing.T) {
	ok := []string{"https://api.exemplo.com/v1", "http://localhost:11434/v1", "http://127.0.0.1:11434/v1"}
	ruim := []string{"http://api.exemplo.com/v1", "ftp://x", "https://user:pw@api.exemplo.com", "", "://x"}
	for _, u := range ok {
		if err := validarURLEmbedding(u, false); err != nil {
			t.Errorf("%q deveria valer: %v", u, err)
		}
	}
	for _, u := range ruim {
		if err := validarURLEmbedding(u, false); err == nil {
			t.Errorf("%q deveria falhar", u)
		}
	}
	if err := validarURLEmbedding("http://api.exemplo.com/v1", true); err != nil {
		t.Errorf("EMBEDDING_ALLOW_HTTP deveria liberar: %v", err)
	}
}

func TestEmbedderDoAmbiente_SemPadrao(t *testing.T) {
	t.Setenv("EMBEDDING_PROVIDER", "")
	if _, err := EmbedderDoAmbiente(); err == nil {
		t.Error("sem provedor deve falhar")
	}
	t.Setenv("EMBEDDING_PROVIDER", "fake")
	if e, err := EmbedderDoAmbiente(); err != nil || e.Modelo() != ModeloFake {
		t.Errorf("fake: %v", err)
	}
}

func TestHTTPEmbedder_400ViraRecusadoComMensagemCurtaEMascarada(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"message":"entrada inválida do CPF 529.982.247-25 ` + strings.Repeat("x", 500) + `"}}`))
	}))
	defer srv.Close()
	h := &HTTPEmbedder{Base: srv.URL, Nome: "m"}
	_, err := h.Embed(context.Background(), []string{"a"})
	if !errors.Is(err, ErrEmbeddingRecusado) {
		t.Fatalf("esperava ErrEmbeddingRecusado: %v", err)
	}
	if strings.Contains(err.Error(), "529.982") || len(err.Error()) > 400 {
		t.Errorf("mensagem longa ou com PII: %q", err.Error())
	}
	// formato de erro como string (Ollama nativo)
	if got := mensagemDeErro(strings.NewReader(`{"error":"contexto excedido"}`)); got != "contexto excedido" {
		t.Errorf("erro em string: %q", got)
	}
	if got := mensagemDeErro(strings.NewReader(`<html>`)); got != "(sem detalhe)" {
		t.Errorf("corpo inesperado: %q", got)
	}
}

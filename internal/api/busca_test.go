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
	"time"

	"github.com/jonasrosa-eng-software/fiscaliza-jf/internal/rag"
	"github.com/jonasrosa-eng-software/fiscaliza-jf/internal/store"
)

type buscaFake struct {
	ultima rag.Consulta
	resp   *rag.Resposta
	err    error
}

func (b *buscaFake) Buscar(_ context.Context, c rag.Consulta) (*rag.Resposta, error) {
	b.ultima = c
	return b.resp, b.err
}

func get(t *testing.T, s *Servidor, alvo string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", alvo, nil)
	r.RemoteAddr = "203.0.113.7:4000"
	s.Handler().ServeHTTP(w, r)
	return w
}

func TestBusca_RotaSoExisteComBusca(t *testing.T) {
	if w := get(t, &Servidor{Dados: &fake{}}, "/api/v1/busca?q=x"); w.Code != http.StatusNotFound {
		t.Errorf("sem Busca a rota não deve existir: %d", w.Code)
	}
}

func TestBusca_ParametrosEResposta(t *testing.T) {
	bf := &buscaFake{resp: &rag.Resposta{Encontrado: true, Aviso: rag.AvisoBusca, Itens: []rag.Item{
		{TrechoCitavel: store.TrechoCitavel{TrechoID: 5, Documento: "Contrato 1/2024", PaginaIni: 2, Texto: "texto", URLFonte: "https://pncp.gov.br/app/contratos/x/2024/1"}}}}}
	s := &Servidor{Dados: &fake{}, Busca: bf}
	q := url.Values{"q": {"prazo de vigência"}, "contrato": {"18338178000102-2-000001/2024"}, "tipo": {"aditivo"},
		"ano": {"2024"}, "fornecedor": {"11111111000191"}, "limite": {"5"}}
	w := get(t, s, "/api/v1/busca?"+q.Encode())
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	c := bf.ultima
	if c.Texto != "prazo de vigência" || c.Limite != 5 || c.Filtros.Tipo != "aditivo" || c.Filtros.Ano != 2024 ||
		c.Filtros.Fornecedor != "11111111000191" || c.Filtros.Contrato == "" {
		t.Errorf("consulta repassada errada: %+v", c)
	}
	var out struct {
		Encontrado bool `json:"encontrado"`
		Aviso      string
		Itens      []map[string]any
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || !out.Encontrado || out.Aviso == "" || len(out.Itens) != 1 {
		t.Fatalf("corpo: %v %s", err, w.Body)
	}
	for _, campo := range []string{"documento", "pagina_ini", "texto", "url_fonte", "trecho_id"} {
		if _, ok := out.Itens[0][campo]; !ok {
			t.Errorf("faltou o campo %q", campo)
		}
	}
	if w.Header().Get("Content-Security-Policy") == "" {
		t.Error("cabeçalhos de segurança ausentes")
	}
}

func TestBusca_EntradasInvalidas(t *testing.T) {
	s := &Servidor{Dados: &fake{}, Busca: &buscaFake{resp: &rag.Resposta{}}, LimiteBusca: NovoLimitadorIP(1000, 1000)}
	ruins := []string{
		"/api/v1/busca", "/api/v1/busca?q=", "/api/v1/busca?q=x&tipo=drop", "/api/v1/busca?q=x&ano=abc",
		"/api/v1/busca?q=x&ano=1800", "/api/v1/busca?q=x&limite=0", "/api/v1/busca?q=x&limite=21",
		"/api/v1/busca?q=x&fornecedor=529.982.247-25", "/api/v1/busca?q=x&fornecedor=52998224725",
		"/api/v1/busca?q=x&contrato=" + url.QueryEscape("a b;c"), "/api/v1/busca?q=x&contrato=" + strings.Repeat("a", 61),
	}
	for _, u := range ruins {
		if w := get(t, s, u); w.Code != 400 {
			t.Errorf("%s => %d, esperava 400", u, w.Code)
		}
	}
}

func TestBusca_ErrosDoServico(t *testing.T) {
	bf := &buscaFake{err: rag.ErrConsultaInvalida}
	s := &Servidor{Dados: &fake{}, Busca: bf}
	if w := get(t, s, "/api/v1/busca?q=x"); w.Code != 400 {
		t.Errorf("consulta inválida: %d", w.Code)
	}
	bf.err = errors.New("provedor caiu: chave sk-SEGREDO")
	w := get(t, s, "/api/v1/busca?q=x")
	if w.Code != 502 || strings.Contains(w.Body.String(), "SEGREDO") {
		t.Errorf("erro interno não pode vazar detalhe: %d %s", w.Code, w.Body)
	}
}

func TestBusca_RateLimitPorIP(t *testing.T) {
	s := &Servidor{Dados: &fake{}, Busca: &buscaFake{resp: &rag.Resposta{}}, LimiteBusca: NovoLimitadorIP(0.0001, 2)}
	for i := 0; i < 2; i++ {
		if w := get(t, s, "/api/v1/busca?q=x"); w.Code != 200 {
			t.Fatalf("chamada %d: %d", i, w.Code)
		}
	}
	w := get(t, s, "/api/v1/busca?q=x")
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") == "" {
		t.Errorf("deveria limitar: %d", w.Code)
	}
	// outro IP não é afetado; X-Forwarded-For não burla o limite
	w = httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/api/v1/busca?q=x", nil)
	r.RemoteAddr = "203.0.113.7:4000"
	r.Header.Set("X-Forwarded-For", "198.51.100.1")
	s.Handler().ServeHTTP(w, r)
	if w.Code != 429 {
		t.Errorf("X-Forwarded-For não deveria burlar o limite: %d", w.Code)
	}
	w = httptest.NewRecorder()
	r = httptest.NewRequest("GET", "/api/v1/busca?q=x", nil)
	r.RemoteAddr = "198.51.100.9:1"
	s.Handler().ServeHTTP(w, r)
	if w.Code != 200 {
		t.Errorf("outro IP: %d", w.Code)
	}
}

func TestLimitadorIP_MemoriaLimitada(t *testing.T) {
	l := NovoLimitadorIP(1, 1)
	l.maxIPs = 3
	agora := time.Now()
	l.agora = func() time.Time { return agora }
	for _, ip := range []string{"a", "b", "c"} {
		if !l.Permitir(ip) {
			t.Fatal(ip)
		}
	}
	if l.Permitir("d") { // cheio e ninguém inativo: recusa (fail-closed)
		t.Error("deveria recusar IP novo com a tabela cheia")
	}
	agora = agora.Add(11 * time.Minute)
	if !l.Permitir("d") {
		t.Error("após inatividade deveria varrer e aceitar")
	}
}

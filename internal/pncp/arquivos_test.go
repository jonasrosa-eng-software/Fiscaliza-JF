package pncp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/time/rate"
)

func clienteArqTeste(base string) *ClienteArquivos {
	c := NovoClienteArquivos(base)
	c.Limiter = rate.NewLimiter(rate.Inf, 1)
	c.Espera = func(context.Context, time.Duration) error { return nil }
	return c
}

func TestArquivos_ListarEBaixar(t *testing.T) {
	var falhas atomic.Int32
	falhas.Store(1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/orgaos/18338178000102/contratos/2024/7/arquivos":
			if falhas.Add(-1) >= 0 {
				http.Error(w, "x", http.StatusServiceUnavailable)
				return
			}
			_, _ = w.Write([]byte(`[{"sequencialDocumento":1,"titulo":"Contrato","tipoDocumentoNome":"Contrato","url":"http://evil.example/x"},
				{"sequencialDocumento":2,"titulo":"Velho","ativo":false},{"sequencialDocumento":0}]`))
		case "/orgaos/18338178000102/contratos/2024/7/arquivos/1":
			_, _ = w.Write([]byte("%PDF-1.4 conteudo"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := clienteArqTeste(srv.URL)
	as, err := c.Listar(context.Background(), "18338178000102", 2024, 7)
	if err != nil || len(as) != 1 || as[0].SequencialDocumento != 1 {
		t.Fatalf("lista: %v %+v", err, as)
	}
	b, err := c.Baixar(context.Background(), "18338178000102", 2024, 7, 1)
	if err != nil || !strings.HasPrefix(string(b), "%PDF") {
		t.Fatalf("baixar: %v", err)
	}
	if as, err := c.Listar(context.Background(), "18338178000102", 2024, 99); err != nil || len(as) != 0 {
		t.Errorf("404 deveria dar lista vazia: %v %v", as, err)
	}
}

func TestArquivos_LimiteERedirectEEntradaInvalida(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/9") {
			http.Redirect(w, r, "http://outro.example/x", http.StatusFound)
			return
		}
		_, _ = w.Write([]byte(strings.Repeat("a", 2000)))
	}))
	defer srv.Close()
	c := clienteArqTeste(srv.URL)
	if _, _, err := c.obter(context.Background(), srv.URL+"/x", 1000); err == nil {
		t.Error("deveria recusar arquivo acima do limite")
	}
	if _, err := c.Baixar(context.Background(), "18338178000102", 2024, 7, 9); err == nil {
		t.Error("deveria recusar redirecionamento para outro host")
	}
	for _, cnpj := range []string{"", "123", "18338178000102/../x"} {
		if _, err := c.Listar(context.Background(), cnpj, 2024, 1); err == nil {
			t.Errorf("cnpj %q deveria ser recusado", cnpj)
		}
	}
	if _, err := c.Listar(context.Background(), "18338178000102", 2024, 0); err == nil {
		t.Error("sequencial 0 deveria ser recusado")
	}
}

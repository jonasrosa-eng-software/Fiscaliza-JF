package pncp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/time/rate"

	"github.com/jonasrosa-eng-software/fiscaliza-jf/internal/lgpd"
)

func fixture(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/contratos_pagina1.json")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func clienteTeste(url string) *Client {
	c := New(url)
	c.Limiter = rate.NewLimiter(rate.Inf, 1)
	c.Espera = func(context.Context, time.Duration) error { return nil }
	return c
}

func TestClientePagina(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("cnpjOrgao") != "18338178000102" || q.Get("dataInicial") != "20240101" || q.Get("dataFinal") != "20241231" || q.Get("pagina") != "1" {
			t.Errorf("query inesperada: %v", q)
		}
		_, _ = w.Write(fixture(t))
	}))
	defer srv.Close()
	p, err := clienteTeste(srv.URL).Contratos(context.Background(), "18338178000102",
		time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2024, 12, 31, 0, 0, 0, 0, time.UTC), 1, 50)
	if err != nil || len(p.Data) != 2 || p.TotalPaginas != 1 {
		t.Fatalf("p=%+v err=%v", p, err)
	}
}

func TestClienteRetry429e5xx(t *testing.T) {
	var n int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch atomic.AddInt32(&n, 1) {
		case 1:
			w.WriteHeader(429)
		case 2:
			w.WriteHeader(503)
		default:
			_, _ = w.Write(fixture(t))
		}
	}))
	defer srv.Close()
	p, err := clienteTeste(srv.URL).Contratos(context.Background(), "x", time.Now(), time.Now(), 1, 10)
	if err != nil || len(p.Data) != 2 || n != 3 {
		t.Fatalf("n=%d err=%v", n, err)
	}
}

func TestClienteNaoRepete4xx(t *testing.T) {
	var n int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&n, 1)
		w.WriteHeader(400)
	}))
	defer srv.Close()
	if _, err := clienteTeste(srv.URL).Contratos(context.Background(), "x", time.Now(), time.Now(), 1, 10); err == nil || n != 1 {
		t.Fatalf("n=%d err=%v", n, err)
	}
}

func TestClienteEsgotaTentativas(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) }))
	defer srv.Close()
	c := clienteTeste(srv.URL)
	c.MaxTentativa = 3
	if _, err := c.Contratos(context.Background(), "x", time.Now(), time.Now(), 1, 10); err == nil {
		t.Fatal("esperava erro")
	}
}

func TestClienteSemConteudo204(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	defer srv.Close()
	p, err := clienteTeste(srv.URL).Contratos(context.Background(), "x", time.Now(), time.Now(), 1, 10)
	if err != nil || !p.Empty || len(p.Data) != 0 {
		t.Fatalf("p=%+v err=%v", p, err)
	}
}

func paginaFixture(t *testing.T) *Pagina {
	var p Pagina
	if err := json.Unmarshal(fixture(t), &p); err != nil {
		t.Fatal(err)
	}
	return &p
}

func TestMascararBrutoPFeTexto(t *testing.T) {
	p := paginaFixture(t)
	for i, raw := range p.Data {
		m, err := MascararBruto(raw)
		if err != nil {
			t.Fatal(err)
		}
		s := string(m)
		if lgpd.ContemCPF(s) || strings.Contains(s, "52998224725") || strings.Contains(s, "529.982.247-25") {
			t.Errorf("registro %d vazou CPF: %s", i, s)
		}
		if i == 0 && !strings.Contains(s, "11222333000181") {
			t.Error("CNPJ de PJ deve ser mantido")
		}
		if i == 1 && !strings.Contains(s, lgpd.CPFMascarado) {
			t.Error("CPF de PF deve estar mascarado")
		}
	}
}

func TestMascararBrutoEhEstavel(t *testing.T) {
	p := paginaFixture(t)
	a, _ := MascararBruto(p.Data[0])
	b, _ := MascararBruto(p.Data[0])
	if string(a) != string(b) {
		t.Error("saída deve ser determinística (base do hash de idempotência)")
	}
	if !strings.Contains(string(a), "100000") {
		t.Errorf("números devem ser preservados: %s", a)
	}
}

func TestNormalizar(t *testing.T) {
	p := paginaFixture(t)
	m, _ := MascararBruto(p.Data[1])
	c, err := Normalizar(m)
	if err != nil {
		t.Fatal(err)
	}
	if c.NumeroControlePNCP != "18338178000102-2-000013/2024" || c.FornecedorTipo != "PF" || c.FornecedorNI != lgpd.CPFMascarado {
		t.Errorf("%+v", c)
	}
	if c.URLFonte != "https://pncp.gov.br/app/contratos/18338178000102/2024/13" {
		t.Errorf("url: %s", c.URLFonte)
	}
	if c.ValorGlobal == nil || *c.ValorGlobal != 5000.50 || c.DataAssinatura == nil || c.DataAssinatura.Day() != 10 {
		t.Errorf("%+v", c)
	}
}

func TestNormalizarSemIdentificacao(t *testing.T) {
	if _, err := Normalizar([]byte(`{"objetoContrato":"x"}`)); err == nil {
		t.Fatal("esperava erro")
	}
}

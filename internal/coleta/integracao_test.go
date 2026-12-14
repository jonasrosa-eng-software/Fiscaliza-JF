package coleta_test

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"golang.org/x/time/rate"

	"github.com/jonasrosa-eng-software/fiscaliza-jf/internal/coleta"
	"github.com/jonasrosa-eng-software/fiscaliza-jf/internal/pncp"
	"github.com/jonasrosa-eng-software/fiscaliza-jf/internal/store"
	"github.com/jonasrosa-eng-software/fiscaliza-jf/migrations"
)

// Ponta a ponta com PNCP simulado (fixture) e Postgres real. Exige TEST_DATABASE_URL
// e APAGA o schema public desse banco.
func TestPontaAPonta(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL não definido")
	}
	fix, err := os.ReadFile("../pncp/testdata/contratos_pagina1.json")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("dataInicial") == "20240101" {
			_, _ = w.Write(fix)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	ctx := context.Background()
	st, err := store.Abrir(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Fechar()
	if _, err := st.Migrar(ctx, migrations.FS); err != nil { // idempotente
		t.Fatal(err)
	}
	cli := pncp.New(srv.URL)
	cli.Limiter = rate.NewLimiter(rate.Inf, 1)
	cli.Espera = func(context.Context, time.Duration) error { return nil }
	col := &coleta.Coletor{Fonte: cli, Repo: st, CNPJ: "18338178000102", Log: slog.New(slog.NewTextHandler(io.Discard, nil))}

	// limpa dados de execuções anteriores
	for _, n := range []string{"18338178000102-2-000012/2024", "18338178000102-2-000013/2024"} {
		_ = st.SubstituirAlertas(ctx, n, nil)
	}
	r, err := col.Executar(ctx, 2024, 2025)
	if err != nil {
		t.Fatal(err)
	}
	if r.Lidos != 2 || r.Rejeitados != 0 || r.Gravados+r.Inalterados != 2 {
		t.Fatalf("%+v", r)
	}
	r2, err := col.Executar(ctx, 2024, 2025)
	if err != nil || r2.Gravados != 0 || r2.Inalterados != 2 {
		t.Fatalf("reexecução deve ser no-op: %+v %v", r2, err)
	}
	cs, total, err := st.ListarContratos(ctx, "", 10, 0)
	if err != nil || total < 2 {
		t.Fatalf("total=%d err=%v", total, err)
	}
	for _, c := range cs {
		if c.FornecedorTipo == "PF" && c.FornecedorNI != "***.***.***-**" {
			t.Errorf("CPF de PF não mascarado no banco: %q", c.FornecedorNI)
		}
	}
	as, err := st.ListarAlertas(ctx, "18338178000102-2-000012/2024", 10, 0)
	if err != nil || len(as) != 2 { // acréscimo 30% e publicação tardia (1/mar -> 10/abr: 26 dias úteis > 20)
		t.Fatalf("alertas=%v err=%v", as, err)
	}
}

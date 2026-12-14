package coleta_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/time/rate"

	"github.com/jonasrosa-eng-software/fiscaliza-jf/internal/coleta"
	"github.com/jonasrosa-eng-software/fiscaliza-jf/internal/contrato"
	"github.com/jonasrosa-eng-software/fiscaliza-jf/internal/lgpd"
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

// Ponta a ponta da modalidade: PNCP simulado com /contratos e /orgaos/.../compras, Postgres real.
// Mede: 1ª coleta busca as compras e grava a modalidade; 2ª não faz nenhuma chamada de compra.
func TestPontaAPontaModalidade(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL não definido")
	}
	mk := func(seq int, compra string) map[string]any {
		return map[string]any{
			"numeroControlePNCP": fmt.Sprintf("18338178000102-2-%06d/2024", seq), "anoContrato": 2024, "sequencialContrato": seq,
			"niFornecedor": "11222333000181", "tipoPessoa": "PJ", "valorInicial": 1, "valorGlobal": 1,
			"dataAssinatura": "2024-03-04T00:00:00", "dataPublicacaoPncp": "2024-03-19T10:00:00", // 11º dia útil
			"numeroControlePncpCompra": compra, "orgaoEntidade": map[string]string{"cnpj": "18338178000102"},
		}
	}
	pagina, _ := json.Marshal(map[string]any{
		"data":           []any{mk(1, "18338178000102-1-000001/2024"), mk(2, "18338178000102-1-000002/2024"), mk(3, "18338178000102-1-000001/2024")},
		"totalRegistros": 3, "totalPaginas": 1, "numeroPagina": 1,
	})
	var chamadasCompra int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/contratos":
			if r.URL.Query().Get("dataInicial") == "20240101" {
				_, _ = w.Write(pagina)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		case "/orgaos/18338178000102/compras/2024/1":
			atomic.AddInt32(&chamadasCompra, 1)
			_, _ = w.Write([]byte(`{"numeroControlePNCP":"18338178000102-1-000001/2024","modalidadeId":8,"modalidadeNome":"Dispensa","usuarioNome":"Fulano","objetoCompra":"CPF 529.982.247-25"}`))
		case "/orgaos/18338178000102/compras/2024/2":
			atomic.AddInt32(&chamadasCompra, 1)
			_, _ = w.Write([]byte(`{"numeroControlePNCP":"18338178000102-1-000002/2024","modalidadeId":6,"modalidadeNome":"Pregão - Eletrônico"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	ctx := context.Background()
	st, err := store.Abrir(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Fechar()
	if _, err := st.Migrar(ctx, migrations.FS); err != nil {
		t.Fatal(err)
	}
	cli := pncp.New(srv.URL)
	cli.Limiter = rate.NewLimiter(rate.Inf, 1)
	cli.Espera = func(context.Context, time.Duration) error { return nil }
	col := &coleta.Coletor{Fonte: cli, Repo: st, CNPJ: "18338178000102", Log: slog.New(slog.NewTextHandler(io.Discard, nil))}

	r, err := col.Executar(ctx, 2024, 2024)
	if err != nil {
		t.Fatal(err)
	}
	if r.Lidos != 3 || r.ComprasBuscadas != 2 || r.ComprasReaproveitadas != 1 || r.ComprasFalhas != 0 || chamadasCompra != 2 {
		t.Fatalf("%+v chamadas=%d", r, chamadasCompra)
	}
	// 11 dias úteis: alerta só nos dois contratos da dispensa (prazo 10); o pregão usa 20.
	if r.Alertas != 2 {
		t.Errorf("alertas=%d, esperado 2: %+v", r.Alertas, r)
	}
	c1, err := st.ObterContrato(ctx, "18338178000102-2-000001/2024")
	if err != nil || c1.ModalidadeID != 8 || c1.Contratacao != contrato.ContratacaoDireta {
		t.Fatalf("%+v %v", c1, err)
	}
	c2, _ := st.ObterContrato(ctx, "18338178000102-2-000002/2024")
	if c2.Contratacao != contrato.ContratacaoLicitacao {
		t.Errorf("%+v", c2)
	}
	as, err := st.ListarAlertas(ctx, "18338178000102-2-000001/2024", 10, 0)
	if err != nil || len(as) != 1 || as[0].Regra != "PUBLICACAO_PNCP_TARDIA" || as[0].Evidencias["prazo_dias_uteis"] != float64(10) {
		t.Fatalf("%+v %v", as, err)
	}
	if as, _ := st.ListarAlertas(ctx, "18338178000102-2-000002/2024", 10, 0); len(as) != 0 {
		t.Errorf("pregão com 11 dias úteis não deve ter alerta: %+v", as)
	}
	// JSON da compra no banco sem CPF nem nome de usuário.
	var payload string
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := pool.QueryRow(ctx, "SELECT payload::text FROM compras_pncp WHERE numero_controle_pncp='18338178000102-1-000001/2024'").Scan(&payload); err != nil {
		t.Fatal(err)
	}
	if lgpd.ContemCPF(payload) || strings.Contains(payload, "Fulano") {
		t.Errorf("dado pessoal no banco: %s", payload)
	}
	// Reexecução: nenhuma chamada de compra, nada regravado, mesmos alertas.
	r2, err := col.Executar(ctx, 2024, 2024)
	if err != nil || chamadasCompra != 2 || r2.Gravados != 0 || r2.Inalterados != 3 || r2.ComprasBuscadas != 0 || r2.Alertas != 2 {
		t.Fatalf("reexecução: %+v err=%v chamadas=%d", r2, err, chamadasCompra)
	}
}

package store

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"

	"github.com/jonasrosa-eng-software/fiscaliza-jf/internal/contrato"
	"github.com/jonasrosa-eng-software/fiscaliza-jf/internal/regras"
	"github.com/jonasrosa-eng-software/fiscaliza-jf/migrations"
)

// Testes de integração: exigem TEST_DATABASE_URL (Postgres com pgvector disponível).
// Estes testes APAGAM o schema public do banco apontado. Use um banco descartável.
func abrirTeste(t *testing.T) *Store {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL não definido; pulando teste de integração")
	}
	ctx := context.Background()
	s, err := Abrir(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Fechar)
	if _, err := s.pool.Exec(ctx, "DROP SCHEMA public CASCADE; CREATE SCHEMA public"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Migrar(ctx, migrations.FS); err != nil {
		t.Fatal(err)
	}
	return s
}

func novo(n string) (*contrato.Contrato, json.RawMessage) {
	v := 100.0
	c := &contrato.Contrato{NumeroControlePNCP: n, OrgaoCNPJ: "18338178000102", AnoContrato: 2024, SequencialContrato: 1,
		Objeto: "merenda 100%_x", FornecedorTipo: "PF", FornecedorNI: "***.***.***-**", FornecedorNome: "A",
		ValorInicial: &v, ValorGlobal: &v, URLFonte: "https://pncp.gov.br/app/contratos/18338178000102/2024/1"}
	return c, json.RawMessage(`{"numeroControlePNCP":"` + n + `","niFornecedor":"***.***.***-**"}`)
}

func TestMigrarIdempotente(t *testing.T) {
	s := abrirTeste(t)
	ap, err := s.Migrar(context.Background(), migrations.FS)
	if err != nil || len(ap) != 0 {
		t.Fatalf("segunda execução não deve aplicar nada: %v %v", ap, err)
	}
}

func TestSalvarContratoIdempotente(t *testing.T) {
	s := abrirTeste(t)
	ctx := context.Background()
	c, raw := novo("A-1")
	if alt, err := s.SalvarContrato(ctx, raw, c); err != nil || !alt {
		t.Fatalf("1ª: alt=%v err=%v", alt, err)
	}
	if alt, err := s.SalvarContrato(ctx, raw, c); err != nil || alt {
		t.Fatalf("2ª (mesmo payload) não deve alterar: alt=%v err=%v", alt, err)
	}
	c.Objeto = "novo objeto"
	raw2 := json.RawMessage(`{"numeroControlePNCP":"A-1","mudou":true}`)
	if alt, err := s.SalvarContrato(ctx, raw2, c); err != nil || !alt {
		t.Fatalf("3ª (payload novo) deve alterar: alt=%v err=%v", alt, err)
	}
	var n int
	_ = s.pool.QueryRow(ctx, "SELECT count(*) FROM contratos").Scan(&n)
	if n != 1 {
		t.Errorf("esperava 1 contrato, há %d", n)
	}
	got, err := s.ObterContrato(ctx, "A-1")
	if err != nil || got.Objeto != "novo objeto" || *got.ValorGlobal != 100 {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err := s.ObterContrato(ctx, "nao-existe"); !errors.Is(err, ErrNaoEncontrado) {
		t.Errorf("err=%v", err)
	}
}

func TestAlertasSubstituiEListar(t *testing.T) {
	s := abrirTeste(t)
	ctx := context.Background()
	c, raw := novo("A-1")
	if _, err := s.SalvarContrato(ctx, raw, c); err != nil {
		t.Fatal(err)
	}
	a := regras.Alerta{Regra: "R1", Versao: 1, Titulo: "t", Descricao: "d", Evidencias: map[string]any{"x": 1}, URLFonte: c.URLFonte}
	if err := s.SubstituirAlertas(ctx, "A-1", []regras.Alerta{a}); err != nil {
		t.Fatal(err)
	}
	if err := s.SubstituirAlertas(ctx, "A-1", []regras.Alerta{a}); err != nil { // reexecução
		t.Fatal(err)
	}
	as, err := s.ListarAlertas(ctx, "A-1", 10, 0)
	if err != nil || len(as) != 1 || as[0].Aviso != regras.Aviso || as[0].Evidencias["x"] != float64(1) {
		t.Fatalf("%+v %v", as, err)
	}
	// alerta sem link é rejeitado pelo banco
	a.URLFonte = ""
	if err := s.SubstituirAlertas(ctx, "A-1", []regras.Alerta{a}); err == nil {
		t.Error("banco deveria rejeitar alerta sem url_fonte")
	}
	as, _ = s.ListarAlertas(ctx, "A-1", 10, 0)
	if len(as) != 1 {
		t.Errorf("falha na transação não pode apagar os alertas antigos; há %d", len(as))
	}
	if err := s.SubstituirAlertas(ctx, "A-1", nil); err != nil {
		t.Fatal(err)
	}
	as, _ = s.ListarAlertas(ctx, "", 10, 0)
	if len(as) != 0 {
		t.Errorf("deveria ter zerado, há %d", len(as))
	}
}

func TestListarContratosBuscaEscapaCuringas(t *testing.T) {
	s := abrirTeste(t)
	ctx := context.Background()
	for _, n := range []string{"A-1", "A-2"} {
		c, raw := novo(n)
		c.SequencialContrato = len(n)
		if n == "A-2" {
			c.Objeto = "outro"
		}
		if _, err := s.SalvarContrato(ctx, raw, c); err != nil {
			t.Fatal(err)
		}
	}
	cs, total, err := s.ListarContratos(ctx, "100%_x", 10, 0)
	if err != nil || total != 1 || len(cs) != 1 {
		t.Fatalf("total=%d len=%d err=%v", total, len(cs), err)
	}
	if _, total, _ := s.ListarContratos(ctx, "%", 10, 0); total != 1 {
		t.Errorf("'%%' deve ser literal, total=%d", total)
	}
	if _, total, _ := s.ListarContratos(ctx, "", 10, 0); total != 2 {
		t.Errorf("total=%d", total)
	}
}

func TestCompraEModalidadeNoContrato(t *testing.T) {
	s := abrirTeste(t)
	ctx := context.Background()
	const num = "18338178000102-1-000050/2024"

	if c, err := s.ObterCompra(ctx, num); err != nil || c != nil {
		t.Fatalf("compra inexistente deve dar (nil, nil): %v %v", c, err)
	}
	// Contrato gravado ANTES de a compra existir: modalidade desconhecida.
	k, raw := novo("A-1")
	k.CompraNumeroControle = num
	if _, err := s.SalvarContrato(ctx, raw, k); err != nil {
		t.Fatal(err)
	}
	got, _ := s.ObterContrato(ctx, "A-1")
	if got.CompraNumeroControle != num || got.ModalidadeID != 0 || got.Contratacao != "" {
		t.Fatalf("%+v", got)
	}
	// Grava a compra: o contrato passa a ter a modalidade, sem regravar o contrato.
	comp := contrato.Compra{NumeroControle: num, ModalidadeID: 8, ModalidadeNome: "Dispensa"}
	bruto := json.RawMessage(`{"modalidadeId":8,"modalidadeNome":"Dispensa"}`)
	if alt, err := s.SalvarCompra(ctx, num, "18338178000102", 2024, 50, comp, bruto); err != nil || !alt {
		t.Fatalf("1ª: alt=%v err=%v", alt, err)
	}
	if alt, err := s.SalvarCompra(ctx, num, "18338178000102", 2024, 50, comp, bruto); err != nil || alt {
		t.Fatalf("2ª (mesmo payload) não deve alterar: alt=%v err=%v", alt, err)
	}
	got, _ = s.ObterContrato(ctx, "A-1")
	if got.ModalidadeID != 8 || got.ModalidadeNome != "Dispensa" || got.Contratacao != contrato.ContratacaoDireta {
		t.Fatalf("%+v", got)
	}
	lista, total, err := s.ListarContratos(ctx, "", 10, 0)
	if err != nil || total != 1 || lista[0].Contratacao != contrato.ContratacaoDireta {
		t.Fatalf("listagem deve trazer a modalidade: %+v %v", lista, err)
	}
	if c, err := s.ObterCompra(ctx, num); err != nil || c == nil || c.ModalidadeID != 8 {
		t.Fatalf("%+v %v", c, err)
	}
	// Compra alterada na fonte: atualiza.
	comp.ModalidadeID, comp.ModalidadeNome = 9, "Inexigibilidade"
	if alt, err := s.SalvarCompra(ctx, num, "18338178000102", 2024, 50, comp, json.RawMessage(`{"modalidadeId":9}`)); err != nil || !alt {
		t.Fatalf("alt=%v err=%v", alt, err)
	}
	if got, _ = s.ObterContrato(ctx, "A-1"); got.ModalidadeID != 9 {
		t.Errorf("%+v", got)
	}
}

// Contratos coletados antes da migração 0002 têm o mesmo payload e nenhuma compra
// vinculada: ao reexecutar, o vínculo precisa ser gravado mesmo com o hash igual.
func TestSalvarContratoGravaVinculoComCompraComMesmoHash(t *testing.T) {
	s := abrirTeste(t)
	ctx := context.Background()
	k, raw := novo("A-1")
	if _, err := s.SalvarContrato(ctx, raw, k); err != nil { // sem compra, como antes da 0002
		t.Fatal(err)
	}
	k.CompraNumeroControle = "18338178000102-1-000050/2024"
	if alt, err := s.SalvarContrato(ctx, raw, k); err != nil || !alt {
		t.Fatalf("vínculo novo com mesmo hash deve gravar: alt=%v err=%v", alt, err)
	}
	if alt, err := s.SalvarContrato(ctx, raw, k); err != nil || alt {
		t.Fatalf("repetir não deve gravar: alt=%v err=%v", alt, err)
	}
	if got, _ := s.ObterContrato(ctx, "A-1"); got.CompraNumeroControle != k.CompraNumeroControle {
		t.Errorf("%+v", got)
	}
}

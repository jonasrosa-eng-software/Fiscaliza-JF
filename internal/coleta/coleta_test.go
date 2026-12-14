package coleta

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jonasrosa-eng-software/fiscaliza-jf/internal/contrato"
	"github.com/jonasrosa-eng-software/fiscaliza-jf/internal/lgpd"
	"github.com/jonasrosa-eng-software/fiscaliza-jf/internal/pncp"
	"github.com/jonasrosa-eng-software/fiscaliza-jf/internal/regras"
)

type fonteFake struct {
	paginas  [][]string // por ano: páginas; cada item é JSON
	err      error
	chamadas int

	compras        map[string]string // "ano/seq" -> JSON da compra
	erroCompra     error             // se != nil, toda busca de compra falha
	chamadasCompra []string
}

func (f *fonteFake) Compra(_ context.Context, cnpj string, ano, seq int) (json.RawMessage, error) {
	k := strconv.Itoa(ano) + "/" + strconv.Itoa(seq)
	f.chamadasCompra = append(f.chamadasCompra, k)
	if f.erroCompra != nil {
		return nil, f.erroCompra
	}
	if s, ok := f.compras[k]; ok {
		return json.RawMessage(s), nil
	}
	return nil, pncp.ErrNaoEncontrado
}

func (f *fonteFake) Contratos(_ context.Context, _ string, ini, _ time.Time, pag, _ int) (*pncp.Pagina, error) {
	f.chamadas++
	if f.err != nil {
		return nil, f.err
	}
	if pag > len(f.paginas) {
		return &pncp.Pagina{Empty: true}, nil
	}
	p := &pncp.Pagina{TotalPaginas: len(f.paginas), NumeroPagina: pag}
	for _, s := range f.paginas[pag-1] {
		p.Data = append(p.Data, json.RawMessage(s))
	}
	return p, nil
}

type repoFake struct {
	hash    map[string]string
	brutos  map[string]string
	alertas map[string][]regras.Alerta
	salvos  map[string]contrato.Contrato // último contrato gravado
	compras map[string]contrato.Compra
	brutosC map[string]string
}

func novoRepo() *repoFake {
	return &repoFake{hash: map[string]string{}, brutos: map[string]string{}, alertas: map[string][]regras.Alerta{},
		salvos: map[string]contrato.Contrato{}, compras: map[string]contrato.Compra{}, brutosC: map[string]string{}}
}
func (r *repoFake) ObterCompra(_ context.Context, n string) (*contrato.Compra, error) {
	if c, ok := r.compras[n]; ok {
		return &c, nil
	}
	return nil, nil
}
func (r *repoFake) SalvarCompra(_ context.Context, n, _ string, _, _ int, c contrato.Compra, b json.RawMessage) (bool, error) {
	r.compras[n], r.brutosC[n] = c, string(b)
	return true, nil
}
func (r *repoFake) SalvarContrato(_ context.Context, b json.RawMessage, c *contrato.Contrato) (bool, error) {
	h := string(b)
	r.salvos[c.NumeroControlePNCP] = *c
	if r.hash[c.NumeroControlePNCP] == h {
		return false, nil
	}
	r.hash[c.NumeroControlePNCP], r.brutos[c.NumeroControlePNCP] = h, h
	return true, nil
}
func (r *repoFake) SubstituirAlertas(_ context.Context, n string, as []regras.Alerta) error {
	r.alertas[n] = as
	return nil
}

func ct(seq int, ni, tipo string, ini, glob float64) string {
	b, _ := json.Marshal(map[string]any{
		"numeroControlePNCP": "18338178000102-2-" + strconv.Itoa(seq) + "/2024", "anoContrato": 2024, "sequencialContrato": seq,
		"niFornecedor": ni, "tipoPessoa": tipo, "valorInicial": ini, "valorGlobal": glob,
		"orgaoEntidade": map[string]string{"cnpj": "18338178000102"},
	})
	return string(b)
}

func coletor(f Fonte, r Repositorio) *Coletor {
	return &Coletor{Fonte: f, Repo: r, CNPJ: "18338178000102", Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
}

func TestExecutarPaginaGravaMascaraEAlerta(t *testing.T) {
	f := &fonteFake{paginas: [][]string{
		{ct(1, "52998224725", "PF", 100, 100), ct(2, "11222333000181", "PJ", 100, 200)},
		{ct(3, "11222333000181", "PJ", 100, 100)},
	}}
	r := novoRepo()
	res, err := coletor(f, r).Executar(context.Background(), 2024, 2024)
	if err != nil {
		t.Fatal(err)
	}
	if res.Lidos != 3 || res.Gravados != 3 || res.Alertas != 1 || res.Rejeitados != 0 {
		t.Errorf("%+v", res)
	}
	for n, b := range r.brutos {
		if strings.Contains(b, "52998224725") || lgpd.ContemCPF(b) {
			t.Errorf("CPF vazou para o repositório em %s", n)
		}
	}
}

func TestReexecucaoNaoDuplicaNemRegrava(t *testing.T) {
	mk := func() *fonteFake {
		return &fonteFake{paginas: [][]string{{ct(1, "52998224725", "PF", 100, 200)}}}
	}
	r := novoRepo()
	if _, err := coletor(mk(), r).Executar(context.Background(), 2024, 2024); err != nil {
		t.Fatal(err)
	}
	res, err := coletor(mk(), r).Executar(context.Background(), 2024, 2024)
	if err != nil || res.Gravados != 0 || res.Inalterados != 1 || res.Alertas != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	if len(r.alertas["18338178000102-2-1/2024"]) != 1 {
		t.Error("alertas da 1ª execução devem permanecer")
	}
}

func TestRegistroInvalidoNaoDerrubaColeta(t *testing.T) {
	f := &fonteFake{paginas: [][]string{{`{"objetoContrato":"sem id"}`, `não é json`, ct(1, "11222333000181", "PJ", 1, 1)}}}
	res, err := coletor(f, novoRepo()).Executar(context.Background(), 2024, 2024)
	if err != nil || res.Rejeitados != 2 || res.Gravados != 1 {
		t.Fatalf("%+v %v", res, err)
	}
}

func TestFalhaDePaginaAborta(t *testing.T) {
	f := &fonteFake{err: errors.New("pncp fora do ar")}
	_, err := coletor(f, novoRepo()).Executar(context.Background(), 2024, 2025)
	if err == nil || f.chamadas != 1 {
		t.Fatalf("err=%v chamadas=%d", err, f.chamadas)
	}
}

func TestAnosInvertidos(t *testing.T) {
	if _, err := coletor(&fonteFake{}, novoRepo()).Executar(context.Background(), 2025, 2024); err == nil {
		t.Fatal("esperava erro")
	}
}

// ctCompra é um contrato assinado em 2024-03-04 e publicado em 2024-03-19 (11º dia útil),
// ligado à compra seq de 2024.
func ctCompra(seq, compraSeq int) string {
	m := map[string]any{
		"numeroControlePNCP": "18338178000102-2-" + strconv.Itoa(seq) + "/2024", "anoContrato": 2024, "sequencialContrato": seq,
		"niFornecedor": "11222333000181", "tipoPessoa": "PJ", "valorInicial": 1, "valorGlobal": 1,
		"dataAssinatura": "2024-03-04T00:00:00", "dataPublicacaoPncp": "2024-03-19T10:00:00",
		"orgaoEntidade": map[string]string{"cnpj": "18338178000102"},
	}
	if compraSeq > 0 {
		m["numeroControlePncpCompra"] = "18338178000102-1-" + strconv.Itoa(compraSeq) + "/2024"
	}
	b, _ := json.Marshal(m)
	return string(b)
}

func comprasFake() map[string]string {
	return map[string]string{
		"2024/1": `{"numeroControlePNCP":"18338178000102-1-000001/2024","modalidadeId":8,"modalidadeNome":"Dispensa","usuarioNome":"Fulano","objetoCompra":"CPF 529.982.247-25"}`,
		"2024/2": `{"numeroControlePNCP":"18338178000102-1-000002/2024","modalidadeId":6,"modalidadeNome":"Pregão - Eletrônico"}`,
	}
}

func TestModalidadeDefinePrazoDeAlerta(t *testing.T) {
	f := &fonteFake{
		paginas: [][]string{{ctCompra(1, 1), ctCompra(2, 2), ctCompra(3, 0), ctCompra(4, 99)}},
		compras: comprasFake(),
	}
	r := novoRepo()
	res, err := coletor(f, r).Executar(context.Background(), 2024, 2024)
	if err != nil {
		t.Fatal(err)
	}
	// 11 dias úteis: só a dispensa (prazo 10) é sinalizada; pregão, sem compra e compra 404 usam 20.
	if res.Alertas != 1 || len(r.alertas["18338178000102-2-1/2024"]) != 1 {
		t.Errorf("%+v alertas=%v", res, r.alertas)
	}
	if res.ComprasBuscadas != 2 || res.SemCompra != 1 || res.ComprasNaoEncontradas != 1 || res.ComprasFalhas != 0 {
		t.Errorf("%+v", res)
	}
	if got := r.salvos["18338178000102-2-1/2024"]; got.Contratacao != contrato.ContratacaoDireta || got.ModalidadeID != 8 {
		t.Errorf("%+v", got)
	}
	if got := r.salvos["18338178000102-2-2/2024"]; got.Contratacao != contrato.ContratacaoLicitacao || got.ModalidadeNome != "Pregão - Eletrônico" {
		t.Errorf("%+v", got)
	}
	if got := r.salvos["18338178000102-2-3/2024"]; got.Contratacao != "" || got.CompraNumeroControle != "" {
		t.Errorf("sem compra: modalidade deve ficar desconhecida: %+v", got)
	}
}

func TestCompraGravadaSemDadosPessoais(t *testing.T) {
	f := &fonteFake{paginas: [][]string{{ctCompra(1, 1)}}, compras: comprasFake()}
	r := novoRepo()
	if _, err := coletor(f, r).Executar(context.Background(), 2024, 2024); err != nil {
		t.Fatal(err)
	}
	b := r.brutosC["18338178000102-1-1/2024"]
	if b == "" {
		t.Fatalf("compra não gravada: %v", r.brutosC)
	}
	if lgpd.ContemCPF(b) || strings.Contains(b, "52998224725") || strings.Contains(b, "Fulano") || strings.Contains(b, "usuarioNome") {
		t.Errorf("dado pessoal vazou para o JSON da compra: %s", b)
	}
}

func TestComprasIdempotenteEMemo(t *testing.T) {
	// dois contratos da mesma compra: uma única busca; reexecução com o repositório já cheio: nenhuma.
	mk := func() *fonteFake {
		return &fonteFake{paginas: [][]string{{ctCompra(1, 1), ctCompra(2, 1)}}, compras: comprasFake()}
	}
	r := novoRepo()
	f1 := mk()
	res, err := coletor(f1, r).Executar(context.Background(), 2024, 2024)
	if err != nil || len(f1.chamadasCompra) != 1 || res.ComprasBuscadas != 1 || res.ComprasReaproveitadas != 1 {
		t.Fatalf("%+v %v chamadas=%v", res, err, f1.chamadasCompra)
	}
	f2 := mk()
	res, err = coletor(f2, r).Executar(context.Background(), 2024, 2024)
	if err != nil || len(f2.chamadasCompra) != 0 || res.ComprasBuscadas != 0 || res.Alertas != 2 {
		t.Fatalf("reexecução não deve buscar de novo e deve manter os alertas: %+v %v chamadas=%v", res, err, f2.chamadasCompra)
	}
}

func TestFalhaDeCompraNaoDerrubaEUsaPrazoMaior(t *testing.T) {
	f := &fonteFake{paginas: [][]string{{ctCompra(1, 1)}}, erroCompra: errors.New("pncp fora do ar")}
	r := novoRepo()
	res, err := coletor(f, r).Executar(context.Background(), 2024, 2024)
	if err != nil || res.Gravados != 1 || res.ComprasFalhas != 1 || res.Alertas != 0 {
		t.Fatalf("%+v %v", res, err)
	}
	if _, ok := r.compras["18338178000102-1-1/2024"]; ok {
		t.Error("não grava compra que falhou")
	}
	// Na próxima execução (PNCP de volta), a modalidade é preenchida e o alerta aparece.
	f2 := &fonteFake{paginas: [][]string{{ctCompra(1, 1)}}, compras: comprasFake()}
	res, err = coletor(f2, r).Executar(context.Background(), 2024, 2024)
	if err != nil || res.Alertas != 1 || res.ComprasBuscadas != 1 {
		t.Fatalf("%+v %v", res, err)
	}
}

func TestDesisteDeComprasAposFalhasSeguidas(t *testing.T) {
	var itens []string
	for i := 1; i <= 12; i++ {
		itens = append(itens, ctCompra(i, i))
	}
	f := &fonteFake{paginas: [][]string{itens}, erroCompra: errors.New("429")}
	res, err := coletor(f, novoRepo()).Executar(context.Background(), 2024, 2024)
	if err != nil || res.Gravados != 12 || res.ComprasFalhas != 12 {
		t.Fatalf("%+v %v", res, err)
	}
	if len(f.chamadasCompra) != maxFalhasSeguidas {
		t.Errorf("deveria parar após %d falhas seguidas, fez %d chamadas", maxFalhasSeguidas, len(f.chamadasCompra))
	}
}

func TestCompraInvalidaNaoGravaModalidade(t *testing.T) {
	f := &fonteFake{
		paginas: [][]string{{ctCompra(1, 1), ctCompra(2, 2)}},
		compras: map[string]string{"2024/1": `{"sem":"modalidade"}`, "2024/2": `não é json`},
	}
	r := novoRepo()
	res, err := coletor(f, r).Executar(context.Background(), 2024, 2024)
	if err != nil || res.Gravados != 2 || res.ComprasInvalidas != 2 || len(r.compras) != 0 {
		t.Fatalf("%+v %v compras=%v", res, err, r.compras)
	}
}

func TestControleDeCompraMalformado(t *testing.T) {
	m := map[string]any{
		"numeroControlePNCP": "X-1", "anoContrato": 2024, "sequencialContrato": 1, "numeroControlePncpCompra": "lixo",
		"orgaoEntidade": map[string]string{"cnpj": "18338178000102"},
	}
	b, _ := json.Marshal(m)
	f := &fonteFake{paginas: [][]string{{string(b)}}}
	res, err := coletor(f, novoRepo()).Executar(context.Background(), 2024, 2024)
	if err != nil || res.ComprasInvalidas != 1 || len(f.chamadasCompra) != 0 {
		t.Fatalf("%+v %v", res, err)
	}
}

func TestContextoCanceladoInterrompe(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	f := &fonteFake{paginas: [][]string{{ctCompra(1, 1)}}, compras: comprasFake()}
	if _, err := coletor(f, novoRepo()).Executar(ctx, 2024, 2024); err == nil {
		t.Fatal("esperava erro de contexto")
	}
}

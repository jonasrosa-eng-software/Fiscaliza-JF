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
}

func novoRepo() *repoFake {
	return &repoFake{hash: map[string]string{}, brutos: map[string]string{}, alertas: map[string][]regras.Alerta{}}
}
func (r *repoFake) SalvarContrato(_ context.Context, b json.RawMessage, c *contrato.Contrato) (bool, error) {
	h := string(b)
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

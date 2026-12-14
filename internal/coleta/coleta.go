// Package coleta orquestra a coleta de contratos do PNCP: busca, mascara (LGPD),
// normaliza, grava e reavalia alertas. Segura para reexecução.
package coleta

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jonasrosa-eng-software/fiscaliza-jf/internal/contrato"
	"github.com/jonasrosa-eng-software/fiscaliza-jf/internal/pncp"
	"github.com/jonasrosa-eng-software/fiscaliza-jf/internal/regras"
)

type Fonte interface {
	Contratos(ctx context.Context, cnpj string, ini, fim time.Time, pagina, tamanho int) (*pncp.Pagina, error)
	// Compra devolve o JSON bruto da compra; pncp.ErrNaoEncontrado se não existir.
	Compra(ctx context.Context, cnpj string, ano, seq int) (json.RawMessage, error)
}

type Repositorio interface {
	SalvarContrato(ctx context.Context, bruto json.RawMessage, c *contrato.Contrato) (bool, error)
	// ObterCompra devolve (nil, nil) se a compra ainda não foi coletada.
	ObterCompra(ctx context.Context, numero string) (*contrato.Compra, error)
	SalvarCompra(ctx context.Context, numero, cnpj string, ano, seq int, c contrato.Compra, bruto json.RawMessage) (bool, error)
	SubstituirAlertas(ctx context.Context, numero string, as []regras.Alerta) error
}

type Resumo struct {
	Lidos, Gravados, Inalterados, Rejeitados, Alertas int
	// Compras associadas (modalidade): buscadas no PNCP, reaproveitadas do banco ou da
	// própria execução, contratos sem compra informada, compra não encontrada (404),
	// compra inválida (id ou JSON) e falhas de rede/HTTP. Contrato com compra pendente
	// segue com modalidade desconhecida (a regra usa o prazo maior) até a próxima coleta.
	ComprasBuscadas, ComprasReaproveitadas, SemCompra, ComprasNaoEncontradas, ComprasInvalidas, ComprasFalhas int
}

// maxFalhasSeguidas: depois de tantas falhas seguidas ao buscar compras, a execução
// para de tentar (PNCP instável ou bloqueando) em vez de esperar o retry de cada contrato.
const maxFalhasSeguidas = 5

type Coletor struct {
	Fonte   Fonte
	Repo    Repositorio
	CNPJ    string
	Tamanho int // itens por página
	Log     *slog.Logger

	memo    map[string]*contrato.Compra // compras já resolvidas nesta execução (nil = sem modalidade)
	falhas  int                         // falhas seguidas ao buscar compras
	desiste bool
}

// Executar coleta de anoIni a anoFim (inclusive), uma janela por ano.
// Falha de página aborta (nada fica pela metade: cada contrato é transacional e a
// reexecução retoma sem duplicar). Registro individual inválido é rejeitado e contado,
// sem derrubar a coleta; nunca se loga conteúdo do registro.
func (c *Coletor) Executar(ctx context.Context, anoIni, anoFim int) (Resumo, error) {
	var r Resumo
	if anoIni > anoFim {
		return r, fmt.Errorf("anoIni %d > anoFim %d", anoIni, anoFim)
	}
	if c.Tamanho == 0 {
		c.Tamanho = 100
	}
	if c.Log == nil {
		c.Log = slog.Default()
	}
	c.memo = map[string]*contrato.Compra{}
	c.falhas, c.desiste = 0, false
	for ano := anoIni; ano <= anoFim; ano++ {
		ini := time.Date(ano, 1, 1, 0, 0, 0, 0, time.UTC)
		fim := time.Date(ano, 12, 31, 0, 0, 0, 0, time.UTC)
		for pag := 1; ; pag++ {
			p, err := c.Fonte.Contratos(ctx, c.CNPJ, ini, fim, pag, c.Tamanho)
			if err != nil {
				return r, fmt.Errorf("ano %d página %d: %w", ano, pag, err)
			}
			for _, raw := range p.Data {
				if err := ctx.Err(); err != nil {
					return r, err
				}
				r.Lidos++
				c.item(ctx, raw, &r)
			}
			c.Log.Info("página coletada", "ano", ano, "pagina", pag, "de", p.TotalPaginas, "itens", len(p.Data))
			if p.Empty || len(p.Data) == 0 || pag >= p.TotalPaginas {
				break
			}
		}
	}
	return r, nil
}

func (c *Coletor) item(ctx context.Context, raw json.RawMessage, r *Resumo) {
	mascarado, err := pncp.MascararBruto(raw)
	if err != nil {
		r.Rejeitados++
		c.Log.Warn("registro rejeitado (máscara)", "erro", err)
		return
	}
	k, err := pncp.Normalizar(mascarado)
	if err != nil {
		r.Rejeitados++
		c.Log.Warn("registro rejeitado (normalização)", "erro", err)
		return
	}
	c.enriquecer(ctx, k, r)
	alterado, err := c.Repo.SalvarContrato(ctx, mascarado, k)
	if err != nil {
		r.Rejeitados++
		c.Log.Error("falha ao gravar", "contrato", k.NumeroControlePNCP, "erro", err)
		return
	}
	if alterado {
		r.Gravados++
	} else {
		r.Inalterados++
	}
	// Alertas são reavaliados sempre (regras são puras e baratas): assim uma nova
	// versão de regra vale para contratos antigos. O repositório só escreve se mudou.
	as := regras.Avaliar(*k)
	if err := c.Repo.SubstituirAlertas(ctx, k.NumeroControlePNCP, as); err != nil {
		c.Log.Error("falha ao gravar alertas", "contrato", k.NumeroControlePNCP, "erro", err)
		return
	}
	r.Alertas += len(as)
}

// enriquecer preenche a modalidade do contrato a partir da compra associada. Nunca
// derruba a coleta: sem a compra, a modalidade fica desconhecida e a regra usa o prazo maior.
func (c *Coletor) enriquecer(ctx context.Context, k *contrato.Contrato, r *Resumo) {
	if k.CompraNumeroControle == "" {
		r.SemCompra++
		return
	}
	id, ok := pncp.ParseControleCompra(k.CompraNumeroControle)
	if !ok {
		r.ComprasInvalidas++
		c.Log.Warn("compra com identificação inválida", "contrato", k.NumeroControlePNCP)
		return
	}
	comp, achou := c.memo[k.CompraNumeroControle]
	if achou {
		r.ComprasReaproveitadas++
	} else {
		var definitivo bool
		comp, definitivo = c.resolverCompra(ctx, k, id, r)
		if definitivo {
			c.memo[k.CompraNumeroControle] = comp
		}
	}
	if comp != nil {
		k.ModalidadeID, k.ModalidadeNome = comp.ModalidadeID, comp.ModalidadeNome
		k.Contratacao = contrato.ContratacaoDaModalidade(comp.ModalidadeID)
	}
}

// resolverCompra devolve a compra (ou nil) e se o resultado é definitivo para esta execução
// (sucesso, 404 ou dado inválido). Falha transitória não é definitiva: outro contrato da
// mesma compra tenta de novo, até o limite de falhas seguidas.
func (c *Coletor) resolverCompra(ctx context.Context, k *contrato.Contrato, id pncp.IDCompra, r *Resumo) (*contrato.Compra, bool) {
	num := k.CompraNumeroControle
	if guardada, err := c.Repo.ObterCompra(ctx, num); err != nil {
		c.Log.Error("falha ao ler compra", "compra", num, "erro", err)
		r.ComprasFalhas++
		return nil, false
	} else if guardada != nil {
		r.ComprasReaproveitadas++
		return guardada, true
	}
	if c.desiste {
		r.ComprasFalhas++
		return nil, false
	}
	raw, err := c.Fonte.Compra(ctx, id.CNPJ, id.Ano, id.Sequencial)
	switch {
	case errors.Is(err, pncp.ErrNaoEncontrado):
		r.ComprasNaoEncontradas++
		c.falhas = 0
		c.Log.Warn("compra não encontrada no PNCP", "compra", num)
		return nil, true
	case err != nil:
		r.ComprasFalhas++
		c.falhas++
		c.Log.Warn("falha ao buscar compra", "compra", num, "erro", err)
		if c.falhas >= maxFalhasSeguidas {
			c.desiste = true
			c.Log.Error("muitas falhas seguidas; não busco mais compras nesta execução", "falhas", c.falhas)
		}
		return nil, false
	}
	c.falhas = 0
	r.ComprasBuscadas++
	mascarado, err := pncp.MascararBrutoCompra(raw)
	if err != nil {
		r.ComprasInvalidas++
		c.Log.Warn("compra rejeitada (máscara)", "compra", num, "erro", err)
		return nil, true
	}
	comp, err := pncp.NormalizarCompra(mascarado)
	if err != nil {
		r.ComprasInvalidas++
		c.Log.Warn("compra rejeitada (normalização)", "compra", num, "erro", err)
		return nil, true
	}
	comp.NumeroControle = num
	if _, err := c.Repo.SalvarCompra(ctx, num, id.CNPJ, id.Ano, id.Sequencial, *comp, mascarado); err != nil {
		c.Log.Error("falha ao gravar compra", "compra", num, "erro", err)
		r.ComprasFalhas++
		return nil, false
	}
	return comp, true
}

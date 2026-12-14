// Package coleta orquestra a coleta de contratos do PNCP: busca, mascara (LGPD),
// normaliza, grava e reavalia alertas. Segura para reexecução.
package coleta

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/jonasrosa-eng-software/fiscaliza-jf/internal/contrato"
	"github.com/jonasrosa-eng-software/fiscaliza-jf/internal/pncp"
	"github.com/jonasrosa-eng-software/fiscaliza-jf/internal/regras"
)

type Fonte interface {
	Contratos(ctx context.Context, cnpj string, ini, fim time.Time, pagina, tamanho int) (*pncp.Pagina, error)
}

type Repositorio interface {
	SalvarContrato(ctx context.Context, bruto json.RawMessage, c *contrato.Contrato) (bool, error)
	SubstituirAlertas(ctx context.Context, numero string, as []regras.Alerta) error
}

type Resumo struct {
	Lidos, Gravados, Inalterados, Rejeitados, Alertas int
}

type Coletor struct {
	Fonte   Fonte
	Repo    Repositorio
	CNPJ    string
	Tamanho int // itens por página
	Log     *slog.Logger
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
	for ano := anoIni; ano <= anoFim; ano++ {
		ini := time.Date(ano, 1, 1, 0, 0, 0, 0, time.UTC)
		fim := time.Date(ano, 12, 31, 0, 0, 0, 0, time.UTC)
		for pag := 1; ; pag++ {
			p, err := c.Fonte.Contratos(ctx, c.CNPJ, ini, fim, pag, c.Tamanho)
			if err != nil {
				return r, fmt.Errorf("ano %d página %d: %w", ano, pag, err)
			}
			for _, raw := range p.Data {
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

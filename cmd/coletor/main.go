// Programa coletor: baixa os contratos do órgão no PNCP e grava no banco.
// Uso: coletor [-de 2021] [-ate <ano atual>]
package main

import (
	"context"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jonasrosa-eng-software/fiscaliza-jf/internal/coleta"
	"github.com/jonasrosa-eng-software/fiscaliza-jf/internal/config"
	"github.com/jonasrosa-eng-software/fiscaliza-jf/internal/pncp"
	"github.com/jonasrosa-eng-software/fiscaliza-jf/internal/store"
	"github.com/jonasrosa-eng-software/fiscaliza-jf/migrations"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	de := flag.Int("de", 2021, "ano inicial (a Lei 14.133 é de 2021)")
	ate := flag.Int("ate", time.Now().Year(), "ano final")
	flag.Parse()
	if err := run(log, *de, *ate); err != nil {
		log.Error("falha", "erro", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger, de, ate int) error {
	cfg, err := config.Carregar()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	st, err := store.Abrir(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer st.Fechar()
	if _, err := st.Migrar(ctx, migrations.FS); err != nil {
		return err
	}
	c := &coleta.Coletor{Fonte: pncp.New(cfg.PNCPBaseURL), Repo: st, CNPJ: cfg.CNPJOrgao, Log: log}
	r, err := c.Executar(ctx, de, ate)
	log.Info("coleta finalizada", "lidos", r.Lidos, "gravados", r.Gravados, "inalterados", r.Inalterados,
		"rejeitados", r.Rejeitados, "alertas", r.Alertas,
		"compras_buscadas", r.ComprasBuscadas, "compras_reaproveitadas", r.ComprasReaproveitadas,
		"sem_compra", r.SemCompra, "compras_nao_encontradas", r.ComprasNaoEncontradas,
		"compras_invalidas", r.ComprasInvalidas, "compras_falhas", r.ComprasFalhas)
	return err
}

// Programa ingestor: baixa os arquivos dos contratos no PNCP e os indexa para a busca (RAG).
//
//	docker compose run --rm ingestor -ano 2024 -limite 50
//
// Só texto já mascarado (LGPD) é gravado ou enviado ao provedor de embeddings.
package main

import (
	"context"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/jonasrosa-eng-software/fiscaliza-jf/internal/config"
	"github.com/jonasrosa-eng-software/fiscaliza-jf/internal/pncp"
	"github.com/jonasrosa-eng-software/fiscaliza-jf/internal/rag"
	"github.com/jonasrosa-eng-software/fiscaliza-jf/internal/store"
	"github.com/jonasrosa-eng-software/fiscaliza-jf/migrations"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(log); err != nil {
		log.Error("falha", "erro", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	ano := flag.Int("ano", 0, "só contratos deste ano (0 = todos)")
	limite := flag.Int("limite", 100, "máximo de contratos nesta execução")
	reindexar := flag.Bool("reindexar", false, "reprocessa mesmo o que já está indexado (ao trocar de modelo)")
	flag.Parse()
	if *limite < 1 || *limite > 100000 {
		return flag.ErrHelp
	}

	cfg, err := config.Carregar()
	if err != nil {
		return err
	}
	emb, err := rag.EmbedderDoAmbiente()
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
	cs, err := st.ContratosParaIngestao(ctx, *ano, *limite)
	if err != nil {
		return err
	}
	g := &rag.Ingestor{
		Repo: st, Fonte: pncp.NovoClienteArquivos(os.Getenv("PNCP_ARQUIVOS_URL")),
		Extrator: rag.PDFouZIP{PDF: rag.PDFToText{}}, Emb: emb, Chunk: rag.ChunkPadrao, Log: log, Reindexar: *reindexar,
	}
	log.Info("ingestão iniciada", "contratos", len(cs), "modelo", emb.Modelo())
	r, err := g.IngerirContratos(ctx, cs)
	log.Info("ingestão terminada", "indexados", r.Indexados, "inalterados", r.Inalterados, "sem_texto", r.SemTexto,
		"falhas", r.Falhas, "trechos", r.Trechos, "pii_mascarada", r.PIIMascarada)
	return err
}

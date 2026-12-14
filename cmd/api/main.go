// Programa api: servidor HTTP somente leitura.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/jonasrosa-eng-software/fiscaliza-jf/internal/api"
	"github.com/jonasrosa-eng-software/fiscaliza-jf/internal/config"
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
	servidor := &api.Servidor{Dados: st, Log: log}
	// A busca do RAG só liga se um provedor de embeddings foi configurado de propósito.
	if os.Getenv("EMBEDDING_PROVIDER") != "" {
		emb, err := rag.EmbedderDoAmbiente()
		if err != nil {
			return err
		}
		b := &rag.Buscador{Repo: st, Emb: emb}
		if v := os.Getenv("RAG_MIN_SIMILARIDADE"); v != "" {
			if b.MinSimilaridade, err = strconv.ParseFloat(v, 64); err != nil || b.MinSimilaridade < 0 || b.MinSimilaridade > 1 {
				return errors.New("RAG_MIN_SIMILARIDADE deve estar entre 0 e 1")
			}
		}
		servidor.Busca = b
		log.Info("busca RAG habilitada", "modelo", emb.Modelo())
	}
	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           servidor.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 16,
	}
	go func() {
		<-ctx.Done()
		c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(c)
	}()
	log.Info("api no ar", "addr", cfg.Addr)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

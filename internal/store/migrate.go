package store

import (
	"context"
	"fmt"
	"io/fs"
	"sort"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
)

const lockMigracao = 727001 // advisory lock: impede duas migrações simultâneas

// Migrar aplica, em ordem, os arquivos NNNN_nome.up.sql ainda não aplicados.
// Cada migração roda em uma transação. Apenas "para frente": sem rollback automático.
func (s *Store) Migrar(ctx context.Context, fsys fs.FS) ([]int, error) {
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1)", lockMigracao); err != nil {
		return nil, err
	}
	defer func() { _, _ = conn.Exec(context.Background(), "SELECT pg_advisory_unlock($1)", lockMigracao) }()

	if _, err := conn.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		versao INT PRIMARY KEY, aplicada_em TIMESTAMPTZ NOT NULL DEFAULT now())`); err != nil {
		return nil, err
	}
	nomes, err := fs.Glob(fsys, "*.up.sql")
	if err != nil {
		return nil, err
	}
	sort.Strings(nomes)
	var aplicadas []int
	for _, nome := range nomes {
		v, err := strconv.Atoi(strings.SplitN(nome, "_", 2)[0])
		if err != nil {
			return aplicadas, fmt.Errorf("migração %q: nome deve começar com número", nome)
		}
		var ja bool
		if err := conn.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE versao=$1)", v).Scan(&ja); err != nil {
			return aplicadas, err
		}
		if ja {
			continue
		}
		sql, err := fs.ReadFile(fsys, nome)
		if err != nil {
			return aplicadas, err
		}
		if err := aplicarMigracao(ctx, conn, v, string(sql)); err != nil {
			return aplicadas, fmt.Errorf("migração %s: %w", nome, err)
		}
		aplicadas = append(aplicadas, v)
	}
	return aplicadas, nil
}

func aplicarMigracao(ctx context.Context, conn interface {
	Begin(context.Context) (pgx.Tx, error)
}, v int, sql string) error {
	tx, err := conn.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, sql); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "INSERT INTO schema_migrations(versao) VALUES($1)", v); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

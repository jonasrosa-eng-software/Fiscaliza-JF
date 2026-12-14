// Package migrations embute os arquivos SQL de migração.
package migrations

import "embed"

//go:embed *.up.sql
var FS embed.FS

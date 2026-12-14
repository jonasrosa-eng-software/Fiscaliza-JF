package main

import (
	"os"
	"strings"
	"testing"
)

// Regressão: com `command:`, `docker compose run coletor -de 2024` substituía o
// comando e falhava ("-de": executable file not found). Os serviços precisam
// usar `entrypoint:` para aceitar flags extras.
func TestComposeUsaEntrypointParaAceitarFlags(t *testing.T) {
	b, err := os.ReadFile("../../docker-compose.yml")
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if !strings.Contains(s, `entrypoint: ["/app/coletor"]`) {
		t.Error("serviço coletor deve usar entrypoint, não command")
	}
	if strings.Contains(s, `command: ["/app/coletor"]`) {
		t.Error("command no coletor impede passar flags via docker compose run")
	}
}

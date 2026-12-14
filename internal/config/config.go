// Package config lê a configuração do ambiente. Segredos só por variável de ambiente.
package config

import (
	"fmt"
	"os"
	"regexp"
)

const CNPJPrefeituraJF = "18338178000102"

type Config struct {
	DatabaseURL string
	Addr        string
	CNPJOrgao   string
	PNCPBaseURL string
}

var reCNPJ = regexp.MustCompile(`^\d{14}$`)

func Carregar() (Config, error) {
	c := Config{
		DatabaseURL: os.Getenv("DATABASE_URL"),
		Addr:        getenv("ADDR", ":8080"),
		CNPJOrgao:   getenv("CNPJ_ORGAO", CNPJPrefeituraJF),
		PNCPBaseURL: os.Getenv("PNCP_BASE_URL"),
	}
	if c.DatabaseURL == "" {
		return c, fmt.Errorf("DATABASE_URL é obrigatório")
	}
	if !reCNPJ.MatchString(c.CNPJOrgao) {
		return c, fmt.Errorf("CNPJ_ORGAO deve ter 14 dígitos, sem pontuação")
	}
	return c, nil
}

func getenv(k, padrao string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return padrao
}

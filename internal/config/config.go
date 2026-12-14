// Package config lê a configuração do ambiente. Segredos só por variável de ambiente.
package config

import (
	"fmt"
	"os"
	"regexp"
	"strconv"
)

const CNPJPrefeituraJF = "18338178000102"

type Config struct {
	DatabaseURL string
	Addr        string
	CNPJOrgao   string
	PNCPBaseURL string
	// PNCPReqPorSeg é o ritmo máximo de chamadas ao PNCP (padrão 0,5/s: o PNCP devolveu
	// 429 em 2 req/s na coleta de compras).
	PNCPReqPorSeg float64
}

var reCNPJ = regexp.MustCompile(`^\d{14}$`)

func Carregar() (Config, error) {
	c := Config{
		DatabaseURL: os.Getenv("DATABASE_URL"),
		Addr:        getenv("ADDR", ":8080"),
		CNPJOrgao:   getenv("CNPJ_ORGAO", CNPJPrefeituraJF),
		PNCPBaseURL: os.Getenv("PNCP_BASE_URL"),
	}
	c.PNCPReqPorSeg = 0.5
	if v := os.Getenv("PNCP_REQ_POR_SEG"); v != "" {
		f, err := strconv.ParseFloat(v, 64)
		if err != nil || f <= 0 || f > 10 {
			return c, fmt.Errorf("PNCP_REQ_POR_SEG deve estar entre 0 (exclusivo) e 10")
		}
		c.PNCPReqPorSeg = f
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

// Package pncp é o cliente da API de consulta do PNCP (somente leitura).
//
// ATENÇÃO: o formato dos campos abaixo segue a documentação pública da API
// (https://pncp.gov.br/api/consulta/swagger-ui/index.html). Os testes usam
// fixtures escritas a partir dela; a validação contra o PNCP real ainda
// precisa ser feita (ver docs/pncp.md).
package pncp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"golang.org/x/time/rate"
)

const BaseURLPadrao = "https://pncp.gov.br/api/consulta/v1"

// Pagina é uma página de resultados; Data guarda o JSON bruto de cada contrato.
type Pagina struct {
	Data            []json.RawMessage `json:"data"`
	TotalRegistros  int               `json:"totalRegistros"`
	TotalPaginas    int               `json:"totalPaginas"`
	NumeroPagina    int               `json:"numeroPagina"`
	PaginasRestante int               `json:"paginasRestantes"`
	Empty           bool              `json:"empty"`
}

// Client faz chamadas com limite de taxa e repetição com backoff.
type Client struct {
	BaseURL      string
	HTTP         *http.Client
	Limiter      *rate.Limiter
	MaxTentativa int
	Espera       func(ctx context.Context, d time.Duration) error // injetável em testes
	UserAgent    string
}

func New(baseURL string) *Client {
	if baseURL == "" {
		baseURL = BaseURLPadrao
	}
	return &Client{
		BaseURL:      baseURL,
		HTTP:         &http.Client{Timeout: 60 * time.Second},
		Limiter:      rate.NewLimiter(rate.Limit(2), 1), // 2 req/s, conservador
		MaxTentativa: 5,
		Espera:       dormir,
		UserAgent:    "fiscaliza-jf-coletor/0.1 (controle social)",
	}
}

func dormir(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// Contratos busca uma página de contratos de um órgão por data de publicação.
func (c *Client) Contratos(ctx context.Context, cnpjOrgao string, ini, fim time.Time, pagina, tamanho int) (*Pagina, error) {
	q := url.Values{}
	q.Set("dataInicial", ini.Format("20060102"))
	q.Set("dataFinal", fim.Format("20060102"))
	q.Set("cnpjOrgao", cnpjOrgao)
	q.Set("pagina", strconv.Itoa(pagina))
	q.Set("tamanhoPagina", strconv.Itoa(tamanho))
	u := c.BaseURL + "/contratos?" + q.Encode()

	var ultimo error
	for t := 0; t < c.MaxTentativa; t++ {
		if t > 0 {
			if err := c.Espera(ctx, backoff(t)); err != nil {
				return nil, err
			}
		}
		if err := c.Limiter.Wait(ctx); err != nil {
			return nil, err
		}
		p, retry, err := c.uma(ctx, u)
		if err == nil {
			return p, nil
		}
		ultimo = err
		if !retry {
			return nil, err
		}
	}
	return nil, fmt.Errorf("pncp: esgotou %d tentativas: %w", c.MaxTentativa, ultimo)
}

func backoff(t int) time.Duration { return time.Duration(1<<uint(t)) * time.Second }

func (c *Client) uma(ctx context.Context, u string) (*Pagina, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, false, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", c.UserAgent)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, false, ctx.Err()
		}
		return nil, true, err // erro de rede: tenta de novo
	}
	defer func() { _ = resp.Body.Close() }()
	switch {
	case resp.StatusCode == http.StatusNoContent:
		return &Pagina{Empty: true}, false, nil
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		return nil, true, fmt.Errorf("pncp: HTTP %d", resp.StatusCode)
	case resp.StatusCode != http.StatusOK:
		return nil, false, fmt.Errorf("pncp: HTTP %d inesperado", resp.StatusCode)
	}
	var p Pagina
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<20)).Decode(&p); err != nil {
		return nil, true, fmt.Errorf("pncp: JSON inválido: %w", err)
	}
	return &p, false, nil
}

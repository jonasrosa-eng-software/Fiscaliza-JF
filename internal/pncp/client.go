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
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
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
		Limiter:      rate.NewLimiter(rate.Limit(0.5), 1), // 1 req a cada 2 s: em 2 req/s o PNCP deu 429
		MaxTentativa: 7,                                   // esperas de 2, 4, 8, 16, 32 e 60 s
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

// ErrNaoEncontrado indica que o PNCP respondeu 404 (ou 204) para um recurso pontual.
var ErrNaoEncontrado = errors.New("pncp: recurso não encontrado")

// Contratos busca uma página de contratos de um órgão por data de publicação.
func (c *Client) Contratos(ctx context.Context, cnpjOrgao string, ini, fim time.Time, pagina, tamanho int) (*Pagina, error) {
	q := url.Values{}
	q.Set("dataInicial", ini.Format("20060102"))
	q.Set("dataFinal", fim.Format("20060102"))
	q.Set("cnpjOrgao", cnpjOrgao)
	q.Set("pagina", strconv.Itoa(pagina))
	q.Set("tamanhoPagina", strconv.Itoa(tamanho))
	corpo, err := c.obter(ctx, c.BaseURL+"/contratos?"+q.Encode())
	if errors.Is(err, errSemConteudo) {
		return &Pagina{Empty: true}, nil
	}
	if err != nil {
		return nil, err
	}
	var p Pagina
	if err := json.Unmarshal(corpo, &p); err != nil {
		return nil, fmt.Errorf("pncp: JSON inválido: %w", err)
	}
	return &p, nil
}

// Compra busca a compra (contratação) associada a um contrato e devolve o JSON bruto,
// AINDA NÃO mascarado (use MascararBrutoCompra antes de persistir). Devolve
// ErrNaoEncontrado se o PNCP não a tem. O endpoint é o de consulta
// (/orgaos/{cnpj}/compras/{ano}/{sequencial}); o /api/pncp/v1 responde 301.
func (c *Client) Compra(ctx context.Context, cnpj string, ano, seq int) (json.RawMessage, error) {
	if len(cnpj) != 14 || ano <= 0 || seq <= 0 {
		return nil, fmt.Errorf("pncp: identificação de compra inválida")
	}
	u := fmt.Sprintf("%s/orgaos/%s/compras/%d/%d", c.BaseURL, url.PathEscape(cnpj), ano, seq)
	corpo, err := c.obter(ctx, u)
	if errors.Is(err, errSemConteudo) {
		return nil, ErrNaoEncontrado
	}
	if err != nil {
		return nil, err
	}
	if !json.Valid(corpo) {
		return nil, fmt.Errorf("pncp: JSON de compra inválido")
	}
	return corpo, nil
}

var (
	errSemConteudo = errors.New("sem conteúdo")
	errRetentavel  = errors.New("retentável")
)

// obter faz GET com limite de taxa e repetição com espera crescente em erro de rede,
// 429 e 5xx (respeitando Retry-After, até 60 s). 204 e 404 viram errSemConteudo /
// ErrNaoEncontrado respectivamente; outros 4xx não são repetidos.
func (c *Client) obter(ctx context.Context, u string) ([]byte, error) {
	var ultimo error
	var espera time.Duration
	for t := 0; t < c.MaxTentativa; t++ {
		if t > 0 {
			if b := backoff(t); b > espera {
				espera = b
			}
			if err := c.Espera(ctx, espera); err != nil {
				return nil, err
			}
		}
		if err := c.Limiter.Wait(ctx); err != nil {
			return nil, err
		}
		corpo, ra, err := c.uma(ctx, u)
		if err == nil {
			return corpo, nil
		}
		if !errors.Is(err, errRetentavel) {
			return nil, err
		}
		ultimo, espera = err, ra
	}
	return nil, fmt.Errorf("pncp: esgotou %d tentativas: %w", c.MaxTentativa, ultimo)
}

func backoff(t int) time.Duration {
	return min(time.Duration(1<<min(t, 6))*time.Second, 60*time.Second)
}

// retryAfter lê Retry-After em segundos (limitado a 60 s); 0 se ausente ou inválido.
func retryAfter(h string) time.Duration {
	n, err := strconv.Atoi(strings.TrimSpace(h))
	if err != nil || n <= 0 {
		return 0
	}
	return min(time.Duration(n)*time.Second, 60*time.Second)
}

func (c *Client) uma(ctx context.Context, u string) ([]byte, time.Duration, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", c.UserAgent)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, 0, ctx.Err()
		}
		return nil, 0, fmt.Errorf("%w: %w", errRetentavel, err) // erro de rede: tenta de novo
	}
	defer func() { _ = resp.Body.Close() }()
	switch {
	case resp.StatusCode == http.StatusNoContent:
		return nil, 0, errSemConteudo
	case resp.StatusCode == http.StatusNotFound:
		return nil, 0, ErrNaoEncontrado
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		return nil, retryAfter(resp.Header.Get("Retry-After")), fmt.Errorf("%w: HTTP %d", errRetentavel, resp.StatusCode)
	case resp.StatusCode != http.StatusOK:
		return nil, 0, fmt.Errorf("pncp: HTTP %d inesperado", resp.StatusCode)
	}
	corpo, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return nil, 0, fmt.Errorf("%w: leitura: %w", errRetentavel, err)
	}
	return corpo, 0, nil
}

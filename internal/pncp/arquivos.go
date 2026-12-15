package pncp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"time"

	"golang.org/x/time/rate"
)

// BaseArquivosPadrao é a API de integração do PNCP, que serve os arquivos dos contratos.
// ATENÇÃO: caminhos e campos seguem o manual do PNCP (seções de documentos); a validação
// contra o PNCP real é feita à parte (ver docs/rag-decisoes.md).
const BaseArquivosPadrao = "https://pncp.gov.br/pncp-api/v1"

// MaxArquivoBytes limita o download (arquivo hostil/gigante).
const MaxArquivoBytes = 50 << 20

// Arquivo descreve um documento anexado a um contrato. O campo "url" devolvido pelo
// PNCP é IGNORADO de propósito: o download usa só a URL montada aqui (anti-SSRF).
type Arquivo struct {
	SequencialDocumento int    `json:"sequencialDocumento"`
	Titulo              string `json:"titulo"`
	TipoDocumentoID     int    `json:"tipoDocumentoId"`
	TipoDocumentoNome   string `json:"tipoDocumentoNome"`
	Ativo               *bool  `json:"ativo"`
}

// ClienteArquivos lista e baixa arquivos de contratos.
type ClienteArquivos struct {
	BaseURL   string
	HTTP      *http.Client
	Limiter   *rate.Limiter
	MaxTent   int
	Espera    func(ctx context.Context, d time.Duration) error
	UserAgent string
}

var reCNPJ14 = regexp.MustCompile(`^\d{14}$`)

func NovoClienteArquivos(base string) *ClienteArquivos {
	if base == "" {
		base = BaseArquivosPadrao
	}
	host := ""
	if u, err := url.Parse(base); err == nil {
		host = u.Host
	}
	return &ClienteArquivos{
		BaseURL: base,
		HTTP: &http.Client{Timeout: 120 * time.Second,
			// só segue redirecionamento dentro do mesmo host
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 3 || req.URL.Host != host {
					return errors.New("pncp: redirecionamento não permitido")
				}
				return nil
			}},
		Limiter:   rate.NewLimiter(rate.Limit(1), 1),
		MaxTent:   4,
		Espera:    dormir,
		UserAgent: "fiscaliza-jf-ingestor/0.1 (controle social)",
	}
}

func (c *ClienteArquivos) caminho(cnpj string, ano, seq int, sufixo string) (string, error) {
	if !reCNPJ14.MatchString(cnpj) || ano < 2000 || ano > 2100 || seq < 1 {
		return "", errors.New("pncp: identificação de contrato inválida")
	}
	return fmt.Sprintf("%s/orgaos/%s/contratos/%d/%d/arquivos%s", c.BaseURL, cnpj, ano, seq, sufixo), nil
}

// Listar devolve os arquivos ativos do contrato (lista vazia se não houver).
func (c *ClienteArquivos) Listar(ctx context.Context, cnpj string, ano, seq int) ([]Arquivo, error) {
	u, err := c.caminho(cnpj, ano, seq, "")
	if err != nil {
		return nil, err
	}
	corpo, status, err := c.obter(ctx, u, 8<<20)
	if err != nil {
		return nil, err
	}
	if status == http.StatusNoContent || status == http.StatusNotFound {
		return nil, nil
	}
	var lista []Arquivo
	if err := json.Unmarshal(corpo, &lista); err != nil {
		var env struct {
			Documentos []Arquivo `json:"documentos"`
		}
		if err2 := json.Unmarshal(corpo, &env); err2 != nil {
			return nil, errors.New("pncp: lista de arquivos com formato inesperado")
		}
		lista = env.Documentos
	}
	out := lista[:0]
	for _, a := range lista {
		if a.SequencialDocumento > 0 && (a.Ativo == nil || *a.Ativo) {
			out = append(out, a)
		}
	}
	return out, nil
}

// Baixar devolve os bytes do arquivo; erro se passar de MaxArquivoBytes.
func (c *ClienteArquivos) Baixar(ctx context.Context, cnpj string, ano, seq, seqDoc int) ([]byte, error) {
	if seqDoc < 1 {
		return nil, errors.New("pncp: sequencial de documento inválido")
	}
	u, err := c.caminho(cnpj, ano, seq, fmt.Sprintf("/%d", seqDoc))
	if err != nil {
		return nil, err
	}
	corpo, status, err := c.obter(ctx, u, MaxArquivoBytes)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("pncp: arquivo indisponível (HTTP %d)", status)
	}
	return corpo, nil
}

// URLFonte é o link oficial do contrato no portal (base da citação).
func URLFonte(cnpj string, ano, seq int) string {
	return fmt.Sprintf("https://pncp.gov.br/app/contratos/%s/%d/%d", cnpj, ano, seq)
}

func (c *ClienteArquivos) obter(ctx context.Context, u string, limite int64) ([]byte, int, error) {
	var ultimo error
	for t := 0; t < c.MaxTent; t++ {
		if t > 0 {
			if err := c.Espera(ctx, backoff(t)); err != nil {
				return nil, 0, err
			}
		}
		if err := c.Limiter.Wait(ctx); err != nil {
			return nil, 0, err
		}
		b, st, retry, err := c.uma(ctx, u, limite)
		if err == nil {
			return b, st, nil
		}
		ultimo = err
		if !retry {
			return nil, 0, err
		}
	}
	return nil, 0, fmt.Errorf("pncp: esgotou %d tentativas: %w", c.MaxTent, ultimo)
}

func (c *ClienteArquivos) uma(ctx context.Context, u string, limite int64) ([]byte, int, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, 0, false, err
	}
	req.Header.Set("User-Agent", c.UserAgent)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, 0, false, ctx.Err()
		}
		return nil, 0, true, errors.New("pncp: falha de rede")
	}
	defer func() { _ = resp.Body.Close() }()
	switch {
	case resp.StatusCode == http.StatusNoContent || resp.StatusCode == http.StatusNotFound:
		return nil, resp.StatusCode, false, nil
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		return nil, 0, true, fmt.Errorf("pncp: HTTP %d", resp.StatusCode)
	case resp.StatusCode != http.StatusOK:
		return nil, 0, false, fmt.Errorf("pncp: HTTP %d inesperado", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, limite+1))
	if err != nil {
		return nil, 0, true, errors.New("pncp: leitura interrompida")
	}
	if int64(len(b)) > limite {
		return nil, 0, false, fmt.Errorf("pncp: arquivo maior que %d bytes", limite)
	}
	return b, http.StatusOK, false, nil
}

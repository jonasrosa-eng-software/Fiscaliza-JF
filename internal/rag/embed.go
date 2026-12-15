package rag

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
	"unicode"

	"github.com/jonasrosa-eng-software/fiscaliza-jf/internal/lgpd"
)

// Dim é a dimensão fixa dos vetores (coluna vector(1024)). Um provedor que devolva
// outra dimensão é rejeitado, nunca truncado nem preenchido.
const Dim = 1024

// Embedder gera vetores a partir de texto JÁ MASCARADO.
type Embedder interface {
	// Modelo identifica nome+versão; é gravado junto do vetor e filtrado na busca.
	Modelo() string
	// Embed devolve um vetor de Dim posições, normalizável, por texto, na mesma ordem.
	Embed(ctx context.Context, textos []string) ([][]float32, error)
}

// ErrEmbeddingRecusado: o provedor rejeitou a entrada (HTTP 4xx). É problema daquele
// documento, não do serviço: a ingestão registra falha no documento e segue.
var ErrEmbeddingRecusado = errors.New("embeddings: entrada recusada pelo provedor")

// ---- Fake determinístico (testes e desenvolvimento) ----

// Fake gera vetores por "feature hashing" de palavras: determinístico, sem rede, e
// textos com palavras em comum ficam próximos. NÃO tem qualidade semântica real; não
// use em produção (a configuração exige pedir o fake explicitamente).
type Fake struct{}

const ModeloFake = "fake-hash-v1"

func (Fake) Modelo() string { return ModeloFake }

func (Fake) Embed(_ context.Context, textos []string) ([][]float32, error) {
	out := make([][]float32, len(textos))
	for i, t := range textos {
		out[i] = vetorFake(t)
	}
	return out, nil
}

func vetorFake(t string) []float32 {
	v := make([]float32, Dim)
	palavras := strings.FieldsFunc(strings.ToLower(t), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	for _, p := range palavras {
		h := fnv.New64a()
		_, _ = h.Write([]byte(p))
		s := h.Sum64()
		sinal := float32(1)
		if s&1 == 1 {
			sinal = -1
		}
		v[(s>>1)%Dim] += sinal
	}
	return normalizar(v)
}

func normalizar(v []float32) []float32 {
	var n float64
	for _, x := range v {
		n += float64(x) * float64(x)
	}
	if n == 0 {
		v[0] = 1 // vetor nulo não tem cosseno definido
		return v
	}
	n = math.Sqrt(n)
	for i := range v {
		v[i] = float32(float64(v[i]) / n)
	}
	return v
}

// ---- Provedor HTTP compatível com a API de embeddings da OpenAI ----

// HTTPEmbedder fala o protocolo POST {base}/embeddings {model, input[]} → data[].embedding,
// aceito por OpenAI, Ollama (/v1), vLLM, LiteLLM, etc.
type HTTPEmbedder struct {
	Base    string
	Nome    string
	APIKey  string // nunca logada
	Cliente *http.Client
	Lote    int
	Tentat  int
	Espera  func(ctx context.Context, d time.Duration) error
}

func (h *HTTPEmbedder) Modelo() string { return h.Nome }

func (h *HTTPEmbedder) Embed(ctx context.Context, textos []string) ([][]float32, error) {
	lote := h.Lote
	if lote <= 0 {
		lote = 16
	}
	var out [][]float32
	for i := 0; i < len(textos); i += lote {
		f := min(i+lote, len(textos))
		vs, err := h.lote(ctx, textos[i:f])
		if err != nil {
			return nil, err
		}
		out = append(out, vs...)
	}
	return out, nil
}

type reqEmb struct {
	Model string   `json:"model"`
	Input []string `json:"input"`
}
type respEmb struct {
	Data []struct {
		Index     int       `json:"index"`
		Embedding []float32 `json:"embedding"`
	} `json:"data"`
}

func (h *HTTPEmbedder) lote(ctx context.Context, textos []string) ([][]float32, error) {
	corpo, _ := json.Marshal(reqEmb{Model: h.Nome, Input: textos})
	tent := h.Tentat
	if tent <= 0 {
		tent = 4
	}
	var ultimo error
	for t := 0; t < tent; t++ {
		if t > 0 {
			d := time.Duration(1<<t) * time.Second
			if h.Espera != nil {
				if err := h.Espera(ctx, d); err != nil {
					return nil, err
				}
			} else {
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-time.After(d):
				}
			}
		}
		vs, retry, err := h.uma(ctx, corpo, len(textos))
		if err == nil {
			return vs, nil
		}
		ultimo = err
		if !retry {
			return nil, err
		}
	}
	return nil, fmt.Errorf("embeddings: esgotou %d tentativas: %w", tent, ultimo)
}

func (h *HTTPEmbedder) uma(ctx context.Context, corpo []byte, n int) ([][]float32, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(h.Base, "/")+"/embeddings", bytes.NewReader(corpo))
	if err != nil {
		return nil, false, err
	}
	req.Header.Set("Content-Type", "application/json")
	if h.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+h.APIKey)
	}
	cli := h.Cliente
	if cli == nil {
		cli = &http.Client{Timeout: 120 * time.Second}
	}
	resp, err := cli.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, false, ctx.Err()
		}
		return nil, true, errors.New("embeddings: falha de rede") // sem detalhes da URL/chave
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		return nil, true, fmt.Errorf("embeddings: HTTP %d", resp.StatusCode)
	}
	if resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusRequestEntityTooLarge || resp.StatusCode == http.StatusUnprocessableEntity {
		return nil, false, fmt.Errorf("%w: HTTP %d: %s", ErrEmbeddingRecusado, resp.StatusCode, mensagemDeErro(resp.Body))
	}
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		return nil, false, fmt.Errorf("embeddings: HTTP %d", resp.StatusCode)
	}
	var r respEmb
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<20)).Decode(&r); err != nil {
		return nil, false, errors.New("embeddings: resposta inválida")
	}
	if len(r.Data) != n {
		return nil, false, fmt.Errorf("embeddings: esperava %d vetores, veio %d", n, len(r.Data))
	}
	out := make([][]float32, n)
	for _, d := range r.Data {
		if d.Index < 0 || d.Index >= n || out[d.Index] != nil {
			return nil, false, errors.New("embeddings: índices inválidos na resposta")
		}
		if len(d.Embedding) != Dim {
			return nil, false, fmt.Errorf("embeddings: dimensão %d, esperado %d (use um modelo de %d dimensões)", len(d.Embedding), Dim, Dim)
		}
		for _, x := range d.Embedding {
			if math.IsNaN(float64(x)) || math.IsInf(float64(x), 0) {
				return nil, false, errors.New("embeddings: valor inválido (NaN/Inf)")
			}
		}
		out[d.Index] = d.Embedding
	}
	return out, false, nil
}

// mensagemDeErro extrai só o campo de mensagem do erro do provedor (formato OpenAI/Ollama),
// curto e mascarado, para o log ajudar no diagnóstico sem expor texto de documento.
func mensagemDeErro(r io.Reader) string {
	b, _ := io.ReadAll(io.LimitReader(r, 16<<10))
	var e struct {
		Error json.RawMessage `json:"error"`
	}
	msg := "(sem detalhe)"
	if json.Unmarshal(b, &e) == nil && len(e.Error) > 0 {
		var o struct {
			Message string `json:"message"`
		}
		var s string
		switch {
		case json.Unmarshal(e.Error, &o) == nil && o.Message != "":
			msg = o.Message
		case json.Unmarshal(e.Error, &s) == nil && s != "":
			msg = s
		}
	}
	msg, _ = lgpd.MascararDocumento(Sanitizar(msg))
	if r := []rune(msg); len(r) > 200 {
		msg = string(r[:200]) + "…"
	}
	return msg
}

// EmbedderDoAmbiente monta o provedor a partir de variáveis de ambiente:
//
//	EMBEDDING_PROVIDER = "fake" | "openai" (obrigatório; sem padrão, de propósito)
//	EMBEDDING_URL, EMBEDDING_MODEL, EMBEDDING_API_KEY (provedor "openai")
//	EMBEDDING_ALLOW_HTTP=1 libera http:// para host não-local (não recomendado)
func EmbedderDoAmbiente() (Embedder, error) {
	switch p := os.Getenv("EMBEDDING_PROVIDER"); p {
	case "fake":
		return Fake{}, nil
	case "openai":
		base, nome := os.Getenv("EMBEDDING_URL"), os.Getenv("EMBEDDING_MODEL")
		if base == "" || nome == "" {
			return nil, errors.New("EMBEDDING_URL e EMBEDDING_MODEL são obrigatórios para EMBEDDING_PROVIDER=openai")
		}
		if err := validarURLEmbedding(base, os.Getenv("EMBEDDING_ALLOW_HTTP") == "1"); err != nil {
			return nil, err
		}
		return &HTTPEmbedder{Base: base, Nome: nome, APIKey: os.Getenv("EMBEDDING_API_KEY")}, nil
	case "":
		return nil, errors.New("defina EMBEDDING_PROVIDER (fake ou openai)")
	default:
		return nil, fmt.Errorf("EMBEDDING_PROVIDER desconhecido: %q", p)
	}
}

// validarURLEmbedding exige https, salvo para loopback (modelo local). O texto enviado
// já está mascarado, mas não deve trafegar em claro por rede externa.
func validarURLEmbedding(s string, permitirHTTP bool) error {
	u, err := url.Parse(s)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return errors.New("EMBEDDING_URL inválida")
	}
	if u.User != nil {
		return errors.New("EMBEDDING_URL não deve conter usuário/senha; use EMBEDDING_API_KEY")
	}
	if u.Scheme == "http" && !permitirHTTP {
		host := u.Hostname()
		ip := net.ParseIP(host)
		if host != "localhost" && (ip == nil || !ip.IsLoopback()) {
			return errors.New("EMBEDDING_URL deve usar https (http só em localhost)")
		}
	}
	return nil
}

// TextoParaEmbedding monta o texto enviado ao modelo: o trecho precedido de um rótulo de
// contexto para melhorar a recuperação. O rótulo NÃO faz parte do texto citado.
func TextoParaEmbedding(rotuloDoc, secao string, paginaIni int, texto string) string {
	var b strings.Builder
	b.WriteString("[")
	b.WriteString(rotuloDoc)
	if secao != "" {
		b.WriteString(" · " + secao)
	}
	fmt.Fprintf(&b, " · p. %d] ", paginaIni)
	b.WriteString(texto)
	return b.String()
}

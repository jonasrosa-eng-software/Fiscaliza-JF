package rag

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"time"
)

// Extrator transforma o arquivo bruto em texto por página (ainda NÃO mascarado).
type Extrator interface {
	Extrair(ctx context.Context, arquivo []byte) ([]Pagina, error)
}

// ErrSemTexto indica arquivo sem camada de texto (provável PDF digitalizado; OCR fica fora desta etapa).
var ErrSemTexto = errors.New("documento sem camada de texto")

// ErrFormato indica arquivo que não é PDF.
var ErrFormato = errors.New("formato de arquivo não suportado")

const maxSaidaExtracao = 32 << 20

// PDFToText usa o `pdftotext` (poppler-utils) em subprocesso: sem shell, argumentos fixos,
// arquivo por stdin (nada em disco), ambiente vazio, tempo e saída limitados.
type PDFToText struct {
	Binario string        // padrão "pdftotext"
	Limite  time.Duration // padrão 90s
}

func (p PDFToText) Extrair(ctx context.Context, arquivo []byte) ([]Pagina, error) {
	if !bytes.HasPrefix(arquivo, []byte("%PDF-")) {
		return nil, ErrFormato
	}
	bin, lim := p.Binario, p.Limite
	if bin == "" {
		bin = "pdftotext"
	}
	if lim == 0 {
		lim = 90 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, lim)
	defer cancel()
	// #nosec G204 -- binário vem da configuração do programa (nunca de entrada externa); argumentos fixos, sem shell.
	cmd := exec.CommandContext(ctx, bin, "-layout", "-enc", "UTF-8", "-q", "-", "-")
	cmd.Env = []string{} // nada do ambiente (segredos) chega ao processo
	cmd.Stdin = bytes.NewReader(arquivo)
	saida, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("extração indisponível: %w", err)
	}
	b, rerr := io.ReadAll(io.LimitReader(saida, maxSaidaExtracao+1))
	if len(b) > maxSaidaExtracao {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, errors.New("texto extraído grande demais")
	}
	if err := cmd.Wait(); err != nil || rerr != nil {
		return nil, errors.New("falha ao extrair texto do PDF") // sem stderr: pode conter trechos do arquivo
	}
	return paginasDe(string(b))
}

// paginasDe separa por \f (uma página por trecho), sanitiza e descarta páginas vazias
// mantendo a numeração real. Sem nenhum texto → ErrSemTexto.
func paginasDe(bruto string) ([]Pagina, error) {
	var out []Pagina
	for i, t := range strings.Split(bruto, "\f") {
		if s := Sanitizar(t); s != "" {
			out = append(out, Pagina{Numero: i + 1, Texto: s})
		}
	}
	if len(out) == 0 {
		return nil, ErrSemTexto
	}
	return out, nil
}

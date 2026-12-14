package rag

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"sort"
)

// Limites contra "zip bomb" e arquivos hostis.
// (variáveis só para os testes poderem reduzi-los; não mude em produção)
var (
	zipMaxEntradas         = 20
	zipMaxPorArquivo int64 = 50 << 20  // descompactado, por PDF
	zipMaxTotal      int64 = 120 << 20 // descompactado, soma
)

var magicZip = []byte("PK\x03\x04")

// PDFouZIP aceita PDF direto ou ZIP contendo PDFs (comum no PNCP). Nada é gravado em
// disco e os nomes das entradas nunca são usados como caminho. Só entradas que realmente
// começam com "%PDF-" são lidas; as demais (inclusive ZIP aninhado) são ignoradas.
// As páginas dos PDFs de um ZIP são numeradas em sequência, na ordem alfabética dos nomes.
type PDFouZIP struct{ PDF Extrator }

func (z PDFouZIP) Extrair(ctx context.Context, arquivo []byte) ([]Pagina, error) {
	if !bytes.HasPrefix(arquivo, magicZip) {
		return z.PDF.Extrair(ctx, arquivo)
	}
	zr, err := zip.NewReader(bytes.NewReader(arquivo), int64(len(arquivo)))
	if err != nil {
		return nil, ErrFormato
	}
	if len(zr.File) > zipMaxEntradas {
		return nil, errors.New("zip com entradas demais")
	}
	arqs := append([]*zip.File(nil), zr.File...)
	sort.Slice(arqs, func(i, j int) bool { return arqs[i].Name < arqs[j].Name })

	var todas []Pagina
	var total int64
	achouPDF, semTexto := false, 0
	for _, f := range arqs {
		if f.FileInfo().IsDir() || f.UncompressedSize64 > uint64(max(zipMaxPorArquivo, 0)) {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			continue
		}
		// o tamanho declarado pode mentir: o limite real é o da leitura
		b, err := io.ReadAll(io.LimitReader(rc, zipMaxPorArquivo+1))
		_ = rc.Close()
		if err != nil || int64(len(b)) > zipMaxPorArquivo {
			continue
		}
		total += int64(len(b))
		if total > zipMaxTotal {
			return nil, errors.New("zip descompactado grande demais")
		}
		if !bytes.HasPrefix(b, []byte("%PDF-")) {
			continue
		}
		achouPDF = true
		ps, err := z.PDF.Extrair(ctx, b)
		if errors.Is(err, ErrSemTexto) {
			semTexto++
			continue
		}
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			continue // PDF corrompido dentro do zip: ignora, aproveita os demais
		}
		desloc := 0
		if n := len(todas); n > 0 {
			desloc = todas[n-1].Numero
		}
		for _, p := range ps {
			todas = append(todas, Pagina{Numero: p.Numero + desloc, Texto: p.Texto})
		}
	}
	switch {
	case len(todas) > 0:
		return todas, nil
	case semTexto > 0:
		return nil, ErrSemTexto
	case !achouPDF:
		return nil, ErrFormato
	}
	return nil, errors.New("nenhum PDF do zip pôde ser lido")
}

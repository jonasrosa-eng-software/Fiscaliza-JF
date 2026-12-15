package rag

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"testing"
)

// pdfSimples monta um PDF mínimo válido com uma página por texto.
func pdfSimples(paginas ...string) []byte {
	var b bytes.Buffer
	var offs []int
	obj := func(s string) { offs = append(offs, b.Len()); b.WriteString(s) }
	b.WriteString("%PDF-1.4\n")
	n := len(paginas)
	kids := ""
	for i := range paginas {
		kids += fmt.Sprintf("%d 0 R ", 3+i*2)
	}
	obj("1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n")
	obj(fmt.Sprintf("2 0 obj\n<< /Type /Pages /Kids [%s] /Count %d >>\nendobj\n", kids, n))
	for i, t := range paginas {
		t = strings.NewReplacer(`\`, `\\`, `(`, `\(`, `)`, `\)`).Replace(t)
		stream := ""
		if t != "" {
			stream = fmt.Sprintf("BT /F1 12 Tf 50 700 Td (%s) Tj ET", t)
		}
		obj(fmt.Sprintf("%d 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents %d 0 R /Resources << /Font << /F1 << /Type /Font /Subtype /Type1 /BaseFont /Helvetica >> >> >> >>\nendobj\n", 3+i*2, 4+i*2))
		obj(fmt.Sprintf("%d 0 obj\n<< /Length %d >>\nstream\n%s\nendstream\nendobj\n", 4+i*2, len(stream), stream))
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(offs)+1)
	for _, o := range offs {
		fmt.Fprintf(&b, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offs)+1, xref)
	return b.Bytes()
}

func temPDFToText(t *testing.T) {
	if _, err := exec.LookPath("pdftotext"); err != nil {
		t.Skip("pdftotext (poppler-utils) não instalado")
	}
}

func TestPDFToText_Paginas(t *testing.T) {
	temPDFToText(t)
	pdf := pdfSimples("CLAUSULA PRIMEIRA objeto do contrato", "", "valor global R$ 1.234,56")
	ps, err := PDFToText{}.Extrair(context.Background(), pdf)
	if err != nil {
		t.Fatal(err)
	}
	if len(ps) != 2 || ps[0].Numero != 1 || ps[1].Numero != 3 {
		t.Fatalf("páginas: %+v", ps)
	}
	if !strings.Contains(ps[1].Texto, "R$ 1.234,56") {
		t.Errorf("texto: %q", ps[1].Texto)
	}
}

func TestPDFToText_SemTextoEFormato(t *testing.T) {
	temPDFToText(t)
	if _, err := (PDFToText{}).Extrair(context.Background(), pdfSimples("", "")); !errors.Is(err, ErrSemTexto) {
		t.Errorf("esperava ErrSemTexto, veio %v", err)
	}
	if _, err := (PDFToText{}).Extrair(context.Background(), []byte("MZ binario")); !errors.Is(err, ErrFormato) {
		t.Errorf("esperava ErrFormato, veio %v", err)
	}
	// lixo com cabeçalho de PDF: falha sem travar
	if _, err := (PDFToText{}).Extrair(context.Background(), []byte("%PDF-1.4\nlixo")); err == nil {
		t.Error("PDF corrompido deveria falhar")
	}
}

func TestPaginasDe(t *testing.T) {
	ps, err := paginasDe("a\fb\f\f")
	if err != nil || len(ps) != 2 || ps[1].Numero != 2 {
		t.Errorf("%v %+v", err, ps)
	}
}

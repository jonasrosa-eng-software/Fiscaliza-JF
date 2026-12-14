package rag

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
)

func fazZip(t *testing.T, arqs map[string][]byte) []byte {
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for n, c := range arqs {
		f, err := w.Create(n)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.Write(c)
	}
	_ = w.Close()
	return b.Bytes()
}

func TestPDFouZIP_PDFsDentroDoZip(t *testing.T) {
	temPDFToText(t)
	z := fazZip(t, map[string][]byte{
		"b_extrato.pdf":  pdfSimples("segundo arquivo valor R$ 10,00"),
		"a_contrato.pdf": pdfSimples("primeiro arquivo clausula", "primeiro arquivo pagina dois"),
		"../../etc/x":    []byte("ignorado"),
		"leia.txt":       []byte("ignorado"),
	})
	ps, err := PDFouZIP{PDFToText{}}.Extrair(context.Background(), z)
	if err != nil || len(ps) != 3 {
		t.Fatalf("%v %+v", err, ps)
	}
	for i, p := range ps {
		if p.Numero != i+1 {
			t.Errorf("numeração sequencial esperada: %+v", ps)
		}
	}
	if !strings.Contains(ps[0].Texto, "primeiro") || !strings.Contains(ps[2].Texto, "segundo") {
		t.Errorf("ordem por nome: %+v", ps)
	}
	// PDF puro continua funcionando
	if ps, err := (PDFouZIP{PDFToText{}}).Extrair(context.Background(), pdfSimples("so um")); err != nil || len(ps) != 1 {
		t.Errorf("pdf puro: %v", err)
	}
}

func TestPDFouZIP_SemPDFEBombas(t *testing.T) {
	x := PDFouZIP{extratorErro{ErrSemTexto}}
	if _, err := x.Extrair(context.Background(), fazZip(t, map[string][]byte{"a.txt": []byte("x")})); !errors.Is(err, ErrFormato) {
		t.Errorf("zip sem pdf: %v", err)
	}
	if _, err := x.Extrair(context.Background(), fazZip(t, map[string][]byte{"a.pdf": []byte("%PDF-1.4 x")})); !errors.Is(err, ErrSemTexto) {
		t.Errorf("pdf sem texto: %v", err)
	}
	muitos := map[string][]byte{}
	for i := 0; i <= zipMaxEntradas; i++ {
		muitos[string(rune('a'+i))+".pdf"] = []byte("%PDF-")
	}
	if _, err := x.Extrair(context.Background(), fazZip(t, muitos)); err == nil {
		t.Error("deveria recusar entradas demais")
	}
	if _, err := x.Extrair(context.Background(), []byte("PK\x03\x04lixo")); !errors.Is(err, ErrFormato) {
		t.Errorf("zip corrompido: %v", err)
	}
	// zip bomb: entradas que descompactam além do total
	zipMaxPorArquivo, zipMaxTotal = 1<<20, 2<<20
	t.Cleanup(func() { zipMaxPorArquivo, zipMaxTotal = int64(50<<20), int64(120<<20) })
	grande := bytes.Repeat([]byte("A"), 900<<10)
	bomba := map[string][]byte{}
	for _, n := range []string{"1.pdf", "2.pdf", "3.pdf"} {
		bomba[n] = append([]byte("%PDF-"), grande...)
	}
	if _, err := x.Extrair(context.Background(), fazZip(t, bomba)); err == nil || errors.Is(err, ErrSemTexto) {
		t.Errorf("deveria recusar zip descompactado grande demais: %v", err)
	}
}

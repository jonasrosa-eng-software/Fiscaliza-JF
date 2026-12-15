// Package rag implementa a ingestão e a busca de documentos do PNCP (Fase 2).
//
// Regras que valem em todo o pacote: só texto JÁ MASCARADO (LGPD) é gravado ou enviado
// a provedor de embeddings; documentos são DADOS não confiáveis (nunca instruções);
// logs nunca contêm texto de documento.
package rag

import (
	"regexp"
	"strings"
	"unicode"
)

// Sanitizar prepara o texto extraído: UTF-8 válido, sem caracteres de controle nem de
// formatação invisíveis (zero-width, marcas bidirecionais — vetores de injeção/ocultação),
// espaços normalizados. Preserva quebras de linha (\n) e remove \f (separador de página,
// tratado antes) e \r.
func Sanitizar(t string) string {
	t = strings.ToValidUTF8(t, "")
	var b strings.Builder
	b.Grow(len(t))
	for _, r := range t {
		switch {
		case r == '\n':
			b.WriteRune('\n')
		case r == '\t' || r == ' ' || unicode.Is(unicode.Zs, r):
			b.WriteRune(' ')
		case r == '\r' || r == '\f' || unicode.IsControl(r) || unicode.Is(unicode.Cf, r):
			// descartado (inclui U+200B..U+200F, U+202A..U+202E, U+2060..U+2064, U+2066..U+2069, U+FEFF)
		default:
			b.WriteRune(r)
		}
	}
	return normalizarEspacos(b.String())
}

var (
	reEspacos    = regexp.MustCompile(` {2,}`)
	reLinhasVazs = regexp.MustCompile(`\n{3,}`)
)

func normalizarEspacos(t string) string {
	linhas := strings.Split(t, "\n")
	for i, l := range linhas {
		linhas[i] = strings.TrimSpace(reEspacos.ReplaceAllString(l, " "))
	}
	return strings.TrimSpace(reLinhasVazs.ReplaceAllString(strings.Join(linhas, "\n"), "\n\n"))
}

// EstimarTokens é uma estimativa conservadora (≈3 caracteres por token em português),
// independente do modelo. Serve só para dimensionar trechos, não para cobrança.
func EstimarTokens(s string) int {
	n := len([]rune(s))
	return (n + 2) / 3
}

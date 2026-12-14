package lgpd

import (
	"regexp"
	"strings"
)

// Marcas usadas no lugar dos dados pessoais encontrados em documentos.
const (
	EmailMascarado    = "[E-MAIL MASCARADO]"
	TelefoneMascarado = "[TELEFONE MASCARADO]"
	RGMascarado       = "[RG MASCARADO]"
)

// Contagem diz quantas substituições foram feitas por tipo. Nunca guarda o valor casado.
type Contagem struct{ CPF, Email, Telefone, RG int }

func (c Contagem) Total() int { return c.CPF + c.Email + c.Telefone + c.RG }

var (
	// CPF com separadores tolerantes: ponto, hífen, espaço e quebra de linha (inclusive
	// "123.456.789-\n09"). Os dígitos verificadores decidem; formatos inválidos não casam.
	candidatoCPFSolto = regexp.MustCompile(`\d{3}[\s.\-]{0,30}\d{3}[\s.\-]{0,30}\d{3}[\s.\-]{0,30}\d{2}`)
	reEmail           = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9\-]+(?:\.[A-Za-z0-9\-]+)*\.[A-Za-z]{2,}`)
	// Telefone: DDD entre parênteses, ou número precedido de rótulo (tel., fone, celular, whatsapp).
	reTelParen   = regexp.MustCompile(`\(\d{2}\)\s*9?\d{4}[\s\-]?\d{4}`)
	reTelRotulo  = regexp.MustCompile(`(?i)\b(?:tel(?:efone)?|fone|cel(?:ular)?|whats(?:app)?|contato)\b\.?\s*:?\s*\+?[\d()\-\s]{8,20}\d`)
	reRGRotulo   = regexp.MustCompile(`(?i)\b(?:R\.?G\.?|c[ée]dula de identidade|carteira de identidade|identidade)\b[^\d\n]{0,25}[\d][\d.\-]{4,13}[\dxX]?`)
	reDigitosFim = regexp.MustCompile(`[\d()+\-\s.]+$`)
)

// MascararDocumento mascara dados pessoais em texto de documento: CPF (com dígitos
// verificadores válidos), e-mail (todos: não dá para saber se é pessoal), telefone e RG
// (estes dois por contexto/heurística). CNPJ, nomes e valores são preservados.
// Política completa em docs/rag-decisoes.md. Não registra nem devolve valores casados.
func MascararDocumento(t string) (string, Contagem) {
	var c Contagem
	t, c.CPF = mascararCPFSolto(t)
	t = reEmail.ReplaceAllStringFunc(t, func(string) string { c.Email++; return EmailMascarado })
	t = reTelParen.ReplaceAllStringFunc(t, func(string) string { c.Telefone++; return TelefoneMascarado })
	t = reTelRotulo.ReplaceAllStringFunc(t, func(m string) string {
		c.Telefone++
		// preserva o rótulo; troca só a parte numérica
		return reDigitosFim.ReplaceAllString(m, "") + " " + TelefoneMascarado
	})
	t = reRGRotulo.ReplaceAllStringFunc(t, func(m string) string {
		c.RG++
		i := strings.IndexAny(m, "0123456789")
		return strings.TrimRight(m[:i], " ") + " " + RGMascarado
	})
	return t, c
}

// ContemDadoPessoal é o gate pós-mascaramento: true se ainda houver CPF válido
// (inclusive com separadores soltos) ou e-mail no texto.
func ContemDadoPessoal(t string) bool {
	return len(acharCPFs(t)) > 0 || reEmail.MatchString(t)
}

type faixa struct{ ini, fim int }

// acharCPFs devolve as faixas de CPFs válidos, exigindo que não haja dígito colado
// antes ou depois (evita pegar pedaço de número maior, como processo ou CNPJ sem pontuação).
func acharCPFs(t string) []faixa {
	var out []faixa
	pos := 0
	for pos < len(t) {
		loc := candidatoCPFSolto.FindStringIndex(t[pos:])
		if loc == nil {
			break
		}
		ini, fim := pos+loc[0], pos+loc[1]
		if ehDigitoAntes(t, ini) || ehDigitoDepois(t, fim) || !CPFValido(t[ini:fim]) {
			pos = ini + 1 // tenta de novo a partir do próximo caractere
			continue
		}
		out = append(out, faixa{ini, fim})
		pos = fim
	}
	return out
}

func ehDigitoAntes(t string, i int) bool { return i > 0 && t[i-1] >= '0' && t[i-1] <= '9' }
func ehDigitoDepois(t string, i int) bool {
	return i < len(t) && t[i] >= '0' && t[i] <= '9'
}

func mascararCPFSolto(t string) (string, int) {
	fs := acharCPFs(t)
	if len(fs) == 0 {
		return t, 0
	}
	var b strings.Builder
	ult := 0
	for _, f := range fs {
		b.WriteString(t[ult:f.ini])
		b.WriteString(CPFMascarado)
		ult = f.fim
	}
	b.WriteString(t[ult:])
	return b.String(), len(fs)
}

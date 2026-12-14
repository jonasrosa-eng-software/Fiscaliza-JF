// Package lgpd concentra o mascaramento de dados pessoais (LGPD).
// CNPJ não é dado pessoal e nunca é mascarado.
package lgpd

import (
	"regexp"
	"strings"
)

// CPFMascarado é o valor usado quando só se sabe que o dado é um CPF.
const CPFMascarado = "***.***.***-**"

var (
	soDigitos = regexp.MustCompile(`\D`)
	// CPF formatado ou sequência de dígitos; a 1ª alternativa tem prioridade.
	candidatoCPF = regexp.MustCompile(`\d{3}\.\d{3}\.\d{3}-\d{2}|\d+`)
)

// CPFValido confere tamanho, dígitos verificadores e rejeita sequências repetidas.
func CPFValido(s string) bool {
	d := soDigitos.ReplaceAllString(s, "")
	if len(d) != 11 || strings.Count(d, string(d[0])) == 11 {
		return false
	}
	return digitoCPF(d[:9]) == int(d[9]-'0') && digitoCPF(d[:10]) == int(d[10]-'0')
}

func digitoCPF(base string) int {
	soma, peso := 0, len(base)+1
	for _, c := range base {
		soma += int(c-'0') * peso
		peso--
	}
	r := (soma * 10) % 11
	if r == 10 {
		return 0
	}
	return r
}

// MascararNI mascara o número de identificação do fornecedor conforme o tipo de pessoa.
// PJ (CNPJ) é mantido. PF e qualquer tipo desconhecido que pareça CPF são mascarados.
// Na dúvida, mascara: o erro seguro é esconder demais, nunca de menos.
func MascararNI(tipoPessoa, ni string) string {
	ni = strings.TrimSpace(ni)
	if ni == "" {
		return ""
	}
	d := soDigitos.ReplaceAllString(ni, "")
	switch strings.ToUpper(tipoPessoa) {
	case "PJ":
		if len(d) == 14 {
			return ni
		}
		return CPFMascarado // PJ com 11 dígitos: dado suspeito, mascara
	case "PE": // pessoa estrangeira: identificador não é CNPJ; mantém só se não parecer CPF
		if len(d) == 11 {
			return CPFMascarado
		}
		return ni
	default: // PF ou vazio/desconhecido
		if len(d) == 14 {
			return ni
		}
		return CPFMascarado
	}
}

// MascararTexto substitui CPFs com dígitos verificadores válidos em texto livre
// e devolve quantos foram mascarados. Não retorna nem registra o valor casado.
// Considera CPF formatado (000.000.000-00) ou uma sequência de exatamente 11 dígitos
// (sequências maiores, como números de processo, não são tocadas).
func MascararTexto(t string) (string, int) {
	n := 0
	out := candidatoCPF.ReplaceAllStringFunc(t, func(m string) string {
		if (len(m) == 14 || len(m) == 11) && CPFValido(m) {
			n++
			return CPFMascarado
		}
		return m
	})
	return out, n
}

// ContemCPF indica se o texto ainda contém um CPF válido (gate pós-mascaramento).
func ContemCPF(t string) bool {
	_, n := MascararTexto(t)
	return n > 0
}

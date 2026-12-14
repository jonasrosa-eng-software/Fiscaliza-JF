package lgpd

import (
	"strings"
	"testing"
)

// CPFs sintéticos com dígitos verificadores válidos (gerados para teste, não são de pessoas).
const (
	cpfA = "529.982.247-25"
	cpfB = "111.444.777-35"
)

func TestMascararDocumento_CPF(t *testing.T) {
	casos := map[string]string{
		"formatado":        "CPF " + cpfA + ", residente",
		"sem pontuação":    "inscrito no CPF sob o nº 52998224725.",
		"quebra de linha":  "CPF 529.982.247-\n25 do contratado",
		"quebra no meio":   "CPF 529.982.\n247-25 do contratado",
		"espaços":          "CPF 529 982 247 25",
		"indentado":        "CPF 529.982.247-\n      25",
		"dois na linha":    cpfA + " e " + cpfB,
		"colado em número": "proc. 2024 " + cpfA, // número anterior separado por espaço
		"hífen de fim":     "CPF 529982247-\n25",
	}
	for nome, in := range casos {
		out, c := MascararDocumento(in)
		if c.CPF == 0 {
			t.Errorf("%s: CPF não mascarado: %q", nome, out)
		}
		if ContemDadoPessoal(out) {
			t.Errorf("%s: gate acusa dado pessoal após mascarar: %q", nome, out)
		}
		for _, d := range []string{"529", "111.444"} {
			if strings.Contains(out, d+".982") || strings.Contains(out, "52998224725") {
				t.Errorf("%s: sobrou dígito: %q", nome, out)
			}
		}
	}
}

func TestMascararDocumento_NaoMascaraNaoCPF(t *testing.T) {
	casos := []string{
		"CNPJ 18.338.178/0001-02 da Prefeitura",
		"CNPJ 18338178000102",
		"valor de R$ 1.234.567,89 (um milhão)",
		"processo 12345678901234 de 2024", // 14 dígitos
		"Processo nº 1234567890123/2024",  // 13 dígitos
		"CPF inválido 123.456.789-00",     // dígitos verificadores errados
		"11111111111",                     // sequência repetida
		"data 14/12/2026 e prazo de 30 dias",
		"Contrato 45/2024 firmado em 2024",
	}
	for _, in := range casos {
		out, c := MascararDocumento(in)
		if c.Total() != 0 || out != in {
			t.Errorf("não deveria alterar %q -> %q (%+v)", in, out, c)
		}
	}
}

func TestMascararDocumento_CPFColadoEmNumeroMaior(t *testing.T) {
	// 11 dígitos válidos dentro de um número de 13: não é CPF.
	in := "protocolo 1" + "52998224725" + "9"
	if out, c := MascararDocumento(in); c.CPF != 0 || out != in {
		t.Errorf("pegou pedaço de número maior: %q", out)
	}
}

func TestMascararDocumento_CPFAposNumeroSeparadoPorEspaco(t *testing.T) {
	out, c := MascararDocumento("2024 " + cpfA)
	if c.CPF != 1 || strings.Contains(out, "982") {
		t.Errorf("deveria mascarar o CPF e manter o ano: %q", out)
	}
	if !strings.HasPrefix(out, "2024 ") {
		t.Errorf("ano alterado: %q", out)
	}
}

func TestMascararDocumento_EmailTelefoneRG(t *testing.T) {
	in := "Contato: joao.silva@exemplo.com.br, tel. (32) 99999-1234, fone: 3215-1234, RG 12.345.678-9 SSP/MG."
	out, c := MascararDocumento(in)
	if c.Email != 1 || c.Telefone < 2 || c.RG != 1 {
		t.Fatalf("contagem inesperada %+v: %q", c, out)
	}
	for _, p := range []string{"joao.silva", "99999", "3215", "12.345.678"} {
		if strings.Contains(out, p) {
			t.Errorf("vazou %q em %q", p, out)
		}
	}
	if !strings.Contains(out, "SSP/MG") {
		t.Errorf("não deveria apagar o resto: %q", out)
	}
}

func TestMascararDocumento_Idempotente(t *testing.T) {
	in := "CPF " + cpfA + " e joao@x.com e (32) 98888-7777"
	um, _ := MascararDocumento(in)
	dois, c := MascararDocumento(um)
	if um != dois || c.Total() != 0 {
		t.Errorf("segunda passada alterou: %q -> %q", um, dois)
	}
}

func TestMascararDocumento_ValoresMonetariosIntactos(t *testing.T) {
	in := "Valor global R$ 529.982.247,25 e R$ 111.444.777,35"
	// 529.982.247,25 tem vírgula antes dos 2 últimos dígitos: não é CPF formatado.
	if out, c := MascararDocumento(in); out != in || c.Total() != 0 {
		t.Errorf("alterou valor monetário: %q", out)
	}
}

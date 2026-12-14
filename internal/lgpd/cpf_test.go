package lgpd

import "testing"

func TestCPFValido(t *testing.T) {
	casos := map[string]bool{
		"529.982.247-25": true,
		"52998224725":    true,
		"529.982.247-24": false,
		"111.111.111-11": false,
		"123":            false,
		"":               false,
	}
	for in, want := range casos {
		if got := CPFValido(in); got != want {
			t.Errorf("CPFValido(%q)=%v, quer %v", in, got, want)
		}
	}
}

func TestMascararNI(t *testing.T) {
	casos := []struct{ tipo, in, want string }{
		{"PJ", "18338178000102", "18338178000102"},
		{"PF", "52998224725", CPFMascarado},
		{"PF", "529.982.247-25", CPFMascarado},
		{"pf", "52998224725", CPFMascarado},
		{"", "52998224725", CPFMascarado},
		{"PJ", "52998224725", CPFMascarado},
		{"PE", "AB123456", "AB123456"},
		{"PE", "52998224725", CPFMascarado},
		{"PF", "", ""},
	}
	for _, c := range casos {
		if got := MascararNI(c.tipo, c.in); got != c.want {
			t.Errorf("MascararNI(%q,%q)=%q, quer %q", c.tipo, c.in, got, c.want)
		}
	}
}

func TestMascararTexto(t *testing.T) {
	casos := []struct {
		in   string
		want string
		n    int
	}{
		{"CPF 529.982.247-25 do contratado", "CPF " + CPFMascarado + " do contratado", 1},
		{"inscrito no CPF sob 52998224725.", "inscrito no CPF sob " + CPFMascarado + ".", 1},
		{"dois: 529.982.247-25 e 52998224725", "dois: " + CPFMascarado + " e " + CPFMascarado, 2},
		{"CNPJ 18.338.178/0001-02 mantido", "CNPJ 18.338.178/0001-02 mantido", 0},
		{"processo 12345678901 inválido", "processo 12345678901 inválido", 0},
		{"número longo 5299822472500", "número longo 5299822472500", 0},
		{"inválido 529.982.247-24 e válido 52998224725", "inválido 529.982.247-24 e válido " + CPFMascarado, 1},
		{"", "", 0},
	}
	for _, c := range casos {
		got, n := MascararTexto(c.in)
		if got != c.want || n != c.n {
			t.Errorf("MascararTexto(%q)=(%q,%d), quer (%q,%d)", c.in, got, n, c.want, c.n)
		}
		if ContemCPF(got) {
			t.Errorf("gate falhou: ainda há CPF em %q", got)
		}
	}
}

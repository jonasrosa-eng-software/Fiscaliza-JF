// Package calendario conta dias úteis considerando feriados nacionais e do
// município de Juiz de Fora, e pontos facultativos recorrentes.
//
// "Dia útil" para o prazo do art. 94 da Lei 14.133/2021 é o dia com expediente
// (art. 183). O calendário aqui é uma APROXIMAÇÃO conservadora: na dúvida, um dia
// sem expediente provável é tratado como não útil, o que alonga o prazo e reduz
// falsos positivos. Decretos pontuais da Prefeitura (pontos facultativos de cada
// ano) não estão cobertos; veja docs/regras-alerta.md.
package calendario

import "time"

// Versao identifica o conteúdo do calendário; vai nas evidências do alerta.
const Versao = 1

type diaMes struct {
	m time.Month
	d int
}

// Feriados nacionais fixos (Lei 662/1949 e posteriores). 20/11 (Consciência Negra)
// vale como feriado nacional a partir de 2024 (Lei 14.759/2023).
var nacionaisFixos = []diaMes{
	{time.January, 1}, {time.April, 21}, {time.May, 1}, {time.September, 7},
	{time.October, 12}, {time.November, 2}, {time.November, 15}, {time.December, 25},
}

// Pontos facultativos recorrentes em que a Prefeitura de Juiz de Fora costuma
// ter expediente suspenso (28/10 Dia do Servidor; vésperas de Natal e Ano Novo).
var facultativosFixos = []diaMes{{time.October, 28}, {time.December, 24}, {time.December, 31}}

// Páscoa devolve o domingo de Páscoa (algoritmo de Meeus/Jones/Butcher).
func Pascoa(ano int) time.Time {
	a := ano % 19
	b, c := ano/100, ano%100
	d, e := b/4, b%4
	f := (b + 8) / 25
	g := (b - f + 1) / 3
	h := (19*a + b - d - g + 15) % 30
	i, k := c/4, c%4
	l := (32 + 2*e + 2*i - h - k) % 7
	m := (a + 11*h + 22*l) / 451
	mes := (h + l - 7*m + 114) / 31
	dia := (h+l-7*m+114)%31 + 1
	return time.Date(ano, time.Month(mes), dia, 0, 0, 0, 0, time.UTC)
}

func data(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

// Motivo devolve o nome do feriado/ponto facultativo do dia, ou "" se não houver.
// Só se aplica a dias de semana; fins de semana já não são úteis.
func Motivo(t time.Time) string {
	t = data(t)
	for _, f := range nacionaisFixos {
		if t.Month() == f.m && t.Day() == f.d {
			return "feriado nacional"
		}
	}
	if t.Month() == time.November && t.Day() == 20 && t.Year() >= 2024 {
		return "Consciência Negra"
	}
	if t.Month() == time.June && t.Day() == 13 {
		return "Santo Antônio (feriado municipal de Juiz de Fora)"
	}
	p := Pascoa(t.Year())
	switch {
	case t.Equal(p.AddDate(0, 0, -2)):
		return "Sexta-feira Santa"
	case t.Equal(p.AddDate(0, 0, 60)):
		return "Corpus Christi (feriado municipal de Juiz de Fora)"
	case t.Equal(p.AddDate(0, 0, -48)), t.Equal(p.AddDate(0, 0, -47)):
		return "Carnaval (ponto facultativo)"
	}
	for _, f := range facultativosFixos {
		if t.Month() == f.m && t.Day() == f.d {
			return "ponto facultativo recorrente"
		}
	}
	return ""
}

// EhUtil: dia de semana sem feriado nem ponto facultativo recorrente.
func EhUtil(t time.Time) bool {
	if wd := t.Weekday(); wd == time.Saturday || wd == time.Sunday {
		return false
	}
	return Motivo(t) == ""
}

// DiasUteis conta os dias úteis após `de` até `ate`, inclusive `ate` (exclui o dia
// do começo, inclui o do fim, como o art. 183 da Lei 14.133/2021). 0 se ate <= de.
func DiasUteis(de, ate time.Time) int {
	d0, d1 := data(de), data(ate)
	n := 0
	for d := d0.AddDate(0, 0, 1); !d.After(d1); d = d.AddDate(0, 0, 1) {
		if EhUtil(d) {
			n++
		}
	}
	return n
}

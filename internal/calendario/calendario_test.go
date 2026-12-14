package calendario

import (
	"testing"
	"time"
)

func d(s string) time.Time { t, _ := time.Parse("2006-01-02", s); return t }

func TestPascoa(t *testing.T) {
	for ano, want := range map[int]string{2023: "2023-04-09", 2024: "2024-03-31", 2025: "2025-04-20", 2026: "2026-04-05"} {
		if got := Pascoa(ano).Format("2006-01-02"); got != want {
			t.Errorf("Pascoa(%d)=%s, quer %s", ano, got, want)
		}
	}
}

func TestMotivo(t *testing.T) {
	casos := map[string]bool{
		"2024-03-29": true, // Sexta-feira Santa
		"2024-02-12": true, // Carnaval (segunda)
		"2024-02-13": true, // Carnaval (terça)
		"2024-05-30": true, // Corpus Christi 2024
		"2024-06-13": true, // Santo Antônio
		"2024-11-20": true, // Consciência Negra (nacional desde 2024)
		"2023-11-20": false,
		"2024-04-21": true, // Tiradentes (domingo, mas é feriado)
		"2024-03-12": false,
	}
	for s, want := range casos {
		if got := Motivo(d(s)) != ""; got != want {
			t.Errorf("Motivo(%s) feriado=%v, quer %v", s, got, want)
		}
	}
}

func TestDiasUteis(t *testing.T) {
	casos := []struct {
		de, ate string
		want    int
	}{
		{"2024-03-04", "2024-03-04", 0},
		{"2024-03-04", "2024-03-08", 4}, // seg -> sex, exclui o dia inicial
		{"2024-03-25", "2024-04-01", 4}, // ter-qui + seg; sexta santa (29/03) fora
		{"2024-02-09", "2024-02-14", 1}, // carnaval seg/ter fora: só quarta 14
		{"2024-03-08", "2024-03-04", 0}, // invertido
		{"2024-06-12", "2024-06-14", 1}, // 13/06 fora
	}
	for _, c := range casos {
		if got := DiasUteis(d(c.de), d(c.ate)); got != c.want {
			t.Errorf("DiasUteis(%s,%s)=%d, quer %d", c.de, c.ate, got, c.want)
		}
	}
}

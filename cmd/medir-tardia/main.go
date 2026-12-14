// Comando medir-tardia: ferramenta de calibragem, somente leitura. Compara, sobre os
// contratos já coletados, quantos alertas PUBLICACAO_PNCP_TARDIA cada critério geraria
// (v3 usa a modalidade gravada pelo coletor).
// Não grava nada. Uso: DATABASE_URL=... go run ./cmd/medir-tardia -ano 2024
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"sort"
	"time"

	"github.com/jonasrosa-eng-software/fiscaliza-jf/internal/calendario"
	"github.com/jonasrosa-eng-software/fiscaliza-jf/internal/regras"
	"github.com/jonasrosa-eng-software/fiscaliza-jf/internal/store"
)

// seg-sex sem feriados: o critério da versão 1 da regra.
func segSex(de, ate time.Time) int {
	n := 0
	for d := de.AddDate(0, 0, 1); !d.After(ate); d = d.AddDate(0, 0, 1) {
		if wd := d.Weekday(); wd != time.Saturday && wd != time.Sunday {
			n++
		}
	}
	return n
}

func main() {
	ano := flag.Int("ano", 2024, "ano da data de publicação no PNCP (0 = todos)")
	flag.Parse()
	ctx := context.Background()
	st, err := store.Abrir(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "erro ao abrir o banco:", err)
		os.Exit(1)
	}
	defer st.Fechar()

	var total, semData, v1, cal10, cal20, v3 int
	porTipo := map[string]int{}
	porModalidade := map[string]int{}
	faixas := map[string]int{}
	for off := 0; ; off += 200 {
		cs, _, err := st.ListarContratos(ctx, "", 200, off)
		if err != nil {
			fmt.Fprintln(os.Stderr, "erro:", err)
			os.Exit(1)
		}
		if len(cs) == 0 {
			break
		}
		for _, c := range cs {
			if c.DataPublicacaoPNCP == nil || (*ano != 0 && c.DataPublicacaoPNCP.Year() != *ano) {
				continue
			}
			total++
			tipo := c.Contratacao
			if tipo == "" {
				tipo = "desconhecida"
			}
			porTipo[tipo]++
			if c.ModalidadeID > 0 {
				porModalidade[fmt.Sprintf("%d %s", c.ModalidadeID, c.ModalidadeNome)]++
			}
			if c.DataAssinatura == nil {
				semData++
				continue
			}
			a, p := *c.DataAssinatura, *c.DataPublicacaoPNCP
			n := calendario.DiasUteis(a, p)
			if segSex(a, p) > 10 {
				v1++
			}
			if n > 10 {
				cal10++
			}
			if n > 20 {
				cal20++
			}
			if prazo, _ := regras.PrazoPara(c); n > prazo {
				v3++
			}
			switch {
			case n <= 10:
				faixas["00-10"]++
			case n <= 20:
				faixas["11-20"]++
			case n <= 30:
				faixas["21-30"]++
			case n <= 60:
				faixas["31-60"]++
			default:
				faixas[">60"]++
			}
		}
	}
	fmt.Printf("contratos publicados em %d: %d (sem data de assinatura: %d)\n", *ano, total, semData)
	fmt.Printf("v1  (seg-sex, 10 dias úteis):             %d\n", v1)
	fmt.Printf("cal (com feriados, 10 dias úteis):        %d\n", cal10)
	fmt.Printf("v2  (com feriados, 20 dias úteis p/ todos): %d\n", cal20)
	fmt.Printf("v3  (prazo por modalidade, regra atual):  %d\n", v3)
	fmt.Println("contratos por tipo de contratação:")
	for _, k := range []string{"licitacao", "direta", "desconhecida"} {
		fmt.Printf("  %-13s %d\n", k, porTipo[k])
	}
	chaves := make([]string, 0, len(porModalidade))
	for k := range porModalidade {
		chaves = append(chaves, k)
	}
	sort.Strings(chaves)
	fmt.Println("contratos por modalidade da compra:")
	for _, k := range chaves {
		fmt.Printf("  %-40s %d\n", k, porModalidade[k])
	}
	fmt.Println("distribuição dos dias úteis (calendário):")
	for _, k := range []string{"00-10", "11-20", "21-30", "31-60", ">60"} {
		fmt.Printf("  %-6s %d\n", k, faixas[k])
	}
}

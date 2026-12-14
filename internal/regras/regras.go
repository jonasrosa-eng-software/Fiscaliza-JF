// Package regras contém as regras de alerta como funções puras e determinísticas:
// mesmo contrato, mesmo resultado, sem rede, sem banco, sem relógio e sem IA.
//
// Um alerta é um INDÍCIO que merece verificação. Nunca é uma acusação.
package regras

import (
	"fmt"
	"math"
	"time"

	"github.com/jonasrosa-eng-software/fiscaliza-jf/internal/contrato"
)

// Aviso acompanha todo alerta.
const Aviso = "Indício que merece verificação. Não é acusação nem prova de irregularidade."

// Alerta é o resultado de uma regra aplicada a um contrato.
type Alerta struct {
	NumeroControlePNCP string         `json:"numero_controle_pncp"`
	Regra              string         `json:"regra"`
	Versao             int            `json:"versao_regra"`
	Titulo             string         `json:"titulo"`
	Descricao          string         `json:"descricao"`
	Evidencias         map[string]any `json:"evidencias"`
	URLFonte           string         `json:"url_fonte"`
	Aviso              string         `json:"aviso"`
}

// Regra é uma função pura: devolve nil quando não há indício.
type Regra struct {
	Codigo string
	Versao int
	Avalia func(c contrato.Contrato) *Alerta
}

// Todas são as regras ativas. Mudar a lógica de uma regra exige subir Versao.
func Todas() []Regra {
	return []Regra{AcrescimoValor, PublicacaoTardia, VigenciaInconsistente}
}

// Avaliar aplica todas as regras a um contrato. Contrato sem URLFonte não gera
// alerta: alerta sem link para a fonte não pode existir.
func Avaliar(c contrato.Contrato) []Alerta {
	if c.URLFonte == "" {
		return nil
	}
	var out []Alerta
	for _, r := range Todas() {
		if a := r.Avalia(c); a != nil {
			a.NumeroControlePNCP = c.NumeroControlePNCP
			a.Regra, a.Versao = r.Codigo, r.Versao
			a.URLFonte, a.Aviso = c.URLFonte, Aviso
			out = append(out, *a)
		}
	}
	return out
}

const dia = 24 * time.Hour

// LimiteAcrescimo é o teto de acréscimo de 25% do valor inicial (Lei 14.133/2021, art. 125).
const LimiteAcrescimo = 0.25

// AcrescimoValor: valor global acima de 125% do valor inicial. O art. 125 limita
// acréscimos unilaterais a 25% (50% em reforma de edifício/equipamento); acima disso
// pode haver justificativa legal, por isso é só indício.
var AcrescimoValor = Regra{
	Codigo: "ACRESCIMO_VALOR_ACIMA_25",
	Versao: 1,
	Avalia: func(c contrato.Contrato) *Alerta {
		if c.ValorInicial == nil || c.ValorGlobal == nil || *c.ValorInicial <= 0 {
			return nil
		}
		ini, glob := *c.ValorInicial, *c.ValorGlobal
		pct := (glob - ini) / ini
		// tolerância de arredondamento de 1 milésimo
		if pct <= LimiteAcrescimo+0.001 {
			return nil
		}
		return &Alerta{
			Titulo: "Valor global bem acima do valor inicial",
			Descricao: fmt.Sprintf("O valor global do contrato é %.1f%% maior que o valor inicial, acima do limite de 25%% "+
				"usado como referência (Lei 14.133/2021, art. 125). Pode haver justificativa; vale conferir os aditivos.", pct*100),
			Evidencias: map[string]any{
				"valor_inicial": ini, "valor_global": glob,
				"acrescimo_percentual": math.Round(pct*1000) / 10, "limite_percentual": LimiteAcrescimo * 100,
			},
		}
	},
}

// PrazoPublicacaoDiasUteis: contratos devem ser divulgados no PNCP em até 10 dias úteis
// da assinatura (Lei 14.133/2021, art. 94, II).
const PrazoPublicacaoDiasUteis = 10

// PublicacaoTardia: contagem em dias úteis de segunda a sexta, SEM calendário de feriados.
// Feriados só reduzem os dias úteis reais, então a regra pode apontar casos que na verdade
// estão no prazo (falso positivo possível), mas não deixa de apontar os fora do prazo.
var PublicacaoTardia = Regra{
	Codigo: "PUBLICACAO_PNCP_TARDIA",
	Versao: 1,
	Avalia: func(c contrato.Contrato) *Alerta {
		if c.DataAssinatura == nil || c.DataPublicacaoPNCP == nil {
			return nil
		}
		n := DiasUteis(*c.DataAssinatura, *c.DataPublicacaoPNCP)
		if n <= PrazoPublicacaoDiasUteis {
			return nil
		}
		return &Alerta{
			Titulo: "Publicação no PNCP depois do prazo de referência",
			Descricao: fmt.Sprintf("Entre a assinatura e a publicação no PNCP passaram %d dias úteis (sem considerar feriados); "+
				"o prazo de referência é de %d (Lei 14.133/2021, art. 94, II).", n, PrazoPublicacaoDiasUteis),
			Evidencias: map[string]any{
				"data_assinatura":        c.DataAssinatura.Format("2006-01-02"),
				"data_publicacao_pncp":   c.DataPublicacaoPNCP.Format("2006-01-02"),
				"dias_uteis_sem_feriado": n, "prazo_dias_uteis": PrazoPublicacaoDiasUteis,
			},
		}
	},
}

// VigenciaInconsistente: vigência termina antes de começar. Aponta erro de cadastro
// (qualidade do dado), não conduta de ninguém.
var VigenciaInconsistente = Regra{
	Codigo: "VIGENCIA_INCONSISTENTE",
	Versao: 1,
	Avalia: func(c contrato.Contrato) *Alerta {
		if c.VigenciaInicio == nil || c.VigenciaFim == nil || !c.VigenciaFim.Before(*c.VigenciaInicio) {
			return nil
		}
		return &Alerta{
			Titulo:    "Datas de vigência incoerentes",
			Descricao: "A data final da vigência é anterior à inicial. Provável erro de cadastro; vale conferir o contrato.",
			Evidencias: map[string]any{
				"vigencia_inicio": c.VigenciaInicio.Format("2006-01-02"),
				"vigencia_fim":    c.VigenciaFim.Format("2006-01-02"),
			},
		}
	},
}

// DiasUteis conta os dias úteis (seg–sex) após `de` até `ate`, inclusive `ate`;
// por data de calendário, ignorando hora. Retorna 0 se ate <= de.
func DiasUteis(de, ate time.Time) int {
	d0 := time.Date(de.Year(), de.Month(), de.Day(), 0, 0, 0, 0, time.UTC)
	d1 := time.Date(ate.Year(), ate.Month(), ate.Day(), 0, 0, 0, 0, time.UTC)
	n := 0
	for d := d0.Add(dia); !d.After(d1); d = d.Add(dia) {
		if wd := d.Weekday(); wd != time.Saturday && wd != time.Sunday {
			n++
		}
	}
	return n
}

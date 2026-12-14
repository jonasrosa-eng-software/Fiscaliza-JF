// Package regras contém as regras de alerta como funções puras e determinísticas:
// mesmo contrato, mesmo resultado, sem rede, sem banco, sem relógio e sem IA.
//
// Um alerta é um INDÍCIO que merece verificação. Nunca é uma acusação.
package regras

import (
	"fmt"
	"math"

	"github.com/jonasrosa-eng-software/fiscaliza-jf/internal/calendario"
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

// Prazos de divulgação no PNCP, contados da assinatura, em dias úteis (Lei 14.133/2021,
// art. 94): I - 20 dias úteis para licitação; II - 10 dias úteis para contratação direta.
const (
	PrazoLicitacaoDiasUteis = 20
	PrazoDiretaDiasUteis    = 10
)

// PrazoPara devolve o prazo aplicável e a descrição da base. Quando o tipo de
// contratação não é conhecido, vale o prazo MAIOR (20): errar para menos geraria
// alerta em contrato que talvez esteja no prazo.
func PrazoPara(c contrato.Contrato) (dias int, base string) {
	switch c.Contratacao {
	case contrato.ContratacaoDireta:
		return PrazoDiretaDiasUteis, "contratação direta (art. 94, II)"
	case contrato.ContratacaoLicitacao:
		return PrazoLicitacaoDiasUteis, "licitação (art. 94, I)"
	}
	return PrazoLicitacaoDiasUteis, "tipo de contratação não identificado; aplicado o prazo maior, de licitação (art. 94, I)"
}

// PublicacaoTardia: dias úteis (sem sábados, domingos, feriados nacionais, feriados de
// Juiz de Fora e pontos facultativos recorrentes; ver internal/calendario) entre a
// assinatura (excluída) e a publicação no PNCP (incluída) acima do prazo do art. 94.
// Versão 2: antes contava só seg–sex e aplicava 10 dias a todos os contratos.
// Versão 3: o coletor passa a gravar a modalidade da compra associada, então a
// contratação direta usa 10 dias úteis; sem modalidade conhecida, segue o prazo de 20.
var PublicacaoTardia = Regra{
	Codigo: "PUBLICACAO_PNCP_TARDIA",
	Versao: 3,
	Avalia: func(c contrato.Contrato) *Alerta {
		if c.DataAssinatura == nil || c.DataPublicacaoPNCP == nil {
			return nil
		}
		prazo, base := PrazoPara(c)
		n := calendario.DiasUteis(*c.DataAssinatura, *c.DataPublicacaoPNCP)
		if n <= prazo {
			return nil
		}
		ev := map[string]any{
			"data_assinatura":      c.DataAssinatura.Format("2006-01-02"),
			"data_publicacao_pncp": c.DataPublicacaoPNCP.Format("2006-01-02"),
			"dias_uteis":           n, "prazo_dias_uteis": prazo, "prazo_base": base,
			"calendario_versao": calendario.Versao,
		}
		if c.ModalidadeID > 0 {
			ev["modalidade_id"], ev["modalidade_nome"] = c.ModalidadeID, c.ModalidadeNome
		}
		return &Alerta{
			Titulo: "Publicação no PNCP depois do prazo de referência",
			Descricao: fmt.Sprintf("Entre a assinatura e a publicação no PNCP passaram %d dias úteis (descontados fins de semana, feriados e pontos facultativos recorrentes); "+
				"o prazo de referência é de %d: %s. Confira o contrato na fonte: pode haver data de assinatura ou de publicação diferente da registrada.", n, prazo, base),
			Evidencias: ev,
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

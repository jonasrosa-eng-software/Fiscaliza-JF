// Package contrato define o modelo normalizado de contrato, compartilhado
// entre coletor, regras, armazenamento e API.
package contrato

import "time"

// Contrato é o contrato já normalizado e com dados pessoais mascarados.
// Campos opcionais usam ponteiro: ausente no PNCP != zero.
type Contrato struct {
	NumeroControlePNCP string     `json:"numero_controle_pncp"`
	OrgaoCNPJ          string     `json:"orgao_cnpj"`
	AnoContrato        int        `json:"ano_contrato"`
	SequencialContrato int        `json:"sequencial_contrato"`
	NumeroContrato     string     `json:"numero_contrato"`
	Objeto             string     `json:"objeto"`
	FornecedorTipo     string     `json:"fornecedor_tipo"` // PJ, PF, PE
	FornecedorNI       string     `json:"fornecedor_ni"`   // CNPJ ou CPF mascarado
	FornecedorNome     string     `json:"fornecedor_nome"`
	ValorInicial       *float64   `json:"valor_inicial"`
	ValorGlobal        *float64   `json:"valor_global"`
	DataAssinatura     *time.Time `json:"data_assinatura"`
	VigenciaInicio     *time.Time `json:"vigencia_inicio"`
	VigenciaFim        *time.Time `json:"vigencia_fim"`
	DataPublicacaoPNCP *time.Time `json:"data_publicacao_pncp"`
	DataAtualizacao    *time.Time `json:"data_atualizacao"`
	URLFonte           string     `json:"url_fonte"`
	// CompraNumeroControle é o numeroControlePNCP da compra associada ("" se o contrato não informa).
	CompraNumeroControle string `json:"compra_numero_controle_pncp,omitempty"`
	// Modalidade da compra associada (domínio do PNCP); 0/"" = ainda não coletada.
	ModalidadeID   int    `json:"modalidade_id,omitempty"`
	ModalidadeNome string `json:"modalidade_nome,omitempty"`
	// Contratacao: "licitacao", "direta" ou "" (desconhecido), derivada de ModalidadeID.
	Contratacao string `json:"contratacao,omitempty"`
}

const (
	ContratacaoLicitacao = "licitacao"
	ContratacaoDireta    = "direta"
)

// Tipo de contratação a partir da modalidade do PNCP (tabela de domínio "Modalidade de
// contratação"): 8 = dispensa e 9 = inexigibilidade são contratação direta (art. 94, II);
// 1 a 7 e 13 são modalidades de licitação (art. 94, I). Os demais códigos (10 manifestação
// de interesse, 11 pré-qualificação, 12 credenciamento) são procedimentos auxiliares ou
// de enquadramento ambíguo: ficam como desconhecido, e a regra aplica o prazo maior.
// Decisão do Jonas (2026-12-14): credenciamento mantém 20 dias úteis.
func ContratacaoDaModalidade(id int) string {
	switch id {
	case 8, 9:
		return ContratacaoDireta
	case 1, 2, 3, 4, 5, 6, 7, 13:
		return ContratacaoLicitacao
	}
	return ""
}

// Compra é o recorte da compra (contratação) associada que o sistema usa.
type Compra struct {
	NumeroControle string
	ModalidadeID   int
	ModalidadeNome string
}

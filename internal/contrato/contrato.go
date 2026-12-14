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
	// Contratacao: "licitacao", "direta" ou "" (desconhecido). Ainda não é preenchido
	// pelo coletor: o contrato do PNCP não traz a modalidade, só a compra associada.
	Contratacao string `json:"contratacao,omitempty"`
}

const (
	ContratacaoLicitacao = "licitacao"
	ContratacaoDireta    = "direta"
)

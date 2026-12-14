package pncp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/jonasrosa-eng-software/fiscaliza-jf/internal/contrato"
	"github.com/jonasrosa-eng-software/fiscaliza-jf/internal/lgpd"
)

// MascararBruto aplica a LGPD ao JSON bruto ANTES de qualquer persistência:
// mascara o NI de fornecedor (e subcontratado) pela regra de tipo de pessoa e
// CPFs válidos em qualquer texto. Preserva números como vieram (sem float).
func MascararBruto(raw json.RawMessage) (json.RawMessage, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("json bruto inválido: %w", err)
	}
	tipo, _ := m["tipoPessoa"].(string)
	if ni, ok := m["niFornecedor"].(string); ok {
		m["niFornecedor"] = lgpd.MascararNI(tipo, ni)
	}
	tipoSub, _ := m["tipoPessoaSubContratada"].(string)
	if ni, ok := m["niFornecedorSubContratado"].(string); ok {
		m["niFornecedorSubContratado"] = lgpd.MascararNI(tipoSub, ni)
	}
	mascararTextos(m)
	out, err := json.Marshal(m) // chaves ordenadas: hash estável
	if err != nil {
		return nil, err
	}
	// Gate: nenhum CPF válido pode restar no JSON persistido.
	if lgpd.ContemCPF(string(out)) {
		return nil, fmt.Errorf("gate LGPD: CPF restante no JSON")
	}
	return out, nil
}

func mascararTextos(v any) {
	switch t := v.(type) {
	case map[string]any:
		for k, x := range t {
			if s, ok := x.(string); ok {
				if strings.HasPrefix(k, "numeroControle") {
					continue
				}
				t[k], _ = lgpd.MascararTexto(s)
			} else {
				mascararTextos(x)
			}
		}
	case []any:
		for i, x := range t {
			if s, ok := x.(string); ok {
				t[i], _ = lgpd.MascararTexto(s)
			} else {
				mascararTextos(x)
			}
		}
	}
}

type contratoJSON struct {
	NumeroControlePNCP string   `json:"numeroControlePNCP"`
	NumeroContrato     string   `json:"numeroContratoEmpenho"`
	AnoContrato        int      `json:"anoContrato"`
	SequencialContrato int      `json:"sequencialContrato"`
	Objeto             string   `json:"objetoContrato"`
	NIFornecedor       string   `json:"niFornecedor"`
	TipoPessoa         string   `json:"tipoPessoa"`
	NomeFornecedor     string   `json:"nomeRazaoSocialFornecedor"`
	ValorInicial       *float64 `json:"valorInicial"`
	ValorGlobal        *float64 `json:"valorGlobal"`
	DataAssinatura     string   `json:"dataAssinatura"`
	VigenciaInicio     string   `json:"dataVigenciaInicio"`
	VigenciaFim        string   `json:"dataVigenciaFim"`
	DataPublicacaoPNCP string   `json:"dataPublicacaoPncp"`
	DataAtualizacao    string   `json:"dataAtualizacao"`
	CompraControle     string   `json:"numeroControlePncpCompra"`
	Orgao              struct {
		CNPJ string `json:"cnpj"`
	} `json:"orgaoEntidade"`
}

// Normalizar converte o JSON (já mascarado) em Contrato. Falha se faltar o
// identificador, pois sem ele não há idempotência nem link para a fonte.
func Normalizar(mascarado json.RawMessage) (*contrato.Contrato, error) {
	var j contratoJSON
	if err := json.Unmarshal(mascarado, &j); err != nil {
		return nil, fmt.Errorf("contrato inválido: %w", err)
	}
	if j.NumeroControlePNCP == "" || j.Orgao.CNPJ == "" || j.AnoContrato == 0 || j.SequencialContrato == 0 {
		return nil, fmt.Errorf("contrato sem identificação (numeroControlePNCP/cnpj/ano/sequencial)")
	}
	c := &contrato.Contrato{
		NumeroControlePNCP:   j.NumeroControlePNCP,
		OrgaoCNPJ:            j.Orgao.CNPJ,
		AnoContrato:          j.AnoContrato,
		SequencialContrato:   j.SequencialContrato,
		NumeroContrato:       j.NumeroContrato,
		Objeto:               j.Objeto,
		FornecedorTipo:       strings.ToUpper(j.TipoPessoa),
		FornecedorNI:         j.NIFornecedor,
		FornecedorNome:       j.NomeFornecedor,
		ValorInicial:         j.ValorInicial,
		ValorGlobal:          j.ValorGlobal,
		DataAssinatura:       parseData(j.DataAssinatura),
		VigenciaInicio:       parseData(j.VigenciaInicio),
		VigenciaFim:          parseData(j.VigenciaFim),
		DataPublicacaoPNCP:   parseData(j.DataPublicacaoPNCP),
		DataAtualizacao:      parseData(j.DataAtualizacao),
		CompraNumeroControle: j.CompraControle,
		URLFonte:             URLContrato(j.Orgao.CNPJ, j.AnoContrato, j.SequencialContrato),
	}
	return c, nil
}

// URLContrato é o link oficial da página do contrato no portal do PNCP.
func URLContrato(cnpj string, ano, seq int) string {
	return fmt.Sprintf("https://pncp.gov.br/app/contratos/%s/%d/%d", cnpj, ano, seq)
}

var layouts = []string{"2006-01-02T15:04:05.999999999", "2006-01-02T15:04:05", time.RFC3339, "2006-01-02"}

func parseData(s string) *time.Time {
	if s == "" {
		return nil
	}
	for _, l := range layouts {
		if t, err := time.Parse(l, s); err == nil {
			return &t
		}
	}
	return nil
}

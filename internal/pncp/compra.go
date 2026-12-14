package pncp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"

	"github.com/jonasrosa-eng-software/fiscaliza-jf/internal/contrato"
	"github.com/jonasrosa-eng-software/fiscaliza-jf/internal/lgpd"
)

// IDCompra identifica uma compra no PNCP (numeroControlePNCP no formato
// "{cnpj}-{esfera}-{sequencial}/{ano}", ex.: 18338178000102-1-000123/2024).
type IDCompra struct {
	CNPJ       string
	Ano        int
	Sequencial int
}

var reControleCompra = regexp.MustCompile(`^(\d{14})-\d+-(\d+)/(\d{4})$`)

// ParseControleCompra extrai cnpj, ano e sequencial. ok=false se o formato não bater
// (nesse caso a modalidade fica desconhecida; nunca se adivinha).
func ParseControleCompra(s string) (IDCompra, bool) {
	m := reControleCompra.FindStringSubmatch(s)
	if m == nil {
		return IDCompra{}, false
	}
	seq, _ := strconv.Atoi(m[2])
	ano, _ := strconv.Atoi(m[3])
	if seq <= 0 || ano <= 0 {
		return IDCompra{}, false
	}
	return IDCompra{CNPJ: m[1], Ano: ano, Sequencial: seq}, true
}

type compraJSON struct {
	NumeroControle string `json:"numeroControlePNCP"`
	ModalidadeID   int    `json:"modalidadeId"`
	ModalidadeNome string `json:"modalidadeNome"`
}

// camposPessoais são campos da compra com nome de pessoa (agente que cadastrou), sem
// valor para a fiscalização: removidos antes de persistir (LGPD, minimização).
var camposPessoais = []string{"usuarioNome"}

// MascararBrutoCompra aplica a LGPD ao JSON da compra ANTES de persistir: remove campos
// com nome de pessoa e mascara qualquer CPF válido em texto. Mesmo gate do contrato.
func MascararBrutoCompra(raw json.RawMessage) (json.RawMessage, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("json bruto de compra inválido: %w", err)
	}
	for _, k := range camposPessoais {
		delete(m, k)
	}
	mascararTextos(m)
	out, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	if lgpd.ContemCPF(string(out)) {
		return nil, fmt.Errorf("gate LGPD: CPF restante no JSON da compra")
	}
	return out, nil
}

// NormalizarCompra lê a modalidade do JSON (já mascarado). Falha se não houver
// modalidadeId, para nunca gravar uma modalidade inventada.
func NormalizarCompra(mascarado json.RawMessage) (*contrato.Compra, error) {
	var j compraJSON
	if err := json.Unmarshal(mascarado, &j); err != nil {
		return nil, fmt.Errorf("compra inválida: %w", err)
	}
	if j.ModalidadeID <= 0 {
		return nil, fmt.Errorf("compra sem modalidadeId")
	}
	return &contrato.Compra{NumeroControle: j.NumeroControle, ModalidadeID: j.ModalidadeID, ModalidadeNome: j.ModalidadeNome}, nil
}

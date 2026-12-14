// Package store é a camada de persistência (PostgreSQL via pgx).
package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jonasrosa-eng-software/fiscaliza-jf/internal/contrato"
	"github.com/jonasrosa-eng-software/fiscaliza-jf/internal/regras"
)

var ErrNaoEncontrado = errors.New("não encontrado")

type Store struct{ pool *pgxpool.Pool }

func Abrir(ctx context.Context, url string) (*Store, error) {
	p, err := pgxpool.New(ctx, url)
	if err != nil {
		return nil, err
	}
	if err := p.Ping(ctx); err != nil {
		p.Close()
		return nil, err
	}
	return &Store{pool: p}, nil
}

func (s *Store) Fechar() { s.pool.Close() }

// Hash devolve o sha256 hexadecimal do payload (já mascarado).
func Hash(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

// SalvarContrato grava o bruto (mascarado) e o normalizado em uma transação.
// Idempotente: se o hash do payload não mudou, não escreve e devolve alterado=false.
func (s *Store) SalvarContrato(ctx context.Context, bruto json.RawMessage, c *contrato.Contrato) (alterado bool, err error) {
	h := Hash(bruto)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Também compara a compra associada: contratos já gravados antes da migração 0002
	// têm o mesmo payload, mas ainda não têm o vínculo com a compra.
	var atual string
	var compraAtual *string
	err = tx.QueryRow(ctx, `SELECT r.hash_payload, k.compra_numero_controle FROM pncp_contratos_raw r
		LEFT JOIN contratos k ON k.numero_controle_pncp = r.numero_controle_pncp
		WHERE r.numero_controle_pncp=$1 FOR UPDATE OF r`, c.NumeroControlePNCP).Scan(&atual, &compraAtual)
	if err == nil && atual == h && ptrStr(compraAtual) == c.CompraNumeroControle {
		return false, nil
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return false, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO pncp_contratos_raw (numero_controle_pncp, payload, hash_payload)
		VALUES ($1,$2,$3)
		ON CONFLICT (numero_controle_pncp) DO UPDATE
		SET payload=EXCLUDED.payload, hash_payload=EXCLUDED.hash_payload, atualizado_em=now()`,
		c.NumeroControlePNCP, []byte(bruto), h); err != nil {
		return false, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO contratos (numero_controle_pncp, orgao_cnpj, ano_contrato, sequencial_contrato,
			numero_contrato, objeto, fornecedor_tipo, fornecedor_ni, fornecedor_nome, valor_inicial, valor_global,
			data_assinatura, vigencia_inicio, vigencia_fim, data_publicacao_pncp, data_atualizacao, url_fonte, compra_numero_controle)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,NULLIF($18,''))
		ON CONFLICT (numero_controle_pncp) DO UPDATE SET
			orgao_cnpj=EXCLUDED.orgao_cnpj, ano_contrato=EXCLUDED.ano_contrato, sequencial_contrato=EXCLUDED.sequencial_contrato,
			numero_contrato=EXCLUDED.numero_contrato, objeto=EXCLUDED.objeto, fornecedor_tipo=EXCLUDED.fornecedor_tipo,
			fornecedor_ni=EXCLUDED.fornecedor_ni, fornecedor_nome=EXCLUDED.fornecedor_nome,
			valor_inicial=EXCLUDED.valor_inicial, valor_global=EXCLUDED.valor_global, data_assinatura=EXCLUDED.data_assinatura,
			vigencia_inicio=EXCLUDED.vigencia_inicio, vigencia_fim=EXCLUDED.vigencia_fim,
			data_publicacao_pncp=EXCLUDED.data_publicacao_pncp, data_atualizacao=EXCLUDED.data_atualizacao,
			url_fonte=EXCLUDED.url_fonte, compra_numero_controle=EXCLUDED.compra_numero_controle, atualizado_em=now()`,
		c.NumeroControlePNCP, c.OrgaoCNPJ, c.AnoContrato, c.SequencialContrato, c.NumeroContrato, c.Objeto,
		c.FornecedorTipo, c.FornecedorNI, c.FornecedorNome, c.ValorInicial, c.ValorGlobal,
		c.DataAssinatura, c.VigenciaInicio, c.VigenciaFim, c.DataPublicacaoPNCP, c.DataAtualizacao, c.URLFonte, c.CompraNumeroControle); err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}

// SubstituirAlertas deixa em `alertas` exatamente o conjunto dado para o contrato.
func (s *Store) SubstituirAlertas(ctx context.Context, numero string, as []regras.Alerta) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// Não reescreve se o conjunto (regra, versão, evidências) é o mesmo: preserva gerado_em.
	atual, err := assinaturaAlertas(ctx, tx, numero)
	if err != nil {
		return err
	}
	novo := make([]string, 0, len(as))
	for _, a := range as {
		ev, err := json.Marshal(a.Evidencias)
		if err != nil {
			return err
		}
		novo = append(novo, fmt.Sprintf("%s|%d|%s|%s", a.Regra, a.Versao, a.URLFonte, canonico(ev)))
	}
	sort.Strings(novo)
	if slices.Equal(atual, novo) {
		return nil
	}
	if _, err := tx.Exec(ctx, "DELETE FROM alertas WHERE numero_controle_pncp=$1", numero); err != nil {
		return err
	}
	for _, a := range as {
		ev, err := json.Marshal(a.Evidencias)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO alertas (numero_controle_pncp, regra, versao_regra, titulo, descricao, evidencias, url_fonte)
			VALUES ($1,$2,$3,$4,$5,$6,$7)`, numero, a.Regra, a.Versao, a.Titulo, a.Descricao, ev, a.URLFonte); err != nil {
			return fmt.Errorf("alerta %s: %w", a.Regra, err)
		}
	}
	return tx.Commit(ctx)
}

const colunas = `c.numero_controle_pncp, c.orgao_cnpj, c.ano_contrato, c.sequencial_contrato, COALESCE(c.numero_contrato,''),
	c.objeto, c.fornecedor_tipo, c.fornecedor_ni, c.fornecedor_nome, c.valor_inicial::float8, c.valor_global::float8,
	c.data_assinatura, c.vigencia_inicio, c.vigencia_fim, c.data_publicacao_pncp, c.data_atualizacao, c.url_fonte,
	COALESCE(c.compra_numero_controle,''), COALESCE(p.modalidade_id,0), COALESCE(p.modalidade_nome,'')`

// origem junta a compra associada (se já coletada) para trazer a modalidade.
const origem = ` FROM contratos c LEFT JOIN compras_pncp p ON p.numero_controle_pncp = c.compra_numero_controle`

func varrer(r pgx.Row) (*contrato.Contrato, error) {
	var c contrato.Contrato
	err := r.Scan(&c.NumeroControlePNCP, &c.OrgaoCNPJ, &c.AnoContrato, &c.SequencialContrato, &c.NumeroContrato,
		&c.Objeto, &c.FornecedorTipo, &c.FornecedorNI, &c.FornecedorNome, &c.ValorInicial, &c.ValorGlobal,
		&c.DataAssinatura, &c.VigenciaInicio, &c.VigenciaFim, &c.DataPublicacaoPNCP, &c.DataAtualizacao, &c.URLFonte,
		&c.CompraNumeroControle, &c.ModalidadeID, &c.ModalidadeNome)
	c.Contratacao = contrato.ContratacaoDaModalidade(c.ModalidadeID)
	return &c, err
}

// ObterContrato devolve ErrNaoEncontrado se não existir.
func (s *Store) ObterContrato(ctx context.Context, numero string) (*contrato.Contrato, error) {
	c, err := varrer(s.pool.QueryRow(ctx, "SELECT "+colunas+origem+" WHERE c.numero_controle_pncp=$1", numero))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNaoEncontrado
	}
	return c, err
}

// ListarContratos pagina por ano desc, sequencial desc. busca (opcional) filtra por objeto/fornecedor.
func (s *Store) ListarContratos(ctx context.Context, busca string, limite, offset int) ([]contrato.Contrato, int, error) {
	filtro, args := "", []any{}
	if busca != "" {
		filtro = " WHERE c.objeto ILIKE $1 OR c.fornecedor_nome ILIKE $1"
		args = append(args, "%"+escaparLike(busca)+"%")
	}
	var total int
	if err := s.pool.QueryRow(ctx, "SELECT count(*)"+origem+filtro, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	n := len(args)
	rows, err := s.pool.Query(ctx, fmt.Sprintf("SELECT %s%s%s ORDER BY c.ano_contrato DESC, c.sequencial_contrato DESC LIMIT $%d OFFSET $%d",
		colunas, origem, filtro, n+1, n+2), append(args, limite, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []contrato.Contrato{}
	for rows.Next() {
		c, err := varrer(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *c)
	}
	return out, total, rows.Err()
}

// AlertaSalvo é o alerta como persistido.
type AlertaSalvo struct {
	regras.Alerta
	ID int64 `json:"id"`
}

// ListarAlertas filtra por contrato quando numero != "".
func (s *Store) ListarAlertas(ctx context.Context, numero string, limite, offset int) ([]AlertaSalvo, error) {
	q := `SELECT id, numero_controle_pncp, regra, versao_regra, titulo, descricao, evidencias, url_fonte FROM alertas`
	args := []any{}
	if numero != "" {
		q += " WHERE numero_controle_pncp=$1"
		args = append(args, numero)
	}
	q += fmt.Sprintf(" ORDER BY id DESC LIMIT $%d OFFSET $%d", len(args)+1, len(args)+2)
	rows, err := s.pool.Query(ctx, q, append(args, limite, offset)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AlertaSalvo{}
	for rows.Next() {
		var a AlertaSalvo
		var ev []byte
		if err := rows.Scan(&a.ID, &a.NumeroControlePNCP, &a.Regra, &a.Versao, &a.Titulo, &a.Descricao, &ev, &a.URLFonte); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(ev, &a.Evidencias); err != nil {
			return nil, err
		}
		a.Aviso = regras.Aviso
		out = append(out, a)
	}
	return out, rows.Err()
}

func escaparLike(s string) string {
	r := make([]rune, 0, len(s))
	for _, c := range s {
		if c == '\\' || c == '%' || c == '_' {
			r = append(r, '\\')
		}
		r = append(r, c)
	}
	return string(r)
}

// Ping verifica a conexão (usado no /saude).
func (s *Store) Ping(ctx context.Context) error { return s.pool.Ping(ctx) }

func assinaturaAlertas(ctx context.Context, tx pgx.Tx, numero string) ([]string, error) {
	rows, err := tx.Query(ctx, "SELECT regra, versao_regra, url_fonte, evidencias FROM alertas WHERE numero_controle_pncp=$1", numero)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var regra, url string
		var v int
		var ev []byte
		if err := rows.Scan(&regra, &v, &url, &ev); err != nil {
			return nil, err
		}
		out = append(out, fmt.Sprintf("%s|%d|%s|%s", regra, v, url, canonico(ev)))
	}
	sort.Strings(out)
	return out, rows.Err()
}

// canonico normaliza JSON (chaves ordenadas, números como float64) para comparação.
func canonico(b []byte) string {
	var v any
	if json.Unmarshal(b, &v) != nil {
		return string(b)
	}
	o, _ := json.Marshal(v)
	return string(o)
}

// ObterCompra devolve (nil, nil) se a compra ainda não foi coletada.
func (s *Store) ObterCompra(ctx context.Context, numero string) (*contrato.Compra, error) {
	var c contrato.Compra
	err := s.pool.QueryRow(ctx, "SELECT numero_controle_pncp, modalidade_id, modalidade_nome FROM compras_pncp WHERE numero_controle_pncp=$1", numero).
		Scan(&c.NumeroControle, &c.ModalidadeID, &c.ModalidadeNome)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// SalvarCompra grava a compra (JSON já sem dados pessoais). Idempotente pelo hash:
// devolve alterado=false se nada mudou.
func (s *Store) SalvarCompra(ctx context.Context, numero, cnpj string, ano, seq int, c contrato.Compra, bruto json.RawMessage) (bool, error) {
	h := Hash(bruto)
	tag, err := s.pool.Exec(ctx, `INSERT INTO compras_pncp (numero_controle_pncp, orgao_cnpj, ano_compra, sequencial_compra,
			modalidade_id, modalidade_nome, payload, hash_payload)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
		ON CONFLICT (numero_controle_pncp) DO UPDATE SET
			modalidade_id=EXCLUDED.modalidade_id, modalidade_nome=EXCLUDED.modalidade_nome,
			payload=EXCLUDED.payload, hash_payload=EXCLUDED.hash_payload, atualizado_em=now()
		WHERE compras_pncp.hash_payload <> EXCLUDED.hash_payload`,
		numero, cnpj, ano, seq, c.ModalidadeID, c.ModalidadeNome, []byte(bruto), h)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

func ptrStr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

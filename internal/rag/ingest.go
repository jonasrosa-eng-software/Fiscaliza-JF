package rag

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/jonasrosa-eng-software/fiscaliza-jf/internal/lgpd"
	"github.com/jonasrosa-eng-software/fiscaliza-jf/internal/pncp"
	"github.com/jonasrosa-eng-software/fiscaliza-jf/internal/store"
)

// RepoIngestao é o que a ingestão precisa da persistência.
type RepoIngestao interface {
	DocumentoRAGPorExterno(ctx context.Context, fonte, idExterno string) (*store.DocumentoRAG, error)
	SalvarDocumentoRAG(ctx context.Context, d store.DocumentoRAG) error
	SalvarDocumentoIndexado(ctx context.Context, d store.DocumentoRAG, modelo string, ts []store.TrechoGravar) error
}

// FonteArquivos é o PNCP (ou um fake nos testes).
type FonteArquivos interface {
	Listar(ctx context.Context, cnpj string, ano, seq int) ([]pncp.Arquivo, error)
	Baixar(ctx context.Context, cnpj string, ano, seq, seqDoc int) ([]byte, error)
}

// Ingestor leva arquivos do PNCP até o índice:
// baixar → hash → extrair → sanitizar → MASCARAR → gate → chunk → embedding → gravar.
type Ingestor struct {
	Repo     RepoIngestao
	Fonte    FonteArquivos
	Extrator Extrator
	Emb      Embedder
	Chunk    ConfigChunk
	Log      *slog.Logger
	// Reindexar ignora o "já indexado e inalterado" (use ao trocar de modelo de embedding).
	Reindexar bool
}

// Resultado conta o que aconteceu. Nunca carrega texto de documento.
type Resultado struct {
	Indexados, Inalterados, SemTexto, Falhas, Trechos, PIIMascarada int
}

func (r *Resultado) somar(o Resultado) {
	r.Indexados += o.Indexados
	r.Inalterados += o.Inalterados
	r.SemTexto += o.SemTexto
	r.Falhas += o.Falhas
	r.Trechos += o.Trechos
	r.PIIMascarada += o.PIIMascarada
}

const fontePNCP = "pncp"

// IngerirContratos processa vários contratos; erro em um arquivo não interrompe os demais,
// mas erro de listagem/infra (ctx cancelado, banco) é devolvido junto do que já foi feito.
func (g *Ingestor) IngerirContratos(ctx context.Context, cs []store.ContratoParaIngestao) (Resultado, error) {
	var total Resultado
	for _, c := range cs {
		r, err := g.IngerirContrato(ctx, c)
		total.somar(r)
		if err != nil {
			return total, err
		}
	}
	return total, nil
}

func (g *Ingestor) IngerirContrato(ctx context.Context, c store.ContratoParaIngestao) (Resultado, error) {
	var tot Resultado
	arqs, err := g.Fonte.Listar(ctx, c.OrgaoCNPJ, c.Ano, c.Sequencial)
	if err != nil {
		return tot, fmt.Errorf("listar arquivos de %s: %w", c.Numero, err)
	}
	for _, a := range arqs {
		r, err := g.ingerirArquivo(ctx, c, a)
		tot.somar(r)
		if err != nil {
			return tot, err
		}
	}
	return tot, nil
}

func (g *Ingestor) log() *slog.Logger {
	if g.Log != nil {
		return g.Log
	}
	return slog.New(slog.DiscardHandler)
}

// ingerirArquivo só devolve erro para falhas de infraestrutura (banco, cancelamento);
// problemas do arquivo viram status "falha"/"sem_texto" registrados.
func (g *Ingestor) ingerirArquivo(ctx context.Context, c store.ContratoParaIngestao, a pncp.Arquivo) (Resultado, error) {
	idExt := fmt.Sprintf("%s/%d", c.Numero, a.SequencialDocumento)
	titulo, _ := lgpd.MascararDocumento(strings.TrimSpace(a.Titulo))
	doc := store.DocumentoRAG{
		Numero: c.Numero, Tipo: TipoDocumento(a.TipoDocumentoNome), Fonte: fontePNCP, IDExterno: idExt,
		URLFonte: pncp.URLFonte(c.OrgaoCNPJ, c.Ano, c.Sequencial), Titulo: tituloCitavel(c.Rotulo, titulo),
		Versao: VersaoPipeline,
	}
	falha := func(status, msg string) (Resultado, error) {
		doc.Status, doc.Erro = status, msg
		if err := g.Repo.SalvarDocumentoRAG(ctx, doc); err != nil {
			return Resultado{}, err
		}
		g.log().Warn("documento não indexado", "doc", idExt, "status", status, "motivo", msg)
		if status == "sem_texto" {
			return Resultado{SemTexto: 1}, nil
		}
		return Resultado{Falhas: 1}, nil
	}

	bruto, err := g.Fonte.Baixar(ctx, c.OrgaoCNPJ, c.Ano, c.Sequencial, a.SequencialDocumento)
	if err != nil {
		if ctx.Err() != nil {
			return Resultado{}, ctx.Err()
		}
		// Falha transitória de rede: NÃO mexe no que já está indexado (só conta e registra).
		g.log().Warn("download falhou", "doc", idExt)
		return Resultado{Falhas: 1}, nil
	}
	if len(bruto) == 0 || len(bruto) <= 22 && bytes.HasPrefix(bruto, []byte("PK\x05\x06")) {
		h := sha256.Sum256(bruto)
		doc.Hash = hex.EncodeToString(h[:])
		return falha("sem_texto", "arquivo vazio no PNCP")
	}
	h := sha256.Sum256(bruto)
	doc.Hash = hex.EncodeToString(h[:])

	if ant, err := g.Repo.DocumentoRAGPorExterno(ctx, fontePNCP, idExt); err == nil {
		if !g.Reindexar && ant.Hash == doc.Hash && ant.Versao == VersaoPipeline && (ant.Status == "indexado" || ant.Status == "sem_texto") {
			return Resultado{Inalterados: 1}, nil
		}
	} else if !errors.Is(err, store.ErrNaoEncontrado) {
		return Resultado{}, err
	}

	paginas, err := g.Extrator.Extrair(ctx, bruto)
	switch {
	case errors.Is(err, ErrSemTexto):
		return falha("sem_texto", "sem camada de texto (provável PDF digitalizado)")
	case errors.Is(err, ErrFormato):
		return falha("falha", "formato não suportado (apenas PDF)")
	case err != nil:
		if ctx.Err() != nil {
			return Resultado{}, ctx.Err()
		}
		return falha("falha", "extração de texto falhou")
	}
	doc.NumPaginas = paginas[len(paginas)-1].Numero

	// MASCARAR antes de qualquer outra etapa derivada.
	var pii lgpd.Contagem
	mascaradas := make([]Pagina, len(paginas))
	for i, p := range paginas {
		t, n := lgpd.MascararDocumento(p.Texto)
		mascaradas[i] = Pagina{Numero: p.Numero, Texto: t}
		pii.CPF += n.CPF
		pii.Email += n.Email
		pii.Telefone += n.Telefone
		pii.RG += n.RG
	}
	doc.PIIMascarada = pii.Total()
	// Gate: relê o texto mascarado (com \f entre páginas, para pegar CPF cortado na virada).
	var todo []string
	for _, p := range mascaradas {
		todo = append(todo, p.Texto)
	}
	if lgpd.ContemDadoPessoal(strings.Join(todo, "\f")) {
		return falha("falha", "dado pessoal remanescente após mascaramento")
	}

	trechos := Chunk(mascaradas, g.Chunk)
	if len(trechos) == 0 {
		return falha("sem_texto", "nenhum trecho gerado")
	}
	entradas := make([]string, len(trechos))
	for i, t := range trechos {
		entradas[i] = TextoParaEmbedding(doc.Titulo, t.Secao, t.PaginaIni, t.Texto)
	}
	vetores, err := g.Emb.Embed(ctx, entradas)
	if err != nil {
		if ctx.Err() != nil {
			return Resultado{}, ctx.Err()
		}
		if errors.Is(err, ErrEmbeddingRecusado) {
			g.log().Warn("embedding recusado", "doc", idExt, "motivo", err.Error())
			return falha("falha", "embedding recusado pelo provedor")
		}
		// provedor fora do ar não é "problema do arquivo": interrompe para não marcar tudo como falha
		return Resultado{}, fmt.Errorf("embeddings: %w", err)
	}
	if len(vetores) != len(trechos) {
		return Resultado{}, errors.New("embeddings: quantidade de vetores diferente da de trechos")
	}
	grav := make([]store.TrechoGravar, len(trechos))
	for i, t := range trechos {
		if len(vetores[i]) != Dim {
			return Resultado{}, fmt.Errorf("embeddings: dimensão %d, esperado %d", len(vetores[i]), Dim)
		}
		hh := sha256.Sum256([]byte(t.Texto))
		grav[i] = store.TrechoGravar{Ordem: t.Ordem, PaginaIni: t.PaginaIni, PaginaFim: t.PaginaFim, NTokens: t.NTokens,
			Secao: t.Secao, Tipo: t.Tipo, Texto: t.Texto, TextoHash: hex.EncodeToString(hh[:]), Vetor: vetores[i]}
	}
	if err := g.Repo.SalvarDocumentoIndexado(ctx, doc, g.Emb.Modelo(), grav); err != nil {
		return Resultado{}, err
	}
	g.log().Info("documento indexado", "doc", idExt, "trechos", len(grav), "pii_mascarada", doc.PIIMascarada)
	return Resultado{Indexados: 1, Trechos: len(grav), PIIMascarada: doc.PIIMascarada}, nil
}

func tituloCitavel(rotulo, titulo string) string {
	if titulo == "" {
		return rotulo
	}
	return rotulo + " — " + titulo
}

// TipoDocumento mapeia o nome do tipo de documento do PNCP para o conjunto fechado do banco.
func TipoDocumento(nome string) string {
	n := strings.ToLower(nome)
	switch {
	case strings.Contains(n, "aditiv"):
		return "aditivo"
	case strings.Contains(n, "ata"):
		return "ata"
	case strings.Contains(n, "edital"):
		return "edital"
	case strings.Contains(n, "refer"):
		return "termo_referencia"
	case strings.Contains(n, "contrato"):
		return "contrato"
	}
	return "outro"
}

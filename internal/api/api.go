// Package api expõe os dados em JSON, somente leitura (GET).
package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/jonasrosa-eng-software/fiscaliza-jf/internal/contrato"
	"github.com/jonasrosa-eng-software/fiscaliza-jf/internal/rag"
	"github.com/jonasrosa-eng-software/fiscaliza-jf/internal/regras"
	"github.com/jonasrosa-eng-software/fiscaliza-jf/internal/store"
)

// Dados é o que a API precisa da camada de persistência.
type Dados interface {
	Ping(ctx context.Context) error
	ObterContrato(ctx context.Context, numero string) (*contrato.Contrato, error)
	ListarContratos(ctx context.Context, busca string, limite, offset int) ([]contrato.Contrato, int, error)
	ListarAlertas(ctx context.Context, numero string, limite, offset int) ([]store.AlertaSalvo, error)
}

const (
	limitePadrao = 50
	limiteMaximo = 200
	buscaMaxima  = 100
)

// Busca é a busca híbrida do RAG (opcional: sem ela a rota /api/v1/busca não existe).
type Busca interface {
	Buscar(ctx context.Context, c rag.Consulta) (*rag.Resposta, error)
}

type Servidor struct {
	Dados Dados
	Log   *slog.Logger
	Busca Busca
	// LimiteBusca é o limitador por IP da busca (cada chamada pode custar um embedding).
	// Se nil e Busca != nil, usa o padrão (30 req/min, rajada 10).
	LimiteBusca *LimitadorIP
}

func (s *Servidor) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /saude", s.saude)
	mux.HandleFunc("GET /api/v1/contratos", s.listarContratos)
	mux.HandleFunc("GET /api/v1/contratos/{numero}", s.obterContrato)
	mux.HandleFunc("GET /api/v1/alertas", s.listarAlertas)
	if s.Busca != nil {
		if s.LimiteBusca == nil {
			s.LimiteBusca = NovoLimitadorIP(30.0/60, 10)
		}
		mux.HandleFunc("GET /api/v1/busca", s.buscar)
	}
	return cabecalhos(mux)
}

func cabecalhos(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Security-Policy", "default-src 'none'")
		h.ServeHTTP(w, r)
	})
}

func (s *Servidor) saude(w http.ResponseWriter, r *http.Request) {
	if err := s.Dados.Ping(r.Context()); err != nil {
		s.erro(w, http.StatusServiceUnavailable, "banco indisponível", err)
		return
	}
	escrever(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Servidor) listarContratos(w http.ResponseWriter, r *http.Request) {
	limite, offset, ok := paginacao(w, r)
	if !ok {
		return
	}
	busca := r.URL.Query().Get("busca")
	if len(busca) > buscaMaxima {
		erroCliente(w, http.StatusBadRequest, "busca longa demais")
		return
	}
	cs, total, err := s.Dados.ListarContratos(r.Context(), busca, limite, offset)
	if err != nil {
		s.erro(w, http.StatusInternalServerError, "erro interno", err)
		return
	}
	escrever(w, http.StatusOK, map[string]any{"total": total, "itens": cs})
}

type contratoComAlertas struct {
	contrato.Contrato
	Alertas []store.AlertaSalvo `json:"alertas"`
}

func (s *Servidor) obterContrato(w http.ResponseWriter, r *http.Request) {
	numero := r.PathValue("numero")
	c, err := s.Dados.ObterContrato(r.Context(), numero)
	if errors.Is(err, store.ErrNaoEncontrado) {
		erroCliente(w, http.StatusNotFound, "contrato não encontrado")
		return
	}
	if err != nil {
		s.erro(w, http.StatusInternalServerError, "erro interno", err)
		return
	}
	as, err := s.Dados.ListarAlertas(r.Context(), numero, limiteMaximo, 0)
	if err != nil {
		s.erro(w, http.StatusInternalServerError, "erro interno", err)
		return
	}
	escrever(w, http.StatusOK, contratoComAlertas{*c, as})
}

func (s *Servidor) listarAlertas(w http.ResponseWriter, r *http.Request) {
	limite, offset, ok := paginacao(w, r)
	if !ok {
		return
	}
	as, err := s.Dados.ListarAlertas(r.Context(), r.URL.Query().Get("contrato"), limite, offset)
	if err != nil {
		s.erro(w, http.StatusInternalServerError, "erro interno", err)
		return
	}
	escrever(w, http.StatusOK, map[string]any{"aviso": regras.Aviso, "itens": as})
}

func paginacao(w http.ResponseWriter, r *http.Request) (limite, offset int, ok bool) {
	limite, offset = limitePadrao, 0
	q := r.URL.Query()
	if v := q.Get("limite"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > limiteMaximo {
			erroCliente(w, http.StatusBadRequest, "limite deve estar entre 1 e "+strconv.Itoa(limiteMaximo))
			return 0, 0, false
		}
		limite = n
	}
	if v := q.Get("offset"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			erroCliente(w, http.StatusBadRequest, "offset inválido")
			return 0, 0, false
		}
		offset = n
	}
	return limite, offset, true
}

func escrever(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func erroCliente(w http.ResponseWriter, status int, msg string) {
	escrever(w, status, map[string]string{"erro": msg})
}

// erro registra o detalhe no log e devolve ao cliente só uma mensagem genérica.
func (s *Servidor) erro(w http.ResponseWriter, status int, msg string, err error) {
	if s.Log != nil {
		s.Log.Error(msg, "erro", err)
	}
	erroCliente(w, status, msg)
}

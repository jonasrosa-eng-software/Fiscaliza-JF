package api

import (
	"errors"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"sync"
	"time"

	"golang.org/x/time/rate"

	"github.com/jonasrosa-eng-software/fiscaliza-jf/internal/rag"
)

var (
	reNumeroControle = regexp.MustCompile(`^[0-9A-Za-z.\-/]{1,60}$`)
	reCNPJ           = regexp.MustCompile(`^\d{14}$`)
	tiposDocumento   = map[string]bool{"edital": true, "contrato": true, "aditivo": true, "ata": true, "termo_referencia": true, "outro": true}
)

// buscar: GET /api/v1/busca?q=...&contrato=&tipo=&ano=&fornecedor=&limite=
// Devolve trechos de documentos com documento, página, seção, texto e link da fonte.
// É busca, não resposta: nenhum texto é gerado por modelo de linguagem.
func (s *Servidor) buscar(w http.ResponseWriter, r *http.Request) {
	if !s.LimiteBusca.Permitir(ipDe(r)) {
		w.Header().Set("Retry-After", "10")
		erroCliente(w, http.StatusTooManyRequests, "muitas buscas; tente novamente em instantes")
		return
	}
	q := r.URL.Query()
	c := rag.Consulta{Texto: q.Get("q")}
	if c.Texto == "" {
		erroCliente(w, http.StatusBadRequest, "parâmetro q é obrigatório")
		return
	}
	if v := q.Get("contrato"); v != "" {
		if !reNumeroControle.MatchString(v) {
			erroCliente(w, http.StatusBadRequest, "contrato inválido")
			return
		}
		c.Filtros.Contrato = v
	}
	if v := q.Get("tipo"); v != "" {
		if !tiposDocumento[v] {
			erroCliente(w, http.StatusBadRequest, "tipo inválido")
			return
		}
		c.Filtros.Tipo = v
	}
	if v := q.Get("ano"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 2000 || n > 2100 {
			erroCliente(w, http.StatusBadRequest, "ano inválido")
			return
		}
		c.Filtros.Ano = n
	}
	if v := q.Get("fornecedor"); v != "" {
		if !reCNPJ.MatchString(v) { // só CNPJ: nunca filtra por CPF
			erroCliente(w, http.StatusBadRequest, "fornecedor deve ser um CNPJ de 14 dígitos, sem pontuação")
			return
		}
		c.Filtros.Fornecedor = v
	}
	if v := q.Get("limite"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > rag.LimiteMaximo {
			erroCliente(w, http.StatusBadRequest, "limite deve estar entre 1 e "+strconv.Itoa(rag.LimiteMaximo))
			return
		}
		c.Limite = n
	}
	resp, err := s.Busca.Buscar(r.Context(), c)
	switch {
	case errors.Is(err, rag.ErrConsultaInvalida):
		erroCliente(w, http.StatusBadRequest, "consulta inválida (vazia ou acima de "+strconv.Itoa(rag.ConsultaMaxRunas)+" caracteres)")
	case err != nil:
		s.erro(w, http.StatusBadGateway, "busca indisponível", err)
	default:
		escrever(w, http.StatusOK, resp)
	}
}

func ipDe(r *http.Request) string {
	h, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return h // X-Forwarded-For NÃO é confiável sem proxy conhecido: não usado
}

// LimitadorIP é um token bucket por IP, com memória limitada.
type LimitadorIP struct {
	mu     sync.Mutex
	por    map[string]*entradaLimite
	r      rate.Limit
	burst  int
	maxIPs int
	agora  func() time.Time
}

type entradaLimite struct {
	l     *rate.Limiter
	visto time.Time
}

func NovoLimitadorIP(r rate.Limit, burst int) *LimitadorIP {
	return &LimitadorIP{por: map[string]*entradaLimite{}, r: r, burst: burst, maxIPs: 10000, agora: time.Now}
}

func (l *LimitadorIP) Permitir(ip string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.agora()
	e, ok := l.por[ip]
	if !ok {
		if len(l.por) >= l.maxIPs { // varre os inativos; se continuar cheio, recusa (fail-closed)
			for k, v := range l.por {
				if now.Sub(v.visto) > 10*time.Minute {
					delete(l.por, k)
				}
			}
			if len(l.por) >= l.maxIPs {
				return false
			}
		}
		e = &entradaLimite{l: rate.NewLimiter(l.r, l.burst)}
		l.por[ip] = e
	}
	e.visto = now
	return e.l.AllowN(now, 1)
}

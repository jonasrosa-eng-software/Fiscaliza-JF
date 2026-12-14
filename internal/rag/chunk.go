package rag

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Pagina é o texto (já mascarado) de uma página, com seu número (a partir de 1).
type Pagina struct {
	Numero int
	Texto  string
}

// Trecho é a unidade citável e indexável.
type Trecho struct {
	Ordem     int
	PaginaIni int
	PaginaFim int
	Secao     string
	Tipo      string // sempre "texto" nesta etapa (ver docs/rag-decisoes.md sobre tabelas)
	Texto     string
	NTokens   int
}

// ConfigChunk usa tokens estimados por EstimarTokens.
type ConfigChunk struct{ Alvo, Max, Min, Sobreposicao int }

// ChunkPadrao segue docs/rag-design.md §2: alvo 300–500, máximo 700, mínimo 80, ~12% de sobreposição.
var ChunkPadrao = ConfigChunk{Alvo: 400, Max: 700, Min: 80, Sobreposicao: 50}

// VersaoPipeline muda quando extração, mascaramento ou chunking mudam de comportamento;
// documentos com versão antiga são reprocessados.
const VersaoPipeline = 1

var reCabecalho = regexp.MustCompile(`(?i)^(?:cl[áa]usula\s+\S+|art(?:igo)?\.?\s*\d+|cap[íi]tulo\s+\S+|se[çc][ãa]o\s+\S+|anexo\s+\S+|termo\s+aditivo|\d{1,2}(?:\.\d{1,2})*[.)]?\s+[A-ZÁÀÂÃÉÊÍÓÔÕÚÇ][A-ZÁÀÂÃÉÊÍÓÔÕÚÇ\s,;-]{3,})`)

type bloco struct {
	texto  string
	pagina int
	secao  string
	inicio bool // começa uma nova seção
}

// Chunk divide páginas já mascaradas em trechos. Determinístico.
func Chunk(paginas []Pagina, cfg ConfigChunk) []Trecho {
	var unidades []bloco
	secao := ""
	for _, p := range paginas {
		for _, pr := range paragrafos(p.Texto) {
			ini := false
			if pr.cabecalho != "" {
				secao = truncar(pr.cabecalho, 120)
				ini = true
			}
			for i, parte := range dividirGrande(pr.texto, cfg) {
				unidades = append(unidades, bloco{texto: parte, pagina: p.Numero, secao: secao, inicio: ini && i == 0})
			}
		}
	}
	var out []Trecho
	var cur *Trecho
	flush := func() {
		if cur != nil {
			cur.Tipo = "texto"
			cur.NTokens = EstimarTokens(cur.Texto)
			out = append(out, *cur)
			cur = nil
		}
	}
	for _, u := range unidades {
		if cur != nil {
			t := EstimarTokens(cur.Texto)
			if t >= cfg.Alvo || t+EstimarTokens(u.texto) > cfg.Max || (u.inicio && t >= cfg.Min) {
				flush()
			}
		}
		if cur == nil {
			cur = &Trecho{Texto: u.texto, PaginaIni: u.pagina, PaginaFim: u.pagina, Secao: u.secao}
			continue
		}
		cur.Texto += "\n\n" + u.texto
		cur.PaginaFim = u.pagina
	}
	flush()
	out = fundirPequenos(out, cfg)
	for i := range out {
		out[i].Ordem = i
	}
	return out
}

// fundirPequenos junta trechos abaixo do mínimo ao anterior (ou ao seguinte), se couber no máximo.
func fundirPequenos(ts []Trecho, cfg ConfigChunk) []Trecho {
	for i := 0; i < len(ts); i++ {
		if EstimarTokens(ts[i].Texto) >= cfg.Min || len(ts) == 1 {
			continue
		}
		t := EstimarTokens(ts[i].Texto)
		switch {
		case i > 0 && EstimarTokens(ts[i-1].Texto)+t <= cfg.Max:
			ts[i-1].Texto += "\n\n" + ts[i].Texto
			ts[i-1].PaginaFim = ts[i].PaginaFim
			ts = append(ts[:i], ts[i+1:]...)
			i--
		case i+1 < len(ts) && EstimarTokens(ts[i+1].Texto)+t <= cfg.Max:
			ts[i+1].Texto = ts[i].Texto + "\n\n" + ts[i+1].Texto
			ts[i+1].PaginaIni = ts[i].PaginaIni
			ts[i+1].Secao = ts[i].Secao
			ts = append(ts[:i], ts[i+1:]...)
			i--
		}
	}
	return ts
}

type paragrafo struct {
	cabecalho string // 1ª linha, se for cabeçalho de cláusula/artigo/seção
	texto     string
}

// paragrafos separa por linha em branco; linhas de cabeçalho iniciam novo parágrafo.
// Quebras simples dentro do parágrafo viram espaço (texto corrido do PDF).
func paragrafos(t string) []paragrafo {
	var out []paragrafo
	var atual []string
	fecha := func() {
		if len(atual) > 0 {
			p := paragrafo{texto: strings.Join(atual, " ")}
			if reCabecalho.MatchString(atual[0]) {
				p.cabecalho = atual[0]
			}
			out = append(out, p)
			atual = nil
		}
	}
	for _, l := range strings.Split(t, "\n") {
		l = strings.TrimSpace(l)
		switch {
		case l == "":
			fecha()
		case reCabecalho.MatchString(l) && len(atual) > 0:
			fecha()
			atual = append(atual, l)
		default:
			atual = append(atual, l)
		}
	}
	fecha()
	return out
}

func truncar(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

// dividirGrande devolve o bloco inteiro se couber em Max; senão divide por sentenças
// (com sobreposição) e, em último caso, por palavras, sem separar "R$" do valor.
func dividirGrande(b string, cfg ConfigChunk) []string {
	if EstimarTokens(b) <= cfg.Max {
		return []string{b}
	}
	var sents []string
	for _, s := range sentencas(b) {
		sents = append(sents, quebrarPorPalavras(s, cfg.Alvo)...)
	}
	var partes []string
	var cur []string
	curT := 0
	for _, s := range sents {
		st := EstimarTokens(s)
		if len(cur) > 0 && curT+st > cfg.Alvo {
			partes = append(partes, strings.Join(cur, " "))
			cur, curT = sobreposicao(cur, cfg.Sobreposicao), 0
			for _, c := range cur {
				curT += EstimarTokens(c)
			}
		}
		cur = append(cur, s)
		curT += st
	}
	if len(cur) > 0 {
		partes = append(partes, strings.Join(cur, " "))
	}
	return partes
}

// sobreposicao devolve as últimas sentenças somando até n tokens (no máximo n).
func sobreposicao(sents []string, n int) []string {
	var out []string
	t := 0
	for i := len(sents) - 1; i >= 0; i-- {
		st := EstimarTokens(sents[i])
		if t+st > n {
			break
		}
		out = append([]string{sents[i]}, out...)
		t += st
	}
	return out
}

var abreviaturas = map[string]bool{
	"art": true, "arts": true, "n": true, "nº": true, "n°": true, "nos": true, "sr": true, "sra": true,
	"dr": true, "dra": true, "ltda": true, "inc": true, "par": true, "fl": true, "fls": true, "cap": true,
	"av": true, "proc": true, "ex": true, "exmo": true, "exma": true, "pág": true, "p": true, "pp": true,
	"s.a": true, "s/a": true, "c/c": true, "cf": true, "obs": true, "al": true, "min": true, "prof": true,
}

// sentencas divide em ".", "!", "?", ";" seguidos de espaço e maiúscula/dígito,
// exceto após abreviaturas, numeração ("1.", "2.1.") e dentro de valores/datas/números.
func sentencas(t string) []string {
	rs := []rune(t)
	var out []string
	ini := 0
	for i, r := range rs {
		if !strings.ContainsRune(".!?;", r) || i+2 >= len(rs) || !unicode.IsSpace(rs[i+1]) {
			continue
		}
		prox := rs[i+2]
		if !unicode.IsUpper(prox) && !unicode.IsDigit(prox) {
			continue
		}
		palavra := ultimaPalavra(rs[ini : i+1])
		if r == '.' && (abreviaturas[strings.ToLower(strings.TrimSuffix(palavra, "."))] || soNumeracao(palavra)) {
			continue
		}
		out = append(out, strings.TrimSpace(string(rs[ini:i+1])))
		ini = i + 1
	}
	if resto := strings.TrimSpace(string(rs[ini:])); resto != "" {
		out = append(out, resto)
	}
	return out
}

func ultimaPalavra(rs []rune) string {
	i := len(rs)
	for i > 0 && !unicode.IsSpace(rs[i-1]) {
		i--
	}
	return string(rs[i:])
}

func soNumeracao(p string) bool {
	p = strings.TrimSuffix(p, ".")
	if p == "" {
		return false
	}
	for _, r := range p {
		if !unicode.IsDigit(r) && r != '.' {
			return false
		}
	}
	return true
}

// quebrarPorPalavras é o último recurso para uma "sentença" maior que o alvo. Mantém
// "R$", "nº", "Art." etc. junto da palavra seguinte para não separar rótulo e valor.
func quebrarPorPalavras(s string, alvo int) []string {
	if EstimarTokens(s) <= alvo {
		return []string{s}
	}
	var grupos []string
	ws := strings.Fields(s)
	for i := 0; i < len(ws); i++ {
		g := ws[i]
		for i+1 < len(ws) && colaComProxima(g) {
			i++
			g += " " + ws[i]
		}
		grupos = append(grupos, g)
	}
	var out []string
	cur := ""
	for _, g := range grupos {
		if cur != "" && EstimarTokens(cur+" "+g) > alvo {
			out = append(out, cur)
			cur = ""
		}
		if cur == "" {
			cur = g
		} else {
			cur += " " + g
		}
	}
	if cur != "" {
		out = append(out, cur)
	}
	return out
}

func colaComProxima(w string) bool {
	switch strings.ToLower(w) {
	case "r$", "nº", "n°", "no", "art.", "arts.", "§", "§§", "lei", "decreto", "cláusula", "clausula", "item", "processo":
		return true
	}
	return false
}

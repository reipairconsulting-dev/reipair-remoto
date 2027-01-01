package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/reipair/reipair-remoto/protocolo"
)

// Pareamento (2.3.65.21): o modo padrao quando o programa e aberto por duplo clique. O cliente cola os dados de
// conexao ("<sessao_uuid>:<64 hex>", mostrados pela pagina depois do codigo de acesso), le o texto de consentimento
// e escolhe Permitir ou Recusar. So com "Permitir" o programa chama a Edge de consentimento (camada 2) e, depois,
// a Edge do ticket, uma vez por conexao com o sinal (FonteTicket). Nenhum endereco vem de argumento: a Edge e o
// sinal sao fixos no binario (build de producao).

// versaoTextoAgente e a versao do texto de consentimento do programa; a Edge so aceita exatamente esta.
const versaoTextoAgente = "agente-v2-2026-11-28"

// Edge Functions da sessao assistida (publicas, verify_jwt = false: o programa nao tem conta, so o segredo da sessao;
// por isso nao ha cabecalho apikey). A base e propria deste arquivo e e conferida contra destinos.Producao() em teste.
const (
	baseEdgeProducao = "https://zfnfqcbnxzguforojabq.supabase.co/functions/v1"
	funcConsentir    = "reipairsys-remoto-agente"        // acoes: info_sessao, consentir, recusar_agente (corpo {acao, sessao_id, segredo, ...})
	funcTicketAgente = "reipairsys-remoto-agente-ticket" // {sessao_id, segredo} -> {ok, ticket, expira_em}
)

const (
	edgePrazo      = 15 * time.Second
	edgeRespostaMx = 64 << 10
	tentativasLer  = 3
)

var (
	errDadosInvalidos   = errors.New("os dados de conexao nao estao no formato esperado")
	errRecusadoDono     = errors.New("o dono do computador recusou: nada foi liberado")
	errSessaoNegada     = errors.New("a sessao nao existe mais, expirou ou o segredo nao vale; peca uma nova sessao ao tecnico")
	errSessaoIndisp     = errors.New("a sessao nao esta disponivel (ja terminou, ja foi usada ou espera outro passo); peca uma nova sessao ao tecnico")
	errEdgeIndisponivel = errors.New("servidor indisponivel")

	reSessaoUUID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	reSegredo    = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// ParseDadosConexao valida estritamente "<uuid>:<64 hex>" (so apara espaco e quebra de linha nas pontas, que a
// colagem costuma trazer). O uuid pode vir em maiusculas e e normalizado; o segredo e sempre minusculo, como a Edge exige.
func ParseDadosConexao(bruto string) (sessao, segredo string, err error) {
	s := strings.TrimSpace(bruto)
	i := strings.IndexByte(s, ':')
	if i < 0 || strings.Count(s, ":") != 1 {
		return "", "", errDadosInvalidos
	}
	sessao, segredo = strings.ToLower(s[:i]), s[i+1:]
	if !reSessaoUUID.MatchString(sessao) || !reSegredo.MatchString(segredo) {
		return "", "", errDadosInvalidos
	}
	return sessao, segredo, nil
}

// perfilAgente e o que o programa concede na camada 2. O perfil efetivo (pedido pelo tecnico E concedido aqui)
// volta da Edge. O programa so implementa video e controle: o resto fica sempre recusado.
type perfilAgente struct {
	Controle        bool `json:"controle"`
	Clipboard       bool `json:"clipboard"`
	Arquivos        bool `json:"arquivos"`
	Audio           bool `json:"audio"`
	BloqueioEntrada bool `json:"bloqueioEntrada"`
	Privacidade     bool `json:"privacidade"`
	Reiniciar       bool `json:"reiniciar"`
}

// perfilConcedidoPeloAgente: controle ate o limite do que o programa faz; o controle ainda e uma SEGUNDA pergunta (S3).
func perfilConcedidoPeloAgente() perfilAgente { return perfilAgente{Controle: true} }

// descricaoPedido diz, em portugues simples, o que o tecnico pediu (so o que o programa entende; o resto e dito como recusado).
func descricaoPedido(p perfilAgente) string {
	linhas := []string{" - ver a tela deste computador"}
	if p.Controle {
		linhas = append(linhas, " - controlar mouse e teclado (só se você permitir de novo, numa pergunta separada)")
	}
	var extras []string
	for _, e := range []struct {
		on   bool
		nome string
	}{{p.Clipboard, "área de transferência"}, {p.Arquivos, "arquivos"}, {p.Audio, "áudio"}, {p.BloqueioEntrada, "bloquear seu mouse e teclado"}, {p.Privacidade, "tela preta"}, {p.Reiniciar, "reiniciar o computador"}} {
		if e.on {
			extras = append(extras, e.nome)
		}
	}
	if len(extras) > 0 {
		linhas = append(linhas, " - também pediu: "+strings.Join(extras, ", ")+" (este programa NÃO oferece isso: será recusado)")
	}
	return strings.Join(linhas, "\n")
}

// textoConsentimento e o texto da versaoTextoAgente. Mudou o texto, muda a versao (e a Edge precisa aceita-la).
func textoConsentimento(i infoSessao) string {
	os := ""
	if i.OS != "" {
		os = "OS: " + i.OS + "\n"
	}
	return "Permitir que o técnico veja a tela deste computador?\n\n" +
		"Loja: " + i.Loja + "\n" +
		"Técnico: " + i.Tecnico + "\n" + os + "\n" +
		"O que foi pedido:\n" + descricaoPedido(i.Pedido) + "\n\n" +
		"Ao clicar em SIM (Permitir):\n" +
		" - antes de qualquer imagem sair daqui, você confirma um código de 6 números que o técnico leu;\n" +
		" - uma faixa de aviso fica visível durante toda a sessão;\n" +
		" - você encerra o acesso quando quiser fechando este programa.\n\n" +
		"Se você não reconhece esta loja ou não pediu este atendimento, clique NÃO.\n\n" +
		"(texto " + versaoTextoAgente + ")"
}

// clienteEdge chama as Edge Functions publicas da sessao assistida. Base e fixa em producao.
type clienteEdge struct {
	Base    string // sem barra final
	HTTP    *http.Client
	Relogio relogioServidor // hora do servidor, aprendida das respostas
}

func novoClienteEdgeProducao() *clienteEdge {
	return &clienteEdge{Base: baseEdgeProducao, HTTP: &http.Client{
		Timeout:       edgePrazo,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

type respostaEdge struct {
	OK          bool          `json:"ok"`
	Erro        string        `json:"erro"`
	Perfil      *perfilAgente `json:"perfil"`
	Ticket      string        `json:"ticket"`
	LojaNome    string        `json:"loja_nome"`
	TecnicoNome string        `json:"tecnico_nome"`
	OsNumero    any           `json:"os_numero"`

	// Modelo AnyDesk (2.3.65.25)
	ComputadorID string `json:"computador_id"`
	IDPublico    string `json:"id_publico"`
	Credencial   string `json:"credencial"`
	Desafio      string `json:"desafio"`
	LojaRef      string `json:"loja_ref"` // aceite: identificador da loja (so para "tirar a loja" depois)
}

// infoSessao e o que a pagina de consentimento do programa mostra ao dono (A2): quem pede e o que pede.
type infoSessao struct {
	Loja, Tecnico, OS string
	Pedido            perfilAgente
}

// limpar tira controles e quebras (o texto vem do servidor e vai para uma caixa de dialogo) e limita o tamanho.
func limpar(s string, max int) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(s) {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) {
			r = ' '
		}
		b.WriteRune(r)
	}
	t := strings.Join(strings.Fields(b.String()), " ")
	if rs := []rune(t); len(rs) > max {
		t = string(rs[:max]) + "..."
	}
	return t
}

// post envia JSON e devolve status + corpo decodificado. Nunca registra corpo nem segredo.
func (c *clienteEdge) post(ctx context.Context, funcao string, corpo any) (int, respostaEdge, error) {
	var r respostaEdge
	b, err := json.Marshal(corpo)
	if err != nil {
		return 0, r, err
	}
	ctx, cancel := context.WithTimeout(ctx, edgePrazo)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.Base+"/"+funcao, bytes.NewReader(b))
	if err != nil {
		return 0, r, err
	}
	req.Header.Set("Content-Type", "application/json")
	cli := c.HTTP
	if cli == nil {
		cli = http.DefaultClient
	}
	envio := time.Now()
	resp, err := cli.Do(req)
	if err != nil {
		if erroDeData(err) {
			return 0, r, fmt.Errorf("%w: %w", errEdgeIndisponivel, errDataErrada)
		}
		return 0, r, fmt.Errorf("%w: %w", errEdgeIndisponivel, errSemRede)
	}
	defer resp.Body.Close()
	c.Relogio.aprender(resp, envio, time.Now())
	dados, err := io.ReadAll(io.LimitReader(resp.Body, edgeRespostaMx))
	if err != nil {
		return resp.StatusCode, r, fmt.Errorf("%w: resposta interrompida", errEdgeIndisponivel)
	}
	_ = json.Unmarshal(dados, &r) // corpo que nao e JSON fica com ok=false e vale so o status
	return resp.StatusCode, r, nil
}

var errSemRede = errors.New("sem conexao com o servidor")

// errosEdge e a lista FECHADA de codigos que as Edge Functions do programa devolvem (ErroPublico de
// _shared/remoto-publico.ts, mais os da Edge do ticket). Codigo fora da lista cai em mensagem generica.
var errosEdge = map[string]error{
	"link_invalido":                  errSessaoNegada,
	"negado":                         errSessaoNegada,
	"segredo_invalido":               errSessaoNegada,
	"indisponivel":                   errSessaoIndisp,
	"estado_final":                   errSessaoIndisp,
	"codigo_invalido":                errors.New("o codigo de acesso esta errado; digite-o de novo na pagina do tecnico"),
	"codigo_invalidado":              errors.New("o codigo de acesso foi bloqueado por tentativas erradas; peca uma nova sessao ao tecnico"),
	"codigo_expirado":                errors.New("o codigo de acesso venceu; peca uma nova sessao ao tecnico"),
	"consentimento_ausente":          errors.New("o codigo de acesso ainda nao foi digitado na pagina; faca isso primeiro e copie os dados de conexao de novo"),
	"texto_consentimento_nao_aceito": errors.New("esta versao do programa e antiga; peca ao tecnico a versao nova"),
	"limite":                         errors.New("muitas tentativas; espere alguns minutos e tente de novo"),
	"falha":                          fmt.Errorf("%w: erro interno do servidor; tente de novo em alguns minutos", errEdgeIndisponivel),
	"nao_configurado":                fmt.Errorf("%w: o servico ainda nao esta configurado; avise a loja", errEdgeIndisponivel),
	"metodo":                         errors.New("pedido recusado pelo servidor (metodo); atualize o programa"),
	"corpo_invalido":                 errors.New("pedido recusado pelo servidor (formato); atualize o programa"),
	"corpo_grande":                   errors.New("pedido recusado pelo servidor (tamanho); atualize o programa"),
}

// mensagemErroEdge traduz o codigo neutro da Edge para o cliente (sem detalhes internos).
func mensagemErroEdge(status int, erro string) error {
	if e, ok := errosEdge[erro]; ok {
		return e
	}
	switch {
	case status == http.StatusTooManyRequests:
		return errosEdge["limite"]
	case status == http.StatusForbidden:
		return errSessaoNegada
	case status >= 500:
		return fmt.Errorf("%w (codigo %d)", errEdgeIndisponivel, status)
	}
	return fmt.Errorf("o servidor respondeu de um jeito inesperado (codigo %d); atualize o programa ou tente de novo", status)
}

// InfoSessao pergunta quem e a loja, o tecnico, a OS e o perfil pedido (sem consumir nada).
func (c *clienteEdge) InfoSessao(ctx context.Context, sessao, segredo string) (infoSessao, error) {
	status, r, err := c.post(ctx, funcConsentir, map[string]any{"acao": "info_sessao", "sessao_id": sessao, "segredo": segredo})
	if err != nil {
		return infoSessao{}, err
	}
	if status != http.StatusOK || !r.OK || r.Perfil == nil {
		return infoSessao{}, mensagemErroEdge(status, r.Erro)
	}
	os := ""
	switch v := r.OsNumero.(type) {
	case string:
		os = v
	case float64:
		os = strconv.FormatFloat(v, 'f', -1, 64)
	}
	return infoSessao{Loja: limpar(r.LojaNome, 80), Tecnico: limpar(r.TecnicoNome, 80), OS: limpar(os, 24), Pedido: *r.Perfil}, nil
}

// Recusar avisa a Edge que o dono disse NAO (melhor esforco: se a acao ainda nao existir ou a rede falhar, so encerra).
func (c *clienteEdge) Recusar(ctx context.Context, sessao, segredo string) {
	_, _, _ = c.post(ctx, funcConsentir, map[string]any{"acao": "recusar_agente", "sessao_id": sessao, "segredo": segredo})
}

// Consentir envia a camada 2 (o "Permitir" aqui) e devolve o perfil efetivo.
func (c *clienteEdge) Consentir(ctx context.Context, sessao, segredo string) (perfilAgente, error) {
	status, r, err := c.post(ctx, funcConsentir, map[string]any{
		"acao": "consentir", "sessao_id": sessao, "segredo": segredo,
		"perfil_concedido": perfilConcedidoPeloAgente(), "versao_texto": versaoTextoAgente,
	})
	if err != nil {
		return perfilAgente{}, err
	}
	if status != http.StatusOK || !r.OK || r.Perfil == nil {
		return perfilAgente{}, mensagemErroEdge(status, r.Erro)
	}
	return *r.Perfil, nil
}

// Ticket pede um ticket rr1 novo (uso unico, 120 s). O endereco do sinal que a Edge possa devolver e IGNORADO.
func (c *clienteEdge) Ticket(ctx context.Context, sessao, segredo string) (string, error) {
	status, r, err := c.post(ctx, funcTicketAgente, map[string]any{"sessao_id": sessao, "segredo": segredo})
	if err != nil {
		return "", err
	}
	if status != http.StatusOK || !r.OK || r.Ticket == "" {
		return "", mensagemErroEdge(status, r.Erro)
	}
	sid, err := protocolo.SidDoTicket(r.Ticket)
	if err != nil || sid != sessao {
		return "", fmt.Errorf("%w: ticket recebido nao confere com a sessao", errEdgeIndisponivel)
	}
	return r.Ticket, nil
}

// fonteEdge e a FonteTicket do pareamento: um ticket novo da Edge a cada conexao com o sinal.
type fonteEdge struct {
	cli             *clienteEdge
	sessao, segredo string
}

func (f *fonteEdge) Proximo(ctx context.Context) (string, error) {
	return f.cli.Ticket(ctx, f.sessao, f.segredo)
}

// interacao reune o que o pareamento pede ao usuario (console e caixa do Windows), para testar sem tela.
type interacao struct {
	LerDados  func() (string, error)  // le a linha colada
	Consentir func(texto string) bool // Permitir = true; o padrao da caixa e Recusar
	Avisar    func(msg string)
}

// resultadoPareamento e o que o laco principal usa depois do "Permitir".
type resultadoPareamento struct {
	Fonte  FonteTicket
	Perfil perfilAgente
	Sessao string
}

// Parear le e valida os dados, mostra o texto, e so com "Permitir" chama a Edge de consentimento.
func Parear(ctx context.Context, cli *clienteEdge, in interacao) (*resultadoPareamento, error) {
	var sessao, segredo string
	for i := 0; ; i++ {
		linha, err := in.LerDados()
		if err != nil {
			return nil, fmt.Errorf("leitura dos dados de conexao: %w", err)
		}
		if sessao, segredo, err = ParseDadosConexao(linha); err == nil {
			break
		}
		if i+1 >= tentativasLer {
			return nil, errDadosInvalidos
		}
		in.Avisar("Os dados não estão no formato esperado (<código da sessão>:<segredo>). Copie de novo, inteiro, da página do técnico.")
	}
	// A2: o dono ve QUEM pede antes de decidir. Sem a informacao do servidor nao ha consentimento as cegas.
	info, err := cli.InfoSessao(ctx, sessao, segredo)
	if err != nil {
		return nil, err
	}
	if !in.Consentir(textoConsentimento(info)) {
		cli.Recusar(ctx, sessao, segredo)
		return nil, errRecusadoDono
	}
	perfil, err := cli.Consentir(ctx, sessao, segredo)
	if err != nil {
		return nil, err
	}
	return &resultadoPareamento{Fonte: &fonteEdge{cli: cli, sessao: sessao, segredo: segredo}, Perfil: perfil, Sessao: sessao}, nil
}

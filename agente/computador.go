package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/reipair/reipair-remoto/agente/permanente/dispositivo"
	"github.com/reipair/reipair-remoto/agente/permanente/servidor"
	"github.com/reipair/reipair-remoto/protocolo"
)

// Modelo AnyDesk (2.3.65.25, R1 a R3): o programa abre SEM cadastro, gera a chave Ed25519 local, registra a chave publica na Edge publica e recebe do
// servidor o ID de 9 digitos ("482 915 307") e a credencial de presenca rc1 (7 dias). A mesma chave registrada de novo devolve o mesmo ID (idempotente);
// por isso a perda do arquivo local nao cria ID novo enquanto a chave existir, e apagar a pasta inteira gera um ID novo (o antigo nunca e reaproveitado).

// Contextos assinados pelo computador (dominio separado: cada assinatura so vale para o seu fim).
const (
	ctxRegistro       = "registro"
	ctxRenovar        = "renovar-credencial"
	ctxSessao         = "sessao-computador"
	ctxAceite         = "aceite"
	ctxRecusa         = "recusa"
	// Acesso sem supervisao (2.3.65.25.8): cada contexto assina UM fim, assim a prova de uma acao nunca vale para outra.
	ctxAceitePermitindo = "aceite-permitindo"     // aceite com "Permitir que esta loja acesse sem supervisao" marcado
	ctxAceiteSemSup     = "aceite-sem-supervisao" // aceite automatico de pedido sem_supervisao (loja ja autorizada)
	ctxSenhaDefinida    = "senha-definida"
	ctxSenhaRemovida    = "senha-removida"
	ctxRetirarLoja      = "retirar-loja"
	ctxSenhaErrada      = "senha-errada"
	ctxSenhaCorreta     = "senha-correta"
	versaoTextoPedido = "agente-v4-2027-01-01"
	renovarFaltando   = 48 * time.Hour // renova quando faltar 2 dias para vencer
)

var (
	reCredencial     = regexp.MustCompile(`^rc1\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+$`)
	errNaoRegistrado = errors.New("este computador ainda nao foi registrado")
)

// registroLocal e o que fica em disco ao lado da chave (nada secreto alem da credencial de presenca, que sozinha nao permite nada: a presenca
// exige tambem a assinatura da chave privada).
type registroLocal struct {
	ComputadorID string `json:"computador_id"`
	IDPublico    string `json:"id_publico"`
	Credencial   string `json:"credencial"`
	ChavePublica string `json:"chave_publica"`
}

// Computador e o aggregate local: chave, registro, credencial e as chamadas assinadas a Edge publica.
type Computador struct {
	Edge    *clienteEdge
	Chave   *dispositivo.Chave
	Pasta   string
	Versao  string
	Agora   func() time.Time
	HostAPI string // host da Edge (entra nas assinaturas; vem de destinos em producao)

	mu  sync.Mutex
	reg registroLocal
}

func (c *Computador) agora() time.Time {
	if c.Agora != nil {
		return c.Agora()
	}
	if c.Edge != nil {
		return c.Edge.Relogio.agora()
	}
	return time.Now()
}

func (c *Computador) arquivoRegistro() string { return filepath.Join(c.Pasta, "registro.json") }

// FormatarID mostra "482915307" como "482 915 307".
func FormatarID(id string) string {
	if len(id) != 9 {
		return id
	}
	return id[:3] + " " + id[3:6] + " " + id[6:]
}

// IDPublico devolve o ID de 9 digitos (vazio antes do registro).
func (c *Computador) IDPublico() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.reg.IDPublico
}

// ComputadorID devolve o identificador interno (uuid), usado nas mensagens assinadas.
func (c *Computador) ComputadorID() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.reg.ComputadorID
}

func (c *Computador) carregarLocal() {
	b, err := os.ReadFile(c.arquivoRegistro())
	if err != nil {
		return
	}
	var r registroLocal
	if json.Unmarshal(b, &r) != nil || r.ChavePublica != c.Chave.PublicaTexto() || !servidor.IDValido(r.IDPublico) ||
		!reSessaoUUID.MatchString(r.ComputadorID) {
		return // arquivo de outra chave ou adulterado: o servidor devolve o mesmo ID para a mesma chave
	}
	c.reg = r
}

func (c *Computador) gravarLocal() error {
	b, err := json.Marshal(c.reg)
	if err != nil {
		return err
	}
	return dispositivo.GravarRestrito(c.arquivoRegistro(), b, nil)
}

// assinar prova a posse da chave para um contexto, com o host da Edge e o carimbo de agora.
func (c *Computador) assinar(contexto, id string, desafio []byte) (assinatura string, carimbo int64, err error) {
	carimbo = c.agora().Unix()
	sig, err := c.Chave.Assinar(contexto, id, c.HostAPI, carimbo, desafio)
	if err != nil {
		return "", 0, err
	}
	return base64.RawURLEncoding.EncodeToString(sig), carimbo, nil
}

func (c *Computador) corpoProva(acao, contexto, id, desafioTexto string, extra map[string]any) (map[string]any, error) {
	bytes, err := base64.RawURLEncoding.DecodeString(desafioTexto)
	if err != nil {
		return nil, errors.New("desafio invalido")
	}
	sig, carimbo, err := c.assinar(contexto, id, bytes)
	if err != nil {
		return nil, err
	}
	corpo := map[string]any{"acao": acao, "computador_id": id, "desafio": desafioTexto, "host": c.HostAPI, "carimbo": carimbo, "assinatura": sig}
	for k, v := range extra {
		corpo[k] = v
	}
	return corpo, nil
}

// Registrar garante o ID: usa o registro local se ele confere com a chave; senao registra na Edge (idempotente por chave publica).
func (c *Computador) Registrar(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.carregarLocal()
	if c.reg.IDPublico != "" && reCredencial.MatchString(c.reg.Credencial) {
		return nil
	}
	pub := c.Chave.Publica()
	var status int
	var r respostaEdge
	for tentativa := 0; ; tentativa++ {
		desvio := c.Edge.Relogio.desvio.Load()
		sig, carimbo, err := c.assinar(ctxRegistro, "-", pub)
		if err != nil {
			return err
		}
		status, r, err = c.Edge.post(ctx, funcConsentir, map[string]any{
			"acao": "registrar_computador", "chave_publica": c.Chave.PublicaTexto(), "so": "windows", "versao_agente": c.Versao,
			"host": c.HostAPI, "carimbo": carimbo, "assinatura": sig,
		})
		if err != nil {
			return err
		}
		// A primeira resposta ensina a hora do servidor: se o relogio daqui estava errado, assina de novo na hora certa, uma vez so.
		if r.OK || tentativa > 0 || c.Edge.Relogio.desvio.Load() == desvio {
			break
		}
	}
	if status != http.StatusOK || !r.OK || !servidor.IDValido(r.IDPublico) || !reSessaoUUID.MatchString(r.ComputadorID) || !reCredencial.MatchString(r.Credencial) {
		return mensagemErroEdge(status, r.Erro)
	}
	c.reg = registroLocal{ComputadorID: strings.ToLower(r.ComputadorID), IDPublico: r.IDPublico, Credencial: r.Credencial, ChavePublica: c.Chave.PublicaTexto()}
	return c.gravarLocal()
}

// vencimentoCredencial le o exp do payload da credencial (so para decidir quando renovar; quem confere a assinatura e o Worker).
func vencimentoCredencial(cred string) (time.Time, bool) {
	p := strings.Split(cred, ".")
	if len(p) != 3 {
		return time.Time{}, false
	}
	b, err := base64.RawURLEncoding.DecodeString(p[1])
	if err != nil {
		return time.Time{}, false
	}
	var o struct {
		Exp int64 `json:"exp"`
	}
	if json.Unmarshal(b, &o) != nil || o.Exp <= 0 {
		return time.Time{}, false
	}
	return time.Unix(o.Exp, 0), true
}

// Credencial devolve a credencial de presenca, renovando-a (assinada pela chave do computador) quando faltar menos de 2 dias.
func (c *Computador) Credencial(ctx context.Context) (string, error) {
	c.mu.Lock()
	cred := c.reg.Credencial
	id := c.reg.ComputadorID
	c.mu.Unlock()
	if id == "" || cred == "" {
		return "", errNaoRegistrado
	}
	if exp, ok := vencimentoCredencial(cred); ok && exp.Sub(c.agora()) > renovarFaltando {
		return cred, nil
	}
	nova, err := c.renovar(ctx, id)
	if err != nil {
		if exp, ok := vencimentoCredencial(cred); ok && exp.After(c.agora()) {
			return cred, nil // renovar falhou, mas a atual ainda vale: segue e tenta de novo na proxima conexao
		}
		return "", err
	}
	return nova, nil
}

func (c *Computador) desafio(ctx context.Context, id, contexto string) (string, error) {
	status, r, err := c.Edge.post(ctx, funcConsentir, map[string]any{"acao": "desafio_computador", "computador_id": id, "contexto": contexto})
	if err != nil {
		return "", err
	}
	if status != http.StatusOK || !r.OK || r.Desafio == "" {
		return "", mensagemErroEdge(status, r.Erro)
	}
	return r.Desafio, nil
}

func (c *Computador) renovar(ctx context.Context, id string) (string, error) {
	d, err := c.desafio(ctx, id, ctxRenovar)
	if err != nil {
		return "", err
	}
	corpo, err := c.corpoProva("renovar_credencial", ctxRenovar, id, d, nil)
	if err != nil {
		return "", err
	}
	status, r, err := c.Edge.post(ctx, funcConsentir, corpo)
	if err != nil {
		return "", err
	}
	if status != http.StatusOK || !r.OK || !reCredencial.MatchString(r.Credencial) {
		return "", mensagemErroEdge(status, r.Erro)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.reg.Credencial = r.Credencial
	_ = c.gravarLocal()
	return r.Credencial, nil
}

// TicketSessao pede um ticket rr1 novo do agente para (re)conectar a sinalizacao de uma sessao ja autorizada.
func (c *Computador) TicketSessao(ctx context.Context, sessao string) (string, error) {
	id := c.ComputadorID()
	if id == "" {
		return "", errNaoRegistrado
	}
	d, err := c.desafio(ctx, id, ctxSessao)
	if err != nil {
		return "", err
	}
	corpo, err := c.corpoProva("ticket_sessao", ctxSessao, id, d, map[string]any{"sessao_id": sessao})
	if err != nil {
		return "", err
	}
	status, r, err := c.Edge.post(ctx, funcConsentir, corpo)
	if err != nil {
		return "", err
	}
	return ticketDaResposta(status, r, sessao)
}

func ticketDaResposta(status int, r respostaEdge, sessao string) (string, error) {
	if status != http.StatusOK || !r.OK || r.Ticket == "" {
		return "", mensagemErroEdge(status, r.Erro)
	}
	sid, err := protocolo.SidDoTicket(r.Ticket)
	if err != nil || sid != sessao {
		return "", fmt.Errorf("%w: ticket recebido nao confere com a sessao", errEdgeIndisponivel)
	}
	return r.Ticket, nil
}

// modoAceite diz como o aceite foi dado (e assinado): normal, permitindo a loja sem supervisao, ou automatico de uma loja ja autorizada.
type modoAceite int

const (
	aceiteNormal modoAceite = iota
	aceitePermitindo
	aceiteAutomatico
)

func (m modoAceite) contexto() string {
	switch m {
	case aceitePermitindo:
		return ctxAceitePermitindo
	case aceiteAutomatico:
		return ctxAceiteSemSup
	}
	return ctxAceite
}

// resultadoAceite e o que o servidor devolve ao aceite: o ticket do programa, o perfil efetivo e o identificador da loja (para "tirar a loja" depois).
type resultadoAceite struct {
	Ticket  string
	Perfil  perfilAgente
	LojaRef string
}

// Aceitar devolve o aceite assinado (o nonce do pedido, assinado pelo servidor, e o desafio) e recebe o ticket e o perfil efetivo.
func (c *Computador) Aceitar(ctx context.Context, sessao, nonce string, perfil perfilAgente, modo modoAceite) (resultadoAceite, error) {
	id := c.ComputadorID()
	extra := map[string]any{"sessao_id": sessao, "perfil_concedido": perfil, "versao_texto": versaoTextoPedido, "contexto_aceite": modo.contexto()}
	if modo == aceitePermitindo {
		extra["permitir_sem_supervisao"] = true
	}
	corpo, err := c.corpoProva("aceitar_pedido", modo.contexto(), id, nonce, extra)
	if err != nil {
		return resultadoAceite{}, err
	}
	status, r, err := c.Edge.post(ctx, funcConsentir, corpo)
	if err != nil {
		return resultadoAceite{}, err
	}
	t, err := ticketDaResposta(status, r, sessao)
	if err != nil || r.Perfil == nil {
		if err == nil {
			err = errSessaoIndisp
		}
		return resultadoAceite{}, err
	}
	ref := strings.ToLower(r.LojaRef)
	if !reSessaoUUID.MatchString(ref) {
		ref = ""
	}
	return resultadoAceite{Ticket: t, Perfil: *r.Perfil, LojaRef: ref}, nil
}

// acaoComDesafio faz uma acao assinada com nonce emitido pelo servidor (desafio_computador) e devolve a resposta.
func (c *Computador) acaoComDesafio(ctx context.Context, acao, contexto string, extra map[string]any) error {
	id := c.ComputadorID()
	if id == "" {
		return errNaoRegistrado
	}
	d, err := c.desafio(ctx, id, contexto)
	if err != nil {
		return err
	}
	corpo, err := c.corpoProva(acao, contexto, id, d, extra)
	if err != nil {
		return err
	}
	status, r, err := c.Edge.post(ctx, funcConsentir, corpo)
	if err != nil {
		return err
	}
	if status != http.StatusOK || !r.OK {
		return mensagemErroEdge(status, r.Erro)
	}
	return nil
}

// ConfigurarSenha avisa o servidor (acao assinada) que este computador tem ou deixou de ter senha de acesso sem supervisao. Sem senha, o servidor
// nem cria pedido sem_supervisao; ao remover, o servidor tambem tira todas as lojas autorizadas.
func (c *Computador) ConfigurarSenha(ctx context.Context, definida bool) error {
	ctxN := ctxSenhaRemovida
	if definida {
		ctxN = ctxSenhaDefinida
	}
	return c.acaoComDesafio(ctx, "config_senha", ctxN, map[string]any{"definida": definida})
}

// RetirarLoja avisa o servidor (acao assinada) que a loja nao pode mais entrar sem supervisao neste computador.
func (c *Computador) RetirarLoja(ctx context.Context, ref string) error {
	if !reSessaoUUID.MatchString(ref) {
		return errors.New("loja sem identificador; remova a senha para tirar todas")
	}
	return c.acaoComDesafio(ctx, "retirar_loja", ctxRetirarLoja, map[string]any{"loja_ref": ref})
}

// SenhaResultado avisa o servidor, com prova de posse, que a senha de uma sessao sem supervisao foi digitada certa ou errada (auditoria, contagem e
// bloqueio de 15 minutos no servidor). Melhor esforco: a conferencia e o bloqueio de verdade sao locais.
func (c *Computador) SenhaResultado(ctx context.Context, sessao string, correta bool) error {
	ctxN := ctxSenhaErrada
	if correta {
		ctxN = ctxSenhaCorreta
	}
	return c.acaoComDesafio(ctx, "senha_resultado", ctxN, map[string]any{"sessao_id": sessao, "correta": correta})
}

// Recusar devolve a recusa assinada (melhor esforco: se a rede falhar, o pedido vence sozinho em 60 s).
func (c *Computador) Recusar(ctx context.Context, sessao, nonce string, naoReconheco bool) error {
	id := c.ComputadorID()
	corpo, err := c.corpoProva("recusar_pedido", ctxRecusa, id, nonce, map[string]any{"sessao_id": sessao, "nao_reconheco": naoReconheco})
	if err != nil {
		return err
	}
	status, r, err := c.Edge.post(ctx, funcConsentir, corpo)
	if err != nil {
		return err
	}
	if status != http.StatusOK || !r.OK {
		return mensagemErroEdge(status, r.Erro)
	}
	return nil
}

// hostDaBase extrai o host (com porta) de https://<host>/functions/v1; assinatura e Edge precisam concordar nele.
func hostDaBase(base string) string {
	u, err := url.Parse(base)
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Host)
}

// ---- Chave local ----

// ChaveLocal carrega ou cria a chave Ed25519 do computador na pasta dada, protegida pelo cofre (DPAPI do usuario no Windows).
func ChaveLocal(pasta string, cofre dispositivo.Cofre) (*dispositivo.Chave, error) {
	if err := os.MkdirAll(pasta, 0o700); err != nil {
		return nil, err
	}
	repo := &dispositivo.Repositorio{Caminho: filepath.Join(pasta, "identidade.chave"), Cofre: cofre}
	c, _, err := repo.CriarSeAusente()
	return c, err
}

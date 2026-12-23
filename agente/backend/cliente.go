package backend

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"log"
	"sync"
	"sync/atomic"
	"time"
)

var (
	// ErrPipeFechado: o pipe com o programa caiu (ou foi fechado). Quem pergunta ao dono do computador trata como "nao".
	ErrPipeFechado = errors.New("o pipe com o programa fechou")
	// ErrPrazo: o programa nao respondeu a tempo.
	ErrPrazo = errors.New("o programa nao respondeu no prazo")
	// ErrAbertura: a primeira mensagem do programa nao foi o iniciar.
	ErrAbertura = errors.New("a primeira mensagem do programa nao foi o iniciar")
)

// ResSenha e o resultado de uma conferencia de senha feita pelo programa (que e quem guarda o hash Argon2id e o contador de erros).
type ResSenha struct {
	Res       string // ResOk, ResErrada, ResBloqueado ou ResFalha
	Restantes int    // tentativas que restam (ResErrada)
	Bloqueou  bool   // este erro acabou de bloquear (ResErrada)
	Ate       time.Time
}

// Prazos padrao dos pedidos que o backend faz ao programa. As perguntas ao dono (confirmar_codigo, confirmar_controle) nao tem prazo aqui: quem manda no
// prazo delas e a sessao (prazoConfirmacao, 2 min) e o fim do pipe.
const (
	PrazoAssinaturaPadrao = 10 * time.Second
	PrazoTicketPadrao     = 30 * time.Second
	PrazoSenhaPadrao      = 30 * time.Second
	// PrazoOkPadrao: o programa tem 3 s para confirmar que a janela (aviso ou faixa) existe; sem o "ok" o backend encerra a sessao.
	PrazoOkPadrao = 3 * time.Second
	// PrazoVivoPadrao: o programa manda "vivo" a cada 2 s; 6 s sem nenhum e a interface esta travada: o backend encerra a sessao.
	PrazoVivoPadrao = 6 * time.Second
)

// ErrSemOk: ainda nao veio o primeiro "ok" do aviso; nada e liberado antes dele.
var ErrSemOk = errors.New("o programa ainda nao confirmou o aviso visivel")

// Cliente e o lado do BACKEND da conversa com o programa. O backend nao tem janela, nao abre as chaves do usuario (DPAPI) e nao fala com o servidor
// da loja: tudo o que depende do usuario ele pede ao programa por aqui. Invariante: pipe caiu => toda pergunta pendente e toda nova vira "nao"/erro e
// Fechado() dispara (o backend encerra a sessao).
type Cliente struct {
	rw     io.ReadWriteCloser
	leitor *Leitor

	// Prazos (variaveis so para os testes).
	PrazoAssinatura time.Duration
	PrazoTicket     time.Duration
	PrazoSenha      time.Duration
	PrazoOk         time.Duration
	PrazoVivo       time.Duration

	avisoPedido atomic.Bool // um aviso ativo ja foi pedido
	primeiroOk  atomic.Bool // o primeiro aviso ativo foi confirmado pelo programa
	vivoT       *time.Timer // dispara se o "vivo" nao chegar em PrazoVivo

	wmu     sync.Mutex
	pend    Pendentes
	fechado chan struct{}
	uma     sync.Once

	mu         sync.Mutex
	aoEncerrar func()                            // chamado quando o programa manda "encerrar" (botao Encerrar da faixa)
	encEspera  func() bool                       // tenta encerrar a sessao que so espera a volta do tecnico
	dados      func(binario bool, quadro []byte) // entrega ao tecnico um quadro vindo do programa
	encFaixa   func()                            // o encerrar entregue a FaixaSem; tem preferencia sobre aoEncerrar
}

// NovoCliente envolve o pipe ja conectado. Nada e lido ate LerIniciar.
func NovoCliente(rw io.ReadWriteCloser) *Cliente {
	return &Cliente{rw: rw, leitor: NovoLeitor(rw), fechado: make(chan struct{}),
		PrazoAssinatura: PrazoAssinaturaPadrao, PrazoTicket: PrazoTicketPadrao, PrazoSenha: PrazoSenhaPadrao,
		PrazoOk: PrazoOkPadrao, PrazoVivo: PrazoVivoPadrao}
}

// AoEncerrar define o que fazer quando o programa pedir o encerramento (sem faixa registrada).
func (c *Cliente) AoEncerrar(f func()) {
	c.mu.Lock()
	c.aoEncerrar = f
	c.mu.Unlock()
}

// AoEncerrarEspera define quem decide o pedido "encerrar_espera" do programa: f so encerra a sessao sem tecnico conectado e devolve se ela acabou.
func (c *Cliente) AoEncerrarEspera(f func() bool) {
	c.mu.Lock()
	c.encEspera = f
	c.mu.Unlock()
}

// LerIniciar espera a primeira mensagem do programa (o iniciar) por ate prazo e so entao liga a leitura continua. Qualquer outra coisa, ou prazo
// estourado, fecha o pipe.
func (c *Cliente) LerIniciar(prazo time.Duration) (Msg, error) {
	t := time.AfterFunc(prazo, func() { _ = c.rw.Close() })
	m, err := c.leitor.Ler()
	expirou := !t.Stop()
	if err != nil {
		c.Fechar()
		if expirou {
			return Msg{}, ErrPrazo
		}
		return Msg{}, err
	}
	if m.T != TIniciar {
		c.Fechar()
		return Msg{}, ErrAbertura
	}
	c.mu.Lock()
	c.vivoT = time.AfterFunc(c.PrazoVivo, c.vivoExpirou)
	c.mu.Unlock()
	go c.laco()
	return m, nil
}

// vivoExpirou: o programa ficou PrazoVivo sem mandar "vivo" (a interface dele travou ou ele morreu). Fecha o pipe: o backend encerra a sessao.
func (c *Cliente) vivoExpirou() {
	select {
	case <-c.fechado:
		return
	default:
	}
	log.Print("backend: o programa parou de mandar o vivo; encerrando a sessao")
	c.Fechar()
}

// laco e o UNICO leitor depois do iniciar: respostas vao a quem espera, "encerrar" vira callback; mensagem invalida ou fim do pipe fecham tudo.
func (c *Cliente) laco() {
	defer c.Fechar()
	for {
		m, err := c.leitor.Ler()
		if err != nil {
			return
		}
		switch m.T {
		case TVivo:
			c.mu.Lock()
			if c.vivoT != nil {
				c.vivoT.Reset(c.PrazoVivo)
			}
			c.mu.Unlock()
		case TDados:
			c.mu.Lock()
			f := c.dados
			c.mu.Unlock()
			if q, err := base64.StdEncoding.DecodeString(m.D); err == nil && f != nil {
				f(m.Bin, q)
			}
		case TResp:
			_ = c.pend.Entregar(m) // resposta a pedido que nao existe mais (prazo): descartada
		case TEncerrar:
			c.mu.Lock()
			f := c.encFaixa
			if f == nil {
				f = c.aoEncerrar
			}
			c.mu.Unlock()
			if f != nil {
				go f()
			}
		case TEncerrarEspera:
			c.mu.Lock()
			f := c.encEspera
			c.mu.Unlock()
			go func(id uint64) { _ = c.enviar(Msg{T: TResp, ID: id, Ok: f != nil && f()}) }(m.ID)
		default:
			// Qualquer outra coisa nao e do programa para o backend: ignorada.
		}
	}
}

// repasseDados leva os quadros do tecnico ao programa, sem olhar o conteudo.
type repasseDados struct{ c *Cliente }

func (r repasseDados) Receber(binario bool, q []byte) {
	if err := r.c.enviar(msgDados(binario, q)); err != nil && !errors.Is(err, ErrPipeFechado) {
		log.Printf("backend: quadro de dados descartado: %v", err) // grande demais ou vazio
	}
}

func (r repasseDados) Fechar() {
	r.c.mu.Lock()
	r.c.dados = nil
	r.c.mu.Unlock()
	_ = r.c.enviar(Msg{T: TDadosFechar})
}

// Dados liga copiar, colar e arquivos: quem os faz e o programa (o usuario); enviar entrega ao tecnico o que vier dele.
func (c *Cliente) Dados(enviar func(binario bool, quadro []byte) error) Dados {
	c.mu.Lock()
	c.dados = func(b bool, q []byte) { _ = enviar(b, q) }
	c.mu.Unlock()
	_ = c.enviar(Msg{T: TDadosAbrir})
	return repasseDados{c}
}

// Fechado fecha (dispara) quando o pipe acaba.
func (c *Cliente) Fechado() <-chan struct{} { return c.fechado }

// Fechar derruba o pipe e solta quem espera. Idempotente.
func (c *Cliente) Fechar() {
	c.uma.Do(func() {
		c.mu.Lock()
		if c.vivoT != nil {
			c.vivoT.Stop()
		}
		c.mu.Unlock()
		close(c.fechado)
		c.pend.Encerrar()
		_ = c.rw.Close()
	})
}

func (c *Cliente) enviar(m Msg) error {
	select {
	case <-c.fechado:
		return ErrPipeFechado
	default:
	}
	b, err := Codificar(m) // erro de forma e do chamador: nao derruba o pipe
	if err != nil {
		return err
	}
	c.wmu.Lock()
	_, err = c.rw.Write(b)
	c.wmu.Unlock()
	if err != nil {
		c.Fechar()
		return ErrPipeFechado
	}
	return nil
}

// pedir envia um pedido e espera a resposta (prazo 0 = so o fim do pipe interrompe).
func (c *Cliente) pedir(m Msg, prazo time.Duration) (Msg, error) {
	return c.pedirComContexto(context.Background(), m, prazo)
}

// ConfirmarCodigo mostra o codigo de verificacao ao dono (no programa) e espera o "Sim". Pipe caido, erro ou "Nao" = false.
func (c *Cliente) ConfirmarCodigo(codigo string) bool {
	if c.semOk() {
		return false
	}
	r, err := c.pedir(Msg{T: TConfirmarCodigo, Codigo: codigo}, 0)
	return err == nil && r.Ok
}

// Confirmar faz a segunda pergunta (liberar mouse e teclado). Pipe caido, erro ou "Nao" = false.
func (c *Cliente) Confirmar() bool {
	if c.semOk() {
		return false
	}
	r, err := c.pedir(Msg{T: TConfirmarControle}, 0)
	return err == nil && r.Ok
}

// semOk: um aviso ativo foi pedido e o programa ainda nao o confirmou. Nenhuma pergunta ao dono, senha ou liberacao de video/entrada passa nesse estado.
func (c *Cliente) semOk() bool { return c.avisoPedido.Load() && !c.primeiroOk.Load() }

// Atualizar avisa o programa do estado da sessao (faixa/janela de aviso): ativo e se mouse e teclado do tecnico estao liberados. Implementa a interface
// "indicador" do agente. E um PEDIDO: o programa so responde "ok" depois de a janela existir. Sem o ok em PrazoOk, ou com erro de envio, o pipe e fechado
// e o backend encerra a sessao (nada de video nem entrada sem um aviso visivel). O aviso de fim (ativo=false) so e enviado, sem esperar.
func (c *Cliente) Atualizar(ativo, controle bool) {
	if !ativo {
		id, _, ok := c.pend.Novo()
		if !ok {
			return
		}
		err := c.enviar(Msg{T: TAviso, ID: id, Ativo: false, Controle: controle})
		c.pend.Cancelar(id) // a resposta, se vier, e descartada
		if err != nil {
			log.Printf("backend: falha ao avisar o fim da sessao ao programa: %v", err)
		}
		return
	}
	c.avisoPedido.Store(true)
	r, err := c.pedir(Msg{T: TAviso, Ativo: true, Controle: controle}, c.PrazoOk)
	if err != nil || !r.Ok {
		c.falhaDeJanela("aviso", err)
		return
	}
	c.primeiroOk.Store(true)
}

// falhaDeJanela: o programa nao confirmou uma janela obrigatoria. Fecha o pipe (o backend encerra a sessao).
func (c *Cliente) falhaDeJanela(qual string, err error) {
	if err == nil {
		err = errors.New("o programa respondeu que nao conseguiu mostrar a janela")
	}
	log.Printf("backend: sem ok do programa para %s (%v); encerrando a sessao", qual, err)
	c.Fechar()
}

// FaixaSem pede ao programa a faixa fixa do acesso sem supervisao ("Loja X esta acessando este computador [Encerrar]"). encerrar roda quando o dono
// clica em Encerrar (o programa manda "encerrar" por aqui). Devolve a funcao que fecha a faixa.
func (c *Cliente) FaixaSem(loja string, encerrar func()) (fechar func()) {
	c.mu.Lock()
	c.encFaixa = encerrar
	c.mu.Unlock()
	if r, err := c.pedir(Msg{T: TFaixaSem, Loja: loja}, c.PrazoOk); err != nil || !r.Ok {
		c.falhaDeJanela("a faixa", err)
	}
	var uma sync.Once
	return func() {
		uma.Do(func() {
			c.mu.Lock()
			c.encFaixa = nil
			c.mu.Unlock()
			if err := c.enviar(Msg{T: TFaixaFechar}); err != nil {
				log.Printf("backend: falha ao fechar a faixa: %v", err)
			}
		})
	}
}

// Ticket pede ao programa um ticket rr1 novo da sessao (so o programa tem a chave do computador, em DPAPI do usuario).
func (c *Cliente) Ticket(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	r, err := c.pedirComContexto(ctx, Msg{T: TTicket}, c.PrazoTicket)
	if err != nil {
		return "", err
	}
	if r.Ticket == "" {
		return "", errors.New("o programa nao entregou o ticket")
	}
	return r.Ticket, nil
}

func (c *Cliente) pedirComContexto(ctx context.Context, m Msg, prazo time.Duration) (Msg, error) {
	if prazo > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, prazo)
		defer cancel()
	}
	id, resp, ok := c.pend.Novo()
	if !ok {
		return Msg{}, ErrPipeFechado
	}
	m.ID = id
	if err := c.enviar(m); err != nil {
		c.pend.Cancelar(id)
		return Msg{}, err
	}
	select {
	case r := <-resp:
		if r.Erro != "" {
			return r, errors.New(r.Erro)
		}
		return r, nil
	case <-c.fechado:
		return Msg{}, ErrPipeFechado
	case <-ctx.Done():
		c.pend.Cancelar(id)
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return Msg{}, ErrPrazo
		}
		return Msg{}, ctx.Err()
	}
}

// VerificarSenha entrega a senha e o codigo do tecnico ao programa, que confere (Argon2id, 5 erros = 15 min de bloqueio) e devolve o resultado.
func (c *Cliente) VerificarSenha(senha, totp string) (ResSenha, error) {
	if c.semOk() {
		return ResSenha{}, ErrSemOk
	}
	r, err := c.pedir(Msg{T: TVerificarSenha, S: senha, CT: totp}, c.PrazoSenha)
	if err != nil {
		return ResSenha{}, err
	}
	out := ResSenha{Res: r.Res, Restantes: r.R, Bloqueou: r.Bloqueou}
	if r.Ate > 0 {
		out.Ate = time.Unix(r.Ate, 0)
	}
	switch out.Res {
	case ResOk, ResErrada, ResBloqueado, ResFalha:
		return out, nil
	}
	return ResSenha{Res: ResFalha}, nil
}

// Resultado avisa o programa se a senha foi certa ou errada (ele avisa o servidor, com a chave do computador). Sem resposta.
func (c *Cliente) Resultado(correta bool) {
	if err := c.enviar(Msg{T: TResultadoSenha, Correta: correta}); err != nil {
		log.Printf("backend: falha ao avisar o resultado da senha: %v", err)
	}
}

// AssinarImpressao pede ao programa a assinatura (chave do computador) da impressao DTLS do agente. Com prazo: sem assinatura a senha nunca e pedida.
func (c *Cliente) AssinarImpressao(sessao, imp string, car int64) ([]byte, error) {
	r, err := c.pedir(Msg{T: TAssinarImpressao, Sessao: sessao, Imp: imp, Car: car}, c.PrazoAssinatura)
	if err != nil {
		return nil, err
	}
	sig, err := base64.RawURLEncoding.DecodeString(r.Sig)
	if err != nil || len(sig) == 0 {
		return nil, errors.New("assinatura do programa invalida")
	}
	return sig, nil
}

// Estado manda um texto curto de acompanhamento para a janela do programa.
func (c *Cliente) Estado(texto string) {
	if err := c.enviar(Msg{T: TEstado, Texto: texto}); err != nil {
		log.Printf("backend: falha ao enviar o estado: %v", err)
	}
}

// Fim avisa o programa que a sessao acabou (o backend sai logo depois).
func (c *Cliente) Fim() {
	if err := c.enviar(Msg{T: TFim}); err != nil {
		log.Printf("backend: falha ao avisar o fim ao programa: %v", err)
	}
}

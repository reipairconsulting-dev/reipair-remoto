package backend

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"sync"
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
)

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

	wmu     sync.Mutex
	pend    Pendentes
	fechado chan struct{}
	uma     sync.Once

	mu         sync.Mutex
	aoEncerrar func() // chamado quando o programa manda "encerrar" (botao Encerrar da faixa)
	encFaixa   func() // o encerrar entregue a FaixaSem; tem preferencia sobre aoEncerrar
}

// NovoCliente envolve o pipe ja conectado. Nada e lido ate LerIniciar.
func NovoCliente(rw io.ReadWriteCloser) *Cliente {
	return &Cliente{rw: rw, leitor: NovoLeitor(rw), fechado: make(chan struct{}),
		PrazoAssinatura: PrazoAssinaturaPadrao, PrazoTicket: PrazoTicketPadrao, PrazoSenha: PrazoSenhaPadrao}
}

// AoEncerrar define o que fazer quando o programa pedir o encerramento (sem faixa registrada).
func (c *Cliente) AoEncerrar(f func()) {
	c.mu.Lock()
	c.aoEncerrar = f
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
	go c.laco()
	return m, nil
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
		default:
			// Qualquer outra coisa nao e do programa para o backend: ignorada.
		}
	}
}

// Fechado fecha (dispara) quando o pipe acaba.
func (c *Cliente) Fechado() <-chan struct{} { return c.fechado }

// Fechar derruba o pipe e solta quem espera. Idempotente.
func (c *Cliente) Fechar() {
	c.uma.Do(func() {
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
	r, err := c.pedir(Msg{T: TConfirmarCodigo, Codigo: codigo}, 0)
	return err == nil && r.Ok
}

// Confirmar faz a segunda pergunta (liberar mouse e teclado). Pipe caido, erro ou "Nao" = false.
func (c *Cliente) Confirmar() bool {
	r, err := c.pedir(Msg{T: TConfirmarControle}, 0)
	return err == nil && r.Ok
}

// Atualizar avisa o programa do estado da sessao (faixa/janela de aviso): ativo e se mouse e teclado do tecnico estao liberados. Implementa a interface
// "indicador" do agente.
func (c *Cliente) Atualizar(ativo, controle bool) {
	_ = c.enviar(Msg{T: TAviso, Ativo: ativo, Controle: controle})
}

// FaixaSem pede ao programa a faixa fixa do acesso sem supervisao ("Loja X esta acessando este computador [Encerrar]"). encerrar roda quando o dono
// clica em Encerrar (o programa manda "encerrar" por aqui). Devolve a funcao que fecha a faixa.
func (c *Cliente) FaixaSem(loja string, encerrar func()) (fechar func()) {
	c.mu.Lock()
	c.encFaixa = encerrar
	c.mu.Unlock()
	_ = c.enviar(Msg{T: TFaixaSem, Loja: loja})
	var uma sync.Once
	return func() {
		uma.Do(func() {
			c.mu.Lock()
			c.encFaixa = nil
			c.mu.Unlock()
			_ = c.enviar(Msg{T: TFaixaFechar})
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
	_ = c.enviar(Msg{T: TResultadoSenha, Correta: correta})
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
func (c *Cliente) Estado(texto string) { _ = c.enviar(Msg{T: TEstado, Texto: texto}) }

// Fim avisa o programa que a sessao acabou (o backend sai logo depois).
func (c *Cliente) Fim() { _ = c.enviar(Msg{T: TFim}) }

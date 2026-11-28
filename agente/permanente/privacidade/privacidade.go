// Package privacidade e o modo "tela preta" (2.3.65.9, trava 7): enquanto o
// tecnico trabalha, o monitor do cliente fica preto. Regras anti-golpe:
//   - NUNCA na sessao assistida; so na permanente;
//   - so se a politica da loja permitir (`privacidade_permitida`) E o dono tiver
//     marcado a opcao no instalador (`privacidade_permitida_pelo_dono`);
//   - o agente confere a regra de novo LOCALMENTE (o dono marcou ou nao, gravado
//     no computador), sem confiar so no que o servidor mandou;
//   - cada uso gera evento proprio; o aviso ao contato e a faixa sempre visivel
//     continuam (a tela preta deixa livre a area da faixa).
//
// A decisao e pura; o que desenha a janela e a interface TelaPreta (Windows em
// tela_preta_windows.go).
package privacidade

import (
	"errors"
	"sync"
)

// Politica reune as quatro condicoes.
type Politica struct {
	SessaoPermanente bool // false na assistida: sempre negado
	// LancadaPeloServico: a captura foi lancada pelo servico (que ja conferiu a
	// politica e entrega a opcao pelo canal local). Um agente aberto "na mao"
	// com -tela-preta NUNCA liga a tela preta (B9).
	LancadaPeloServico bool
	PerfilPediu        bool // o tecnico pediu o modo privacidade no perfil da sessao
	LojaPermite        bool // politica da loja (vem autorizada pelo servidor)
	DonoPermitiu       bool // opcao marcada no instalador, gravada neste computador
}

// Negativas, para o log e para a tela do tecnico.
var (
	ErrNaoPermanente = errors.New("modo privacidade so existe no acesso permanente")
	ErrNaoLancada    = errors.New("a tela preta so liga em sessao lancada pelo servico do acesso permanente")
	ErrNaoPediu      = errors.New("o perfil da sessao nao pediu modo privacidade")
	ErrLojaNegou     = errors.New("a politica da loja nao permite o modo privacidade")
	ErrDonoNegou     = errors.New("o dono deste computador nao permitiu o modo privacidade")
	ErrJaLigada      = errors.New("a tela preta ja esta ligada")
)

// Decidir devolve nil so se TODAS as condicoes valem.
func Decidir(p Politica) error {
	switch {
	case !p.LancadaPeloServico:
		return ErrNaoLancada
	case !p.SessaoPermanente:
		return ErrNaoPermanente
	case !p.PerfilPediu:
		return ErrNaoPediu
	case !p.LojaPermite:
		return ErrLojaNegou
	case !p.DonoPermitiu:
		return ErrDonoNegou
	}
	return nil
}

// TelaPreta e o desenho da cobertura.
type TelaPreta interface {
	Ligar() error
	Desligar()
}

// Controle liga e desliga a tela preta respeitando a politica.
type Controle struct {
	Tela TelaPreta
	// Evento e chamado a cada ligar e desligar ("ModoPrivacidadeAtivado",
	// "ModoPrivacidadeEncerrado") para virar evento auditado.
	Evento func(nome string)

	mu     sync.Mutex
	ligada bool
}

// Ligar so liga se a politica permitir.
func (c *Controle) Ligar(p Politica) error {
	if err := Decidir(p); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ligada {
		return ErrJaLigada
	}
	if err := c.Tela.Ligar(); err != nil {
		return err
	}
	c.ligada = true
	if c.Evento != nil {
		c.Evento("ModoPrivacidadeAtivado")
	}
	return nil
}

// Desligar e idempotente e deve ser chamado em TODO fim de sessao.
func (c *Controle) Desligar() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.ligada {
		return
	}
	c.Tela.Desligar()
	c.ligada = false
	if c.Evento != nil {
		c.Evento("ModoPrivacidadeEncerrado")
	}
}

// Ligada diz se a cobertura esta ativa.
func (c *Controle) Ligada() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ligada
}

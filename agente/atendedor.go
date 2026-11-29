package main

import (
	"context"
	"fmt"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"github.com/reipair/reipair-remoto/agente/permanente/servidor"
)

// Atendedor trata o PEDIDO DE CONEXAO por ID (2.3.65.25, R3). O programa nunca mostra nada que nao venha assinado pelo servidor: a loja e o tecnico
// da janela saem do pedido ja conferido contra a chave publica fixa no binario (servidor.Chaves), nao do Worker nem do navegador do tecnico.

// respostaPedido e a decisao do dono do computador na janela Aceitar/Recusar.
type respostaPedido int

const (
	respRecusou respostaPedido = iota // clicou em Recusar (padrao)
	respAceitou
	respSemResposta // 60 s sem clicar: recusa silenciosa (o pedido vence sozinho)
)

type Atendedor struct {
	Comp     *Computador
	Publicas map[string]string
	// Confirmar mostra a janela (sempre no topo, padrao Recusar) e bloqueia ate a resposta ou o prazo.
	Confirmar func(texto string, prazo time.Duration) respostaPedido
	// Iniciar roda a sessao (ticket de uso unico ja em maos) e so volta quando ela termina.
	Iniciar func(sessao, ticket string, controle bool)
	// AoAceitar roda depois de o servidor confirmar o aceite (loja e tecnico ja conferidos): alimenta a lista "Lojas que ja acessaram este computador".
	AoAceitar func(p servidor.Pedido)
	Agora     func() time.Time

	ocupado atomic.Bool // uma janela ou sessao por vez

	mu     sync.Mutex
	vistos map[string]int64 // nonce -> expira (unix) dos pedidos ja tratados: o mesmo pedido assinado nao vale duas vezes
}

// registrarNonce guarda em memoria o nonce de um pedido ja conferido ate o instante em que ele expira e devolve false se ele ja tinha sido visto
// (repeticao do mesmo pedido assinado). Os vencidos saem da memoria a cada chamada, entao o mapa so guarda pedidos ainda validos.
func (a *Atendedor) registrarNonce(nonce string, expira int64) bool {
	agora := a.agora().Unix()
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.vistos == nil {
		a.vistos = map[string]int64{}
	}
	for n, e := range a.vistos {
		if e <= agora {
			delete(a.vistos, n)
		}
	}
	if _, ja := a.vistos[nonce]; ja {
		return false
	}
	a.vistos[nonce] = expira
	return true
}

func (a *Atendedor) agora() time.Time {
	if a.Agora != nil {
		return a.Agora()
	}
	return time.Now()
}

// textoPedido monta a pergunta. Loja e tecnico conferidos pelo servidor.
func textoPedido(p servidor.Pedido) string {
	t := "A loja " + p.Loja + " (conferida pelo ReiPair) quer acessar este computador.\n" +
		"Técnico: " + p.Tecnico + "\n\n" +
		"O que foi pedido:\n - ver a tela deste computador\n"
	if p.PerfilControle() {
		t += " - controlar mouse e teclado (só se você permitir de novo, numa pergunta separada)\n"
	}
	if p.PrimeiraVez {
		t += "\nATENÇÃO: é a primeira vez que esta loja pede acesso a este computador. " +
			"Banco, órgão público e central de cartão NUNCA pedem acesso remoto.\n"
	}
	t += "\nAntes de qualquer imagem sair daqui, você ainda confirma um código de verificação. Uma faixa de aviso fica visível durante toda a sessão.\n\n" +
		"SIM = aceitar.  NÃO = recusar.\nSe você não reconhece esta loja ou não pediu este atendimento, clique NÃO.\n\n(texto " + versaoTextoPedido + ")"
	return t
}

// Tratar confere e atende um pedido. Roda em goroutine propria (a presenca nao fica bloqueada).
func (a *Atendedor) Tratar(ctx context.Context, p servidor.Pedido) {
	if !a.ocupado.CompareAndSwap(false, true) {
		return // ja ha um pedido ou uma sessao em andamento
	}
	defer a.ocupado.Store(false)
	if err := p.Verificar(a.Publicas, a.Comp.ComputadorID(), a.agora()); err != nil || p.Modo != "com_aceite" {
		log.Print("pedido de conexao ignorado: nao confere com o servidor")
		return
	}
	prazo := time.Unix(p.Expira, 0).Sub(a.agora())
	if prazo <= 0 {
		return
	}
	if !a.registrarNonce(p.Nonce, p.Expira) {
		log.Print("pedido de conexao ignorado: repetido (mesmo nonce ja tratado)")
		return
	}
	switch a.Confirmar(textoPedido(p), prazo) {
	case respAceitou:
	case respRecusou:
		cctx, cancel := context.WithTimeout(ctx, edgePrazo)
		_ = a.Comp.Recusar(cctx, p.Sessao, p.Nonce, false)
		cancel()
		return
	default:
		return
	}
	cctx, cancel := context.WithTimeout(ctx, edgePrazo)
	ticket, perfil, err := a.Comp.Aceitar(cctx, p.Sessao, p.Nonce, perfilConcedidoPeloAgente())
	cancel()
	if err != nil {
		log.Print(fmt.Sprintf("aceite nao concluido: %v", err))
		return
	}
	if a.AoAceitar != nil {
		a.AoAceitar(p)
	}
	a.Iniciar(p.Sessao, ticket, perfil.Controle && p.PerfilControle())
}

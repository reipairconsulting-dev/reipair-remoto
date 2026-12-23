package main

import (
	"sync"
	"time"
)

// prazoVolta: se o tecnico sai e nao volta nesse tempo, a sessao por pedido acaba (o ticket e de uso unico e a Edge nega ticket novo depois do fim).
const prazoVolta = 20 * time.Second

// esperaTecnico acompanha a presenca do tecnico em UMA sessao por pedido, do aceite ao fim (inclusive nas reconexoes da sinalizacao). Quando o tecnico sai,
// a sessao so espera a volta dele; nesse estado, e so nele, um pedido novo pode encerra-la (Interromper). O mesmo cadeado decide "voltou" e "interrompido":
// ou o tecnico voltou primeiro e o pedido novo perde, ou a sessao acabou primeiro e a volta e recusada. Sessao com tecnico conectado nunca cai por aqui.
type esperaTecnico struct {
	prazo time.Duration
	fim   chan struct{} // fecha quando a sessao acaba

	mu        sync.Mutex
	visto     bool // o tecnico ja entrou nesta sessao
	esperando bool
	acabou    bool
	timer     *time.Timer
	rodada    int // invalida o timer de uma espera anterior que disparou enquanto o tecnico voltava
}

func novaEspera(prazo time.Duration) *esperaTecnico {
	return &esperaTecnico{prazo: prazo, fim: make(chan struct{})}
}

// Presente registra o tecnico na sinalizacao. Devolve false se a sessao ja acabou: quem chama nao pode seguir com ela.
func (e *esperaTecnico) Presente() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.acabou {
		return false
	}
	e.visto, e.esperando = true, false
	e.pararTimer()
	return true
}

// Ausente registra a saida do tecnico (chamar DEPOIS de fechar a conexao WebRTC) e comeca a contar o prazo da volta. Antes de ele entrar nao conta nada.
func (e *esperaTecnico) Ausente() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.acabou || e.esperando || !e.visto {
		return
	}
	e.esperando = true
	e.rodada++
	r := e.rodada
	e.timer = time.AfterFunc(e.prazo, func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		if e.esperando && e.rodada == r {
			e.encerrar()
		}
	})
}

// Interromper encerra a sessao se ela so estiver esperando a volta do tecnico. Devolve true se a sessao acabou (agora ou antes) e false se ela continua.
func (e *esperaTecnico) Interromper() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.esperando {
		e.encerrar()
	}
	return e.acabou
}

func (e *esperaTecnico) Acabou() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.acabou
}

func (e *esperaTecnico) encerrar() { // com mu
	e.pararTimer()
	e.esperando, e.acabou = false, true
	close(e.fim)
}

func (e *esperaTecnico) pararTimer() { // com mu
	if e.timer != nil {
		e.timer.Stop()
		e.timer = nil
	}
}

// Descartar solta o timer quando a sessao terminou por outro motivo.
func (e *esperaTecnico) Descartar() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.acabou {
		e.encerrar()
	}
}

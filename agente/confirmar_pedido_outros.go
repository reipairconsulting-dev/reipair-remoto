//go:build !windows

package main

import (
	"log"
	"time"
)

// confirmarPedidoLocal so existe no Windows; fora dele recusa (nada e liberado).
func confirmarPedidoLocal(string, time.Duration) respostaPedido { return respRecusou }

// Sem janela nativa fora do Windows: nunca permite o acesso sem supervisao e nao ha faixa.
func perguntarPermitirSemSupervisao(string) bool { return false }

func faixaSemSupervisao(loja string, encerrar func()) func() {
	log.Printf("SESSAO SEM SUPERVISAO: a loja %s esta acessando este computador", loja)
	return func() {}
}

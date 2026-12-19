//go:build !windows

package main

import "log"

// Fora do Windows (so desenvolvimento e testes) o aviso vai para o log.
type avisoLog struct{}

func novoAviso() indicador { return avisoLog{} }

func (avisoLog) Atualizar(ativo, controle bool) {
	if ativo {
		log.Printf("SESSAO ATIVA (controle liberado: %v)", controle)
	} else {
		log.Print("sessao encerrada")
	}
}

// confirmarControleLocal: sem janela nativa fora do Windows, nunca autoriza.
func confirmarControleLocal() bool { return false }

// confirmarCodigoLocal: sem janela nativa fora do Windows, nunca confirma.
func confirmarCodigoLocal(string) bool { return false }

// Visivel: fora do Windows o aviso e o log, que sempre "existe".
func (avisoLog) Visivel() bool { return true }

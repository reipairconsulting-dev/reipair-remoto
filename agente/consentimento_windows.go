//go:build windows

package main

import (
	"sync"

	"golang.org/x/sys/windows"
)

var dialogoAberto sync.Mutex // uma pergunta por vez

// confirmarControleLocal pergunta ao dono do computador, numa caixa do Windows
// sempre no topo, se o tecnico pode controlar mouse e teclado (S3). O padrao do
// botao e "Nao". Bloqueia ate a resposta; so "Sim" libera.
func confirmarControleLocal() bool {
	dialogoAberto.Lock()
	defer dialogoAberto.Unlock()
	texto, err1 := windows.UTF16PtrFromString("Permitir que o técnico controle mouse e teclado?\n\n" +
		"Se responder Não, ele só vê a tela. Você pode encerrar a qualquer momento fechando o agente.")
	titulo, err2 := windows.UTF16PtrFromString("ReiPair Remoto")
	if err1 != nil || err2 != nil {
		return false
	}
	const idYes = 6
	r, err := windows.MessageBox(0, texto, titulo,
		windows.MB_YESNO|windows.MB_ICONQUESTION|windows.MB_DEFBUTTON2|windows.MB_SETFOREGROUND|windows.MB_TOPMOST)
	return err == nil && r == idYes
}

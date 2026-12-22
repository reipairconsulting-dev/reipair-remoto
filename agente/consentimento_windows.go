//go:build windows

package main

import (
	"fmt"
	"sync"

	"golang.org/x/sys/windows"
)

var dialogoAberto sync.Mutex // uma pergunta por vez

// confirmarCodigoLocal mostra o codigo de verificacao (A2) e pergunta se o tecnico o leu. O padrao e "Nao".
func confirmarCodigoLocal(codigo string) bool {
	dialogoAberto.Lock()
	defer dialogoAberto.Unlock()
	texto, err1 := windows.UTF16PtrFromString(fmt.Sprintf("O técnico leu o código %s?\n\n"+
		"Responda Sim só se ele disse exatamente este número. Se o número for diferente, ou se você não pediu este suporte, "+
		"responda Não: nada será liberado e a sessão termina.", codigo))
	titulo, err2 := windows.UTF16PtrFromString("ReiPair Remoto: confirme o código")
	if err1 != nil || err2 != nil {
		return false
	}
	const idYes = 6
	r, err := windows.MessageBox(0, texto, titulo,
		windows.MB_YESNO|windows.MB_ICONQUESTION|windows.MB_DEFBUTTON2|windows.MB_SETFOREGROUND|windows.MB_TOPMOST)
	return err == nil && r == idYes
}

// confirmarControleLocal pergunta ao dono do computador, numa caixa do Windows
// sempre no topo, se o tecnico pode controlar mouse e teclado (S3). O padrao do
// botao e "Nao". Bloqueia ate a resposta; so "Sim" libera.
func confirmarControleLocal() bool {
	dialogoAberto.Lock()
	defer dialogoAberto.Unlock()
	texto, err1 := windows.UTF16PtrFromString("Permitir que o técnico controle mouse e teclado?\n\nIsso também deixa ele copiar e colar texto e enviar e receber arquivos.\n\n" +
		"Se responder Não, ele só vê a tela. Você pode encerrar a qualquer momento fechando o ReiPair Remoto.")
	titulo, err2 := windows.UTF16PtrFromString("ReiPair Remoto")
	if err1 != nil || err2 != nil {
		return false
	}
	const idYes = 6
	r, err := windows.MessageBox(0, texto, titulo,
		windows.MB_YESNO|windows.MB_ICONQUESTION|windows.MB_DEFBUTTON2|windows.MB_SETFOREGROUND|windows.MB_TOPMOST)
	return err == nil && r == idYes
}

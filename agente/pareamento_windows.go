//go:build windows

package main

import "golang.org/x/sys/windows"

// confirmarPareamentoLocal mostra o texto de consentimento (agente-v1) numa caixa sempre no topo.
// SIM = Permitir; NAO = Recusar, e NAO e o botao padrao (Enter nao permite sem querer).
func confirmarPareamentoLocal(texto string) bool {
	dialogoAberto.Lock()
	defer dialogoAberto.Unlock()
	t, err1 := windows.UTF16PtrFromString(texto)
	titulo, err2 := windows.UTF16PtrFromString("ReiPair Remoto: permitir o acesso?")
	if err1 != nil || err2 != nil {
		return false
	}
	const idYes = 6
	r, err := windows.MessageBox(0, t, titulo,
		windows.MB_YESNO|windows.MB_ICONQUESTION|windows.MB_DEFBUTTON2|windows.MB_SETFOREGROUND|windows.MB_TOPMOST)
	return err == nil && r == idYes
}

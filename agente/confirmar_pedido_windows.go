//go:build windows

package main

import (
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const tituloPedido = "ReiPair Remoto: pedido de acesso"

var (
	pFindWindow = u32.NewProc("FindWindowW")
	pPostMsg    = u32.NewProc("PostMessageW")
)

// confirmarPedidoLocal mostra Aceitar (Sim) / Recusar (Nao) numa caixa sempre no topo; o botao padrao e Recusar.
// Passado o prazo sem resposta, a caixa e fechada como "Nao" e a resposta e respSemResposta (recusa silenciosa).
func confirmarPedidoLocal(texto string, prazo time.Duration) respostaPedido {
	dialogoAberto.Lock()
	defer dialogoAberto.Unlock()
	t, err1 := windows.UTF16PtrFromString(texto)
	titulo, err2 := windows.UTF16PtrFromString(tituloPedido)
	if err1 != nil || err2 != nil {
		return respRecusou
	}
	var venceu atomic.Bool
	timer := time.AfterFunc(prazo, func() {
		venceu.Store(true)
		h, _, _ := pFindWindow.Call(0, uintptr(unsafe.Pointer(titulo)))
		if h != 0 {
			pPostMsg.Call(h, 0x0111 /* WM_COMMAND */, 7 /* IDNO */, 0)
		}
	})
	defer timer.Stop()
	const idYes = 6
	r, err := windows.MessageBox(0, t, titulo,
		windows.MB_YESNO|windows.MB_ICONQUESTION|windows.MB_DEFBUTTON2|windows.MB_SETFOREGROUND|windows.MB_TOPMOST)
	switch {
	case venceu.Load():
		return respSemResposta
	case err == nil && r == idYes:
		return respAceitou
	}
	return respRecusou
}

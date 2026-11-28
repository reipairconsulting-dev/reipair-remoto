//go:build windows

package lancador

import (
	"errors"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Ajuda para o PROCESSO DE CAPTURA (nao para o servico): acompanhar a area de
// trabalho que recebe a entrada. Quando o UAC, o bloqueio ou o Ctrl+Alt+Del
// aparecem, a entrada vai para a Winlogon (secure desktop) e a thread de
// captura precisa se anexar a ela. Doc:
//   https://learn.microsoft.com/en-us/windows/win32/winstation/desktops
//   https://learn.microsoft.com/en-us/windows/win32/api/winuser/nf-winuser-openinputdesktop
// So um processo com token SYSTEM consegue (ModoSistema). A integracao com o laco
// de captura do agente (recriar o dispositivo DXGI no novo desktop) e A CONFIRMAR.

var (
	user32d             = windows.NewLazySystemDLL("user32.dll")
	pOpenInputDesktop   = user32d.NewProc("OpenInputDesktop")
	pSetThreadDesktop   = user32d.NewProc("SetThreadDesktop")
	pCloseDesktop       = user32d.NewProc("CloseDesktop")
	pGetUserObjectInfoW = user32d.NewProc("GetUserObjectInformationW")
)

const (
	genericAll = 0x10000000
	uoiName    = 2
)

// NomeDoDesktopDeEntrada devolve "Default", "Winlogon" ou "Screen-saver".
func NomeDoDesktopDeEntrada() (string, error) {
	h, _, err := pOpenInputDesktop.Call(0, 0, genericAll)
	if h == 0 {
		return "", err
	}
	defer pCloseDesktop.Call(h)
	var buf [128]uint16
	var n uint32
	r, _, err := pGetUserObjectInfoW.Call(h, uoiName, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)*2), uintptr(unsafe.Pointer(&n)))
	if r == 0 {
		return "", err
	}
	return windows.UTF16ToString(buf[:]), nil
}

// AnexarThreadAoDesktopDeEntrada prende a thread ATUAL do SO ao desktop que
// recebe a entrada agora. Quem chama deve ter feito runtime.LockOSThread() e
// nao pode ter janelas ou hooks nessa thread (limitacao do SetThreadDesktop).
// Devolve o nome do desktop e uma funcao que fecha o handle.
func AnexarThreadAoDesktopDeEntrada() (string, func(), error) {
	runtime.LockOSThread()
	h, _, err := pOpenInputDesktop.Call(0, 0, genericAll)
	if h == 0 {
		runtime.UnlockOSThread()
		return "", nil, errors.New("OpenInputDesktop: " + err.Error())
	}
	if r, _, err := pSetThreadDesktop.Call(h); r == 0 {
		pCloseDesktop.Call(h)
		runtime.UnlockOSThread()
		return "", nil, errors.New("SetThreadDesktop: " + err.Error())
	}
	nome, _ := NomeDoDesktopDeEntrada()
	return nome, func() { pCloseDesktop.Call(h) }, nil
}

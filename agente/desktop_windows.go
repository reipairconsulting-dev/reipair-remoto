//go:build windows

package main

import (
	"errors"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/reipair/reipair-remoto/agente/ajudante"
)

// Area de trabalho que recebe a entrada. Docs usadas (Microsoft):
//   OpenInputDesktop: https://learn.microsoft.com/en-us/windows/win32/api/winuser/nf-winuser-openinputdesktop
//   SetThreadDesktop: https://learn.microsoft.com/en-us/windows/win32/api/winuser/nf-winuser-setthreaddesktop
//   Desktops:         https://learn.microsoft.com/en-us/windows/win32/winstation/desktops
// Um processo de usuario nao abre a area Winlogon: OpenInputDesktop falha com acesso negado; isso e o sinal de "tela segura".

var (
	user32dk            = windows.NewLazySystemDLL("user32.dll")
	pOpenInputDesktop   = user32dk.NewProc("OpenInputDesktop")
	pSetThreadDesktop   = user32dk.NewProc("SetThreadDesktop")
	pCloseDesktop       = user32dk.NewProc("CloseDesktop")
	pGetUserObjectInfoW = user32dk.NewProc("GetUserObjectInformationW")
)

const (
	desktopReadObjects = 0x0001
	genericAll         = 0x10000000
	uoiName            = 2
)

// abrirDesktopEntrada abre a area que recebe a entrada com o acesso pedido.
func abrirDesktopEntrada(acesso uintptr) (uintptr, error) {
	h, _, err := pOpenInputDesktop.Call(0, 0, acesso)
	if h == 0 {
		return 0, err
	}
	return h, nil
}

func nomeDoDesktop(h uintptr) (string, error) {
	var buf [128]uint16
	var n uint32
	r, _, err := pGetUserObjectInfoW.Call(h, uoiName, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)*2), uintptr(unsafe.Pointer(&n)))
	if r == 0 {
		return "", err
	}
	return windows.UTF16ToString(buf[:]), nil
}

// lerDesktopEntrada devolve o nome e o codigo de erro do Windows (0 = ok), sem prender a thread a nada.
func lerDesktopEntrada() (string, uint32) {
	h, err := abrirDesktopEntrada(desktopReadObjects)
	if err != nil {
		var errno windows.Errno
		if errors.As(err, &errno) {
			return "", uint32(errno)
		}
		return "", 0xFFFFFFFF
	}
	defer pCloseDesktop.Call(h)
	nome, err := nomeDoDesktop(h)
	if err != nil {
		var errno windows.Errno
		if errors.As(err, &errno) {
			return "", uint32(errno)
		}
		return "", 0xFFFFFFFF
	}
	return nome, 0
}

// observarDesktopEntrada classifica o desktop que recebe a entrada (regra pura em ajudante.Classificar). Barato: roda a cada ~100 ms.
func observarDesktopEntrada() ajudante.Desktop {
	return ajudante.Classificar(lerDesktopEntrada())
}

// anexadorDesktop prende A THREAD ATUAL ao desktop de entrada. So o ajudante usa (a thread dele fica travada ate o processo acabar; nunca devolve
// a thread ao pool do Go ligada a outra area). Tem de ser chamado sempre da mesma goroutine travada (runtime.LockOSThread feito por quem chama).
type anexadorDesktop struct {
	h    uintptr
	nome string
}

func (a *anexadorDesktop) Anexar() error { return a.anexar(false) }

// AnexarPadrao prende a thread ao desktop COMUM, so para o ajudante injetar em janela de administrador (decisao tomada por quem chama, com
// ajudante.InjecaoPermitida). Continua recusando qualquer outra area fora da lista fechada.
func (a *anexadorDesktop) AnexarPadrao() error { return a.anexar(true) }

func (a *anexadorDesktop) anexar(padrao bool) error {
	return a.anexarCom(func(nome string) bool {
		// O ajudante e SYSTEM: so se prende a area SEGURA (Winlogon) ou ao protetor de tela. Na area comum ("Default") ele NAO anexa, nao captura e nao injeta.
		return desktopPermitidoAoAjudante(nome) || (padrao && strings.EqualFold(nome, "default"))
	}, "desktop de entrada nao e a tela segura: o ajudante nao anexa ao desktop comum")
}

// AnexarBackend prende a thread a area de entrada atual para o BACKEND SYSTEM por conexao (0.7): lista fechada Default, Winlogon e Screen-saver
// (ajudante.PermitidoAoBackend). Qualquer outra area e recusada.
func (a *anexadorDesktop) AnexarBackend() error {
	return a.anexarCom(ajudante.PermitidoAoBackend, "desktop de entrada fora da lista do backend (Default, Winlogon, Screen-saver)")
}

func (a *anexadorDesktop) anexarCom(permite func(string) bool, recusa string) error {
	h, err := abrirDesktopEntrada(genericAll)
	if err != nil {
		return errors.New("OpenInputDesktop: " + err.Error())
	}
	nome, errNome := nomeDoDesktop(h)
	if errNome != nil || !permite(nome) {
		pCloseDesktop.Call(h)
		return errors.New(recusa)
	}
	if a.h != 0 && nome == a.nome {
		pCloseDesktop.Call(h) // ja estamos nela
		return nil
	}
	if r, _, err := pSetThreadDesktop.Call(h); r == 0 {
		pCloseDesktop.Call(h)
		return errors.New("SetThreadDesktop: " + err.Error())
	}
	if a.h != 0 {
		pCloseDesktop.Call(a.h) // so depois de sair da area antiga
	}
	a.h, a.nome = h, nome
	return nil
}

// desktopPermitidoAoAjudante aplica a lista fechada do ajudante (so Winlogon e Screen-saver); nome desconhecido NAO e tratado como seguro aqui.
func desktopPermitidoAoAjudante(nome string) bool {
	return ajudante.PermitidoAoAjudante(nome)
}

// Anexado devolve o nome da area a que ESTA thread esta efetivamente presa (vazio se nunca anexou). Diferente de Nome, que le a area de entrada viva (pode
// ja ter mudado): a conferencia de uma janela lida depois de anexar tem de usar este.
func (a *anexadorDesktop) Anexado() string { return a.nome }

func (a *anexadorDesktop) Nome() string {
	n, _ := lerDesktopEntrada()
	return n
}

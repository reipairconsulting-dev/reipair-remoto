//go:build windows

package main

import (
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Indicador de sessao ativa (S3): titulo do console e icone ao lado do relogio (icone_sessao_windows.go). Win32 puro, sem dependencia GPL.

var (
	kernel32Aviso         = windows.NewLazySystemDLL("kernel32.dll")
	pSetConsoleTitle      = kernel32Aviso.NewProc("SetConsoleTitleW")
	pCreateWindowEx       = u32.NewProc("CreateWindowExW")
	pDestroyWindow        = u32.NewProc("DestroyWindow")
	pGetMessage           = u32.NewProc("GetMessageW")
	pTranslateMessage     = u32.NewProc("TranslateMessage")
	pDispatchMessage      = u32.NewProc("DispatchMessageW")
	pPostThreadMessage    = u32.NewProc("PostThreadMessageW")
	pSetWindowText        = u32.NewProc("SetWindowTextW")
	pGetSystemMetricsAvis = u32.NewProc("GetSystemMetrics")
	pIsWindow             = u32.NewProc("IsWindow")
	pGetCurrentThreadID   = kernel32Aviso.NewProc("GetCurrentThreadId")
	pSendMsgTimeout       = u32.NewProc("SendMessageTimeoutW")
)

const (
	wsPopup         = 0x80000000
	wsBorder        = 0x00800000
	ssCenterImage   = 0x00000200
	wsExTopmost     = 0x00000008
	wsExToolWindow  = 0x00000080
	wsExNoActivate  = 0x08000000
	wmQuit          = 0x0012
	tituloEsperando = "ReiPair Remoto - aguardando tecnico"
)

type mensagemWin struct {
	Janela  uintptr
	Msg     uint32
	WParam  uintptr
	LParam  uintptr
	Tempo   uint32
	Ponto   pontoWin
	Privado uint32
}

// avisoWindows implementa indicador: toma o icone da sessao (icone_sessao_windows.go) enquanto houver sessao.
type avisoWindows struct {
	mu       sync.Mutex
	icone    *iconeSessao
	vista    atomic.Pointer[iconeSessao] // copia de icone para Visivel e Responde lerem sem esperar o mu (Atualizar pode segurar o mu por ate 3 s)
	encerrar func()
}

// Visivel diz se o icone de sessao ativa existe agora (so entao o programa responde "ok" ao backend).
func (a *avisoWindows) Visivel() bool { return a.vista.Load().existe() }

// Responde diz se a thread do icone atende mensagens agora (1 s). Sem icone = false: sessao ativa sem indicacao nenhuma nao pode continuar.
func (a *avisoWindows) Responde() bool { return a.vista.Load().responde(time.Second) }

// AoEncerrar define o que o "Encerrar acesso" do icone faz nas sessoes com aceite (a sem supervisao define o seu, junto com o nome da loja).
func (a *avisoWindows) AoEncerrar(f func()) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.encerrar = f
	if a.icone != nil {
		a.icone.mudar(func(i *iconeSessao) {
			if i.encerrar == nil {
				i.encerrar = f
			}
		})
	}
}

func novoAviso() indicador { return &avisoWindows{} }

func tituloDoAviso(controle bool) string {
	if controle {
		return "ReiPair Remoto - SESSAO ATIVA: tecnico VENDO e CONTROLANDO este computador"
	}
	return "ReiPair Remoto - SESSAO ATIVA: tecnico VENDO este computador (sem controle)"
}

func definirTituloConsole(t string) {
	p, err := windows.UTF16PtrFromString(t)
	if err == nil {
		pSetConsoleTitle.Call(uintptr(unsafe.Pointer(p)))
	}
}

func (a *avisoWindows) Atualizar(ativo, controle bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !ativo {
		definirTituloConsole(tituloEsperando)
		if a.icone != nil {
			a.vista.Store(nil)
			soltarIcone(a.icone)
			a.icone = nil
		}
		return
	}
	definirTituloConsole(tituloDoAviso(controle))
	if a.icone == nil {
		a.icone = tomarIcone()
		a.vista.Store(a.icone)
	}
	f := a.encerrar
	a.icone.mudar(func(i *iconeSessao) {
		i.controle = controle
		if i.encerrar == nil {
			i.encerrar = f
		}
	})
}

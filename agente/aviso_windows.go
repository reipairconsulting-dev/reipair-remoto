//go:build windows

package main

import (
	"log"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Indicador de sessao ativa (S3), sem dependencia GPL, so Win32 por user32:
//  1. titulo do console: "ReiPair Remoto - SESSAO ATIVA ...";
//  2. uma faixa pequena e sempre no topo (janela STATIC, sem foco, sem barra de
//     tarefas) no centro superior do monitor principal, enquanto houver sessao.
// A janela precisa de uma thread que bombeie mensagens: ela vive numa goroutine
// presa a uma thread do SO ate receber WM_QUIT.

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
	wsVisible       = 0x10000000
	wsBorder        = 0x00800000
	ssCenter        = 0x00000001
	ssCenterImage   = 0x00000200
	wsExTopmost     = 0x00000008
	wsExToolWindow  = 0x00000080
	wsExNoActivate  = 0x08000000
	wmQuit          = 0x0012
	larguraAviso    = 640
	alturaAviso     = 30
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

type janelaAviso struct {
	hwnd   uintptr
	tid    uint32
	pronta chan struct{}
	fim    chan struct{}
}

func novaJanelaAviso(texto string) *janelaAviso {
	j := &janelaAviso{pronta: make(chan struct{}), fim: make(chan struct{})}
	go j.laco(texto)
	select {
	case <-j.pronta:
	case <-time.After(3 * time.Second):
	}
	return j
}

func (j *janelaAviso) laco(texto string) {
	runtime.LockOSThread()
	defer close(j.fim)
	tid, _, _ := pGetCurrentThreadID.Call()
	j.tid = uint32(tid)
	classe, _ := windows.UTF16PtrFromString("STATIC")
	t, _ := windows.UTF16PtrFromString(texto)
	largura := larguraAviso
	cx, _, _ := pGetSystemMetricsAvis.Call(0) // SM_CXSCREEN
	x := (int(cx) - largura) / 2
	if x < 0 {
		x = 0
	}
	h, _, err := pCreateWindowEx.Call(wsExTopmost|wsExToolWindow|wsExNoActivate,
		uintptr(unsafe.Pointer(classe)), uintptr(unsafe.Pointer(t)),
		wsPopup|wsVisible|wsBorder|ssCenter|ssCenterImage,
		uintptr(x), 0, uintptr(largura), alturaAviso, 0, 0, 0, 0)
	if h == 0 {
		log.Printf("aviso: nao foi possivel criar a faixa de sessao ativa (%v); fica so o titulo do console", err)
		close(j.pronta)
		return
	}
	j.hwnd = h
	close(j.pronta)
	var m mensagemWin
	for {
		r, _, _ := pGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 { // WM_QUIT (0) ou erro (-1)
			break
		}
		pTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		pDispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
	}
	pDestroyWindow.Call(h)
}

func (j *janelaAviso) definirTexto(texto string) {
	if j.hwnd == 0 {
		return
	}
	t, _ := windows.UTF16PtrFromString(texto)
	pSetWindowText.Call(j.hwnd, uintptr(unsafe.Pointer(t)))
}

func (j *janelaAviso) fechar() {
	select {
	case <-j.fim: // a thread ja saiu: o numero dela pode ter sido reaproveitado
		return
	default:
	}
	if j.tid != 0 {
		pPostThreadMessage.Call(uintptr(j.tid), wmQuit, 0, 0)
	}
	select {
	case <-j.fim:
	case <-time.After(3 * time.Second):
	}
}

func (j *janelaAviso) existe() bool {
	if j.hwnd == 0 {
		return false
	}
	r, _, _ := pIsWindow.Call(j.hwnd)
	return r != 0
}

// responde manda WM_NULL para a janela e espera a thread dela atender (ate prazo). false = a thread da janela esta travada (ou a janela sumiu).
func (j *janelaAviso) responde(prazo time.Duration) bool {
	if j.hwnd == 0 {
		return false
	}
	const smtoAbortIfHung = 0x0002
	var res uintptr
	r, _, _ := pSendMsgTimeout.Call(j.hwnd, 0 /* WM_NULL */, 0, 0, smtoAbortIfHung, uintptr(prazo/time.Millisecond), uintptr(unsafe.Pointer(&res)))
	return r != 0
}

// avisoWindows implementa indicador.
type avisoWindows struct {
	mu     sync.Mutex
	janela *janelaAviso
	vista  atomic.Pointer[janelaAviso] // copia de janela para Visivel e Responde lerem sem esperar o mu (Atualizar pode segurar o mu por ate 3 s)
}

// Visivel diz se a faixa de sessao ativa existe agora (so entao o programa responde "ok" ao backend).
func (a *avisoWindows) Visivel() bool {
	j := a.vista.Load()
	return j != nil && j.existe()
}

// Responde diz se a thread da interface atende mensagens agora (SendMessageTimeout na faixa de aviso, 1 s). Sem faixa = false: sessao ativa sem
// aviso visivel nao pode continuar.
func (a *avisoWindows) Responde() bool {
	j := a.vista.Load()
	return j != nil && j.responde(time.Second)
}

func novoAviso() indicador { return &avisoWindows{} }

func textosAviso(controle bool) (titulo, faixa string) {
	if controle {
		return "ReiPair Remoto - SESSAO ATIVA: tecnico VENDO e CONTROLANDO este computador",
			"REIPAIR REMOTO: tecnico conectado - VENDO e CONTROLANDO mouse e teclado"
	}
	return "ReiPair Remoto - SESSAO ATIVA: tecnico VENDO este computador (sem controle)",
		"REIPAIR REMOTO: tecnico conectado - VENDO sua tela (sem controle)"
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
		if a.janela != nil {
			a.janela.fechar()
			a.janela = nil
			a.vista.Store(nil)
		}
		return
	}
	titulo, faixa := textosAviso(controle)
	definirTituloConsole(titulo)
	if a.janela == nil {
		a.janela = novaJanelaAviso(faixa)
		a.vista.Store(a.janela)
	} else {
		a.janela.definirTexto(faixa)
	}
}

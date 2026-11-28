//go:build windows

package privacidade

import (
	"errors"
	"fmt"
	"image"
	"runtime"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Tela preta no Windows: UMA janela preta, sem borda, "sempre no topo", que
// cobre a area virtual inteira (todos os monitores), mais a exclusao da
// captura por SetWindowDisplayAffinity(WDA_EXCLUDEFROMCAPTURE). Assim o cliente
// ve preto no monitor e o tecnico continua vendo a tela real na captura.
//
// B9 da revisao Opus: a janela nasce INVISIVEL; a exclusao da captura e aplicada
// e conferida ANTES de mostrar (senao o primeiro quadro capturado sairia preto
// e cegaria o tecnico); os campos compartilhados entre a thread da janela e
// quem liga/desliga ficam sob mutex; e uma verificacao periodica refaz a
// geometria quando o conjunto de monitores muda.
//
// Doc (lida em 28/11/2026):
//
//	https://learn.microsoft.com/en-us/windows/win32/api/winuser/nf-winuser-setwindowdisplayaffinity
//	  - WDA_EXCLUDEFROMCAPTURE = 0x11: "displayed only on a monitor; everywhere else
//	    the window does not appear at all". Introduzido no Windows 10 versao 2004
//	    (build 19041). Em versao anterior se comporta como WDA_MONITOR, que mostraria
//	    um retangulo preto NA CAPTURA e cegaria o tecnico: por isso recusamos abaixo
//	    da build 19041.
//	  - So funciona com o Desktop Window Manager compondo a area de trabalho; a doc
//	    avisa que nao e recurso de seguranca (uma foto da tela vence).
//	  - A janela precisa pertencer ao processo que chama (o processo de captura).
//
// O que a doc NAO fecha e fica A CONFIRMAR no teste manual: se a captura por
// DXGI Desktop Duplication e por GDI de fato omitem a janela excluida, e se a
// janela deixa o mouse sintetico passar (usamos WS_EX_LAYERED|WS_EX_TRANSPARENT
// para o hit-test atravessar a janela).

// BuildMinima e a primeira build do Windows 10 que entende WDA_EXCLUDEFROMCAPTURE (2004).
const BuildMinima = 19041

const (
	wdaExcluirDaCaptura = 0x11
	wsPopup             = 0x80000000
	wsExTopmost         = 0x00000008
	wsExToolWindow      = 0x00000080
	wsExNoActivate      = 0x08000000
	wsExLayered         = 0x00080000
	wsExTransparent     = 0x00000020
	lwaAlpha            = 0x2
	swShowNoActivate    = 4
	swpNoActivate       = 0x10
	hwndTopmost         = ^uintptr(0) // (HWND)-1
	smXVirtual          = 76
	smYVirtual          = 77
	smCXVirtual         = 78
	smCYVirtual         = 79
	blackBrush          = 4
	rgnDiff             = 4
	wmQuit              = 0x0012
)

var (
	user32p                = windows.NewLazySystemDLL("user32.dll")
	gdi32p                 = windows.NewLazySystemDLL("gdi32.dll")
	kernel32p              = windows.NewLazySystemDLL("kernel32.dll")
	pRegisterClassEx       = user32p.NewProc("RegisterClassExW")
	pDefWindowProc         = user32p.NewProc("DefWindowProcW")
	pCreateWindowEx        = user32p.NewProc("CreateWindowExW")
	pDestroyWindow         = user32p.NewProc("DestroyWindow")
	pShowWindow            = user32p.NewProc("ShowWindow")
	pSetWindowPos          = user32p.NewProc("SetWindowPos")
	pSetLayeredWindowAttrs = user32p.NewProc("SetLayeredWindowAttributes")
	pSetWindowDisplayAff   = user32p.NewProc("SetWindowDisplayAffinity")
	pGetWindowDisplayAff   = user32p.NewProc("GetWindowDisplayAffinity")
	pSetWindowRgn          = user32p.NewProc("SetWindowRgn")
	pGetSystemMetrics      = user32p.NewProc("GetSystemMetrics")
	pGetMessage            = user32p.NewProc("GetMessageW")
	pTranslateMessage      = user32p.NewProc("TranslateMessage")
	pDispatchMessage       = user32p.NewProc("DispatchMessageW")
	pPostThreadMessage     = user32p.NewProc("PostThreadMessageW")
	pGetStockObject        = gdi32p.NewProc("GetStockObject")
	pCreateRectRgn         = gdi32p.NewProc("CreateRectRgn")
	pCombineRgn            = gdi32p.NewProc("CombineRgn")
	pGetModuleHandle       = kernel32p.NewProc("GetModuleHandleW")
	pGetCurrentThreadID    = kernel32p.NewProc("GetCurrentThreadId")
)

// Erros da tela preta no Windows.
var (
	ErrWindowsAntigo     = fmt.Errorf("a tela preta exige Windows 10 versao 2004 (build %d) ou mais novo; antes disso a captura tambem ficaria preta", BuildMinima)
	ErrAfinidadeRecusada = errors.New("o Windows nao aplicou a exclusao da captura (composicao do Desktop Window Manager desligada?)")
)

// BuildDoWindows le a build pela RtlGetVersion (nao e enganada por manifesto).
func BuildDoWindows() uint32 { return windows.RtlGetVersion().BuildNumber }

// TelaPretaWindows implementa TelaPreta.
type TelaPretaWindows struct {
	// Reserva e um retangulo (coordenadas da area virtual) que a cobertura deixa
	// livre: a faixa fixa de "sessao ativa" do agente, que nunca pode ficar
	// escondida do dono do computador.
	Reserva image.Rectangle

	mu   sync.Mutex // protege os campos abaixo
	tid  uint32
	fim  chan struct{} // fechado quando a thread da janela termina
	hwnd uintptr
	para chan struct{} // fechado em Desligar: para a vigia de monitores
	once *sync.Once
}

var _ TelaPreta = (*TelaPretaWindows)(nil)

type wndClassEx struct {
	cbSize        uint32
	style         uint32
	lpfnWndProc   uintptr
	cbClsExtra    int32
	cbWndExtra    int32
	hInstance     uintptr
	hIcon         uintptr
	hCursor       uintptr
	hbrBackground uintptr
	lpszMenuName  *uint16
	lpszClassName *uint16
	hIconSm       uintptr
}

type msgWin struct {
	hwnd    uintptr
	msg     uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	ptX     int32
	ptY     int32
	privado uint32
}

// Ligar cria a janela numa thread propria (precisa de bomba de mensagens).
func (t *TelaPretaWindows) Ligar() error {
	if b := BuildDoWindows(); b < BuildMinima {
		return fmt.Errorf("%w (esta e a build %d)", ErrWindowsAntigo, b)
	}
	t.mu.Lock()
	if t.fim != nil {
		t.mu.Unlock()
		return ErrJaLigada
	}
	fim := make(chan struct{})
	t.fim, t.para, t.once = fim, make(chan struct{}), new(sync.Once)
	t.mu.Unlock()

	pronta := make(chan error, 1)
	go t.laco(fim, pronta)
	select {
	case err := <-pronta:
		if err != nil {
			<-fim // a thread ja terminou
			t.zerar()
			return err
		}
		go t.vigiarMonitores()
		return nil
	case <-time.After(5 * time.Second):
		t.Desligar()
		return errors.New("tempo esgotado ao criar a tela preta")
	}
}

func (t *TelaPretaWindows) zerar() {
	t.mu.Lock()
	t.fim, t.tid, t.hwnd, t.para, t.once = nil, 0, 0, nil, nil
	t.mu.Unlock()
}

func metrica(i uintptr) int32 {
	r, _, _ := pGetSystemMetrics.Call(i)
	return int32(r)
}

type geometria struct{ x, y, w, h int32 }

func areaVirtual() geometria {
	return geometria{metrica(smXVirtual), metrica(smYVirtual), metrica(smCXVirtual), metrica(smCYVirtual)}
}

// aplicarRegiao deixa a faixa de aviso livre: regiao = janela inteira menos a reserva.
func (t *TelaPretaWindows) aplicarRegiao(hw uintptr, g geometria) {
	if t.Reserva.Empty() {
		return
	}
	total, _, _ := pCreateRectRgn.Call(0, 0, uintptr(g.w), uintptr(g.h))
	buraco, _, _ := pCreateRectRgn.Call(
		uintptr(int32(t.Reserva.Min.X)-g.x), uintptr(int32(t.Reserva.Min.Y)-g.y),
		uintptr(int32(t.Reserva.Max.X)-g.x), uintptr(int32(t.Reserva.Max.Y)-g.y))
	pCombineRgn.Call(total, total, buraco, rgnDiff)
	pSetWindowRgn.Call(hw, total, 1) // o sistema assume a regiao `total`
}

func (t *TelaPretaWindows) laco(fim chan struct{}, pronta chan<- error) {
	runtime.LockOSThread()
	defer close(fim)
	tid, _, _ := pGetCurrentThreadID.Call()

	inst, _, _ := pGetModuleHandle.Call(0)
	pincel, _, _ := pGetStockObject.Call(blackBrush)
	nome, _ := windows.UTF16PtrFromString("ReiPairRemotoTelaPreta")
	wc := wndClassEx{lpfnWndProc: pDefWindowProc.Addr(), hInstance: inst, hbrBackground: pincel, lpszClassName: nome}
	wc.cbSize = uint32(unsafe.Sizeof(wc))
	// Registrar duas vezes da erro 1410 (ja existe): tudo bem, a classe e a mesma.
	pRegisterClassEx.Call(uintptr(unsafe.Pointer(&wc)))

	g := areaVirtual()
	titulo, _ := windows.UTF16PtrFromString("ReiPair Remoto - modo privacidade")
	// SEM WS_VISIBLE: a janela nasce escondida.
	hw, _, err := pCreateWindowEx.Call(wsExTopmost|wsExToolWindow|wsExNoActivate|wsExLayered|wsExTransparent,
		uintptr(unsafe.Pointer(nome)), uintptr(unsafe.Pointer(titulo)), wsPopup,
		uintptr(g.x), uintptr(g.y), uintptr(g.w), uintptr(g.h), 0, 0, inst, 0)
	if hw == 0 {
		pronta <- fmt.Errorf("CreateWindowEx: %w", err)
		return
	}
	defer pDestroyWindow.Call(hw)
	pSetLayeredWindowAttrs.Call(hw, 0, 255, lwaAlpha) // layered precisa disto para aparecer

	// 1) Exclui da captura e CONFERE que o Windows aceitou, com a janela ainda escondida.
	if r, _, err := pSetWindowDisplayAff.Call(hw, wdaExcluirDaCaptura); r == 0 {
		pronta <- fmt.Errorf("SetWindowDisplayAffinity: %w", err)
		return
	}
	var lido uint32
	if r, _, _ := pGetWindowDisplayAff.Call(hw, uintptr(unsafe.Pointer(&lido))); r == 0 || lido != wdaExcluirDaCaptura {
		pronta <- ErrAfinidadeRecusada
		return
	}
	t.aplicarRegiao(hw, g)
	// 2) So agora mostra, sem roubar o foco.
	pShowWindow.Call(hw, swShowNoActivate)

	t.mu.Lock()
	t.tid, t.hwnd = uint32(tid), hw
	t.mu.Unlock()
	pronta <- nil

	var m msgWin
	for {
		r, _, _ := pGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		pTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		pDispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
	}
}

// vigiarMonitores refaz posicao, tamanho e recorte se monitores forem
// ligados, desligados ou reposicionados com a tela preta no ar (B9): sem isso,
// um monitor novo ficaria sem cobertura e o dono veria a tela do tecnico.
func (t *TelaPretaWindows) vigiarMonitores() {
	t.mu.Lock()
	para := t.para
	t.mu.Unlock()
	if para == nil {
		return
	}
	atual := areaVirtual()
	tk := time.NewTicker(500 * time.Millisecond)
	defer tk.Stop()
	for {
		select {
		case <-para:
			return
		case <-tk.C:
		}
		t.mu.Lock()
		hw := t.hwnd
		t.mu.Unlock()
		if hw == 0 {
			return
		}
		if g := areaVirtual(); g != atual {
			// SetWindowPos entre threads e permitido: o sistema envia as mensagens a thread da janela.
			pSetWindowPos.Call(hw, hwndTopmost, uintptr(g.x), uintptr(g.y), uintptr(g.w), uintptr(g.h), swpNoActivate)
			t.aplicarRegiao(hw, g)
			atual = g
		}
	}
}

// Desligar fecha a janela e espera a thread acabar. Idempotente e segura contra chamadas simultaneas.
func (t *TelaPretaWindows) Desligar() {
	t.mu.Lock()
	fim, tid, para, once := t.fim, t.tid, t.para, t.once
	t.mu.Unlock()
	if fim == nil {
		return
	}
	once.Do(func() {
		close(para)
		if tid != 0 {
			pPostThreadMessage.Call(uintptr(tid), wmQuit, 0, 0)
		}
	})
	select {
	case <-fim:
	case <-time.After(3 * time.Second):
	}
	t.zerar()
}

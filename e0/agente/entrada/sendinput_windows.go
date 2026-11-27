//go:build windows

package entrada

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/reipair/reipair-remoto/e0/protocolo"
)

var (
	user32                 = windows.NewLazySystemDLL("user32.dll")
	procSendInput          = user32.NewProc("SendInput")
	procGetSystemMetrics   = user32.NewProc("GetSystemMetrics")
	procSetProcessDPIAware = user32.NewProc("SetProcessDPIAware")
)

const (
	inputMouse    = 0
	inputKeyboard = 1

	mouseeventfMove        = 0x0001
	mouseeventfLeftDown    = 0x0002
	mouseeventfLeftUp      = 0x0004
	mouseeventfRightDown   = 0x0008
	mouseeventfRightUp     = 0x0010
	mouseeventfMiddleDown  = 0x0020
	mouseeventfMiddleUp    = 0x0040
	mouseeventfXDown       = 0x0080
	mouseeventfXUp         = 0x0100
	mouseeventfWheel       = 0x0800
	mouseeventfHWheel      = 0x1000
	mouseeventfVirtualDesk = 0x4000
	mouseeventfAbsolute    = 0x8000

	keyeventfExtended = 0x0001
	keyeventfKeyUp    = 0x0002
	keyeventfScancode = 0x0008
)

// Layouts de INPUT para x64: 4 bytes de tipo + 4 de padding + uniao de 32 bytes.
type mouseInput struct {
	dx, dy      int32
	mouseData   uint32
	dwFlags     uint32
	time        uint32
	_           uint32
	dwExtraInfo uintptr
}

type keybdInput struct {
	wVk         uint16
	wScan       uint16
	dwFlags     uint32
	time        uint32
	_           uint32
	dwExtraInfo uintptr
}

type inputMouseT struct {
	typ uint32
	_   uint32
	mi  mouseInput
}

type inputKeyT struct {
	typ uint32
	_   uint32
	ki  keybdInput
	_   [8]byte
}

// SendInput injeta entrada real no Windows. Usa so as APIs do user32.
type SendInput struct{}

func NovoSendInput() *SendInput { return &SendInput{} }

func (SendInput) enviar(ptr unsafe.Pointer, tamanho uintptr) {
	r, _, err := procSendInput.Call(1, uintptr(ptr), tamanho)
	if r == 0 {
		fmt.Printf("SendInput falhou: %v\n", err)
	}
}

func (s SendInput) mouse(flags uint32, dx, dy int32, dados uint32) {
	in := inputMouseT{typ: inputMouse, mi: mouseInput{dx: dx, dy: dy, mouseData: dados, dwFlags: flags}}
	s.enviar(unsafe.Pointer(&in), unsafe.Sizeof(in))
}

func (s SendInput) MoverAbsoluto(ax, ay int32) {
	s.mouse(mouseeventfMove|mouseeventfAbsolute|mouseeventfVirtualDesk, ax, ay, 0)
}

func (s SendInput) BotaoMouse(b int, baixo bool) {
	var flags, dados uint32
	switch b {
	case 0:
		flags = mouseeventfLeftUp
		if baixo {
			flags = mouseeventfLeftDown
		}
	case 1:
		flags = mouseeventfMiddleUp
		if baixo {
			flags = mouseeventfMiddleDown
		}
	case 2:
		flags = mouseeventfRightUp
		if baixo {
			flags = mouseeventfRightDown
		}
	case 3, 4:
		flags = mouseeventfXUp
		if baixo {
			flags = mouseeventfXDown
		}
		dados = uint32(b - 2) // XBUTTON1 = 1, XBUTTON2 = 2
	default:
		return
	}
	s.mouse(flags, 0, 0, dados)
}

func (s SendInput) Rolar(horizontal bool, delta int32) {
	f := uint32(mouseeventfWheel)
	if horizontal {
		f = mouseeventfHWheel
	}
	s.mouse(f, 0, 0, uint32(delta))
}

func (s SendInput) Tecla(t protocolo.Tecla, baixo bool) {
	flags := uint32(keyeventfScancode)
	if t.Estendida {
		flags |= keyeventfExtended
	}
	if !baixo {
		flags |= keyeventfKeyUp
	}
	in := inputKeyT{typ: inputKeyboard, ki: keybdInput{wScan: t.Scan, dwFlags: flags}}
	s.enviar(unsafe.Pointer(&in), unsafe.Sizeof(in))
}

// ConfigurarDPI deixa o processo ciente de DPI para que captura e entrada
// usem pixels fisicos. Deve ser chamada antes de qualquer outra coisa.
func ConfigurarDPI() { _, _, _ = procSetProcessDPIAware.Call() }

// AreaVirtual devolve o retangulo da area de trabalho virtual (todos os monitores).
func AreaVirtual() protocolo.Retangulo {
	m := func(i uintptr) int { r, _, _ := procGetSystemMetrics.Call(i); return int(int32(r)) }
	x, y, w, h := m(76), m(77), m(78), m(79) // SM_X/Y/CX/CYVIRTUALSCREEN
	return protocolo.Retangulo{MinX: x, MinY: y, MaxX: x + w, MaxY: y + h}
}

var _ Injetor = SendInput{}

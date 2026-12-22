package dados

import (
	"encoding/binary"
	"errors"
	"os"
	"runtime"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

// AreaDoWindows e a area de transferencia do usuario que roda o programa.
type AreaDoWindows struct{}

var (
	u32              = windows.NewLazySystemDLL("user32.dll")
	k32              = windows.NewLazySystemDLL("kernel32.dll")
	s32              = windows.NewLazySystemDLL("shell32.dll")
	pAbrir           = u32.NewProc("OpenClipboard")
	pFechar          = u32.NewProc("CloseClipboard")
	pEsvaziar        = u32.NewProc("EmptyClipboard")
	pLer             = u32.NewProc("GetClipboardData")
	pGravar          = u32.NewProc("SetClipboardData")
	pTemFormato      = u32.NewProc("IsClipboardFormatAvailable")
	pRegistrarFmt    = u32.NewProc("RegisterClipboardFormatW")
	pAlocar          = k32.NewProc("GlobalAlloc")
	pLiberar         = k32.NewProc("GlobalFree")
	pTravar          = k32.NewProc("GlobalLock")
	pDestravar       = k32.NewProc("GlobalUnlock")
	pTamanho         = k32.NewProc("GlobalSize")
	pArrastarArquivo = s32.NewProc("DragQueryFileW")
)

const (
	cfTexto    = 13 // CF_UNICODETEXT
	cfArquivos = 15 // CF_HDROP
	movel      = 0x0002
)

// comArea abre a area de transferencia (outro programa pode estar com ela: tenta por ate ~300 ms) numa thread fixa e a fecha no fim.
func comArea(f func() error) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	for i := 0; ; i++ {
		if r, _, _ := pAbrir.Call(0); r != 0 {
			break
		}
		if i == 10 {
			return errors.New("area de transferencia ocupada por outro programa")
		}
		time.Sleep(30 * time.Millisecond)
	}
	defer pFechar.Call()
	return f()
}

func tem(formato uintptr) bool { r, _, _ := pTemFormato.Call(formato); return r != 0 }

// protegida: gerenciadores de senha marcam o que copiam com este formato registrado.
func protegida() bool {
	n, err := windows.UTF16PtrFromString("ExcludeClipboardContentFromMonitorProcessing")
	if err != nil {
		return false
	}
	id, _, _ := pRegistrarFmt.Call(uintptr(unsafe.Pointer(n)))
	return id != 0 && tem(id)
}

func ponteiro(p uintptr) unsafe.Pointer { return *(*unsafe.Pointer)(unsafe.Pointer(&p)) } // endereco devolvido pelo Windows

func (AreaDoWindows) LerTexto() (t string, err error) {
	err = comArea(func() error {
		if protegida() {
			return ErrProtegido
		}
		if !tem(cfTexto) {
			return nil
		}
		h, _, _ := pLer.Call(cfTexto)
		if h == 0 {
			return errors.New("sem texto")
		}
		tam, _, _ := pTamanho.Call(h)
		p, _, _ := pTravar.Call(h)
		if p == 0 || tam < 2 {
			return errors.New("sem texto")
		}
		defer pDestravar.Call(h)
		if tam > 4*TextoMax { // nunca copia mais do que o que ainda poderia caber no limite
			tam = 4 * TextoMax
		}
		u := unsafe.Slice((*uint16)(ponteiro(p)), tam/2)
		for i, c := range u {
			if c == 0 {
				u = u[:i]
				break
			}
		}
		t = string(utf16.Decode(u))
		return nil
	})
	return t, err
}

func gravar(formato uintptr, b []byte) error {
	return comArea(func() error {
		mem, _, _ := pAlocar.Call(movel, uintptr(len(b)))
		if mem == 0 {
			return errors.New("sem memoria")
		}
		p, _, _ := pTravar.Call(mem)
		if p == 0 {
			pLiberar.Call(mem)
			return errors.New("sem memoria")
		}
		copy(unsafe.Slice((*byte)(ponteiro(p)), len(b)), b)
		pDestravar.Call(mem)
		pEsvaziar.Call()
		if r, _, _ := pGravar.Call(formato, mem); r == 0 { // deu certo: a memoria passa a ser do Windows
			pLiberar.Call(mem)
			return errors.New("a area de transferencia recusou")
		}
		return nil
	})
}

func utf16Bytes(dst []byte, s string) []byte {
	for _, c := range utf16.Encode([]rune(s)) {
		dst = binary.LittleEndian.AppendUint16(dst, c)
	}
	return append(dst, 0, 0)
}

func (AreaDoWindows) EscreverTexto(t string) error { return gravar(cfTexto, utf16Bytes(nil, t)) }

func (AreaDoWindows) LerArquivos() (nomes []string, err error) {
	err = comArea(func() error {
		if !tem(cfArquivos) {
			return nil
		}
		h, _, _ := pLer.Call(cfArquivos)
		if h == 0 {
			return errors.New("sem arquivos")
		}
		n, _, _ := pArrastarArquivo.Call(h, 0xFFFFFFFF, 0, 0)
		if n > ArquivosMax {
			n = ArquivosMax + 1 // o Gerente recusa pelo total
		}
		for i := uintptr(0); i < n; i++ {
			tam, _, _ := pArrastarArquivo.Call(h, i, 0, 0)
			if tam == 0 || tam > 32767 {
				continue
			}
			b := make([]uint16, tam+1)
			pArrastarArquivo.Call(h, i, uintptr(unsafe.Pointer(&b[0])), tam+1)
			nomes = append(nomes, windows.UTF16ToString(b))
		}
		return nil
	})
	return nomes, err
}

func (AreaDoWindows) DefinirArquivos(nomes []string) error {
	// DROPFILES: deslocamento dos nomes (20), ponto (0,0), fNC (0), fWide (1); depois os caminhos em UTF-16 com zero e mais um zero no fim.
	b := binary.LittleEndian.AppendUint32(nil, 20)
	b = append(b, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0)
	b = binary.LittleEndian.AppendUint32(b, 1)
	for _, n := range nomes {
		b = utf16Bytes(b, n)
	}
	return gravar(cfArquivos, append(b, 0, 0))
}

// PastaDownloads do usuario (o Windows a informa: ela pode ter sido movida para outro disco).
func PastaDownloads() (string, error) {
	return windows.KnownFolderPath(windows.FOLDERID_Downloads, windows.KF_FLAG_CREATE)
}

// MarcarInternet grava a marca que o navegador grava: o SmartScreen e o Office conferem o arquivo antes de abrir.
func MarcarInternet(caminho string) error {
	return os.WriteFile(caminho+":Zone.Identifier", []byte("[ZoneTransfer]\r\nZoneId=3\r\n"), 0o600)
}

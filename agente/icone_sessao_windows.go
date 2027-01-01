//go:build windows

package main

import (
	"log"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Indicador de sessao ativa (decisao do Davi, 28/12/2026): nada por cima da tela. Enquanto houver sessao existe UM icone ao lado do relogio, com o nome da
// loja, se o tecnico so ve ou tambem controla, e "Encerrar acesso" no menu (clique esquerdo ou direito). A trava de seguranca continua a mesma: a sessao so
// comeca e so continua se o icone existe e a thread dele responde.
//
// O aviso da sessao (S3) e o aviso do acesso sem supervisao usam o MESMO icone: cada um o toma e o solta; o ultimo que soltar o tira.

const (
	idIconeSessao     = 2
	idMenuEncerrar    = 2101
	idMenuTexto       = 2102
	mfGrayed          = 0x1
	wmEncerrarTestes  = 0x8000 + 12
	prazoIconeNaBarra = 2 * time.Second // menos que o PrazoOk de 3 s do backend
)

type iconeSessao struct {
	hwnd   uintptr
	tid    uint32
	pronta chan struct{}
	fim    chan struct{}
	naTela atomic.Bool

	mu       sync.Mutex
	loja     string
	controle bool
	encerrar func()
}

var (
	iconeMu      sync.Mutex
	iconeAtual   *iconeSessao
	iconeDonos   int
	classeIcone  sync.Once
	cbIcone      uintptr
	iconePorWnd  sync.Map // hwnd -> *iconeSessao
	nomeClasseIc = "ReiPairRemotoSessao"
)

// tomarIcone devolve o icone da sessao, criando-o se for o primeiro dono.
func tomarIcone() *iconeSessao {
	iconeMu.Lock()
	defer iconeMu.Unlock()
	if iconeAtual == nil {
		iconeAtual = novoIconeSessao()
	}
	iconeDonos++
	return iconeAtual
}

func soltarIcone(ic *iconeSessao) {
	iconeMu.Lock()
	defer iconeMu.Unlock()
	if ic == nil || ic != iconeAtual {
		return
	}
	if iconeDonos--; iconeDonos <= 0 {
		iconeAtual, iconeDonos = nil, 0
		ic.fechar()
	}
}

// iconeDaSessao carrega o icone pequeno do programa (o mesmo da janela principal).
func iconeDaSessao() uintptr {
	inst, _, _ := pGetModuleHandle.Call(0)
	cx, _, _ := pGetSystemMetricsAvis.Call(49) // SM_CXSMICON
	cy, _, _ := pGetSystemMetricsAvis.Call(50)
	const lrShared = 0x8000
	h, _, _ := pLoadImage.Call(inst, idIconePrograma, 1, cx, cy, lrShared)
	return h
}

func novoIconeSessao() *iconeSessao {
	ic := &iconeSessao{pronta: make(chan struct{}), fim: make(chan struct{})}
	go ic.laco()
	select {
	case <-ic.pronta:
	case <-time.After(prazoIconeNaBarra + time.Second):
	}
	return ic
}

func (ic *iconeSessao) dados() notifyIconData {
	ic.mu.Lock()
	dica := textoIconeSessao(ic.loja, ic.controle)
	ic.mu.Unlock()
	d := notifyIconData{Janela: ic.hwnd, ID: idIconeSessao, Flags: nifMessage | nifIcon | nifTip, MsgRetorno: wmBandeja, Icone: iconeDaSessao()}
	d.Size = uint32(unsafe.Sizeof(d))
	u, _ := windows.UTF16FromString(dica)
	copy(d.Dica[:len(d.Dica)-1], u)
	return d
}

func (ic *iconeSessao) por() bool {
	d := ic.dados()
	r, _, _ := pShellNotifyIcon.Call(nimAdd, uintptr(unsafe.Pointer(&d)))
	if r != 0 {
		ic.naTela.Store(true)
	}
	return r != 0
}

func (ic *iconeSessao) laco() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(ic.fim)
	tid, _, _ := pGetCurrentThreadID.Call()
	ic.tid = uint32(tid)
	inst, _, _ := pGetModuleHandle.Call(0)
	classe, _ := windows.UTF16PtrFromString(nomeClasseIc)
	classeIcone.Do(func() {
		registrarMensagemBarra()
		cbIcone = syscall.NewCallback(procIcone)
		wc := wndClassEx{Size: uint32(unsafe.Sizeof(wndClassEx{})), WndProc: cbIcone, Instance: inst, ClassName: classe}
		pRegisterClassEx.Call(uintptr(unsafe.Pointer(&wc)))
	})
	titulo, _ := windows.UTF16PtrFromString("ReiPair Remoto: sessão em andamento")
	// Janela de topo SEM wsVisible: nunca aparece; so recebe o clique do icone e o aviso de que a barra de tarefas foi recriada.
	h, _, err := pCreateWindowEx.Call(wsExToolWindow|wsExNoActivate, uintptr(unsafe.Pointer(classe)), uintptr(unsafe.Pointer(titulo)), uintptr(wsPopup), 0, 0, 0, 0, 0, 0, inst, 0)
	if h == 0 {
		log.Printf("icone da sessao: janela: %v", err)
		close(ic.pronta)
		return
	}
	ic.hwnd = h
	iconePorWnd.Store(h, ic)
	// A barra pode demorar (logon, Explorer reiniciando): tenta por ate 2 s. Sem icone nao ha sessao.
	for limite := time.Now().Add(prazoIconeNaBarra); !ic.por() && time.Now().Before(limite); {
		time.Sleep(150 * time.Millisecond)
	}
	if !ic.naTela.Load() {
		log.Print("icone da sessao: o Windows nao aceitou o icone ao lado do relogio")
	}
	close(ic.pronta)
	var m mensagemWin
	for {
		r, _, _ := pGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		pTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		pDispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
	}
	d := ic.dados()
	pShellNotifyIcon.Call(nimDelete, uintptr(unsafe.Pointer(&d)))
	ic.naTela.Store(false)
	iconePorWnd.Delete(h)
	pDestroyWindow.Call(h)
}

func procIcone(hwnd, msg, wp, lp uintptr) uintptr {
	if v, ok := iconePorWnd.Load(hwnd); ok {
		ic := v.(*iconeSessao)
		switch {
		case uint32(msg) == wmBandeja:
			if acaoDoMouse(uint32(lp&0xFFFF)) != acaoNada {
				ic.menu()
			}
			return 0
		case msgTaskbarCreated != 0 && uint32(msg) == msgTaskbarCreated:
			ic.por()
			return 0
		case uint32(msg) == wmEncerrarTestes:
			ic.pedirEncerrar()
			return 0
		case uint32(msg) == wmClose:
			return 0 // so a sessao fecha
		}
	}
	r, _, _ := pDefWindowProc.Call(hwnd, msg, wp, lp)
	return r
}

func (ic *iconeSessao) menu() {
	m, _, _ := pCreatePopupMenu.Call()
	if m == 0 {
		return
	}
	defer pDestroyMenu.Call(m)
	ic.mu.Lock()
	texto, _ := windows.UTF16PtrFromString(textoIconeSessao(ic.loja, ic.controle))
	pode := ic.encerrar != nil
	ic.mu.Unlock()
	pAppendMenu.Call(m, mfString|mfGrayed, idMenuTexto, uintptr(unsafe.Pointer(texto)))
	if pode {
		enc, _ := windows.UTF16PtrFromString("Encerrar acesso")
		pAppendMenu.Call(m, mfSeparator, 0, 0)
		pAppendMenu.Call(m, mfString, idMenuEncerrar, uintptr(unsafe.Pointer(enc)))
	}
	var p pontoWin
	pGetCursorPosBandeja.Call(uintptr(unsafe.Pointer(&p)))
	pSetForegroundWnd.Call(ic.hwnd)
	cmd, _, _ := pTrackPopupMenu.Call(m, tpmRightButton|tpmReturnCmd, uintptr(p.X), uintptr(p.Y), 0, ic.hwnd, 0)
	pPostMsg.Call(ic.hwnd, wmNull, 0, 0)
	if cmd == idMenuEncerrar {
		ic.pedirEncerrar()
	}
}

func (ic *iconeSessao) pedirEncerrar() {
	ic.mu.Lock()
	f := ic.encerrar
	ic.mu.Unlock()
	if f != nil {
		go f() // fora da thread do icone: encerrar fecha o proprio icone e espera esta thread
	}
}

// mudar aplica a alteracao e atualiza a dica do icone.
func (ic *iconeSessao) mudar(f func(*iconeSessao)) {
	ic.mu.Lock()
	f(ic)
	ic.mu.Unlock()
	if ic.naTela.Load() {
		d := ic.dados()
		pShellNotifyIcon.Call(nimModify, uintptr(unsafe.Pointer(&d)))
	}
}

// existe: a janela escondida existe E o Windows aceitou o icone. So entao o programa responde "ok" ao backend.
func (ic *iconeSessao) existe() bool {
	if ic == nil || ic.hwnd == 0 || !ic.naTela.Load() {
		return false
	}
	r, _, _ := pIsWindow.Call(ic.hwnd)
	return r != 0
}

// responde manda WM_NULL e espera a thread do icone atender (ate prazo). Com o menu aberto a thread continua atendendo.
func (ic *iconeSessao) responde(prazo time.Duration) bool {
	if !ic.existe() {
		return false
	}
	const smtoAbortIfHung = 0x0002
	var res uintptr
	r, _, _ := pSendMsgTimeout.Call(ic.hwnd, wmNull, 0, 0, smtoAbortIfHung, uintptr(prazo/time.Millisecond), uintptr(unsafe.Pointer(&res)))
	return r != 0
}

func (ic *iconeSessao) fechar() {
	select {
	case <-ic.fim: // a thread ja saiu: o numero dela pode ter sido reaproveitado
		return
	default:
	}
	if ic.tid != 0 {
		pPostThreadMessage.Call(uintptr(ic.tid), wmQuit, 0, 0)
	}
	select {
	case <-ic.fim:
	case <-time.After(3 * time.Second):
	}
}

// faixaSemSupervisaoOk avisa do acesso sem supervisao no icone da sessao, com o nome da loja e "Encerrar acesso", e diz se o icone EXISTE de fato (o backend
// so libera a sessao depois desse ok). O nome ficou o da faixa antiga, que saiu da tela em 01/2027.
func faixaSemSupervisaoOk(loja string, encerrar func()) (func(), bool) {
	ic := tomarIcone()
	ic.mudar(func(i *iconeSessao) { i.loja, i.encerrar = loja, encerrar })
	var uma sync.Once
	return func() {
		uma.Do(func() {
			ic.mudar(func(i *iconeSessao) { i.loja, i.encerrar = "", nil })
			soltarIcone(ic)
		})
	}, ic.existe()
}

func faixaSemSupervisao(loja string, encerrar func()) func() {
	fechar, _ := faixaSemSupervisaoOk(loja, encerrar)
	return fechar
}

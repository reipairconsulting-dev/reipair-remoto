//go:build windows

package main

import (
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Janela principal do programa (2.3.65.25, R1): mostra o ID de 9 digitos, o estado da conexao e o botao Copiar. Win32 puro (user32), sem dependencia nova.
// Vive numa goroutine presa a uma thread do SO (a janela precisa bombear mensagens). Fechar a janela encerra o programa.

var (
	g32               = windows.NewLazySystemDLL("gdi32.dll")
	k32               = windows.NewLazySystemDLL("kernel32.dll")
	pRegisterClassEx  = u32.NewProc("RegisterClassExW")
	pDefWindowProc    = u32.NewProc("DefWindowProcW")
	pPostQuitMessage  = u32.NewProc("PostQuitMessage")
	pShowWindow       = u32.NewProc("ShowWindow")
	pSendMessage      = u32.NewProc("SendMessageW")
	pLoadCursor       = u32.NewProc("LoadCursorW")
	pOpenClipboard    = u32.NewProc("OpenClipboard")
	pCloseClipboard   = u32.NewProc("CloseClipboard")
	pEmptyClipboard   = u32.NewProc("EmptyClipboard")
	pSetClipboardData = u32.NewProc("SetClipboardData")
	pCreateFont       = g32.NewProc("CreateFontW")
	pGlobalAlloc      = k32.NewProc("GlobalAlloc")
	pGlobalLock       = k32.NewProc("GlobalLock")
	pGlobalUnlock     = k32.NewProc("GlobalUnlock")
	pGetModuleHandle  = k32.NewProc("GetModuleHandleW")
	pSetForegroundWnd = u32.NewProc("SetForegroundWindow")
	pLoadImage        = u32.NewProc("LoadImageW")
)

const (
	wsOverlapped    = 0x00000000
	wsCaption       = 0x00C00000
	wsSysMenu       = 0x00080000
	wsMinimizeBox   = 0x00020000
	wsChild         = 0x40000000
	wsVisibleBit    = 0x10000000
	wsTabStop       = 0x00010000
	bsPushButton    = 0x00000000
	ssLeft          = 0x00000000
	wmCommand       = 0x0111
	wmClose         = 0x0010
	wmDestroy       = 0x0002
	wmSetFont       = 0x0030
	swShow          = 5
	idCopiar        = 1001
	idSSCriar       = 1002
	idSSRemover     = 1003
	idSSLista       = 1004
	idSSTirar       = 1005
	idSSInicio      = 1006
	idLiberarFW     = 1007
	cfUnicodeText   = 13
	gmemMoveable    = 0x0002
	larguraJanela   = 440
	alturaJanela    = 690
	idIconePrograma = 1 // recurso do icone em rsrc_windows_amd64.syso (favicon da ReiPair)
	tituloJanelaID  = "ReiPair Remoto"
)

type wndClassEx struct {
	Size       uint32
	Style      uint32
	WndProc    uintptr
	ClsExtra   int32
	WndExtra   int32
	Instance   uintptr
	Icon       uintptr
	Cursor     uintptr
	Background uintptr
	MenuName   *uint16
	ClassName  *uint16
	IconSm     uintptr
}

type janelaID struct {
	hwnd, hID, hStatus, hAceitos uintptr
	// acesso sem supervisao
	hSSEstado, hSSCriar, hSSRemover, hSSTitLista, hSSLista, hSSTirar, hSSInicio, hSSMsg uintptr
	cmd                                                                                 comandosSemSup
	aoLiberarFW                                                                         func()
	lojasSS                                                                             []string
	tid                                                                                 uint32
	idTexto                                                                             string
	minimizado                                                                          bool
	iconePeq                                                                            uintptr
	naBandeja                                                                           bool
	saindo bool
	aviso avisoUnico
	pronta, fim                                                                         chan struct{}
	once                                                                                sync.Once
}

var janelaAtual *janelaID

func novaJanelaID(minimizado bool) *janelaID {
	j := &janelaID{pronta: make(chan struct{}), fim: make(chan struct{}), minimizado: minimizado}
	janelaAtual = j
	go j.laco()
	select {
	case <-j.pronta:
	case <-time.After(3 * time.Second):
	}
	return j
}

func (j *janelaID) filho(classe, texto string, estilo uint32, x, y, w, h int, id uintptr, fnt uintptr) uintptr {
	c, _ := windows.UTF16PtrFromString(classe)
	t, _ := windows.UTF16PtrFromString(texto)
	hw, _, _ := pCreateWindowEx.Call(0, uintptr(unsafe.Pointer(c)), uintptr(unsafe.Pointer(t)), uintptr(wsChild|wsVisibleBit|estilo),
		uintptr(x), uintptr(y), uintptr(w), uintptr(h), j.hwnd, id, 0, 0)
	if hw != 0 && fnt != 0 {
		pSendMessage.Call(hw, wmSetFont, fnt, 1)
	}
	return hw
}

func fonte(altura int, peso int) uintptr {
	n, _ := windows.UTF16PtrFromString("Segoe UI")
	f, _, _ := pCreateFont.Call(uintptr(uint32(int32(-altura))), 0, 0, 0, uintptr(peso), 0, 0, 0, 1, 0, 0, 5, 0, uintptr(unsafe.Pointer(n)))
	return f
}

func procJanela(hwnd, msg, wp, lp uintptr) uintptr {
	if j := janelaAtual; j != nil && j.hwnd == hwnd && j.aoMensagemBandeja(uint32(msg), wp, lp) {
		return 0
	}
	switch msg {
	case wmCommand:
		if janelaAtual != nil {
			janelaAtual.aoComando(wp&0xFFFF, (wp>>16)&0xFFFF)
		}
		return 0
	case wmClose:
		if janelaAtual == nil || janelaAtual.hwnd != hwnd || janelaAtual.aoFechar() {
			pDestroyWindow.Call(hwnd)
		}
		return 0
	case wmDestroy:
		if janelaAtual != nil {
			janelaAtual.removerBandeja()
		}
		pPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := pDefWindowProc.Call(hwnd, msg, wp, lp)
	return r
}

func copiarTexto(texto string) {
	u, err := windows.UTF16FromString(texto)
	if err != nil {
		return
	}
	if r, _, _ := pOpenClipboard.Call(0); r == 0 {
		return
	}
	defer pCloseClipboard.Call()
	pEmptyClipboard.Call()
	mem, _, _ := pGlobalAlloc.Call(gmemMoveable, uintptr(len(u)*2))
	if mem == 0 {
		return
	}
	p, _, _ := pGlobalLock.Call(mem)
	if p == 0 {
		return
	}
	ptr := *(*unsafe.Pointer)(unsafe.Pointer(&p)) // endereco devolvido pelo Windows (idioma aceito pelo vet)
	copy(unsafe.Slice((*uint16)(ptr), len(u)), u)
	pGlobalUnlock.Call(mem)
	pSetClipboardData.Call(cfUnicodeText, mem)
}

func (j *janelaID) laco() {
	runtime.LockOSThread()
	defer close(j.fim)
	tid, _, _ := pGetCurrentThreadID.Call()
	j.tid = uint32(tid)
	inst, _, _ := pGetModuleHandle.Call(0)
	cur, _, _ := pLoadCursor.Call(0, 32512)
	// Icone do programa (barra de titulo e barra de tarefas): grande para o Alt+Tab e a barra de tarefas, pequeno para o titulo.
	cxg, _, _ := pGetSystemMetricsAvis.Call(11) // SM_CXICON
	cyg, _, _ := pGetSystemMetricsAvis.Call(12)
	cxp, _, _ := pGetSystemMetricsAvis.Call(49) // SM_CXSMICON
	cyp, _, _ := pGetSystemMetricsAvis.Call(50)
	iconeG, _, _ := pLoadImage.Call(inst, idIconePrograma, 1, cxg, cyg, 0)
	iconeP, _, _ := pLoadImage.Call(inst, idIconePrograma, 1, cxp, cyp, 0)
	classe, _ := windows.UTF16PtrFromString("ReiPairRemotoID")
	wc := wndClassEx{Size: uint32(unsafe.Sizeof(wndClassEx{})), WndProc: syscall.NewCallback(procJanela), Instance: inst, Icon: iconeG, IconSm: iconeP, Cursor: cur, Background: 6, ClassName: classe}
	pRegisterClassEx.Call(uintptr(unsafe.Pointer(&wc)))
	registrarMensagemBarra()
	cx, _, _ := pGetSystemMetricsAvis.Call(0)
	cy, _, _ := pGetSystemMetricsAvis.Call(1)
	titulo, _ := windows.UTF16PtrFromString(tituloJanelaID)
	estilo := uintptr(wsOverlapped | wsCaption | wsSysMenu | wsMinimizeBox)
	if janelaNasceVisivel(j.minimizado) {
		estilo |= wsVisibleBit
	}
	h, _, _ := pCreateWindowEx.Call(0, uintptr(unsafe.Pointer(classe)), uintptr(unsafe.Pointer(titulo)), estilo,
		uintptr((int(cx)-larguraJanela)/2), uintptr((int(cy)-alturaJanela)/2), larguraJanela, alturaJanela, 0, 0, inst, 0)
	if h == 0 {
		close(j.pronta)
		return
	}
	j.hwnd = h
	j.iconePeq = iconeP
	fp, fg, fm := fonte(16, 400), fonte(54, 700), fonte(15, 400)
	j.filho("STATIC", "ID deste computador", ssLeft, 24, 18, 380, 24, 0, fp)
	j.hID = j.filho("STATIC", "...", ssLeft, 24, 46, 390, 74, 0, fg)
	j.hStatus = j.filho("STATIC", "Conectando ao servidor...", ssLeft, 24, 126, 390, 24, 0, fp)
	j.filho("STATIC", "Passe este ID ao técnico. Cada pedido de acesso mostra o nome da loja e do técnico "+
		"e só abre se você clicar em Aceitar.", ssLeft, 24, 156, 390, 54, 0, fm)
	j.filho("BUTTON", "Copiar ID", wsTabStop|bsPushButton, 24, 218, 130, 32, idCopiar, fp)
	j.filho("BUTTON", "Liberar no firewall", wsTabStop|bsPushButton, 164, 218, 170, 32, idLiberarFW, fp)
	j.filho("STATIC", "Lojas que já acessaram este computador", ssLeft, 24, 266, 390, 22, 0, fp)
	j.hAceitos = j.filho("STATIC", "Nenhuma ainda.", ssLeft, 24, 290, 390, 60, 0, fm)
	// Acesso sem supervisao (2.3.65.25.8): senha criada neste computador, lojas autorizadas e inicio junto com o Windows.
	j.filho("STATIC", "Acesso sem supervisão", ssLeft, 24, 358, 390, 22, 0, fp)
	j.hSSEstado = j.filho("STATIC", "Desligado. Toda loja precisa do seu Aceitar.", ssLeft, 24, 382, 390, 36, 0, fm)
	j.hSSCriar = j.filho("BUTTON", "Permitir acesso sem supervisão...", wsTabStop|bsPushButton, 24, 422, 260, 30, idSSCriar, fp)
	j.hSSRemover = j.filho("BUTTON", "Remover senha", wsTabStop|bsPushButton, 24, 422, 150, 30, idSSRemover, fp)
	j.hSSTitLista = j.filho("STATIC", "Lojas autorizadas (selecione para tirar)", ssLeft, 24, 458, 390, 20, 0, fm)
	j.hSSLista = j.filho("LISTBOX", "", wsTabStop|lbsNotify|wsVScroll|wsBorder, 24, 480, 390, 52, idSSLista, fm)
	j.hSSTirar = j.filho("BUTTON", "Tirar loja selecionada", wsTabStop|bsPushButton, 24, 536, 200, 26, idSSTirar, fm)
	j.hSSInicio = j.filho("BUTTON", "Iniciar o ReiPair Remoto junto com o Windows", wsTabStop|bsAutoCheckbox, 24, 568, 390, 22, idSSInicio, fm)
	j.hSSMsg = j.filho("STATIC", "", ssLeft, 24, 594, 390, 34, 0, fm)
	j.mostrarSS(estadoSemSup{})
	if janelaNasceVisivel(j.minimizado) {
		pShowWindow.Call(h, swShow)
		pSetForegroundWnd.Call(h)
	} // iniciado pelo Windows: janela oculta (sem botao na barra de tarefas); so o icone da area de notificacao aparece
	j.adicionarBandeja()
	close(j.pronta)
	var m mensagemWin
	for {
		r, _, _ := pGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		pTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		pDispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
	}
}

func (j *janelaID) texto(h uintptr, s string) {
	if h == 0 {
		return
	}
	t, _ := windows.UTF16PtrFromString(s)
	pSetWindowText.Call(h, uintptr(unsafe.Pointer(t)))
}

// Mostrar atualiza o ID (formatado "482 915 307") e a linha de estado.
func (j *janelaID) Mostrar(id, estado string) {
	if id != "" {
		j.idTexto = id
		j.texto(j.hID, id)
	}
	j.texto(j.hStatus, estado)
}

// Aceitos mostra a lista das lojas e tecnicos que ja foram ACEITOS neste computador (so o que o servidor assinou; ver aceitos.go).
func (j *janelaID) Aceitos(linhas []string) {
	if len(linhas) == 0 {
		j.texto(j.hAceitos, "Nenhuma ainda.")
		return
	}
	j.texto(j.hAceitos, strings.Join(linhas, "\r\n"))
}

// Estado so troca a linha de estado.
func (j *janelaID) Estado(estado string) { j.texto(j.hStatus, estado) }

// Fim fecha quando a janela for fechada pelo usuario.
func (j *janelaID) Fim() <-chan struct{} { return j.fim }

// Fechar manda a janela encerrar.
func (j *janelaID) Fechar() {
	select {
	case <-j.fim: // a thread ja saiu: o numero dela pode ter sido reaproveitado por outra
		return
	default:
	}
	if j.tid != 0 {
		pPostThreadMessage.Call(uintptr(j.tid), wmQuit, 0, 0)
	}
}

// ---- Acesso sem supervisao na janela ----

func mostrar(h uintptr, ver bool) {
	if h == 0 {
		return
	}
	cmd := uintptr(0) // SW_HIDE
	if ver {
		cmd = swShow
	}
	pShowWindow.Call(h, cmd)
}

// mostrarSS poe o estado do acesso sem supervisao nos controles (pode rodar fora da thread da janela: so manda mensagens).
func (j *janelaID) mostrarSS(e estadoSemSup) {
	j.lojasSS = e.Lojas
	if e.TemSenha {
		j.texto(j.hSSEstado, "Ligado. Só lojas que você autorizou entram sem o seu Aceitar, e só com a senha, enquanto este programa estiver aberto.")
	} else {
		j.texto(j.hSSEstado, "Desligado. Toda loja precisa do seu Aceitar.")
	}
	mostrar(j.hSSCriar, !e.TemSenha)
	mostrar(j.hSSRemover, e.TemSenha)
	mostrar(j.hSSTitLista, e.TemSenha)
	mostrar(j.hSSLista, e.TemSenha)
	mostrar(j.hSSTirar, e.TemSenha)
	pSendMessage.Call(j.hSSLista, lbResetContent, 0, 0)
	for _, l := range e.Lojas {
		t, _ := windows.UTF16PtrFromString(l)
		pSendMessage.Call(j.hSSLista, lbAddString, 0, uintptr(unsafe.Pointer(t)))
	}
	marca := uintptr(0)
	if e.Inicio {
		marca = 1
	}
	pSendMessage.Call(j.hSSInicio, bmSetCheck, marca, 0)
	j.texto(j.hSSMsg, e.Mensagem)
}

func (j *janelaID) aoComando(id, notif uintptr) {
	switch id {
	case idCopiar:
		copiarTexto(j.idTexto)
	case idLiberarFW:
		if f := j.aoLiberarFW; f != nil {
			go f()
		}
	case idSSCriar:
		if j.cmd != nil {
			go func() {
				dialogoCriarSenha(j.hwnd, j.cmd.Criar)
			}()
		}
	case idSSRemover:
		if j.cmd != nil {
			go func() {
				if !confirmarRemoverSenha() {
					return
				}
				if err := j.cmd.Remover(); err != nil {
					j.texto(j.hSSMsg, "Não foi possível remover a senha: "+err.Error())
				}
			}()
		}
	case idSSTirar:
		sel, _, _ := pSendMessage.Call(j.hSSLista, lbGetCurSel, 0, 0)
		i := int(int32(sel))
		if j.cmd != nil && i >= 0 && i < len(j.lojasSS) {
			loja := j.lojasSS[i]
			go func() {
				if !confirmarTirarLoja(loja) {
					return
				}
				if err := j.cmd.TirarLoja(loja); err != nil {
					j.texto(j.hSSMsg, "Não foi possível tirar a loja: "+err.Error())
				}
			}()
		}
	case idSSInicio:
		if j.cmd != nil && notif == bnClicked {
			r, _, _ := pSendMessage.Call(j.hSSInicio, bmGetCheck, 0, 0)
			ligar := r == 1
			go func() {
				if err := j.cmd.DefinirInicio(ligar); err != nil {
					j.texto(j.hSSMsg, "Não foi possível mudar o início junto com o Windows.")
				}
			}()
		}
	}
}

// SemSupervisao liga os botoes as acoes e mostra o estado inicial.
func (j *janelaID) SemSupervisao(cmd comandosSemSup, e estadoSemSup) {
	j.cmd = cmd
	j.mostrarSS(e)
}

// LiberarFirewall define o que o botao "Liberar no firewall" faz.
func (j *janelaID) LiberarFirewall(f func()) { j.aoLiberarFW = f }

// AtualizarSemSup mostra o estado novo (depois de criar a senha, remover, tirar loja etc.).
func (j *janelaID) AtualizarSemSup(e estadoSemSup) { j.mostrarSS(e) }

func abrirJanelaPrincipal(minimizado bool) telaPrincipal { return novaJanelaID(minimizado) }

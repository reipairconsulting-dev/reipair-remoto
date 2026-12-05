//go:build windows

package main

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// Icone na area de notificacao (2.3.65.25.22): Win32 puro (Shell_NotifyIconW), sem biblioteca nova. Todas as funcoes rodam na thread da janela.

var (
	sh32                 = windows.NewLazySystemDLL("shell32.dll")
	pShellNotifyIcon     = sh32.NewProc("Shell_NotifyIconW")
	pRegisterWinMessage  = u32.NewProc("RegisterWindowMessageW")
	pCreatePopupMenu     = u32.NewProc("CreatePopupMenu")
	pAppendMenu          = u32.NewProc("AppendMenuW")
	pTrackPopupMenu      = u32.NewProc("TrackPopupMenu")
	pDestroyMenu         = u32.NewProc("DestroyMenu")
	pGetCursorPosBandeja = u32.NewProc("GetCursorPos")
)

const (
	nimAdd         = 0
	nimModify      = 1
	nimDelete      = 2
	nifMessage     = 0x1
	nifIcon        = 0x2
	nifTip         = 0x4
	nifInfo        = 0x10
	niifInfo       = 0x1
	wmQueryEnd     = 0x0011
	wmEndSession   = 0x0016
	wmBandeja      = 0x8000 + 10 // WM_APP+10: retorno do icone
	wmEsconder     = 0x8000 + 11 // WM_APP+11: esconde a janela (adiado, para nao mexer na janela dentro do WM_SIZE)
	wmSizeMsg      = 0x0005
	sizeMinimized  = 1
	idBandeja      = 1
	idMenuAbrir    = 2001
	idMenuSair     = 2002
	mfString       = 0x0
	mfSeparator    = 0x800
	tpmRightButton = 0x2
	tpmReturnCmd   = 0x100
	swHide         = 0
	swRestore      = 9
	wmNull         = 0x0000
)

// notifyIconData e o NOTIFYICONDATAW completo (976 bytes no x64); o alinhamento natural do Go bate com o do C.
type notifyIconData struct {
	Size          uint32
	Janela        uintptr
	ID            uint32
	Flags         uint32
	MsgRetorno    uint32
	Icone         uintptr
	Dica          [128]uint16
	Estado        uint32
	MascaraEstado uint32
	Info          [256]uint16
	VersaoOuTempo uint32
	InfoTitulo    [64]uint16
	InfoFlags     uint32
	Guid          [4]uint32
	IconeBalao    uintptr
}

// msgTaskbarCreated e a mensagem registrada que o Explorer difunde quando a barra de tarefas e recriada (o icone precisa ser recolocado).
var msgTaskbarCreated uint32

// msgSairRegistrada e a mensagem registrada que o "ReiPairRemoto.exe -sair" posta na janela do programa para pedir a saida limpa.
var msgSairRegistrada uint32

const nomeMensagemSair = "ReiPairRemoto.Sair.v1"

func registrarMensagemSair() {
	n, _ := windows.UTF16PtrFromString(nomeMensagemSair)
	r, _, _ := pRegisterWinMessage.Call(uintptr(unsafe.Pointer(n)))
	msgSairRegistrada = uint32(r)
}

// enviarPedidoSair acha a janela do programa na sessao atual e pede a saida limpa; 0 = pedido enviado, 1 = nenhuma instancia nesta sessao.
func enviarPedidoSair() int {
	registrarMensagemSair()
	cl, _ := windows.UTF16PtrFromString("ReiPairRemotoID")
	h, _, _ := pFindWindow.Call(uintptr(unsafe.Pointer(cl)), 0)
	if h == 0 || msgSairRegistrada == 0 {
		return 1
	}
	pPostMsg.Call(h, uintptr(msgSairRegistrada), 0, 0)
	return 0
}

func registrarMensagemBarra() {
	registrarMensagemSair()
	n, _ := windows.UTF16PtrFromString("TaskbarCreated")
	r, _, _ := pRegisterWinMessage.Call(uintptr(unsafe.Pointer(n)))
	msgTaskbarCreated = uint32(r)
}

func (j *janelaID) dadosBandeja() notifyIconData {
	d := notifyIconData{Janela: j.hwnd, ID: idBandeja, Flags: nifMessage | nifIcon | nifTip, MsgRetorno: wmBandeja, Icone: j.iconePeq}
	d.Size = uint32(unsafe.Sizeof(d))
	dica, _ := windows.UTF16FromString(textoDicaBandeja)
	copy(d.Dica[:], dica)
	return d
}

// adicionarBandeja poe (ou recoloca) o icone. Se a barra ainda nao existe (inicio com o Windows), o TaskbarCreated chama de novo.
func (j *janelaID) adicionarBandeja() bool {
	d := j.dadosBandeja()
	pShellNotifyIcon.Call(nimDelete, uintptr(unsafe.Pointer(&d))) // evita duplicar quando recriamos
	r, _, _ := pShellNotifyIcon.Call(nimAdd, uintptr(unsafe.Pointer(&d)))
	j.naBandeja = r != 0
	return j.naBandeja
}

func (j *janelaID) removerBandeja() {
	if j.hwnd == 0 {
		return
	}
	d := j.dadosBandeja()
	pShellNotifyIcon.Call(nimDelete, uintptr(unsafe.Pointer(&d)))
	j.naBandeja = false
}

// irParaBandeja esconde a janela (sem botao na barra de tarefas) e, so na primeira vez da execucao, mostra o balao do icone.
func (j *janelaID) irParaBandeja() {
	pShowWindow.Call(j.hwnd, swHide)
	if j.naBandeja && j.aviso.deveMostrar() {
		d := j.dadosBandeja()
		d.Flags |= nifInfo
		d.InfoFlags = niifInfo
		info, _ := windows.UTF16FromString(textoBalaoBandeja)
		copy(d.Info[:], info)
		tit, _ := windows.UTF16FromString(tituloBalaoBandeja)
		copy(d.InfoTitulo[:], tit)
		pShellNotifyIcon.Call(nimModify, uintptr(unsafe.Pointer(&d)))
	}
}

// pedirSaida encerra de verdade: marca a saida e posta o WM_CLOSE (que so esconde quando a saida nao foi pedida).
func (j *janelaID) pedirSaida() {
	j.saindo = true
	pPostMsg.Call(j.hwnd, wmClose, 0, 0)
}

// aoFechar trata o WM_CLOSE: devolve true quando a janela deve ser destruida.
func (j *janelaID) aoFechar() bool {
	if decidirFechar(j.saindo, j.naBandeja) == fecharEsconde {
		j.irParaBandeja()
		return false
	}
	return true
}

// mostrarJanela mostra a janela (mesmo oculta ou minimizada) e a traz para a frente.
func (j *janelaID) mostrarJanela() {
	pShowWindow.Call(j.hwnd, swShow)
	pShowWindow.Call(j.hwnd, swRestore)
	pSetForegroundWnd.Call(j.hwnd)
}

// menuBandeja abre o menu do botao direito: "Abrir ReiPair Remoto" e "Sair".
func (j *janelaID) menuBandeja() {
	m, _, _ := pCreatePopupMenu.Call()
	if m == 0 {
		return
	}
	defer pDestroyMenu.Call(m)
	abrir, _ := windows.UTF16PtrFromString(textoMenuAbrir)
	sair, _ := windows.UTF16PtrFromString(textoMenuSair)
	pAppendMenu.Call(m, mfString, idMenuAbrir, uintptr(unsafe.Pointer(abrir)))
	pAppendMenu.Call(m, mfSeparator, 0, 0)
	pAppendMenu.Call(m, mfString, idMenuSair, uintptr(unsafe.Pointer(sair)))
	var p pontoWin
	pGetCursorPosBandeja.Call(uintptr(unsafe.Pointer(&p)))
	pSetForegroundWnd.Call(j.hwnd) // exigido pelo Windows para o menu fechar ao clicar fora
	cmd, _, _ := pTrackPopupMenu.Call(m, tpmRightButton|tpmReturnCmd, uintptr(p.X), uintptr(p.Y), 0, j.hwnd, 0)
	pPostMsg.Call(j.hwnd, wmNull, 0, 0)
	switch cmd {
	case idMenuAbrir:
		j.mostrarJanela()
	case idMenuSair:
		j.pedirSaida()
	}
}

// aoMensagemBandeja trata as mensagens da bandeja e do Explorer; devolve true quando a mensagem foi consumida.
func (j *janelaID) aoMensagemBandeja(msg uint32, wp, lp uintptr) bool {
	switch {
	case msg == wmBandeja:
		switch acaoDoMouse(uint32(lp & 0xFFFF)) {
		case acaoMostrarJanela:
			j.mostrarJanela()
		case acaoAbrirMenu:
			j.menuBandeja()
		}
		return true
	case msgTaskbarCreated != 0 && msg == msgTaskbarCreated:
		j.adicionarBandeja()
		return true
	case msg == wmSizeMsg:
		if wp == sizeMinimized && minimizarVaiParaBandeja(j.minimizado) {
			pPostMsg.Call(j.hwnd, wmEsconder, 0, 0)
		}
		return false // o Windows ainda trata o WM_SIZE normalmente
	case msg == wmEsconder:
		j.irParaBandeja()
		return true
	case msgSairRegistrada != 0 && msg == msgSairRegistrada:
		j.pedirSaida() // pedido do instalador/desinstalador (-sair)
		return true
	case msg == wmQueryEnd:
		j.saindo = saidaPorFimDeSessao(true, 0) // logoff/desligar: nao pode esconder
		return false                            // o Windows responde TRUE
	case msg == wmEndSession:
		j.saindo = saidaPorFimDeSessao(false, wp)
		return false
	}
	return false
}

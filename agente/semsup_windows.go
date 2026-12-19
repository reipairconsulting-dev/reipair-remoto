//go:build windows

package main

import (
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Win32 do acesso sem supervisao (2.3.65.25.8): (1) caixa "Criar senha" com duas digitacoes e a opcao de iniciar com o Windows; (2) pergunta
// "Permitir que esta loja acesse sem supervisao?" depois do Aceitar; (3) faixa fixa "Loja X esta acessando este computador [Encerrar]".
// So user32/gdi32 (mesma tecnica de janela_id_windows.go e aviso_windows.go): nenhuma biblioteca nova.

var (
	pEnableWindow     = u32.NewProc("EnableWindow")
	pIsDialogMessage  = u32.NewProc("IsDialogMessageW")
	pSetFocus         = u32.NewProc("SetFocus")
	pSetBkMode        = g32.NewProc("SetBkMode")
	pCreateSolidBrush = g32.NewProc("CreateSolidBrush")
	pSetTextColor     = g32.NewProc("SetTextColor")
)

const (
	esPassword     = 0x0020
	esAutoHScroll  = 0x0080
	bsAutoCheckbox = 0x0003
	bsDefPush      = 0x0001
	lbsNotify      = 0x0001
	wsVScroll      = 0x00200000
	wsExClientEdge = 0x00000200
	wsExControlPar = 0x00010000
	wmGetText      = 0x000D
	wmGetTextLen   = 0x000E
	wmApp          = 0x8000
	wmCtlColorStat = 0x0138
	bmGetCheck     = 0x00F0
	bmSetCheck     = 0x00F1
	lbAddString    = 0x0180
	lbResetContent = 0x0184
	lbGetCurSel    = 0x0188
	lbGetText      = 0x0189
	lbGetTextLen   = 0x018A
	bnClicked      = 0
	idOK           = 1
	idCancel       = 2
)

func textoDoControle(h uintptr) string {
	n, _, _ := pSendMessage.Call(h, wmGetTextLen, 0, 0)
	if n == 0 {
		return ""
	}
	buf := make([]uint16, n+1)
	pSendMessage.Call(h, wmGetText, uintptr(n+1), uintptr(unsafe.Pointer(&buf[0])))
	return windows.UTF16ToString(buf)
}

func criarFilhoDe(pai uintptr, classe, texto string, estilo, estiloEx uint32, x, y, w, h int, id uintptr, fnt uintptr) uintptr {
	c, _ := windows.UTF16PtrFromString(classe)
	t, _ := windows.UTF16PtrFromString(texto)
	hw, _, _ := pCreateWindowEx.Call(uintptr(estiloEx), uintptr(unsafe.Pointer(c)), uintptr(unsafe.Pointer(t)), uintptr(wsChild|wsVisibleBit|estilo),
		uintptr(x), uintptr(y), uintptr(w), uintptr(h), pai, id, 0, 0)
	if hw != 0 && fnt != 0 {
		pSendMessage.Call(hw, wmSetFont, fnt, 1)
	}
	return hw
}

func caixaSimNao(titulo, texto string) bool {
	dialogoAberto.Lock()
	defer dialogoAberto.Unlock()
	t, e1 := windows.UTF16PtrFromString(texto)
	ti, e2 := windows.UTF16PtrFromString(titulo)
	if e1 != nil || e2 != nil {
		return false
	}
	r, err := windows.MessageBox(0, t, ti, windows.MB_YESNO|windows.MB_ICONQUESTION|windows.MB_DEFBUTTON2|windows.MB_SETFOREGROUND|windows.MB_TOPMOST)
	return err == nil && r == 6
}

func caixaAviso(titulo, texto string) {
	t, e1 := windows.UTF16PtrFromString(texto)
	ti, e2 := windows.UTF16PtrFromString(titulo)
	if e1 != nil || e2 != nil {
		return
	}
	_, _ = windows.MessageBox(0, t, ti, windows.MB_OK|windows.MB_ICONINFORMATION|windows.MB_SETFOREGROUND|windows.MB_TOPMOST)
}

// perguntarPermitirSemSupervisao e a pergunta depois do Aceitar. O padrao e NAO.
func perguntarPermitirSemSupervisao(loja string) bool {
	return caixaSimNao("ReiPair Remoto: acesso sem supervisão",
		"Permitir que a loja "+loja+" acesse este computador SEM SUPERVISÃO?\n\n"+
			"Nas próximas vezes, enquanto o ReiPair Remoto estiver aberto, esta loja poderá entrar sem você clicar em Aceitar, "+
			"mas só depois de digitar a senha que você criou. Uma faixa de aviso aparece na tela em toda sessão e você pode encerrar a qualquer momento.\n\n"+
			"Você pode tirar esta loja da lista quando quiser, na janela do programa.\n\n"+
			"SIM = permitir.  NÃO = continuar pedindo Aceitar a cada acesso.")
}

func confirmarRemoverSenha() bool {
	return caixaSimNao("ReiPair Remoto", "Remover a senha do acesso sem supervisão?\n\nNenhuma loja poderá mais entrar sem você clicar em Aceitar. "+
		"Se o início junto com o Windows foi ligado com a senha, ele também será desligado.")
}

func confirmarTirarLoja(loja string) bool {
	return caixaSimNao("ReiPair Remoto", "Tirar a loja "+loja+" do acesso sem supervisão?\n\nEla continua podendo pedir acesso, mas você terá que clicar em Aceitar.")
}

// ---- Caixa "Criar senha" ----

type dialogoSenha struct {
	hwnd, hS1, hS2, hInicio, hMsg, hOK, hCancel uintptr
	// pronto vira verdadeiro depois que TODOS os controles acima foram criados (a Store atomica publica os campos para quem espera em outra goroutine).
	pronto  atomic.Bool
	pai     uintptr
	criar   func(senha, confirmacao string, inicio bool) error
	ok      bool
	erro    string
	ocupado bool
}

var (
	dialogosMu    sync.Mutex
	dialogoPorWnd = map[uintptr]*dialogoSenha{}
	classeSenhaOK sync.Once
	cbSenha       uintptr
)

const msgSenhaFim = wmApp + 1

func procSenha(hwnd, msg, wp, lp uintptr) uintptr {
	dialogosMu.Lock()
	d := dialogoPorWnd[hwnd]
	dialogosMu.Unlock()
	if d != nil {
		switch msg {
		case wmCommand:
			id := wp & 0xFFFF
			if id == idCancel && !d.ocupado {
				pDestroyWindow.Call(hwnd)
			} else if id == idOK && !d.ocupado {
				d.tentar()
			}
			return 0
		case msgSenhaFim:
			d.ocupado = false
			pEnableWindow.Call(d.hOK, 1)
			pEnableWindow.Call(d.hCancel, 1)
			if d.erro == "" {
				d.ok = true
				pDestroyWindow.Call(hwnd)
			} else {
				pSetWindowTextTo(d.hMsg, d.erro)
				pSetFocus.Call(d.hS1)
			}
			return 0
		case wmClose:
			if !d.ocupado {
				pDestroyWindow.Call(hwnd)
			}
			return 0
		case wmDestroy:
			pPostQuitMessage.Call(0)
			return 0
		}
	}
	r, _, _ := pDefWindowProc.Call(hwnd, msg, wp, lp)
	return r
}

func pSetWindowTextTo(h uintptr, s string) {
	t, _ := windows.UTF16PtrFromString(s)
	pSetWindowText.Call(h, uintptr(unsafe.Pointer(t)))
}

// tentar le os campos, apaga as copias em memoria depois de usar e cria a senha numa goroutine (Argon2id e rede podem demorar).
func (d *dialogoSenha) tentar() {
	s1, s2 := textoDoControle(d.hS1), textoDoControle(d.hS2)
	inicio := false
	if r, _, _ := pSendMessage.Call(d.hInicio, bmGetCheck, 0, 0); r == 1 {
		inicio = true
	}
	d.ocupado = true
	pEnableWindow.Call(d.hOK, 0)
	pEnableWindow.Call(d.hCancel, 0)
	pSetWindowTextTo(d.hMsg, "Criando a senha...")
	go func() {
		err := d.criar(s1, s2, inicio)
		s1, s2 = "", ""
		d.erro = ""
		if err != nil {
			d.erro = err.Error()
		}
		pPostMsg.Call(d.hwnd, msgSenhaFim, 0, 0)
	}()
}

// dialogoCriarSenha abre a caixa (modal em relacao a janela principal) e devolve true se a senha foi criada. `criar` faz o trabalho de verdade.
func dialogoCriarSenha(pai uintptr, criar func(senha, confirmacao string, inicio bool) error) bool {
	d := &dialogoSenha{pai: pai, criar: criar}
	feito := make(chan struct{})
	go func() {
		defer close(feito)
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		classeSenhaOK.Do(func() {
			cbSenha = syscall.NewCallback(procSenha)
		})
		inst, _, _ := pGetModuleHandle.Call(0)
		cur, _, _ := pLoadCursor.Call(0, 32512)
		classe, _ := windows.UTF16PtrFromString("ReiPairRemotoSenha")
		wc := wndClassEx{Size: uint32(unsafe.Sizeof(wndClassEx{})), WndProc: cbSenha, Instance: inst, Cursor: cur, Background: 6, ClassName: classe}
		pRegisterClassEx.Call(uintptr(unsafe.Pointer(&wc))) // repetir e inofensivo (devolve 0)
		titulo, _ := windows.UTF16PtrFromString("ReiPair Remoto: acesso sem supervisão")
		cx, _, _ := pGetSystemMetricsAvis.Call(0)
		cy, _, _ := pGetSystemMetricsAvis.Call(1)
		const w, h = 460, 400
		hw, _, _ := pCreateWindowEx.Call(wsExControlPar|wsExTopmost, uintptr(unsafe.Pointer(classe)), uintptr(unsafe.Pointer(titulo)),
			uintptr(wsOverlapped|wsCaption|wsSysMenu|wsVisibleBit), uintptr((int(cx)-w)/2), uintptr((int(cy)-h)/2), w, h, pai, 0, inst, 0)
		if hw == 0 {
			return
		}
		d.hwnd = hw
		dialogosMu.Lock()
		dialogoPorWnd[hw] = d
		dialogosMu.Unlock()
		defer func() {
			dialogosMu.Lock()
			delete(dialogoPorWnd, hw)
			dialogosMu.Unlock()
		}()
		fp, fb := fonte(16, 400), fonte(16, 700)
		criarFilhoDe(hw, "STATIC", "Permitir acesso sem supervisão", ssLeft, 0, 20, 14, 410, 24, 0, fb)
		criarFilhoDe(hw, "STATIC", "Só faça isso se você quer que uma loja acesse este computador sem você estar presente. "+
			"Você cria uma senha aqui; o técnico a digita no ReiPairSyS. A senha fica só neste computador (guardada de forma protegida) e só funciona com o programa aberto. "+
			"Mesmo assim, uma faixa de aviso aparece na tela em toda sessão.", ssLeft, 0, 20, 42, 410, 90, 0, fp)
		criarFilhoDe(hw, "STATIC", "Senha (mínimo de 12 caracteres)", ssLeft, 0, 20, 140, 410, 20, 0, fp)
		d.hS1 = criarFilhoDe(hw, "EDIT", "", wsTabStop|esPassword|esAutoHScroll, wsExClientEdge, 20, 162, 410, 26, 0, fp)
		criarFilhoDe(hw, "STATIC", "Repita a senha", ssLeft, 0, 20, 196, 410, 20, 0, fp)
		d.hS2 = criarFilhoDe(hw, "EDIT", "", wsTabStop|esPassword|esAutoHScroll, wsExClientEdge, 20, 218, 410, 26, 0, fp)
		d.hInicio = criarFilhoDe(hw, "BUTTON", "Iniciar o ReiPair Remoto junto com o Windows", wsTabStop|bsAutoCheckbox, 0, 20, 254, 410, 24, 0, fp)
		pSendMessage.Call(d.hInicio, bmSetCheck, 1, 0) // ja marcada; o cliente pode desmarcar
		d.hMsg = criarFilhoDe(hw, "STATIC", "", ssLeft, 0, 20, 286, 410, 40, 0, fp)
		d.hOK = criarFilhoDe(hw, "BUTTON", "Criar senha", wsTabStop|bsDefPush, 0, 20, 330, 130, 32, idOK, fp)
		d.hCancel = criarFilhoDe(hw, "BUTTON", "Cancelar", wsTabStop|bsPushButton, 0, 160, 330, 110, 32, idCancel, fp)
		d.pronto.Store(true)
		pEnableWindow.Call(pai, 0)
		defer func() {
			pEnableWindow.Call(pai, 1)
			pSetForegroundWnd.Call(pai)
		}()
		pShowWindow.Call(hw, swShow)
		pSetForegroundWnd.Call(hw)
		pSetFocus.Call(d.hS1)
		var m mensagemWin
		for {
			r, _, _ := pGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
			if int32(r) <= 0 {
				break
			}
			if ok, _, _ := pIsDialogMessage.Call(hw, uintptr(unsafe.Pointer(&m))); ok != 0 {
				continue
			}
			pTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
			pDispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
		}
	}()
	<-feito
	return d.ok
}

// ---- Faixa fixa "Loja X esta acessando este computador [Encerrar]" ----

const idEncerrarFaixa = 2001

var (
	faixasMu     sync.Mutex
	faixaPorWnd  = map[uintptr]func(){}
	classeFaixa  sync.Once
	cbFaixa      uintptr
	pincelFaixa  uintptr
	larguraFaixa = 660
	alturaFaixa  = 40
)

func procFaixa(hwnd, msg, wp, lp uintptr) uintptr {
	switch msg {
	case wmCommand:
		if wp&0xFFFF == idEncerrarFaixa {
			faixasMu.Lock()
			f := faixaPorWnd[hwnd]
			faixasMu.Unlock()
			if f != nil {
				f()
			}
		}
		return 0
	case wmCtlColorStat:
		pSetBkMode.Call(wp, 1) // texto transparente sobre o fundo ambar
		pSetTextColor.Call(wp, 0x00000000)
		return pincelFaixa
	case wmClose:
		return 0 // so a sessao fecha a faixa
	}
	r, _, _ := pDefWindowProc.Call(hwnd, msg, wp, lp)
	return r
}

// faixaSemSupervisao mostra a faixa sempre no topo, sem tirar o foco de quem esta usando o computador, e devolve a funcao que a fecha. So avisa:
// o botao Encerrar chama `encerrar` (que fecha a sessao). Nao pede nada.
func faixaSemSupervisao(loja string, encerrar func()) func() {
	fechar, _ := faixaSemSupervisaoOk(loja, encerrar)
	return fechar
}

// faixaSemSupervisaoOk e faixaSemSupervisao e diz tambem se a faixa EXISTE de fato (o backend so libera a sessao depois desse ok).
func faixaSemSupervisaoOk(loja string, encerrar func()) (func(), bool) {
	pronta := make(chan struct{})
	fim := make(chan struct{})
	var criada atomic.Bool
	var tid uint32
	go func() {
		defer close(fim)
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		t, _, _ := pGetCurrentThreadID.Call()
		tid = uint32(t)
		classeFaixa.Do(func() {
			cbFaixa = syscall.NewCallback(procFaixa)
			pincelFaixa, _, _ = pCreateSolidBrush.Call(0x00B3ECFF) // ambar claro (BGR)
		})
		inst, _, _ := pGetModuleHandle.Call(0)
		classe, _ := windows.UTF16PtrFromString("ReiPairRemotoFaixa")
		wc := wndClassEx{Size: uint32(unsafe.Sizeof(wndClassEx{})), WndProc: cbFaixa, Instance: inst, Background: pincelFaixa, ClassName: classe}
		pRegisterClassEx.Call(uintptr(unsafe.Pointer(&wc)))
		titulo, _ := windows.UTF16PtrFromString("ReiPair Remoto: acesso sem supervisão")
		cx, _, _ := pGetSystemMetricsAvis.Call(0)
		x := (int(cx) - larguraFaixa) / 2
		if x < 0 {
			x = 0
		}
		hw, _, _ := pCreateWindowEx.Call(wsExTopmost|wsExToolWindow|wsExNoActivate, uintptr(unsafe.Pointer(classe)), uintptr(unsafe.Pointer(titulo)),
			uintptr(wsPopup|wsVisibleBit|wsBorder), uintptr(x), 34, uintptr(larguraFaixa), uintptr(alturaFaixa), 0, 0, inst, 0)
		if hw == 0 {
			close(pronta)
			return
		}
		faixasMu.Lock()
		faixaPorWnd[hw] = encerrar
		faixasMu.Unlock()
		fp := fonte(16, 700)
		criarFilhoDe(hw, "STATIC", "A loja "+loja+" está acessando este computador", ssLeft|ssCenterImage, 0, 12, 4, larguraFaixa-150, 30, 0, fp)
		criarFilhoDe(hw, "BUTTON", "Encerrar", bsPushButton, 0, larguraFaixa-120, 5, 100, 28, idEncerrarFaixa, fp)
		criada.Store(true)
		close(pronta)
		var m mensagemWin
		for {
			r, _, _ := pGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
			if int32(r) <= 0 {
				break
			}
			pTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
			pDispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
		}
		faixasMu.Lock()
		delete(faixaPorWnd, hw)
		faixasMu.Unlock()
		pDestroyWindow.Call(hw)
	}()
	select {
	case <-pronta:
	case <-time.After(3 * time.Second):
	}
	ok := criada.Load()
	var uma sync.Once
	return func() {
		uma.Do(func() {
			select {
			case <-fim: // a thread ja saiu (ex.: Encerrar): o numero dela pode ter sido reaproveitado, nao se manda nada
				return
			default:
			}
			if tid != 0 {
				pPostThreadMessage.Call(uintptr(tid), wmQuit, 0, 0)
			}
			select {
			case <-fim:
			case <-time.After(3 * time.Second):
			}
		})
	}, ok
}

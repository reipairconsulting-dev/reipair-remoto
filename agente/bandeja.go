package main

// Regras puras do icone na area de notificacao (2.3.65.25.22). Sem Win32: compila e testa em qualquer sistema.
// A parte do Windows (Shell_NotifyIcon, menu, mensagens) fica em bandeja_windows.go.

// Mensagens de mouse que o Windows manda ao icone (sem NOTIFYICON_VERSION_4, o lParam traz a mensagem do mouse).
const (
	msgMouseBotaoEsqSolto = 0x0202 // WM_LBUTTONUP
	msgMouseBotaoEsqDuplo = 0x0203 // WM_LBUTTONDBLCLK
	msgMouseBotaoDirSolto = 0x0205 // WM_RBUTTONUP
	msgMouseTeclaMenu     = 0x007B // WM_CONTEXTMENU (teclado)
	textoDicaBandeja      = "ReiPair Remoto"
	textoMenuAbrir        = "Abrir ReiPair Remoto"
	textoMenuSair         = "Sair"
)

// acaoBandeja e o que o programa faz diante de um evento do icone.
type acaoBandeja int

const (
	acaoNada acaoBandeja = iota
	acaoMostrarJanela
	acaoAbrirMenu
)

// acaoDoMouse decide o que fazer com a mensagem de mouse recebida pelo icone: clique simples ou duplo mostra a janela, botao direito abre o menu.
func acaoDoMouse(msg uint32) acaoBandeja {
	switch msg {
	case msgMouseBotaoEsqSolto, msgMouseBotaoEsqDuplo:
		return acaoMostrarJanela
	case msgMouseBotaoDirSolto, msgMouseTeclaMenu:
		return acaoAbrirMenu
	}
	return acaoNada
}

// janelaNasceVisivel: iniciado pelo Windows (-minimizado) a janela nasce OCULTA (sem botao na barra de tarefas); aberto pelo usuario, nasce visivel.
func janelaNasceVisivel(iniciadoPeloWindows bool) bool { return !iniciadoPeloWindows }

// minimizarVaiParaBandeja: so a janela aberta pelo inicio com o Windows some da barra de tarefas ao minimizar; a aberta pelo usuario minimiza como sempre.
func minimizarVaiParaBandeja(iniciadoPeloWindows bool) bool { return iniciadoPeloWindows }

// Fechar no X (2.3.65.25.23): o X nunca encerra, so esconde para a area de notificacao. Encerrar de verdade so pelo "Sair" do menu do icone,
// pelo pedido do instalador (-sair) e pelo fim da sessao do Windows (logoff/desligar).
const (
	tituloBalaoBandeja = "ReiPair Remoto"
	textoBalaoBandeja  = "O ReiPair Remoto continua ativo perto do relógio. Para encerrar, clique com o botão direito no ícone e escolha Sair."
)

type acaoFechar int

const (
	fecharEsconde acaoFechar = iota
	fecharEncerra
)

// decidirFechar: encerra quando a saida foi pedida de verdade (Sair, instalador, fim da sessao do Windows). Sem icone na area de
// notificacao esconder deixaria o programa inalcancavel, entao nesse caso o X encerra.
func decidirFechar(saindo, naBandeja bool) acaoFechar {
	if saindo || !naBandeja {
		return fecharEncerra
	}
	return fecharEsconde
}

// avisoUnico garante o balao so na primeira ida para a area de notificacao de cada execucao.
type avisoUnico struct{ jaMostrou bool }

func (a *avisoUnico) deveMostrar() bool {
	if a.jaMostrou {
		return false
	}
	a.jaMostrou = true
	return true
}

// saidaPorFimDeSessao: WM_QUERYENDSESSION marca a saida; WM_ENDSESSION com wParam falso e logoff cancelado (o X volta a esconder).
func saidaPorFimDeSessao(msgQuery bool, wpEndSession uintptr) bool {
	if msgQuery {
		return true
	}
	return wpEndSession != 0
}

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

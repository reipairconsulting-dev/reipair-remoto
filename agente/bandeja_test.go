package main

import "testing"

func TestAcaoDoMouse(t *testing.T) {
	casos := map[uint32]acaoBandeja{
		msgMouseBotaoEsqSolto: acaoMostrarJanela,
		msgMouseBotaoEsqDuplo: acaoMostrarJanela,
		msgMouseBotaoDirSolto: acaoAbrirMenu,
		msgMouseTeclaMenu:     acaoAbrirMenu,
		0x0200:                acaoNada, // WM_MOUSEMOVE
		0:                     acaoNada,
	}
	for msg, quer := range casos {
		if got := acaoDoMouse(msg); got != quer {
			t.Errorf("mensagem 0x%04X: acao %d, esperava %d", msg, got, quer)
		}
	}
}

func TestJanelaOcultaSoNoInicioComOWindows(t *testing.T) {
	if janelaNasceVisivel(true) {
		t.Error("iniciada com -minimizado a janela nasce oculta")
	}
	if !janelaNasceVisivel(false) {
		t.Error("aberta pelo usuario a janela nasce visivel")
	}
	if !minimizarVaiParaBandeja(true) {
		t.Error("iniciada pelo Windows, minimizar volta para a area de notificacao")
	}
	if minimizarVaiParaBandeja(false) {
		t.Error("aberta pelo usuario, minimizar se comporta como sempre")
	}
}

func TestDecidirFechar(t *testing.T) {
	if decidirFechar(false, true) != fecharEsconde {
		t.Error("X com icone na area de notificacao deve esconder")
	}
	if decidirFechar(true, true) != fecharEncerra {
		t.Error("Sair (saindo) deve encerrar")
	}
	if decidirFechar(true, false) != fecharEncerra {
		t.Error("saindo sempre encerra")
	}
	if decidirFechar(false, false) != fecharEncerra {
		t.Error("sem icone, esconder deixaria o programa inalcancavel: X encerra")
	}
}

func TestAvisoUnico(t *testing.T) {
	var a avisoUnico
	if !a.deveMostrar() {
		t.Error("primeira ida para a area de notificacao mostra o balao")
	}
	if a.deveMostrar() || a.deveMostrar() {
		t.Error("o balao aparece uma vez por execucao")
	}
}

func TestSaidaPorFimDeSessao(t *testing.T) {
	if !saidaPorFimDeSessao(true, 0) {
		t.Error("QUERYENDSESSION deve marcar saida")
	}
	if !saidaPorFimDeSessao(false, 1) {
		t.Error("ENDSESSION verdadeiro encerra")
	}
	if saidaPorFimDeSessao(false, 0) {
		t.Error("ENDSESSION falso (logoff cancelado) desfaz a saida")
	}
}

func TestTextoDoBalaoExato(t *testing.T) {
	quer := "O ReiPair Remoto continua ativo perto do relógio. Para encerrar, clique com o botão direito no ícone e escolha Sair."
	if textoBalaoBandeja != quer {
		t.Errorf("texto do balao diferente do da secao: %q", textoBalaoBandeja)
	}
	if len([]rune(textoBalaoBandeja)) >= 256 {
		t.Error("o balao do Windows aceita menos de 256 caracteres")
	}
}

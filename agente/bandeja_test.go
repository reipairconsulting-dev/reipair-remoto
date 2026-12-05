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

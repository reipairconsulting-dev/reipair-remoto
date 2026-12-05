package main

import (
	"image"

	"github.com/reipair/reipair-remoto/agente/entrada"
)

// indicador mostra, enquanto houver sessao, que um tecnico esta conectado: o
// dono do computador nunca pode ser observado ou controlado sem ver um aviso
// (S3). controle diz se mouse e teclado do tecnico estao liberados.
type indicador interface {
	Atualizar(ativo, controle bool)
}

// ambiente reune o que a sessao pede ao sistema operacional, para que a regra
// (consentimento antes da entrada, aviso visivel, recriar captura) seja testada
// sem Windows, sem tela e sem janela.
type ambiente struct {
	// injetor e nil quando a flag -entrada nao foi usada: nenhuma entrada, nunca.
	injetor entrada.Injetor
	// confirmar pergunta ao dono do computador (bloqueia ate a resposta).
	confirmar func() bool
	// confirmarCodigo mostra o codigo de verificacao ao dono (A2) e bloqueia ate a resposta; so "Sim" libera.
	confirmarCodigo func(codigo string) bool
	// aviso e o indicador visivel de sessao ativa.
	aviso indicador
	// faixaSem mostra a faixa fixa do acesso sem supervisao ("Loja X esta acessando este computador [Encerrar]") e devolve a funcao que a fecha.
	faixaSem func(loja string, encerrar func()) (fechar func())
	// limites devolve o retangulo atual do monitor capturado.
	limites func() (image.Rectangle, error)
	// geometria monta a geometria de entrada para o monitor.
	geometria func(monitor image.Rectangle) entrada.Geometria
}

// semAviso e o indicador nulo (testes e plataformas sem janela).
type semAviso struct{}

func (semAviso) Atualizar(bool, bool) {}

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
	// seguidor acompanha a area de trabalho de entrada (tela segura: UAC, Seguranca do Windows, Ctrl+Alt+Del, bloqueio). Nulo = comportamento antigo (testes).
	seguidor *seguidorDesktop
	// aoLiberar roda UMA vez quando video e entrada deixam de ser retidos (o dono confirmou o codigo, ou a senha do acesso sem supervisao foi aceita; ou a sessao
	// nao tem verificacao). So a partir dai o programa conecta ao ajudante da tela segura (A3): antes disso o pedido assinado nao sai do programa.
	aoLiberar func()
	// geometria monta a geometria de entrada para o monitor.
	geometria func(monitor image.Rectangle) entrada.Geometria
	// capturaSistema, quando presente, cria o capturador da rodada em vez da escolha por fonte (so o backend SYSTEM, 0.7): a thread de captura fica presa
	// a area de trabalho de entrada e nao e devolvida ao Go (cicloCaptura nao chama UnlockOSThread).
	capturaSistema funcaoCapturaSistema
	// ctrlAltDel pede o Ctrl+Alt+Del por software (SendSAS) no backend SYSTEM. Nulo no programa portatil e no programa de usuario.
	ctrlAltDel func()
	// aoCriarSessao roda toda vez que rodar() cria uma Sessao (o backend guarda a corrente para fecha-la na hora se o pipe com o programa cair).
	aoCriarSessao func(*Sessao)
	// dados abre copiar, colar e arquivos (0.8.0) quando o tecnico tem o controle; enviar manda um quadro ao tecnico. Nulo = recurso desligado. No programa e
	// a area de transferencia do usuario; no backend SYSTEM e so um repasse ao programa.
	dados func(enviar func(binario bool, quadro []byte) error) canalDados
}

// canalDados recebe os quadros do DataChannel "dados" (agente/dados) enquanto o tecnico tiver o controle.
type canalDados interface {
	Receber(binario bool, quadro []byte)
	Fechar()
}

// semAviso e o indicador nulo (testes e plataformas sem janela).
type semAviso struct{}

func (semAviso) Atualizar(bool, bool) {}

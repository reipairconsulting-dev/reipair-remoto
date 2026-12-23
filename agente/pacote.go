package main

import (
	"errors"
	"path/filepath"
	"strings"
	"sync"
)

// Pacote da Microsoft Store (instalador/store): sem o servico SYSTEM, sem elevacao para o Firewall e com o inicio automatico pela extensao startupTask do
// manifesto. Fora do pacote nada disso se aplica.

// noPacote diz se ESTE programa roda de dentro do pacote (nao muda durante a execucao). Variavel so para os testes.
var noPacote = sync.OnceValue(consultarPacote)

// exeNoPacote confere que o executavel esta na pasta do pacote. Um programa comum aberto por um aplicativo empacotado pode herdar a identidade dele; o
// nome do pacote sozinho nao basta.
func exeNoPacote(exe, pasta string) bool {
	if !filepath.IsAbs(exe) || !filepath.IsAbs(pasta) {
		return false
	}
	rel, err := filepath.Rel(strings.ToLower(filepath.Clean(pasta)), strings.ToLower(filepath.Clean(exe)))
	return err == nil && filepath.IsLocal(rel) && rel != "."
}

// idTarefaInicio e o TaskId da startupTask no AppxManifest.xml.
const idTarefaInicio = "ReiPairRemotoInicio"

// Estados de Windows.ApplicationModel.StartupTaskState.
const (
	tarefaDesligada            = 0
	tarefaDesligadaPeloUsuario = 1
	tarefaLigada               = 2
	tarefaDesligadaPorPolitica = 3
	tarefaLigadaPorPolitica    = 4
)

// tarefaInicio e a startupTask do pacote (no Windows, a API do sistema; nos testes, uma falsa).
type tarefaInicio interface {
	Estado() (int32, error)
	Pedir() (int32, error) // pede para ligar e devolve o estado que ficou
	Desligar() error
}

var (
	errInicioUsuario  = errors.New("O início foi desligado no Windows. Ligue em Configurações > Aplicativos > Inicialização.")
	errInicioPolitica = errors.New("O administrador deste computador não permite o início junto com o Windows.")
)

// inicioPacote e o InicioAutomatico do pacote: nunca toca no registro.
type inicioPacote struct{ t tarefaInicio }

func (i inicioPacote) Ligado() bool {
	e, err := i.t.Estado()
	return err == nil && (e == tarefaLigada || e == tarefaLigadaPorPolitica)
}

func (i inicioPacote) Ligar() error {
	e, err := i.t.Pedir()
	switch {
	case err != nil:
		return err
	case e == tarefaLigada, e == tarefaLigadaPorPolitica:
		return nil
	case e == tarefaDesligadaPorPolitica:
		return errInicioPolitica
	}
	return errInicioUsuario
}

func (i inicioPacote) Desligar() error { return i.t.Desligar() }

// mensagemErroInicio e o que a janela mostra quando a caixa "Iniciar junto com o Windows" falha.
func mensagemErroInicio(err error) string {
	if errors.Is(err, errInicioUsuario) || errors.Is(err, errInicioPolitica) {
		return err.Error()
	}
	return "Não foi possível mudar o início junto com o Windows."
}

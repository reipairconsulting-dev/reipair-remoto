//go:build windows

package main

import (
	"strings"
	"testing"
)

func TestNoPacoteNaoPedeElevacaoNemPergunta(t *testing.T) {
	simularPacote(t)
	elevarAntes, perguntarAntes := relancarElevado, perguntarLiberarFirewall
	t.Cleanup(func() { relancarElevado, perguntarLiberarFirewall = elevarAntes, perguntarAntes })
	relancarElevado = func(string) bool { t.Error("pediu elevacao dentro do pacote"); return false }
	perguntarLiberarFirewall = func() bool { t.Error("perguntou do firewall dentro do pacote"); return false }
	verificarFirewallNaAbertura(t.TempDir())
	if pedirLiberacaoFirewall(`C:\nao-existe\ReiPairRemoto.exe`) {
		t.Error("nao ha regra a criar dentro do pacote")
	}
}

func TestInicioAutomaticoNoPacoteNaoUsaORegistro(t *testing.T) {
	if _, ok := novoInicioAutomatico().(inicioRegistro); !ok {
		t.Fatal("fora do pacote continua no HKCU Run")
	}
	simularPacote(t)
	if _, ok := novoInicioAutomatico().(inicioPacote); !ok {
		t.Fatal("no pacote o inicio e a startupTask")
	}
}

// Sem o pacote a API recusa: prova que a chamada chega ao Windows (classe e interface aceitas) e volta como erro, sem derrubar o programa.
func TestStartupTaskForaDoPacoteDevolveErro(t *testing.T) {
	err := comWinRT(func() error {
		for classe, iid := range map[string]any{"Windows.ApplicationModel.StartupTask": 0, "Windows.ApplicationModel.AppInstance": 1} {
			g := &iidStartupTaskStatics
			if iid == 1 {
				g = &iidAppInstanceStatics
			}
			f, err := fabricaWinRT(classe, g)
			if err != nil {
				return err
			}
			f.soltar()
		}
		return nil
	})
	if err != nil {
		t.Fatalf("fabrica: %v", err)
	}
	for i := 0; i < 20; i++ { // chamadas seguidas dao sempre a mesma resposta: "elemento nao encontrado" ou "sem pacote"
		if _, err := (tarefaWinRT{}).Estado(); err == nil || !(strings.Contains(err.Error(), "0x80070490") || strings.Contains(err.Error(), "0x80073d54")) {
			t.Fatalf("chamada %d: %v", i, err)
		}
	}
	if abertoPelaTarefaDeInicio() {
		t.Fatal("o teste nao foi aberto pela tarefa de inicio")
	}
}

package main

import (
	"encoding/xml"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func simularPacote(t *testing.T) {
	t.Helper()
	antes := noPacote
	noPacote = func() bool { return true }
	t.Cleanup(func() { noPacote = antes })
}

func TestTesteNaoRodaNoPacote(t *testing.T) {
	// Vale mesmo quando quem abriu o teste e um aplicativo empacotado e o processo herda a identidade dele.
	if noPacote() {
		t.Fatal("fora do pacote do ReiPair Remoto tem de ser falso")
	}
}

func TestExeNoPacote(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("caminhos do Windows")
	}
	const pasta = `C:\Program Files\WindowsApps\ReiPair.Remoto_0.8.0.0_x64__abc`
	for exe, quer := range map[string]bool{
		pasta + `\ReiPairRemoto.exe`:                        true,
		strings.ToUpper(pasta) + `\reipairremoto.exe`:       true,
		pasta + `2\ReiPairRemoto.exe`:                       false,
		`C:\Program Files\ReiPair Remoto\ReiPairRemoto.exe`: false,
		`D:\ReiPairRemoto.exe`:                              false,
		pasta:                                               false,
	} {
		if exeNoPacote(exe, pasta) != quer {
			t.Errorf("%s: queria %v", exe, quer)
		}
	}
	if exeNoPacote(`C:\x.exe`, "") {
		t.Error("sem pasta de pacote: falso")
	}
}

type tarefaFalsa struct {
	estado   int32
	aoPedir  int32
	err      error
	desligou bool
}

func (f *tarefaFalsa) Estado() (int32, error) { return f.estado, f.err }
func (f *tarefaFalsa) Pedir() (int32, error)  { f.estado = f.aoPedir; return f.estado, f.err }
func (f *tarefaFalsa) Desligar() error        { f.desligou, f.estado = true, tarefaDesligada; return f.err }

func TestInicioPelaTarefaDoPacote(t *testing.T) {
	for _, c := range []struct {
		fica   int32
		ligado bool
		erro   error
	}{
		{tarefaLigada, true, nil},
		{tarefaLigadaPorPolitica, true, nil},
		{tarefaDesligadaPeloUsuario, false, errInicioUsuario},
		{tarefaDesligadaPorPolitica, false, errInicioPolitica},
	} {
		f := &tarefaFalsa{aoPedir: c.fica}
		i := inicioPacote{f}
		if err := i.Ligar(); !errors.Is(err, c.erro) || i.Ligado() != c.ligado {
			t.Errorf("estado %d: err=%v ligado=%v", c.fica, err, i.Ligado())
		}
		if i.Desligar() != nil || !f.desligou || i.Ligado() {
			t.Errorf("estado %d: desligar", c.fica)
		}
	}
	if mensagemErroInicio(errInicioUsuario) != errInicioUsuario.Error() || strings.Contains(mensagemErroInicio(errors.New("0x80070490")), "0x") {
		t.Error("so as mensagens escritas para o dono vao para a janela")
	}
}

func TestManifestoDaStore(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "instalador", "store", "AppxManifest.xml"))
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		Apps []struct {
			Exe  string `xml:"Executable,attr"`
			Exts []struct {
				Categoria string `xml:"Category,attr"`
				Exe       string `xml:"Executable,attr"`
				Entrada   string `xml:"EntryPoint,attr"`
				Tarefa    struct {
					ID     string `xml:"TaskId,attr"`
					Ligada string `xml:"Enabled,attr"`
				} `xml:"http://schemas.microsoft.com/appx/manifest/desktop/windows10 StartupTask"`
			} `xml:"Extensions>Extension"`
		} `xml:"Applications>Application"`
		Caps []struct {
			Nome string `xml:"Name,attr"`
		} `xml:"Capabilities>Capability"`
	}
	if err := xml.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if len(m.Apps) != 1 || len(m.Apps[0].Exts) != 1 {
		t.Fatalf("manifesto: %+v", m)
	}
	x := m.Apps[0].Exts[0]
	if x.Categoria != "windows.startupTask" || x.Exe != m.Apps[0].Exe || x.Entrada != "Windows.FullTrustApplication" || x.Tarefa.ID != idTarefaInicio || x.Tarefa.Ligada != "false" {
		t.Errorf("startupTask: %+v", x)
	}
	for _, c := range m.Caps {
		if c.Nome == "localSystemServices" || c.Nome == "packagedServices" {
			t.Errorf("o pacote da Store nao leva servico: %s", c.Nome)
		}
	}
}

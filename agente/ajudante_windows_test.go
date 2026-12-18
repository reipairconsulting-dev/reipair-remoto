//go:build windows

package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/reipair/reipair-remoto/agente/ajudante"
	"github.com/reipair/reipair-remoto/agente/permanente/canal"
	"github.com/reipair/reipair-remoto/agente/permanente/seguro"
)

func sidDoTeste(t *testing.T) string {
	t.Helper()
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	return u.User.Sid.String()
}

// A4: o programa so manda o pedido assinado a um pipe cujo dono e SYSTEM. Aqui o pipe e criado por um processo comum (dono = o usuario): com exigirSystem
// o cliente RECUSA antes de mandar qualquer byte; sem a exigencia (so no teste) conecta, e a conferencia de sessao e de executavel passa (mesmo processo).
func TestClienteRecusaPipeQueNaoEDeSystem(t *testing.T) {
	nome := "reipair-teste-ajudante-" + time.Now().Format("150405.000000")
	p, err := canal.NovoPipeReutilizavel(nome, sidDoTeste(t))
	if err != nil {
		t.Fatal(err)
	}
	defer p.Fechar()
	aceitou := make(chan struct{}, 2)
	go func() {
		for {
			rw, err := p.AceitarSe(context.Background(), 3*time.Second, func(uint32) error { return nil })
			if err != nil {
				return
			}
			aceitou <- struct{}{}
			time.Sleep(100 * time.Millisecond)
			rw.Close()
		}
	}()
	if c, err := abrirCanalAjudanteCom(nome, true); err == nil {
		c.Close()
		t.Fatal("o programa conectou a um pipe que nao e de SYSTEM")
	}
	c, err := abrirCanalAjudanteCom(nome, false)
	if err != nil {
		t.Fatalf("sem a exigencia de SYSTEM (so teste) deveria conectar: %v", err)
	}
	c.Close()
}

func TestComputadorVinculadoLeSoOVinculoDoSID(t *testing.T) {
	pasta := t.TempDir()
	sid := "S-1-5-21-1-2-3-1001"
	comp := "11111111-1111-4111-8111-111111111111"
	arq := seguro.Arquivos{} // nao estrito: a pasta de teste tem a ACL do usuario (o Estrito e conferido em seguro_windows_test.go)
	if _, err := computadorVinculado(arq, pasta, sid); err == nil {
		t.Fatal("sem ajudante.json nao ha vinculo")
	}
	v, _ := ajudante.ArquivoVinculos{Versao: 1}.Vincular(sid, comp)
	b, _ := v.Codificar()
	if err := os.WriteFile(filepath.Join(pasta, ajudante.NomeArquivoVinculos), b, 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := computadorVinculado(arq, pasta, sid); err != nil || got != comp {
		t.Fatalf("%q %v", got, err)
	}
	if got, err := computadorVinculado(arq, pasta, "S-1-5-21-1-2-3-1002"); err == nil || got != "" {
		t.Fatalf("outro usuario nao pode herdar o vinculo: %q %v", got, err)
	}
	// estrito: uma pasta de teste (dono = usuario comum) NAO e confiavel
	if _, err := computadorVinculado(seguro.Arquivos{Estrito: true}, pasta, sid); err == nil {
		t.Fatal("o modo estrito deveria recusar pasta e arquivo do usuario comum")
	}
	// arquivo adulterado
	os.WriteFile(filepath.Join(pasta, ajudante.NomeArquivoVinculos), []byte("{lixo"), 0o600)
	if _, err := computadorVinculado(arq, pasta, sid); err == nil {
		t.Fatal("aceitou arquivo invalido")
	}
}

// A9: depois de SetDefaultDllDirectories(System32) o processo ainda enxerga as DLLs do sistema que o ajudante usa.
func TestDllsDoSistemaAindaCarregamDepoisDeRestringir(t *testing.T) {
	if err := windows.SetDefaultDllDirectories(windows.LOAD_LIBRARY_SEARCH_SYSTEM32); err != nil {
		t.Skipf("SetDefaultDllDirectories: %v", err)
	}
	for _, d := range []string{"wtsapi32.dll", "user32.dll", "d3d11.dll"} {
		if err := windows.NewLazySystemDLL(d).Load(); err != nil {
			t.Errorf("%s: %v", d, err)
		}
	}
}

// R3: o ajudante so anexa/injeta em Winlogon e Screen-saver; nome desconhecido, vazio e Default sao recusados.
func TestDesktopPermitidoAoAjudanteListaFechada(t *testing.T) {
	for nome, quer := range map[string]bool{"Winlogon": true, "winlogon": true, "Screen-saver": true, "Default": false, "": false, "OutraArea": false, "Disconnect": false} {
		if got := desktopPermitidoAoAjudante(nome); got != quer {
			t.Errorf("desktopPermitidoAoAjudante(%q)=%v quer %v", nome, got, quer)
		}
	}
}

package main

import (
	"context"
	"errors"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var pShellExecute = windows.NewLazySystemDLL("shell32.dll").NewProc("ShellExecuteW")

// caminhoDoNetsh e o netsh.exe da pasta do sistema (GetSystemDirectory), nunca o que o PATH ou a pasta atual indicarem.
func caminhoDoNetsh() (string, error) {
	dir, err := windows.GetSystemDirectory()
	if err != nil || dir == "" {
		return "", errors.New("pasta do sistema indisponivel")
	}
	return filepath.Join(dir, "netsh.exe"), nil
}

func netsh(args ...string) (string, error) {
	exe, err := caminhoDoNetsh()
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// regraDoFirewallExiste: ler as regras nao exige administrador.
func regraDoFirewallExiste(exe string) bool {
	out, _ := netsh(argsMostrarRegras()...)
	return regraCobre(out, exe)
}

// criarRegrasDoFirewall exige administrador: apaga a regra antiga DESTE caminho (nunca duplica; a de outro caminho fica) e cria a de entrada UDP.
func criarRegrasDoFirewall(exe string) error {
	criar, err := argsCriarRegra(exe)
	if err != nil {
		return err
	}
	if apagar, err := argsRemoverRegras(exe); err == nil {
		_, _ = netsh(apagar...) // sem regra antiga o netsh devolve erro: ignorado
	}
	if out, err := netsh(criar...); err != nil {
		log.Printf("firewall: %v: %s", err, out)
		return err
	}
	return nil
}

// executarLiberacaoFirewall e o que roda com "--liberar-firewall" (ja elevado): cria as regras para ESTE executavel e sai. Codigo 0 = ok.
func executarLiberacaoFirewall() int {
	exe, err := os.Executable()
	if noPacote() || err != nil || criarRegrasDoFirewall(exe) != nil {
		return 1
	}
	return 0
}

// pedirLiberacaoFirewall relanca o proprio programa elevado (UAC, "runas") so para criar a regra e espera ate 90 s ela aparecer.
// Devolve falso se o dono recusou o UAC ou a regra nao surgiu.
func pedirLiberacaoFirewall(exe string) bool {
	if noPacote() || !relancarElevado(exe) {
		return false
	}
	for i := 0; i < 90; i++ {
		if regraDoFirewallExiste(exe) {
			return true
		}
		time.Sleep(time.Second)
	}
	return false
}

// relancarElevado abre o UAC; falso se o dono recusou ou falhou. Variavel so para os testes.
var relancarElevado = func(exe string) bool {
	verbo, _ := windows.UTF16PtrFromString("runas")
	arq, _ := windows.UTF16PtrFromString(exe)
	par, _ := windows.UTF16PtrFromString(flagLiberarFW)
	r, _, _ := pShellExecute.Call(0, uintptr(unsafe.Pointer(verbo)), uintptr(unsafe.Pointer(arq)), uintptr(unsafe.Pointer(par)), 0, 0)
	return r > 32
}

// perguntarLiberarFirewall explica e pergunta. Variavel so para os testes.
var perguntarLiberarFirewall = func() bool {
	t, _ := windows.UTF16PtrFromString("Para receber conexões direto, sem depender de servidor intermediário, o ReiPair Remoto precisa ser liberado no Firewall do Windows.\n\nO Windows vai pedir a sua confirmação uma única vez (administrador). A regra libera só a entrada UDP, só para este programa (sem entrada TCP e sem regra de saída).\n\nSe você não liberar, o programa continua funcionando e não pergunta de novo; dá para liberar depois no botão \"Liberar no firewall\".\n\nLiberar agora?")
	ti, _ := windows.UTF16PtrFromString("ReiPair Remoto: Firewall do Windows")
	r, err := windows.MessageBox(0, t, ti, windows.MB_YESNO|windows.MB_ICONQUESTION|windows.MB_SETFOREGROUND|windows.MB_TOPMOST)
	return err == nil && r == 6
}

func avisoFirewall(texto string) {
	t, _ := windows.UTF16PtrFromString(texto)
	ti, _ := windows.UTF16PtrFromString("ReiPair Remoto: Firewall do Windows")
	_, _ = windows.MessageBox(0, t, ti, windows.MB_OK|windows.MB_ICONINFORMATION|windows.MB_SETFOREGROUND|windows.MB_TOPMOST)
}

// verificarFirewallNaAbertura: primeira abertura sem regra para este caminho => explica e pede o UAC uma vez. Recusou: grava e nao insiste.
func verificarFirewallNaAbertura(pasta string) {
	if noPacote() {
		return
	}
	exe, err := os.Executable()
	if err != nil || regraDoFirewallExiste(exe) || jaPerguntouFirewall(pasta, exe) {
		return
	}
	_ = marcarPerguntouFirewall(pasta, exe) // grava antes: nunca insiste, mesmo se o programa fechar no meio
	if perguntarLiberarFirewall() && !pedirLiberacaoFirewall(exe) {
		log.Printf("firewall: regra nao criada (UAC recusado ou falhou)")
	}
}

// liberarFirewallPeloBotao refaz a liberacao quando o dono pede.
func liberarFirewallPeloBotao() {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	if pedirLiberacaoFirewall(exe) {
		avisoFirewall("Pronto: o ReiPair Remoto está liberado no Firewall do Windows.")
	} else {
		avisoFirewall("A liberação não foi feita. O programa continua funcionando; você pode tentar de novo no botão.")
	}
}

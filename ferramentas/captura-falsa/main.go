//go:build windows

// captura-falsa e um substituto de TESTE do agente.exe para o roteiro manual do
// acesso permanente (E5): nao captura nada. Registra em captura-falsa.txt, na
// pasta de dados, com que identidade, em qual sessao e em qual desktop o servico
// o lancou, e entao fica vivo ate ser encerrado (ou por 10 minutos). Serve para
// conferir o que a documentacao nao fecha (A CONFIRMAR): sessao do console,
// SYSTEM x usuario, Default x Winlogon, e que o Job derruba o processo.
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"

	"github.com/reipair/reipair-remoto/agente/permanente/lancador"
)

func main() {
	var sessao uint32
	_ = windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &sessao)
	quem := "?"
	if u, err := windows.GetCurrentProcessToken().GetTokenUser(); err == nil {
		if conta, dom, _, err := u.User.Sid.LookupAccount(""); err == nil {
			quem = dom + `\` + conta
		}
	}
	desktop, errDesk := lancador.NomeDoDesktopDeEntrada()
	if errDesk != nil {
		desktop = "erro: " + errDesk.Error()
	}
	base := os.Getenv("ProgramData")
	if base == "" {
		base = `C:\ProgramData`
	}
	pasta := filepath.Join(base, "ReiPair Remoto")
	_ = os.MkdirAll(pasta, 0o700)
	linha := fmt.Sprintf("%s | pid=%d | sessao=%d | usuario=%s | desktop_de_entrada=%s | args=%s\r\n",
		time.Now().Format(time.RFC3339), os.Getpid(), sessao, quem, desktop, strings.Join(os.Args[1:], " "))
	f, err := os.OpenFile(filepath.Join(pasta, "captura-falsa.txt"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err == nil {
		_, _ = f.WriteString(linha)
		_ = f.Close()
	}
	time.Sleep(10 * time.Minute)
	if f, err := os.OpenFile(filepath.Join(pasta, "captura-falsa.txt"), os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
		_, _ = f.WriteString("fim normal (10 min)\r\n")
		_ = f.Close()
	}
}

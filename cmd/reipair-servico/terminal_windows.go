//go:build windows

package main

import (
	"bufio"
	"fmt"
	"os"
	"strings"

	"golang.org/x/sys/windows"
)

// terminalConsole conversa com o dono no console. A senha e lida com o eco do
// console desligado (SetConsoleMode sem ENABLE_ECHO_INPUT) e nunca vai para
// argumento, variavel de ambiente ou log.
type terminalConsole struct {
	entrada *bufio.Reader
	h       windows.Handle
}

func novoTerminal() (*terminalConsole, func(), error) {
	// Se o stdin estiver redirecionado, o dono ainda digita a senha no CONSOLE:
	// abre CONIN$ direto. Sem console nao ha como pedir a senha (LerSenha recusa).
	if nome, err := windows.UTF16PtrFromString("CONIN$"); err == nil {
		if ch, err := windows.CreateFile(nome, windows.GENERIC_READ|windows.GENERIC_WRITE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE,
			nil, windows.OPEN_EXISTING, 0, 0); err == nil {
			f := os.NewFile(uintptr(ch), "CONIN$")
			return &terminalConsole{entrada: bufio.NewReader(f), h: ch}, func() { _ = f.Close() }, nil
		}
	}
	h, err := windows.GetStdHandle(windows.STD_INPUT_HANDLE)
	if err != nil {
		return nil, nil, err
	}
	return &terminalConsole{entrada: bufio.NewReader(os.Stdin), h: h}, func() {}, nil
}

func (t *terminalConsole) Escrever(s string) { fmt.Print(s) }

func (t *terminalConsole) LerLinha(pergunta string) (string, error) {
	fmt.Print(pergunta)
	l, err := t.entrada.ReadString('\n')
	return strings.TrimRight(l, "\r\n"), err
}

func (t *terminalConsole) LerSenha(pergunta string) (string, error) {
	fmt.Print(pergunta)
	var modo uint32
	if err := windows.GetConsoleMode(t.h, &modo); err != nil {
		return "", fmt.Errorf("a senha so pode ser digitada em um console (sem redirecionamento): %w", err)
	}
	if err := windows.SetConsoleMode(t.h, modo&^windows.ENABLE_ECHO_INPUT); err != nil {
		return "", err
	}
	defer func() {
		_ = windows.SetConsoleMode(t.h, modo)
		fmt.Println()
	}()
	l, err := t.entrada.ReadString('\n')
	return strings.TrimRight(l, "\r\n"), err
}

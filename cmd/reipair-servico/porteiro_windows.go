//go:build windows

package main

import (
	"fmt"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// conferirClientePorteiro confere quem conectou ao pipe do porteiro: tem de estar na sessao do console e ser o programa INSTALADO (o caminho do exe e o
// ReiPairRemoto.exe da pasta de instalacao). Aqui o servico e SYSTEM e consegue consultar o processo do usuario; se falhar, o erro real vai na mensagem.
func conferirClientePorteiro(programa string) func(pid, sessaoConsole uint32) error {
	return func(pid, sessaoConsole uint32) error {
		var s uint32
		if err := windows.ProcessIdToSessionId(pid, &s); err != nil {
			return fmt.Errorf("sessao do cliente %d: %w: recusado", pid, err)
		}
		if s != sessaoConsole {
			return fmt.Errorf("cliente %d na sessao %d, a do console e %d: recusado", pid, s, sessaoConsole)
		}
		h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
		if err != nil {
			return fmt.Errorf("abrir o cliente %d: %w: recusado", pid, err)
		}
		defer windows.CloseHandle(h)
		buf := make([]uint16, 1024)
		n := uint32(len(buf))
		if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &n); err != nil {
			return fmt.Errorf("caminho do cliente %d: %w: recusado", pid, err)
		}
		if exe := windows.UTF16ToString(buf[:n]); !strings.EqualFold(filepath.Clean(exe), filepath.Clean(programa)) {
			return fmt.Errorf("cliente %d nao e o programa instalado (%s): recusado", pid, exe)
		}
		return nil
	}
}

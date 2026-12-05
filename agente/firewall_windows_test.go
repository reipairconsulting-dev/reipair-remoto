//go:build windows

package main

import (
	"path/filepath"
	"strings"
	"testing"
)

// O netsh e chamado pelo caminho absoluto da pasta do sistema, nunca pelo nome (que o PATH ou a pasta atual poderiam trocar).
func TestNetshPorCaminhoAbsolutoDoSistema(t *testing.T) {
	p, err := caminhoDoNetsh()
	if err != nil || !filepath.IsAbs(p) || !strings.EqualFold(filepath.Base(p), "netsh.exe") {
		t.Fatalf("caminho do netsh: %q %v", p, err)
	}
	if !strings.Contains(strings.ToLower(p), `\system32\`) {
		t.Fatalf("netsh deve vir da pasta do sistema: %s", p)
	}
}

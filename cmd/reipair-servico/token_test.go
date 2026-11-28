package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func escreverToken(t *testing.T, conteudo string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "convite.tmp")
	if err := os.WriteFile(p, []byte(conteudo), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLerTokenArquivoLeEApaga(t *testing.T) {
	bom := strings.Repeat("ab12", 8)
	for _, c := range []string{bom, bom + "\n", bom + "\r\nsobra", "  " + bom + "  \r\n"} {
		p := escreverToken(t, c)
		got, err := lerTokenArquivo(p)
		if err != nil || got != bom {
			t.Errorf("%q -> %q %v", c, got, err)
		}
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("o arquivo do token deveria ter sido apagado (%q)", c)
		}
	}
}

func TestLerTokenArquivoInvalidoTambemApaga(t *testing.T) {
	for _, c := range []string{"", "\n", "a b", "tok\"en", "a&b", "a|b", "a%b", strings.Repeat("a", tokenMax+1)} {
		p := escreverToken(t, c)
		if _, err := lerTokenArquivo(p); !errors.Is(err, errTokenInvalido) {
			t.Errorf("%q deveria ser invalido: %v", c, err)
		}
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("token invalido tambem deve ser apagado (%q)", c)
		}
	}
}

func TestLerTokenArquivoRecusas(t *testing.T) {
	if _, err := lerTokenArquivo("relativo.tmp"); err == nil {
		t.Error("caminho relativo deve ser recusado")
	}
	if _, err := lerTokenArquivo(filepath.Join(t.TempDir(), "nao-existe.tmp")); err == nil {
		t.Error("arquivo inexistente deve falhar")
	}
	d := t.TempDir()
	if _, err := lerTokenArquivo(d); err == nil {
		t.Error("diretorio deve ser recusado")
	}
	alvo := escreverToken(t, strings.Repeat("ab12", 8))
	link := filepath.Join(t.TempDir(), "link.tmp")
	if err := os.Symlink(alvo, link); err != nil {
		t.Skip("sem permissao para criar link simbolico neste ambiente: " + err.Error())
	}
	if _, err := lerTokenArquivo(link); err == nil {
		t.Error("link simbolico deve ser recusado")
	}
	if _, err := os.Stat(alvo); err != nil {
		t.Error("o alvo do link nao pode ser lido nem apagado")
	}
}

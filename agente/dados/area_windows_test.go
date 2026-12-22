package dados

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Nao mexe na area de transferencia de quem roda o teste: so confere a marca de internet e a pasta.
func TestMarcaDeInternetEPastaDownloads(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a.txt")
	if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := MarcarInternet(p); err != nil {
		t.Skipf("disco sem fluxos alternativos: %v", err)
	}
	if b, _ := os.ReadFile(p + ":Zone.Identifier"); !strings.Contains(string(b), "ZoneId=3") {
		t.Fatal("sem a marca")
	}
	if b, _ := os.ReadFile(p); string(b) != "x" {
		t.Fatal("a marca mudou o conteudo")
	}
	if d, err := PastaDownloads(); err != nil || !filepath.IsAbs(d) {
		t.Fatalf("pasta: %q %v", d, err)
	}
}

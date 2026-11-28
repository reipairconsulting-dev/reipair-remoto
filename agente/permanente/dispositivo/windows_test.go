//go:build windows

package dispositivo

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestDPAPIIdaEVolta(t *testing.T) {
	var c CofreDPAPI
	claro := []byte("semente-de-teste-32-bytes-123456")
	p, err := c.Proteger(claro)
	if err != nil {
		t.Fatalf("CryptProtectData: %v", err)
	}
	if bytes.Contains(p, claro) {
		t.Fatal("o blob protegido contem o texto em claro")
	}
	d, err := c.Desproteger(p)
	if err != nil || !bytes.Equal(d, claro) {
		t.Fatalf("CryptUnprotectData: %v", err)
	}
	p[len(p)-1] ^= 0xFF // a DPAPI tem MAC: adulterar tem que falhar
	if _, err := c.Desproteger(p); err == nil {
		t.Fatal("blob adulterado deveria falhar")
	}
	if _, err := c.Proteger(nil); err == nil {
		t.Fatal("proteger vazio deveria falhar")
	}
}

func TestACLRestritaAplicadaELida(t *testing.T) {
	f := filepath.Join(t.TempDir(), "chave.bin")
	if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := RestringirACL(f); err != nil {
		t.Fatalf("aplicar ACL: %v", err)
	}
	s, err := LerSDDL(f)
	if err != nil {
		t.Fatal(err)
	}
	// SY e BA com controle total e DACL protegida (sem heranca): so 2 ACEs.
	if !strings.Contains(s, "D:P") || strings.Count(s, "(A;") != 2 ||
		!strings.Contains(s, ";;;SY)") || !strings.Contains(s, ";;;BA)") {
		t.Fatalf("DACL inesperada: %s", s)
	}
}

func TestRepositorioComDPAPIEACL(t *testing.T) {
	// Em producao o instalador roda elevado (BA ativo). No teste o token pode
	// nao ser elevado, entao inclui o usuario atual para o rename funcionar.
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	sddl := SDDLRestrito + "(A;;FA;;;" + u.User.Sid.String() + ")"
	r := &Repositorio{Caminho: filepath.Join(t.TempDir(), "chave.bin"), Cofre: CofreDPAPI{},
		Restringir: func(p string) error { return RestringirComSDDL(p, sddl) }}
	c, criou, err := r.CriarSeAusente()
	if err != nil || !criou {
		t.Fatalf("criar com DPAPI+ACL: %v", err)
	}
	c2, err := r.Carregar()
	if err != nil || c2.PublicaTexto() != c.PublicaTexto() {
		t.Fatalf("recarregar a chave protegida pela DPAPI: %v", err)
	}
	if s, err := LerSDDL(r.Caminho); err != nil || strings.Count(s, "(A;") != 3 {
		t.Fatalf("ACL nao aplicada: %v %s", err, s)
	}
}

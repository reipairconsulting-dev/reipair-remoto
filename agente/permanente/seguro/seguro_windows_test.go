//go:build windows

package seguro

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestPastaDeDadosViaKnownFolder(t *testing.T) {
	p, err := PastaDeDados()
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(p) != "ReiPair Remoto" || !filepath.IsAbs(p) {
		t.Fatalf("pasta inesperada: %s", p)
	}
	t.Logf("pasta de dados: %s", p)
}

// O Windows do sistema e o modelo do que "confiavel" quer dizer.
func TestExecutavelDoSistemaEConfiavel(t *testing.T) {
	win := os.Getenv("SystemRoot")
	if err := VerificarExecutavel(win+`\System32\notepad.exe`, win+`\System32`); err != nil {
		t.Fatalf("notepad.exe do sistema deveria passar: %v", err)
	}
}

// A pasta temporaria do usuario tem como dono o usuario: tem que ser recusada.
func TestPastaDoUsuarioERecusada(t *testing.T) {
	dir := t.TempDir()
	if err := VerificarPasta(dir); !errors.Is(err, ErrDono) && !errors.Is(err, ErrACL) {
		t.Fatalf("pasta do usuario deveria ser recusada por dono/ACL: %v", err)
	}
	exe := filepath.Join(dir, "agente.exe")
	_ = os.WriteFile(exe, []byte("MZ"), 0o600)
	if err := VerificarExecutavel(exe, dir); err == nil {
		t.Fatal("exe numa pasta do usuario nao pode ser aceito")
	}
	if err := VerificarExecutavel(filepath.Join(dir, "agente"), dir); err == nil {
		t.Fatal("exe sem extensao deve ser recusado")
	}
}

func TestJuncaoERecusada(t *testing.T) {
	base := t.TempDir()
	alvo := filepath.Join(base, "alvo")
	_ = os.Mkdir(alvo, 0o700)
	juncao := filepath.Join(base, "juncao")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", juncao, alvo).CombinedOutput(); err != nil {
		t.Skipf("nao consegui criar juncao: %v %s", err, out)
	}
	if err := VerificarPasta(juncao); !errors.Is(err, ErrReparse) {
		t.Fatalf("juncao deveria dar ErrReparse: %v", err)
	}
}

func TestArquivosLerGravarRemover(t *testing.T) {
	a := Arquivos{} // nao estrito: o teste nao roda elevado
	dir := t.TempDir()
	f := filepath.Join(dir, "x.bin")
	if err := a.Gravar(f, []byte("um")); err != nil {
		t.Fatal(err)
	}
	if err := a.Gravar(f, []byte("dois")); err != nil {
		t.Fatalf("regravar: %v", err)
	}
	b, err := a.Ler(f)
	if err != nil || string(b) != "dois" {
		t.Fatalf("ler: %q %v", b, err)
	}
	if _, err := os.Stat(f + ".tmp"); err == nil {
		t.Fatal("sobrou .tmp")
	}
	if _, err := a.Ler(filepath.Join(dir, "nao-existe")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("ausente deveria ser ErrNotExist: %v", err)
	}
	if err := a.Remover(f); err != nil {
		t.Fatal(err)
	}
	if err := a.Remover(f); err != nil {
		t.Fatalf("remover de novo: %v", err)
	}
}

func TestLerRecusaSymlinkEHardlink(t *testing.T) {
	a := Arquivos{}
	dir := t.TempDir()
	real := filepath.Join(dir, "real.txt")
	_ = os.WriteFile(real, []byte("x"), 0o600)
	hard := filepath.Join(dir, "hard.txt")
	if err := os.Link(real, hard); err != nil {
		t.Skipf("hardlink indisponivel: %v", err)
	}
	if _, err := a.Ler(real); !errors.Is(err, ErrHardlink) {
		t.Fatalf("arquivo com 2 links deveria ser recusado: %v", err)
	}
	sym := filepath.Join(dir, "sym.txt")
	if err := os.Symlink(hard, sym); err != nil {
		t.Skipf("symlink exige privilegio: %v", err)
	}
	if _, err := a.Ler(sym); !errors.Is(err, ErrReparse) {
		t.Fatalf("symlink deveria dar ErrReparse: %v", err)
	}
}

func TestGravarNaoSegueSymlinkDeTmp(t *testing.T) {
	// Se alguem plantar um link no nome do .tmp, ele e apagado e o alvo nao e tocado.
	a := Arquivos{}
	dir := t.TempDir()
	alvo := filepath.Join(dir, "alvo.txt")
	_ = os.WriteFile(alvo, []byte("original"), 0o600)
	dest := filepath.Join(dir, "d.bin")
	if err := os.Symlink(alvo, dest+".tmp"); err != nil {
		t.Skipf("symlink exige privilegio: %v", err)
	}
	if err := a.Gravar(dest, []byte("novo")); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(alvo); string(b) != "original" {
		t.Fatalf("o alvo do link foi sobrescrito: %q", b)
	}
}

func TestGarantirPastaExigeElevacaoOuCria(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "ReiPair Remoto")
	err := GarantirPasta(dir)
	if !Elevado() {
		if !errors.Is(err, ErrNaoElevado) {
			t.Fatalf("sem elevacao deveria dar ErrNaoElevado: %v", err)
		}
		return
	}
	if err != nil {
		t.Fatalf("elevado: %v", err)
	}
	if err := VerificarPasta(dir); err != nil {
		t.Fatal(err)
	}
}

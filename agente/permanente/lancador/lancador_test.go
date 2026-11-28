package lancador

import (
	"errors"
	"path/filepath"
	"testing"
)

var permitidos = map[string]bool{"-sessao-permanente": true, "-ticket": true, "-tela-preta": true}

func TestValidarPedido(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "ReiPair Remoto")
	exe := filepath.Join(dir, "agente.exe")
	ok := Pedido{Exe: exe, Args: []string{"-sessao-permanente", "-ticket=abc.def"}, Modo: ModoSistema, Desktop: DesktopLogin}
	if err := ValidarPedido(ok, dir, permitidos); err != nil {
		t.Fatalf("pedido valido recusado: %v", err)
	}
	casos := []struct {
		nome string
		p    Pedido
		erro error
	}{
		{"exe fora da pasta", Pedido{Exe: filepath.Join(filepath.Dir(dir), "agente.exe")}, ErrExeForaDaPasta},
		{"exe em subpasta", Pedido{Exe: filepath.Join(dir, "sub", "agente.exe")}, ErrExeForaDaPasta},
		{"escape com ..", Pedido{Exe: filepath.Join(dir, "..", "x.exe")}, ErrExeForaDaPasta},
		{"relativo", Pedido{Exe: "agente.exe"}, ErrExeForaDaPasta},
		{"nao exe", Pedido{Exe: filepath.Join(dir, "x.bat")}, ErrExeForaDaPasta},
		{"sem extensao (B14)", Pedido{Exe: filepath.Join(dir, "agente")}, ErrExeForaDaPasta},
		{"argumento desconhecido", Pedido{Exe: exe, Args: []string{"-entrada-livre"}}, ErrArgumento},
		{"argumento com quebra de linha", Pedido{Exe: exe, Args: []string{"-ticket=a\nb"}}, ErrArgumento},
	}
	for _, c := range casos {
		if err := ValidarPedido(c.p, dir, permitidos); !errors.Is(err, c.erro) {
			t.Errorf("%s: esperava %v, veio %v", c.nome, c.erro, err)
		}
	}
	if err := ValidarPedido(Pedido{Exe: exe, Desktop: `winsta0\outro`}, dir, permitidos); err == nil {
		t.Error("desktop fora da lista deveria ser recusado")
	}
	if err := ValidarPedido(ok, "relativo", permitidos); err == nil {
		t.Error("pasta de instalacao relativa deveria ser recusada")
	}
}

func TestModoString(t *testing.T) {
	if ModoUsuario.String() != "usuario" || ModoSistema.String() != "sistema" {
		t.Fatal("nomes dos modos")
	}
}

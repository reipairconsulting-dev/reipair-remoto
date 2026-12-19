package ajudante

import "testing"

func TestPermitidoAoBackendListaFechada(t *testing.T) {
	casos := []struct {
		nome string
		want bool
	}{
		{"Default", true},
		{"default", true},
		{"DEFAULT", true},
		{"Winlogon", true},
		{"WINLOGON", true},
		{"winlogon", true},
		{"Screen-saver", true},
		{"SCREEN-SAVER", true},
		{"screen-saver", true},
		{"", false},
		{"Disconnect", false},
		{"Sbox", false},
		{"defaultx", false},
		{" default", false},
		{"default\x00", false},
		{"Winlogon2", false},
		{"screensaver", false},
		{`winsta0\default`, false},
	}
	for _, c := range casos {
		if got := PermitidoAoBackend(c.nome); got != c.want {
			t.Errorf("PermitidoAoBackend(%q) = %v, queria %v", c.nome, got, c.want)
		}
	}
	// A regra do ajudante antigo continua mais estreita: Default nao e dele.
	if PermitidoAoAjudante("Default") {
		t.Error("o ajudante antigo nao pode ganhar o Default")
	}
}

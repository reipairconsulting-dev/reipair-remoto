package ajudante

import "testing"

func TestInjecaoPermitidaTabela(t *testing.T) {
	const con = 1
	alta := Janela{Valida: true, Integ: IntegAlta, Sessao: con}
	casos := []struct {
		nome string
		desk string
		j    Janela
		sess uint32
		want bool
	}{
		{"winlogon sem janela", "Winlogon", Janela{}, con, true},
		{"protetor", "Screen-saver", Janela{}, con, true},
		{"default alta mesma sessao", "Default", alta, con, true},
		{"default minuscula", "default", alta, con, true},
		{"default sistema na sessao do console", "Default", Janela{Valida: true, Integ: IntegSistema, Sessao: con}, con, true},
		{"default media", "Default", Janela{Valida: true, Integ: IntegMedia, Sessao: con}, con, false},
		{"default baixa", "Default", Janela{Valida: true, Integ: IntegBaixa, Sessao: con}, con, false},
		{"default desconhecida", "Default", Janela{Valida: true, Integ: IntegDesconhecida, Sessao: con}, con, false},
		{"default invalida", "Default", Janela{Integ: IntegAlta, Sessao: con}, con, false},
		{"default outra sessao", "Default", Janela{Valida: true, Integ: IntegAlta, Sessao: 2}, con, false},
		{"default SYSTEM sessao 0", "Default", Janela{Valida: true, Integ: IntegSistema, Sessao: 0}, con, false},
		{"console 0 nunca", "Default", Janela{Valida: true, Integ: IntegAlta, Sessao: 0}, 0, false},
		{"area desconhecida mesmo elevada", "Teste", alta, con, false},
		{"nome vazio", "", alta, con, false},
	}
	for _, c := range casos {
		if got := InjecaoPermitida(c.desk, c.j, c.sess); got != c.want {
			t.Errorf("%s: %v, esperado %v", c.nome, got, c.want)
		}
	}
}

func TestJanelaMaisAltaQueOPrograma(t *testing.T) {
	v := func(i Integridade) Janela { return Janela{Valida: true, Integ: i} }
	casos := []struct {
		j     Janela
		minha Integridade
		want  bool
	}{
		{v(IntegAlta), IntegMedia, true},
		{v(IntegSistema), IntegMedia, true},
		{v(IntegMedia), IntegMedia, false},
		{v(IntegBaixa), IntegMedia, false},
		{v(IntegAlta), IntegAlta, false},
		{v(IntegAlta), IntegDesconhecida, true}, // desconhecida conta como media
		{v(IntegMedia), IntegDesconhecida, false},
		{Janela{Integ: IntegAlta}, IntegMedia, false}, // sem janela
	}
	for i, c := range casos {
		if got := JanelaMaisAltaQueOPrograma(c.j, c.minha); got != c.want {
			t.Errorf("caso %d: %v", i, got)
		}
	}
}

func TestIntegridadeDoRID(t *testing.T) {
	for rid, want := range map[uint32]Integridade{0: IntegBaixa, 0x1000: IntegBaixa, 0x2000: IntegMedia, 0x2100: IntegMedia, 0x3000: IntegAlta, 0x4000: IntegSistema} {
		if got := IntegridadeDoRID(rid); got != want {
			t.Errorf("%#x: %v", rid, got)
		}
	}
}

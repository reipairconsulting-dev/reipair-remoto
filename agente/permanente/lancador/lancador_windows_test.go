//go:build windows

package lancador

import "testing"

func TestSessaoAtivaNaoQuebra(t *testing.T) {
	id, ok := Windows{}.SessaoAtiva()
	t.Logf("sessao do console: %d (ha sessao: %v)", id, ok)
	if ok && id == 0xFFFFFFFF {
		t.Fatal("ok=true com id invalido")
	}
}

func TestIniciarForaDoServicoFalhaLimpo(t *testing.T) {
	// Fora do servico (sem SE_TCB) nao pode lancar nada: tem que dar erro, sem panico.
	// Nao lanca processo algum: o pedido aponta para um exe que nem existe.
	p, err := Windows{}.Iniciar(Pedido{Exe: `C:\nao-existe\agente.exe`, Modo: ModoSistema})
	if err == nil {
		p.Fechar()
		t.Fatal("deveria falhar fora do servico")
	}
	t.Logf("erro esperado: %v", err)
}

func TestDesktopDeEntrada(t *testing.T) {
	nome, err := NomeDoDesktopDeEntrada()
	if err != nil {
		t.Skipf("sem acesso ao desktop de entrada neste ambiente: %v", err)
	}
	if nome == "" {
		t.Fatal("nome do desktop vazio")
	}
	t.Logf("desktop de entrada: %s", nome)
}

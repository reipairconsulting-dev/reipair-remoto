//go:build windows

package main

import (
	"errors"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/reipair/reipair-remoto/agente/permanente/canal"
)

const exeInstaladoTeste = `C:\Program Files\ReiPair Remoto\ReiPairRemoto.exe`

// consultasBoas devolve consultas de um servidor legitimo: SYSTEM, mesma sessao, exe legivel e igual ao meu. Cada teste estraga so o que quer provar.
func consultasBoas() consultasServidorAjudante {
	return consultasServidorAjudante{
		sessaoDoServidor: func(windows.Handle) (uint32, error) { return 1, nil },
		minhaSessao:      func() (uint32, error) { return 1, nil },
		pidDoServidor:    func(windows.Handle) (uint32, error) { return 5844, nil },
		exeDoProcesso:    func(uint32) (string, error) { return exeInstaladoTeste, nil },
		meuExe:           func() (string, error) { return exeInstaladoTeste, nil },
		donoDoPipe:       func(windows.Handle) (string, error) { return sidSystemTexto, nil },
		sidDoProcesso:    func(uint32) (string, bool) { return sidSystemTexto, true },
	}
}

func TestConferirServidorAjudante(t *testing.T) {
	negado := func(uint32) (string, error) { return "", windows.ERROR_ACCESS_DENIED }
	casos := []struct {
		nome         string
		exigirSystem bool
		ajusta       func(q *consultasServidorAjudante)
		erro         string // vazio = aceita; senao, trecho esperado na mensagem
	}{
		{"servidor legitimo", true, func(*consultasServidorAjudante) {}, ""},
		// o caso real: o usuario comum nao consegue abrir o processo SYSTEM (acesso negado), mas o dono do pipe e SYSTEM
		{"acesso negado ao exe e dono SYSTEM", true, func(q *consultasServidorAjudante) {
			q.exeDoProcesso = negado
			q.sidDoProcesso = func(uint32) (string, bool) { return "", false }
		}, ""},
		{"acesso negado ao exe e exigirSystem=false", false, func(q *consultasServidorAjudante) { q.exeDoProcesso = negado }, "caminho do servidor"}, // o texto do erro do Windows depende do idioma (CI em ingles); o errors.Is abaixo confere o codigo
		{"acesso negado ao exe mas dono do pipe nao e SYSTEM", true, func(q *consultasServidorAjudante) {
			q.exeDoProcesso = negado
			q.donoDoPipe = func(windows.Handle) (string, error) { return "S-1-5-21-1-2-3-1001", nil }
		}, "dono do pipe nao e SYSTEM"},
		{"sessao do servidor diferente (lida do pipe)", true, func(q *consultasServidorAjudante) {
			q.sessaoDoServidor = func(windows.Handle) (uint32, error) { return 0, nil }
		}, "sessao 0"},
		{"falha ao ler a sessao do servidor mostra o erro real", true, func(q *consultasServidorAjudante) {
			q.sessaoDoServidor = func(windows.Handle) (uint32, error) { return 0, windows.ERROR_INVALID_HANDLE }
		}, "GetNamedPipeServerSessionId"},
		{"dono do pipe nao e SYSTEM", true, func(q *consultasServidorAjudante) {
			q.donoDoPipe = func(windows.Handle) (string, error) { return "S-1-5-21-1-2-3-1001", nil }
		}, "dono do pipe nao e SYSTEM"},
		{"dono do pipe ilegivel", true, func(q *consultasServidorAjudante) {
			q.donoDoPipe = func(windows.Handle) (string, error) { return "", windows.ERROR_ACCESS_DENIED }
		}, "ler o dono do pipe"},
		{"exe legivel mas outro programa", true, func(q *consultasServidorAjudante) {
			q.exeDoProcesso = func(uint32) (string, error) { return `C:\Users\x\impostor.exe`, nil }
		}, "nao e o programa instalado"},
		{"exe com falha que nao e acesso negado", true, func(q *consultasServidorAjudante) {
			q.exeDoProcesso = func(uint32) (string, error) { return "", windows.ERROR_INVALID_PARAMETER }
		}, "caminho do servidor"},
		{"token legivel e nao e SYSTEM", true, func(q *consultasServidorAjudante) {
			q.sidDoProcesso = func(uint32) (string, bool) { return "S-1-5-21-1-2-3-1001", true }
		}, "nao roda como SYSTEM"},
		{"sem exigirSystem nao olha o dono", false, func(q *consultasServidorAjudante) {
			q.donoDoPipe = func(windows.Handle) (string, error) { return "S-1-5-21-1-2-3-1001", nil }
		}, ""},
	}
	for _, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			q := consultasBoas()
			c.ajusta(&q)
			err := conferirServidorAjudanteCom(0, c.exigirSystem, q)
			if c.erro == "" {
				if err != nil {
					t.Fatalf("deveria aceitar: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatal("deveria recusar")
			}
			if !strings.Contains(err.Error(), c.erro) {
				t.Fatalf("erro %q sem %q", err, c.erro)
			}
		})
	}
	// o erro real do Windows fica encadeado (nao e escondido atras de "outra sessao")
	q := consultasBoas()
	q.exeDoProcesso = negado
	err := conferirServidorAjudanteCom(0, false, q)
	if !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		t.Fatalf("o erro real deveria estar encadeado: %v", err)
	}
}

// GetNamedPipeServerSessionId num pipe real: o servidor e este processo, entao a sessao e a minha.
func TestSessaoDoServidorLidaDoPipeReal(t *testing.T) {
	nome := "reipair-teste-sessao-" + time.Now().Format("150405.000000")
	p, err := canal.NovoPipeReutilizavel(nome, sidDoTeste(t))
	if err != nil {
		t.Fatal(err)
	}
	defer p.Fechar()
	pn, _ := windows.UTF16PtrFromString(`\\.\pipe\` + nome)
	h, err := windows.CreateFile(pn, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, windows.SECURITY_SQOS_PRESENT|windows.SECURITY_IDENTIFICATION, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h)
	minha, err := sessaoDoProcesso(windows.GetCurrentProcessId())
	if err != nil {
		t.Fatal(err)
	}
	if s, err := getNamedPipeServerSessionID(h); err != nil || s != minha {
		t.Fatalf("sessao %d err %v, esperado %d", s, err, minha)
	}
}

//go:build windows

package main

import (
	"errors"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

const (
	dirInstaladoTeste = `C:\Program Files\ReiPair Remoto`
	exeServicoTeste   = dirInstaladoTeste + `\reipair-servico.exe`
)

// consultasServico devolve consultas de um porteiro legitimo: SYSTEM, sessao 0, reipair-servico.exe na pasta do meu executavel.
func consultasServico() consultasServidorAjudante {
	return consultasServidorAjudante{
		sessaoDoServidor: func(windows.Handle) (uint32, error) { return 0, nil },
		minhaSessao:      func() (uint32, error) { return 1, nil },
		pidDoServidor:    func(windows.Handle) (uint32, error) { return 812, nil },
		exeDoProcesso:    func(uint32) (string, error) { return exeServicoTeste, nil },
		meuExe:           func() (string, error) { return exeInstaladoTeste, nil },
		donoDoPipe:       func(windows.Handle) (string, error) { return sidSystemTexto, nil },
		sidDoProcesso:    func(uint32) (string, bool) { return sidSystemTexto, true },
	}
}

func TestConferirServidorServico(t *testing.T) {
	negado := func(uint32) (string, error) { return "", windows.ERROR_ACCESS_DENIED }
	casos := []struct {
		nome   string
		ajusta func(q *consultasServidorAjudante)
		erro   string
	}{
		{"porteiro legitimo", func(*consultasServidorAjudante) {}, ""},
		{"usuario comum nao abre o processo SYSTEM mas o dono do pipe e SYSTEM", func(q *consultasServidorAjudante) {
			q.exeDoProcesso = negado
			q.sidDoProcesso = func(uint32) (string, bool) { return "", false }
		}, ""},
		{"acesso negado e dono do pipe nao e SYSTEM", func(q *consultasServidorAjudante) {
			q.exeDoProcesso = negado
			q.donoDoPipe = func(windows.Handle) (string, error) { return "S-1-5-21-1-2-3-1001", nil }
		}, "dono do pipe nao e SYSTEM"},
		{"servidor fora da sessao 0 (um processo de usuario)", func(q *consultasServidorAjudante) {
			q.sessaoDoServidor = func(windows.Handle) (uint32, error) { return 1, nil }
		}, "roda na sessao 0"},
		{"sessao ilegivel mostra o erro real", func(q *consultasServidorAjudante) {
			q.sessaoDoServidor = func(windows.Handle) (uint32, error) { return 0, windows.ERROR_INVALID_HANDLE }
		}, "GetNamedPipeServerSessionId"},
		{"exe do servidor e o programa e nao o servico", func(q *consultasServidorAjudante) {
			q.exeDoProcesso = func(uint32) (string, error) { return exeInstaladoTeste, nil }
		}, "nao e o servico instalado"},
		{"servico de outra pasta", func(q *consultasServidorAjudante) {
			q.exeDoProcesso = func(uint32) (string, error) { return `C:\Users\x\reipair-servico.exe`, nil }
		}, "nao e o servico instalado"},
		{"maiusculas no caminho nao importam", func(q *consultasServidorAjudante) {
			q.exeDoProcesso = func(uint32) (string, error) { return strings.ToUpper(exeServicoTeste), nil }
		}, ""},
		{"falha ao ler o exe que nao e acesso negado", func(q *consultasServidorAjudante) {
			q.exeDoProcesso = func(uint32) (string, error) { return "", windows.ERROR_INVALID_PARAMETER }
		}, "caminho do servidor"},
		{"dono ilegivel", func(q *consultasServidorAjudante) {
			q.donoDoPipe = func(windows.Handle) (string, error) { return "", windows.ERROR_ACCESS_DENIED }
		}, "ler o dono do pipe"},
		{"token legivel e nao e SYSTEM", func(q *consultasServidorAjudante) {
			q.sidDoProcesso = func(uint32) (string, bool) { return "S-1-5-21-1-2-3-1001", true }
		}, "nao roda como SYSTEM"},
		{"pid ilegivel", func(q *consultasServidorAjudante) {
			q.pidDoServidor = func(windows.Handle) (uint32, error) { return 0, windows.ERROR_INVALID_HANDLE }
		}, "GetNamedPipeServerProcessId"},
	}
	for _, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			q := consultasServico()
			c.ajusta(&q)
			err := conferirServidorServicoCom(0, q)
			if c.erro == "" {
				if err != nil {
					t.Fatalf("deveria aceitar: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), c.erro) {
				t.Fatalf("erro %v, queria algo com %q", err, c.erro)
			}
		})
	}
}

func TestConferirServidorBackendExigeOPidQueOPorteiroInformou(t *testing.T) {
	q := consultasBoas() // backend legitimo: SYSTEM, mesma sessao, mesmo executavel, pid 5844
	if err := conferirServidorBackendCom(0, 5844, q); err != nil {
		t.Fatalf("pid certo: %v", err)
	}
	if err := conferirServidorBackendCom(0, 5845, q); err == nil || !strings.Contains(err.Error(), "porteiro informou") {
		t.Fatalf("pid errado: %v", err)
	}
	// Mesmo com o pid certo, valem todas as conferencias do ajudante (sessao, exe e dono SYSTEM).
	q.donoDoPipe = func(windows.Handle) (string, error) { return "S-1-5-21-1-2-3-1001", nil }
	if err := conferirServidorBackendCom(0, 5844, q); err == nil || !strings.Contains(err.Error(), "dono do pipe nao e SYSTEM") {
		t.Fatalf("dono: %v", err)
	}
	q = consultasBoas()
	q.sessaoDoServidor = func(windows.Handle) (uint32, error) { return 0, nil }
	if err := conferirServidorBackendCom(0, 5844, q); err == nil {
		t.Fatal("backend em outra sessao")
	}
}

func TestNomeDoCanalDoBackendSoAceitaOFormatoSorteado(t *testing.T) {
	for nome, want := range map[string]bool{
		"reipair-remoto-0123456789abcdef0123456789abcdef":  true,
		"reipair-remoto-0123456789ABCDEF0123456789abcdef":  false,
		"reipair-remoto-0123":                              false,
		`..\reipair-remoto-0123456789abcdef0123456789abcd`: false,
		"reipair-remoto-ajudante":                          false,
		"":                                                 false,
	} {
		if got := nomeCanalBackendValido(nome); got != want {
			t.Errorf("%q: %v", nome, got)
		}
	}
	if _, err := abrirCanalControleBackend("nome-invalido"); err == nil {
		t.Error("abriu um pipe de nome invalido")
	}
	if _, err := abrirCanalDoBackend("nome-invalido", 1); err == nil {
		t.Error("abriu um pipe de nome invalido")
	}
}

func TestPorteiroAusenteDaErroRapido(t *testing.T) {
	t0 := time.Now()
	if rw, err := abrirPipeConferido("reipair-teste-nao-existe-"+time.Now().Format("150405.000000"), 2, 10*time.Millisecond, func(windows.Handle) error { return nil }); err == nil {
		rw.Close()
		t.Fatal("pipe inexistente nao pode abrir")
	}
	if time.Since(t0) > 2*time.Second {
		t.Fatal("demorou demais")
	}
	_ = errors.New
}

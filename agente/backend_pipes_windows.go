//go:build windows

package main

import (
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

// Pipes do backend (0.7). Todos sao abertos pelo CLIENTE com SECURITY_IDENTIFICATION e o servidor e conferido ANTES do primeiro byte:
//
//	programa -> porteiro  (nomePipePorteiro):   dono SYSTEM, sessao 0, exe reipair-servico.exe da pasta instalada
//	backend  -> porteiro  (pipe de controle):   a mesma conferencia
//	programa -> backend   (pipe do programa):   o PID tem de ser o que o porteiro informou, dono SYSTEM, mesma sessao, mesmo executavel

var reNomeCanalBackend = regexp.MustCompile(`^reipair-remoto-[0-9a-f]{32}$`)

func nomeCanalBackendValido(n string) bool { return reNomeCanalBackend.MatchString(n) }

// conferirServidorServico confere quem esta do outro lado do pipe do porteiro (o servico).
func conferirServidorServico(h windows.Handle) error {
	return conferirServidorServicoCom(h, consultasReaisServidorAjudante())
}

// conferirServidorServicoCom: o servidor tem de estar na sessao 0 (servico), ser o reipair-servico.exe da MESMA pasta do meu executavel, ser dono do pipe
// como SYSTEM e, se o token do processo puder ser lido, ser SYSTEM. Como em conferirServidorAjudanteCom, um usuario comum nao consegue abrir o processo
// SYSTEM (acesso negado): isso nao recusa, porque o DONO do pipe ser SYSTEM e a prova que um processo comum nao consegue forjar ("O:SY").
func conferirServidorServicoCom(h windows.Handle, q consultasServidorAjudante) error {
	pid, err := q.pidDoServidor(h)
	if err != nil {
		return fmt.Errorf("GetNamedPipeServerProcessId: %w", err)
	}
	sessaoServidor, err := q.sessaoDoServidor(h)
	if err != nil {
		return fmt.Errorf("GetNamedPipeServerSessionId (servidor %d): %w", pid, err)
	}
	if sessaoServidor != 0 {
		return fmt.Errorf("servidor %d na sessao %d: o servico roda na sessao 0", pid, sessaoServidor)
	}
	meuExe, err := q.meuExe()
	if err != nil {
		return fmt.Errorf("os.Executable: %w", err)
	}
	esperado := filepath.Join(filepath.Dir(meuExe), exeServicoNome)
	exe, err := q.exeDoProcesso(pid)
	switch {
	case err == nil:
		if !strings.EqualFold(filepath.Clean(exe), filepath.Clean(esperado)) {
			return fmt.Errorf("servidor %d nao e o servico instalado (%s)", pid, exe)
		}
	case errors.Is(err, windows.ERROR_ACCESS_DENIED):
		// coerente com SYSTEM: segue para a prova do dono do pipe.
	default:
		return fmt.Errorf("caminho do servidor %d: %w", pid, err)
	}
	dono, err := q.donoDoPipe(h)
	if err != nil {
		return fmt.Errorf("ler o dono do pipe: %w", err)
	}
	if dono != sidSystemTexto {
		return fmt.Errorf("o dono do pipe nao e SYSTEM (%s)", dono)
	}
	if sid, lido := q.sidDoProcesso(pid); lido && sid != sidSystemTexto {
		return errors.New("o processo servidor nao roda como SYSTEM")
	}
	return nil
}

// conferirServidorBackendCom: o programa so fala com o backend que o PORTEIRO lancou: o PID do dono do pipe tem de ser o informado, e vale a conferencia
// completa do ajudante (mesma sessao, mesmo executavel instalado, dono SYSTEM).
func conferirServidorBackendCom(h windows.Handle, pidEsperado uint32, q consultasServidorAjudante) error {
	pid, err := q.pidDoServidor(h)
	if err != nil {
		return fmt.Errorf("GetNamedPipeServerProcessId: %w", err)
	}
	if pid != pidEsperado {
		return fmt.Errorf("o pipe e do PID %d, o porteiro informou o %d", pid, pidEsperado)
	}
	return conferirServidorAjudanteCom(h, true, q)
}

// abrirCanalPorteiro e o lado do PROGRAMA: abre o pipe do porteiro (servico). Sem servico (copia portatil) o erro e rapido: 5 tentativas de 200 ms.
func abrirCanalPorteiro() (io.ReadWriteCloser, error) {
	rw, err := abrirPipeConferido(nomePipePorteiro, 5, 200*time.Millisecond, conferirServidorServico)
	if err != nil {
		return nil, fmt.Errorf("porteiro do servico indisponivel: %w", err)
	}
	return rw, nil
}

// abrirCanalControleBackend e o lado do BACKEND: abre o pipe de controle sorteado pelo porteiro (ele acabou de cria-lo: ate 5 s de folga).
func abrirCanalControleBackend(nome string) (io.ReadWriteCloser, error) {
	if !nomeCanalBackendValido(nome) {
		return nil, errors.New("nome de canal invalido")
	}
	return abrirPipeConferido(nome, 50, 100*time.Millisecond, conferirServidorServico)
}

// abrirCanalDoBackend e o lado do PROGRAMA: abre o pipe que o backend criou (o porteiro so devolveu "pronto" depois de ele existir).
func abrirCanalDoBackend(nome string, pidBackend uint32) (io.ReadWriteCloser, error) {
	if !nomeCanalBackendValido(nome) {
		return nil, errors.New("nome de canal invalido")
	}
	return abrirPipeConferido(nome, 25, 200*time.Millisecond, func(h windows.Handle) error {
		return conferirServidorBackendCom(h, pidBackend, consultasReaisServidorAjudante())
	})
}

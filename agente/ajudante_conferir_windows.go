//go:build windows

package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

const sidSystemTexto = "S-1-5-18"

var (
	pGetNamedPipeServerSessionId = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetNamedPipeServerSessionId")
)

// getNamedPipeServerSessionID le a sessao do servidor DIRETO do handle do pipe (kernel32!GetNamedPipeServerSessionId). Nao abre o processo servidor:
// por isso funciona para um usuario comum olhando um servidor SYSTEM, caso em que ProcessIdToSessionId/OpenProcess(pid) dao ERROR_ACCESS_DENIED.
func getNamedPipeServerSessionID(h windows.Handle) (uint32, error) {
	var s uint32
	r, _, e := pGetNamedPipeServerSessionId.Call(uintptr(h), uintptr(unsafe.Pointer(&s)))
	if r == 0 {
		return 0, e
	}
	return s, nil
}

// consultasServidorAjudante agrupa o que conferirServidorAjudante pergunta ao Windows; nos testes cada uma e trocada por uma falsa.
type consultasServidorAjudante struct {
	sessaoDoServidor func(h windows.Handle) (uint32, error) // sessao do servidor lida do pipe
	minhaSessao      func() (uint32, error)
	pidDoServidor    func(h windows.Handle) (uint32, error)
	exeDoProcesso    func(pid uint32) (string, error)
	meuExe           func() (string, error)
	donoDoPipe       func(h windows.Handle) (string, error) // SID (texto) do dono do pipe
	// sidDoProcesso devolve o SID do token do processo; lido=false quando o processo/token nao pode ser aberto por este usuario (melhor esforco).
	sidDoProcesso func(pid uint32) (sid string, lido bool)
}

func consultasReaisServidorAjudante() consultasServidorAjudante {
	return consultasServidorAjudante{
		sessaoDoServidor: getNamedPipeServerSessionID,
		minhaSessao:      func() (uint32, error) { return sessaoDoProcesso(windows.GetCurrentProcessId()) },
		pidDoServidor: func(h windows.Handle) (uint32, error) {
			var pid uint32
			err := windows.GetNamedPipeServerProcessId(h, &pid)
			return pid, err
		},
		exeDoProcesso: caminhoDoProcesso,
		meuExe:        os.Executable,
		donoDoPipe: func(h windows.Handle) (string, error) {
			sd, err := windows.GetSecurityInfo(h, windows.SE_KERNEL_OBJECT, windows.OWNER_SECURITY_INFORMATION)
			if err != nil {
				return "", err
			}
			dono, _, err := sd.Owner()
			if err != nil || dono == nil {
				return "", errors.New("pipe sem dono")
			}
			return dono.String(), nil
		},
		sidDoProcesso: func(pid uint32) (string, bool) {
			ph, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
			if err != nil {
				return "", false
			}
			defer windows.CloseHandle(ph)
			var t windows.Token
			if err := windows.OpenProcessToken(ph, windows.TOKEN_QUERY, &t); err != nil {
				return "", false
			}
			defer t.Close()
			u, err := t.GetTokenUser()
			if err != nil {
				return "", true // legivel mas sem usuario: nao e SYSTEM
			}
			return u.User.Sid.String(), true
		},
	}
}

// conferirServidorAjudante confere quem esta do outro lado do pipe antes de o programa mandar o pedido assinado.
func conferirServidorAjudante(h windows.Handle, exigirSystem bool) error {
	return conferirServidorAjudanteCom(h, exigirSystem, consultasReaisServidorAjudante())
}

// conferirServidorAjudanteCom: mesma sessao, mesmo executavel instalado e, com exigirSystem, dono do pipe SYSTEM e (se legivel) token SYSTEM.
//
// O programa roda como usuario comum e o ajudante como SYSTEM, entao o Windows NEGA a este usuario abrir o processo servidor (OpenProcess) e consultar a
// sessao dele por PID (ProcessIdToSessionId; tambem da ERROR_ACCESS_DENIED). Por isso:
//   - a sessao do servidor vem do proprio handle do pipe (GetNamedPipeServerSessionId), que nao exige abrir o processo;
//   - se o executavel do servidor nao puder ser lido por ACESSO NEGADO e exigirSystem for true, isso NAO recusa: um processo do mesmo usuario (impostor) seria
//     sempre legivel, entao nao conseguir abrir e coerente com um processo SYSTEM; a prova de que o servidor e privilegiado continua sendo o DONO do pipe ser
//     SYSTEM (S-1-5-18), conferido logo abaixo e que um processo comum nao consegue atribuir (o "O:SY" so vale quando quem cria e SYSTEM). Se o exe for legivel,
//     a comparacao do caminho continua obrigatoria. Sem exigirSystem (so teste) acesso negado recusa.
//
// As mensagens carregam o erro REAL do Windows.
func conferirServidorAjudanteCom(h windows.Handle, exigirSystem bool, q consultasServidorAjudante) error {
	pid, err := q.pidDoServidor(h)
	if err != nil {
		return fmt.Errorf("GetNamedPipeServerProcessId: %w", err)
	}
	minha, err := q.minhaSessao()
	if err != nil {
		return fmt.Errorf("sessao do proprio processo: %w", err)
	}
	sessaoServidor, err := q.sessaoDoServidor(h)
	if err != nil {
		return fmt.Errorf("GetNamedPipeServerSessionId (servidor %d): %w", pid, err)
	}
	if sessaoServidor != minha {
		return fmt.Errorf("servidor %d na sessao %d, a minha e %d", pid, sessaoServidor, minha)
	}
	meuExe, err := q.meuExe()
	if err != nil {
		return fmt.Errorf("os.Executable: %w", err)
	}
	exe, err := q.exeDoProcesso(pid)
	switch {
	case err == nil:
		if !strings.EqualFold(filepath.Clean(exe), filepath.Clean(meuExe)) {
			return fmt.Errorf("servidor %d nao e o programa instalado (%s)", pid, exe)
		}
	case exigirSystem && errors.Is(err, windows.ERROR_ACCESS_DENIED):
		// coerente com SYSTEM (veja o comentario da funcao): segue para a prova do dono do pipe.
	default:
		return fmt.Errorf("caminho do servidor %d: %w", pid, err)
	}
	if !exigirSystem {
		return nil
	}
	dono, err := q.donoDoPipe(h)
	if err != nil {
		return fmt.Errorf("ler o dono do pipe: %w", err)
	}
	if dono != sidSystemTexto {
		return fmt.Errorf("o dono do pipe nao e SYSTEM (%s)", dono)
	}
	// Melhor esforco: o token do processo servidor so e legivel para quem tem direito; se for legivel, TEM de ser SYSTEM.
	if sid, lido := q.sidDoProcesso(pid); lido && sid != sidSystemTexto {
		return errors.New("o processo servidor nao roda como SYSTEM")
	}
	return nil
}

func sessaoDoProcesso(pid uint32) (uint32, error) {
	var s uint32
	if err := windows.ProcessIdToSessionId(pid, &s); err != nil {
		return 0, err
	}
	return s, nil
}

func caminhoDoProcesso(pid uint32) (string, error) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, 1024)
	n := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &n); err != nil {
		return "", err
	}
	return windows.UTF16ToString(buf[:n]), nil
}

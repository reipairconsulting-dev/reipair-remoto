//go:build windows

package lancador

import (
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Windows e o Lancador real. So funciona dentro do servico (LocalSystem com
// SE_TCB_NAME); fora dele WTSQueryUserToken e SetTokenInformation falham com
// ERROR_PRIVILEGE_NOT_HELD. Validado apenas por teste manual (ver o LEIAME).
type Windows struct{}

var _ Lancador = Windows{}

// SessaoAtiva usa WTSGetActiveConsoleSessionId.
func (Windows) SessaoAtiva() (uint32, bool) {
	id := windows.WTSGetActiveConsoleSessionId()
	return id, id != semSessaoAtiva
}

// SidDoAlvo devolve o SID que o filho vai usar.
func (w Windows) SidDoAlvo(modo Modo) (string, error) {
	if modo == ModoSistema {
		return "S-1-5-18", nil
	}
	sessao, ok := w.SessaoAtiva()
	if !ok {
		return "", ErrSemSessao
	}
	var t windows.Token
	if err := windows.WTSQueryUserToken(sessao, &t); err != nil {
		return "", fmt.Errorf("WTSQueryUserToken(sessao %d): %w", sessao, err)
	}
	defer t.Close()
	u, err := t.GetTokenUser()
	if err != nil {
		return "", err
	}
	return u.User.Sid.String(), nil
}

func tokenDoPedido(modo Modo, sessao uint32) (windows.Token, error) {
	switch modo {
	case ModoUsuario:
		var t windows.Token
		if err := windows.WTSQueryUserToken(sessao, &t); err != nil {
			return 0, fmt.Errorf("WTSQueryUserToken(sessao %d): %w", sessao, err)
		}
		defer t.Close()
		var dup windows.Token
		if err := windows.DuplicateTokenEx(t, windows.MAXIMUM_ALLOWED, nil, windows.SecurityIdentification, windows.TokenPrimary, &dup); err != nil {
			return 0, fmt.Errorf("DuplicateTokenEx: %w", err)
		}
		return dup, nil
	case ModoSistema:
		var proprio windows.Token
		acesso := uint32(windows.TOKEN_DUPLICATE | windows.TOKEN_QUERY | windows.TOKEN_ASSIGN_PRIMARY | windows.TOKEN_ADJUST_DEFAULT | windows.TOKEN_ADJUST_SESSIONID)
		if err := windows.OpenProcessToken(windows.CurrentProcess(), acesso, &proprio); err != nil {
			return 0, fmt.Errorf("OpenProcessToken: %w", err)
		}
		defer proprio.Close()
		var dup windows.Token
		if err := windows.DuplicateTokenEx(proprio, windows.MAXIMUM_ALLOWED, nil, windows.SecurityIdentification, windows.TokenPrimary, &dup); err != nil {
			return 0, fmt.Errorf("DuplicateTokenEx: %w", err)
		}
		s := sessao
		if err := windows.SetTokenInformation(dup, windows.TokenSessionId, (*byte)(unsafe.Pointer(&s)), 4); err != nil {
			dup.Close()
			return 0, fmt.Errorf("SetTokenInformation(TokenSessionId=%d): %w", sessao, err)
		}
		return dup, nil
	}
	return 0, errors.New("modo desconhecido")
}

// Iniciar cria o processo na sessao do console, dentro de um Job com
// KILL_ON_JOB_CLOSE: se o servico cair ou parar, o processo de captura morre
// junto (nunca sobra uma sessao remota orfa).
func (w Windows) Iniciar(p Pedido) (Processo, error) {
	sessao, ok := w.SessaoAtiva()
	if !ok {
		return nil, ErrSemSessao
	}
	tok, err := tokenDoPedido(p.Modo, sessao)
	if err != nil {
		return nil, err
	}
	defer tok.Close()

	var env *uint16
	if err := windows.CreateEnvironmentBlock(&env, tok, false); err != nil {
		return nil, fmt.Errorf("CreateEnvironmentBlock: %w", err)
	}
	defer windows.DestroyEnvironmentBlock(env)

	desktop := p.Desktop
	if desktop == "" {
		desktop = DesktopPadrao
	}
	dir := p.DirTrabalho
	if dir == "" {
		dir = filepath.Dir(p.Exe)
	}
	exe, err := windows.UTF16PtrFromString(p.Exe)
	if err != nil {
		return nil, err
	}
	linha, err := windows.UTF16PtrFromString(windows.ComposeCommandLine(append([]string{p.Exe}, p.Args...)))
	if err != nil {
		return nil, err
	}
	dirP, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return nil, err
	}
	desk, err := windows.UTF16PtrFromString(desktop)
	if err != nil {
		return nil, err
	}
	si := windows.StartupInfo{Desktop: desk}
	si.Cb = uint32(unsafe.Sizeof(si))
	var pi windows.ProcessInformation
	// Criado suspenso para entrar no Job antes de executar qualquer instrucao.
	flags := uint32(windows.CREATE_UNICODE_ENVIRONMENT | windows.CREATE_NO_WINDOW | windows.CREATE_SUSPENDED)
	if err := windows.CreateProcessAsUser(tok, exe, linha, nil, nil, false, flags, env, dirP, &si, &pi); err != nil {
		return nil, fmt.Errorf("CreateProcessAsUser: %w", err)
	}
	job, err := novoJob()
	if err == nil {
		err = windows.AssignProcessToJobObject(job, pi.Process)
	}
	if err != nil {
		_ = windows.TerminateProcess(pi.Process, 1)
		windows.CloseHandle(pi.Process)
		windows.CloseHandle(pi.Thread)
		if job != 0 {
			windows.CloseHandle(job)
		}
		return nil, fmt.Errorf("job do processo de captura: %w", err)
	}
	if _, err := windows.ResumeThread(pi.Thread); err != nil {
		_ = windows.TerminateProcess(pi.Process, 1)
		windows.CloseHandle(pi.Process)
		windows.CloseHandle(pi.Thread)
		windows.CloseHandle(job)
		return nil, fmt.Errorf("ResumeThread: %w", err)
	}
	windows.CloseHandle(pi.Thread)
	return &procWin{pid: pi.ProcessId, h: pi.Process, job: job}, nil
}

func novoJob() (windows.Handle, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0, err
	}
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		windows.CloseHandle(job)
		return 0, err
	}
	return job, nil
}

type procWin struct {
	pid      uint32
	h        windows.Handle
	job      windows.Handle
	encerrou sync.Once
	fechou   sync.Once
}

func (p *procWin) PID() uint32 { return p.pid }

func (p *procWin) Esperar(parar <-chan struct{}) (uint32, bool) {
	for {
		ev, err := windows.WaitForSingleObject(p.h, 200)
		if err == nil && ev == windows.WAIT_OBJECT_0 {
			var code uint32
			_ = windows.GetExitCodeProcess(p.h, &code)
			return code, true
		}
		select {
		case <-parar:
			return 0, false
		default:
		}
	}
}

// Encerrar fecha o Job (derruba o processo e qualquer filho). B9: uma unica vez,
// mesmo chamado de Gerente.Encerrar e de Fechar ao mesmo tempo.
func (p *procWin) Encerrar() error {
	p.encerrou.Do(func() { _ = windows.CloseHandle(p.job) })
	return nil
}

// Fechar derruba (se ainda nao caiu) e solta o handle do processo, uma unica vez.
func (p *procWin) Fechar() {
	_ = p.Encerrar()
	p.fechou.Do(func() { _ = windows.CloseHandle(p.h) })
}

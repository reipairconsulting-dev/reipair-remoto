// Package lancador inicia o processo de captura na sessao do console a partir
// do servico (sessao 0). Doc da Microsoft usada (lida em 28/11/2026):
//   - Session 0 / servicos nao interagem com o usuario desde o Windows Vista:
//     https://learn.microsoft.com/en-us/windows/win32/services/interactive-services
//   - WTSGetActiveConsoleSessionId (0xFFFFFFFF = nenhuma sessao no console):
//     https://learn.microsoft.com/en-us/windows/win32/api/winbase/nf-winbase-wtsgetactiveconsolesessionid
//   - WTSQueryUserToken (so LocalSystem com SE_TCB_NAME; fechar o handle):
//     https://learn.microsoft.com/en-us/windows/win32/api/wtsapi32/nf-wtsapi32-wtsqueryusertoken
//   - CreateProcessAsUser (lpDesktop "winsta0\default"; sessao vem do token; ajustar
//     com SetTokenInformation; ambiente por CreateEnvironmentBlock):
//     https://learn.microsoft.com/en-us/windows/win32/api/processthreadsapi/nf-processthreadsapi-createprocessasuserw
//
// A regra (quem pode ser lancado, com que argumentos) e pura e testada aqui;
// a parte que chama a API do Windows fica em *_windows.go.
package lancador

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

// Modo diz com que identidade o processo de captura roda na sessao do console.
type Modo int

const (
	// ModoUsuario: token do usuario logado (WTSQueryUserToken). Ve a area de
	// trabalho normal; NAO ve UAC nem tela de login nem Ctrl+Alt+Del.
	ModoUsuario Modo = iota
	// ModoSistema: copia do token SYSTEM do servico com a sessao trocada para a
	// do console (SetTokenInformation TokenSessionId). Unico jeito documentado
	// de alcancar a area de trabalho segura (UAC, bloqueio, login): a doc do
	// DuplicateOutput diz que so LOCAL_SYSTEM acessa a secure desktop. A tecnica
	// de lancar o SYSTEM na sessao do usuario e A CONFIRMAR em teste real.
	ModoSistema
)

func (m Modo) String() string {
	if m == ModoSistema {
		return "sistema"
	}
	return "usuario"
}

// Desktops conhecidos da estacao interativa Winsta0.
const (
	DesktopPadrao  = `winsta0\default`
	DesktopLogin   = `winsta0\winlogon`
	semSessaoAtiva = 0xFFFFFFFF
)

// Pedido descreve o que lancar.
type Pedido struct {
	Exe         string   // caminho absoluto do executavel de captura
	Args        []string // argumentos (sem o nome do exe)
	Modo        Modo
	Desktop     string // vazio = DesktopPadrao
	DirTrabalho string // vazio = pasta do executavel
}

// Erros.
var (
	ErrSemSessao      = errors.New("nao ha sessao no console (ninguem ligado e sem tela de login ativa)")
	ErrExeForaDaPasta = errors.New("o executavel de captura precisa estar na pasta de instalacao")
	ErrArgumento      = errors.New("argumento nao permitido para o processo de captura")
)

// Processo e o processo de captura em execucao.
type Processo interface {
	PID() uint32
	// Esperar bloqueia ate o processo terminar ou o canal parar ser fechado;
	// devolve o codigo de saida e se terminou.
	Esperar(parar <-chan struct{}) (codigo uint32, terminou bool)
	// Encerrar derruba o processo (e o job que o contem).
	Encerrar() error
	// Fechar solta os handles.
	Fechar()
}

// Lancador cria processos na sessao ativa.
type Lancador interface {
	// SessaoAtiva devolve o id da sessao do console; ok=false se nao ha.
	SessaoAtiva() (id uint32, ok bool)
	// SidDoAlvo devolve o SID (texto) da identidade com que o filho vai rodar
	// neste modo: o do usuario logado na sessao do console (ModoUsuario) ou
	// S-1-5-18 (ModoSistema). O canal local usa para montar a ACL do pipe.
	SidDoAlvo(Modo) (string, error)
	Iniciar(Pedido) (Processo, error)
}

// ValidarPedido e a trava de seguranca do servico: ele roda como SYSTEM, entao
// so lanca o executavel de captura que esta DENTRO da pasta de instalacao
// (protegida por ACL de administrador) e so aceita os argumentos conhecidos.
// Nada que chega pela rede escolhe o executavel nem monta a linha de comando.
func ValidarPedido(p Pedido, dirInstalacao string, argsPermitidos map[string]bool) error {
	if dirInstalacao == "" || !filepath.IsAbs(dirInstalacao) {
		return errors.New("pasta de instalacao invalida")
	}
	if !filepath.IsAbs(p.Exe) {
		return fmt.Errorf("%w: caminho relativo", ErrExeForaDaPasta)
	}
	dir := filepath.Clean(dirInstalacao)
	exe := filepath.Clean(p.Exe)
	rel, err := filepath.Rel(dir, exe)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") || strings.ContainsRune(rel, filepath.Separator) {
		return ErrExeForaDaPasta
	}
	// B14: exige a extensao .exe (sem extensao, o CreateProcess poderia
	// acrescentar ".exe" a outro nome e a conferencia nao valeria para o que roda).
	if !strings.EqualFold(filepath.Ext(exe), ".exe") {
		return fmt.Errorf("%w: o executavel precisa ter extensao .exe", ErrExeForaDaPasta)
	}
	for _, a := range p.Args {
		nome, _, _ := strings.Cut(a, "=")
		if !argsPermitidos[nome] {
			return fmt.Errorf("%w: %q", ErrArgumento, nome)
		}
		if strings.ContainsAny(a, "\x00\r\n") {
			return fmt.Errorf("%w: caractere de controle", ErrArgumento)
		}
	}
	if p.Desktop != "" && p.Desktop != DesktopPadrao && p.Desktop != DesktopLogin {
		return fmt.Errorf("desktop nao permitido: %q", p.Desktop)
	}
	return nil
}

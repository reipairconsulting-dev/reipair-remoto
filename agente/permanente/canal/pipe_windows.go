//go:build windows

package canal

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const prefixoPipe = `\\.\pipe\`

// Pipe e o servidor de UMA conexao: criado ANTES de lancar o filho, ele ja
// existe com a ACL certa quando o filho tenta conectar (FILE_FLAG_FIRST_PIPE_INSTANCE
// impede que outro processo ocupe o nome antes). Acesso so de SYSTEM e do SID
// alvo (o usuario da sessao em ModoUsuario; so SYSTEM em ModoSistema); clientes
// remotos rejeitados.
type Pipe struct {
	h    windows.Handle
	nome string
	mu   sync.Mutex
	fech bool
}

// NovoPipe cria o pipe. sidAlvo e o SID (texto) que tambem pode conectar; vazio = so SYSTEM.
func NovoPipe(nome, sidAlvo string) (*Pipe, error) {
	sddl := "D:P(A;;GA;;;SY)"
	if sidAlvo != "" && sidAlvo != "S-1-5-18" {
		sddl += "(A;;GA;;;" + sidAlvo + ")"
	}
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		return nil, fmt.Errorf("sddl do pipe: %w", err)
	}
	sa := &windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(*sa))
	pn, err := windows.UTF16PtrFromString(prefixoPipe + nome)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateNamedPipe(pn,
		windows.PIPE_ACCESS_DUPLEX|windows.FILE_FLAG_FIRST_PIPE_INSTANCE,
		windows.PIPE_TYPE_BYTE|windows.PIPE_READMODE_BYTE|windows.PIPE_WAIT|windows.PIPE_REJECT_REMOTE_CLIENTS,
		1, 16<<10, 16<<10, 0, sa)
	if err != nil {
		return nil, fmt.Errorf("CreateNamedPipe: %w", err)
	}
	return &Pipe{h: h, nome: nome}, nil
}

// Nome devolve o nome (sem o prefixo) que o filho recebe por argumento.
func (p *Pipe) Nome() string { return p.nome }

// Aceitar espera o filho conectar e SO ENTAO confere que o processo que
// conectou e o PID esperado (o filho que o servico lancou). Outro PID, mesmo
// com permissao no pipe, e desconectado.
func (p *Pipe) Aceitar(ctx context.Context, pidEsperado uint32, prazo time.Duration) (io.ReadWriteCloser, error) {
	res := make(chan error, 1)
	go func() {
		err := windows.ConnectNamedPipe(p.h, nil)
		if errors.Is(err, windows.ERROR_PIPE_CONNECTED) {
			err = nil // o cliente conectou antes do Connect: tudo bem
		}
		res <- err
	}()
	select {
	case err := <-res:
		if err != nil {
			return nil, fmt.Errorf("ConnectNamedPipe: %w", err)
		}
	case <-time.After(prazo):
		_ = windows.CancelIoEx(p.h, nil)
		<-res
		return nil, errors.New("o processo de captura nao conectou no prazo")
	case <-ctx.Done():
		_ = windows.CancelIoEx(p.h, nil)
		<-res
		return nil, ctx.Err()
	}
	var pid uint32
	if err := windows.GetNamedPipeClientProcessId(p.h, &pid); err != nil {
		_ = windows.DisconnectNamedPipe(p.h)
		return nil, fmt.Errorf("GetNamedPipeClientProcessId: %w", err)
	}
	if pid != pidEsperado {
		_ = windows.DisconnectNamedPipe(p.h)
		return nil, fmt.Errorf("conectou o PID %d, esperado %d: recusado", pid, pidEsperado)
	}
	return &conexao{p: p}, nil
}

// Fechar encerra o pipe (aborta qualquer espera) e solta o handle. Idempotente.
func (p *Pipe) Fechar() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.fech {
		return
	}
	p.fech = true
	_ = windows.CancelIoEx(p.h, nil)
	_ = windows.DisconnectNamedPipe(p.h)
	_ = windows.CloseHandle(p.h)
}

type conexao struct{ p *Pipe }

func (c *conexao) Read(b []byte) (int, error) {
	var n uint32
	err := windows.ReadFile(c.p.h, b, &n, nil)
	if err != nil {
		if errors.Is(err, windows.ERROR_BROKEN_PIPE) || errors.Is(err, windows.ERROR_OPERATION_ABORTED) {
			return int(n), io.EOF
		}
		return int(n), err
	}
	return int(n), nil
}

func (c *conexao) Write(b []byte) (int, error) {
	var n uint32
	if err := windows.WriteFile(c.p.h, b, &n, nil); err != nil {
		return int(n), err
	}
	return int(n), nil
}

func (c *conexao) Close() error { c.p.Fechar(); return nil }

// Conectar e o lado do FILHO: abre o pipe do servico pelo nome recebido.
// Aceita so nomes com o formato de NovoNome (nada de caminho arbitrario).
func Conectar(nome string) (io.ReadWriteCloser, error) {
	if !nomeValido(nome) {
		return nil, errors.New("nome de canal invalido")
	}
	pn, err := windows.UTF16PtrFromString(prefixoPipe + nome)
	if err != nil {
		return nil, err
	}
	var h windows.Handle
	for i := 0; i < 50; i++ { // o servico acabou de criar o pipe; da uma folga de 5 s
		h, err = windows.CreateFile(pn, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, 0, 0)
		if err == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err != nil {
		return nil, fmt.Errorf("conectar ao servico: %w", err)
	}
	return &clienteConexao{h: h}, nil
}

func nomeValido(n string) bool {
	if len(n) != len("reipair-remoto-")+32 || n[:15] != "reipair-remoto-" {
		return false
	}
	for _, r := range n[15:] {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
			return false
		}
	}
	return true
}

type clienteConexao struct{ h windows.Handle }

func (c *clienteConexao) Read(b []byte) (int, error) {
	var n uint32
	err := windows.ReadFile(c.h, b, &n, nil)
	if err != nil {
		if errors.Is(err, windows.ERROR_BROKEN_PIPE) {
			return int(n), io.EOF
		}
		return int(n), err
	}
	return int(n), nil
}

func (c *clienteConexao) Write(b []byte) (int, error) {
	var n uint32
	err := windows.WriteFile(c.h, b, &n, nil)
	return int(n), err
}

func (c *clienteConexao) Close() error { return windows.CloseHandle(c.h) }

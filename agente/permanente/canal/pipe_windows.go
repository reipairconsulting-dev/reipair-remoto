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

// Pipe e o servidor de UMA conexao por vez: criado ANTES de lancar o filho, ele ja
// existe com a ACL certa quando o filho tenta conectar (FILE_FLAG_FIRST_PIPE_INSTANCE
// impede que outro processo ocupe o nome antes). Acesso so de SYSTEM e do SID
// alvo (o usuario da sessao em ModoUsuario; so SYSTEM em ModoSistema); clientes
// remotos rejeitados. O handle e OVERLAPPED: Fechar/Close de outra goroutine cancela
// a leitura ou escrita pendente (CancelIoEx) e so depois solta o handle (A6: nunca
// CloseHandle com ReadFile sincrono pendente em outra thread).
//
// Com reutilizavel=true (NovoPipeReutilizavel) o MESMO pipe atende varias conexoes
// seguidas: Close da conexao so a desconecta (DisconnectNamedPipe) e o nome continua
// nosso (ninguem consegue ocupa-lo entre uma conexao e outra); Fechar encerra tudo.
type Pipe struct {
	h         windows.Handle
	nome      string
	reutiliza bool
	mu        sync.Mutex
	fech      bool
	atual     *esAssincrona
}

// NovoPipe cria o pipe de uma conexao. sidAlvo e o SID (texto) que tambem pode conectar; vazio = so SYSTEM.
func NovoPipe(nome, sidAlvo string) (*Pipe, error) { return novoPipe(nome, sidAlvo, false) }

// NovoPipeReutilizavel cria o pipe uma vez para varias conexoes seguidas (ajudante da tela segura).
func NovoPipeReutilizavel(nome, sidAlvo string) (*Pipe, error) { return novoPipe(nome, sidAlvo, true) }

// sddlDoPipe: SYSTEM tem controle total; o usuario alvo so LE e ESCREVE (GRGW, sem GA: nao muda a ACL, nao cria outra instancia, nao toma posse).
//
// Dono: quando quem cria e SYSTEM (servico/ajudante), o dono do pipe e fixado em SYSTEM ("O:SY"). Um processo comum NAO consegue atribuir esse dono a um pipe
// seu, entao o cliente pode PROVAR que o servidor e privilegiado lendo o dono do pipe (ajudante_windows.go, conferirServidorAjudante).
func sddlDoPipe(sidAlvo string) string {
	sddl := "D:P(A;;GA;;;SY)"
	if u, err := windows.GetCurrentProcessToken().GetTokenUser(); err == nil && u.User.Sid.String() == "S-1-5-18" {
		sddl = "O:SY" + sddl
	}
	if sidAlvo != "" && sidAlvo != "S-1-5-18" {
		sddl += "(A;;GRGW;;;" + sidAlvo + ")"
	}
	return sddl
}

func novoPipe(nome, sidAlvo string, reutiliza bool) (*Pipe, error) {
	sd, err := windows.SecurityDescriptorFromString(sddlDoPipe(sidAlvo))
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
		windows.PIPE_ACCESS_DUPLEX|windows.FILE_FLAG_FIRST_PIPE_INSTANCE|windows.FILE_FLAG_OVERLAPPED,
		windows.PIPE_TYPE_BYTE|windows.PIPE_READMODE_BYTE|windows.PIPE_WAIT|windows.PIPE_REJECT_REMOTE_CLIENTS,
		1, 16<<10, 16<<10, 0, sa)
	if err != nil {
		return nil, fmt.Errorf("CreateNamedPipe: %w", err)
	}
	return &Pipe{h: h, nome: nome, reutiliza: reutiliza}, nil
}

// Nome devolve o nome (sem o prefixo) que o filho recebe por argumento.
func (p *Pipe) Nome() string { return p.nome }

// Aceitar espera o filho conectar e SO ENTAO confere que o processo que
// conectou e o PID esperado (o filho que o servico lancou). Outro PID, mesmo
// com permissao no pipe, e desconectado.
func (p *Pipe) Aceitar(ctx context.Context, pidEsperado uint32, prazo time.Duration) (io.ReadWriteCloser, error) {
	return p.AceitarSe(ctx, prazo, func(pid uint32) error {
		if pid != pidEsperado {
			return fmt.Errorf("conectou o PID %d, esperado %d: recusado", pid, pidEsperado)
		}
		return nil
	})
}

// AceitarSe espera alguem conectar e SO ENTAO chama valida(pid do cliente); se valida devolver erro, o cliente e desconectado e o erro volta.
// Usada pelo ajudante da tela segura (0.6.0), cujo cliente (o programa do usuario) nao e filho do servico: quem valida confere sessao e caminho do exe.
func (p *Pipe) AceitarSe(ctx context.Context, prazo time.Duration, valida func(pid uint32) error) (io.ReadWriteCloser, error) {
	ev, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return nil, fmt.Errorf("CreateEvent: %w", err)
	}
	defer windows.CloseHandle(ev)
	ov := &windows.Overlapped{HEvent: ev}
	res := make(chan error, 1)
	go func() {
		err := windows.ConnectNamedPipe(p.h, ov)
		switch {
		case errors.Is(err, windows.ERROR_PIPE_CONNECTED):
			err = nil // o cliente conectou antes do Connect: tudo bem
		case errors.Is(err, windows.ERROR_IO_PENDING):
			var n uint32
			err = windows.GetOverlappedResult(p.h, ov, &n, true)
		}
		res <- err
	}()
	cancelar := func() { // repete ate a goroutine voltar: o cancelamento pode chegar antes de o Connect ser emitido
		for {
			_ = windows.CancelIoEx(p.h, nil)
			select {
			case <-res:
				return
			case <-time.After(5 * time.Millisecond):
			}
		}
	}
	select {
	case err := <-res:
		if err != nil {
			return nil, fmt.Errorf("ConnectNamedPipe: %w", err)
		}
	case <-time.After(prazo):
		cancelar()
		return nil, errors.New("o processo de captura nao conectou no prazo")
	case <-ctx.Done():
		cancelar()
		return nil, ctx.Err()
	}
	var pid uint32
	if err := windows.GetNamedPipeClientProcessId(p.h, &pid); err != nil {
		_ = windows.DisconnectNamedPipe(p.h)
		return nil, fmt.Errorf("GetNamedPipeClientProcessId: %w", err)
	}
	if err := valida(pid); err != nil {
		_ = windows.DisconnectNamedPipe(p.h)
		return nil, err
	}
	c := &esAssincrona{h: p.h}
	if p.reutiliza {
		c.aoFechar = p.desconectar
	} else {
		c.aoFechar = p.Fechar
	}
	p.mu.Lock()
	if p.fech {
		p.mu.Unlock()
		return nil, errors.New("pipe fechado")
	}
	p.atual = c
	p.mu.Unlock()
	return c, nil
}

// desconectar solta o cliente atual e deixa o pipe pronto para o proximo (so no modo reutilizavel; as operacoes pendentes ja foram canceladas).
func (p *Pipe) desconectar() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.fech {
		return
	}
	p.atual = nil
	_ = windows.DisconnectNamedPipe(p.h)
}

// Fechar encerra o pipe (aborta qualquer espera) e solta o handle. Idempotente.
func (p *Pipe) Fechar() {
	p.mu.Lock()
	if p.fech {
		p.mu.Unlock()
		return
	}
	p.fech = true
	atual := p.atual
	p.mu.Unlock()
	if atual != nil {
		atual.Close() // cancela e espera as operacoes pendentes ANTES de soltar o handle
	}
	_ = windows.CancelIoEx(p.h, nil)
	_ = windows.DisconnectNamedPipe(p.h)
	_ = windows.CloseHandle(p.h)
}

// esAssincrona faz Read e Write OVERLAPPED num handle de pipe e deixa Close ser chamado de OUTRA goroutine a qualquer momento: Close marca como
// fechado, cancela as operacoes pendentes (CancelIoEx, repetido ate elas voltarem) e so entao executa aoFechar (soltar o handle ou desconectar).
// Leituras concorrentes entre si e escritas concorrentes entre si nao sao suportadas (quem chama serializa; um Read e um Write juntos podem).
type esAssincrona struct {
	h        windows.Handle
	aoFechar func()

	mu        sync.Mutex
	fechado   bool
	fecharUma sync.Once
	ops       sync.WaitGroup
}

func (e *esAssincrona) comecar() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.fechado {
		return false
	}
	e.ops.Add(1)
	return true
}

func (e *esAssincrona) executar(b []byte, ler bool) (int, error) {
	if !e.comecar() {
		return 0, io.ErrClosedPipe
	}
	defer e.ops.Done()
	ev, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return 0, err
	}
	defer windows.CloseHandle(ev)
	ov := windows.Overlapped{HEvent: ev}
	var n uint32
	if ler {
		err = windows.ReadFile(e.h, b, &n, &ov)
	} else {
		err = windows.WriteFile(e.h, b, &n, &ov)
	}
	if errors.Is(err, windows.ERROR_IO_PENDING) {
		err = windows.GetOverlappedResult(e.h, &ov, &n, true)
	}
	return int(n), err
}

func (e *esAssincrona) fim(err error) bool {
	return errors.Is(err, windows.ERROR_BROKEN_PIPE) || errors.Is(err, windows.ERROR_OPERATION_ABORTED) ||
		errors.Is(err, windows.ERROR_PIPE_NOT_CONNECTED) || errors.Is(err, windows.ERROR_NO_DATA)
}

func (e *esAssincrona) Read(b []byte) (int, error) {
	if len(b) == 0 {
		return 0, nil
	}
	n, err := e.executar(b, true)
	if err != nil {
		if errors.Is(err, io.ErrClosedPipe) || e.fim(err) {
			return n, io.EOF
		}
		return n, err
	}
	return n, nil
}

func (e *esAssincrona) Write(b []byte) (int, error) {
	if len(b) == 0 {
		return 0, nil
	}
	n, err := e.executar(b, false)
	if err != nil && (errors.Is(err, io.ErrClosedPipe) || e.fim(err)) {
		return n, io.ErrClosedPipe
	}
	return n, err
}

// Close e seguro de qualquer goroutine, inclusive com Read/Write pendentes em outras: espera as operacoes voltarem antes de aoFechar. Idempotente e
// SINCRONO para todos os chamadores: uma segunda chamada (ou concorrente) so volta depois que a primeira terminou aoFechar (sync.Once bloqueia os
// demais), para ninguem seguir adiante com o pipe ainda "conectado" ao cliente antigo (ERROR_PIPE_CONNECTED na proxima conexao) nem deixar um
// DisconnectNamedPipe atrasado derrubar a conexao nova.
func (e *esAssincrona) Close() error {
	e.mu.Lock()
	e.fechado = true
	e.mu.Unlock()
	e.fecharUma.Do(func() {
		feito := make(chan struct{})
		go func() { e.ops.Wait(); close(feito) }()
		for {
			_ = windows.CancelIoEx(e.h, nil)
			select {
			case <-feito:
				if e.aoFechar != nil {
					e.aoFechar()
				}
				return
			case <-time.After(5 * time.Millisecond):
			}
		}
	})
	return nil
}

// EmbrulharCliente devolve um io.ReadWriteCloser OVERLAPPED sobre um handle de CLIENTE do pipe (aberto com FILE_FLAG_OVERLAPPED). Fica dono do handle:
// Close cancela o que estiver pendente e fecha o handle, de qualquer goroutine.
func EmbrulharCliente(h windows.Handle) io.ReadWriteCloser {
	e := &esAssincrona{h: h}
	e.aoFechar = func() { _ = windows.CloseHandle(h) }
	return e
}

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

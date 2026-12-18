//go:build windows

package canal

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func meuSID(t *testing.T) string {
	t.Helper()
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	return u.User.Sid.String()
}

// Pipe de verdade: o "filho" e esta mesma thread de teste (mesmo PID), o que
// exercita criacao com ACL, conexao, conferencia de PID e o protocolo completo.
func TestPipeRealComPIDCerto(t *testing.T) {
	nome, _ := NovoNome()
	p, err := NovoPipe(nome, meuSID(t))
	if err != nil {
		t.Fatal(err)
	}
	defer p.Fechar()
	pronto := make(chan error, 1)
	go func() {
		rw, err := p.Aceitar(context.Background(), uint32(os.Getpid()), 5*time.Second)
		if err != nil {
			pronto <- err
			return
		}
		defer rw.Close()
		pronto <- Atender(context.Background(), rw, cfg, &verifFalso{certa: "s", limite: 5}, &relFalso{}, nil)
	}()
	cx, err := Conectar(nome)
	if err != nil {
		t.Fatal(err)
	}
	defer cx.Close()
	c := NovoCliente(cx)
	got, err := c.LerConfig()
	if err != nil || got.Ticket != cfg.Ticket {
		t.Fatalf("config pelo pipe: %+v %v", got, err)
	}
	r, err := c.Conferir("s", "123456")
	if err != nil || !r.OK {
		t.Fatalf("conferir pelo pipe: %+v %v", r, err)
	}
	cx.Close() // o filho fecha: Atender termina com EOF
	select {
	case <-pronto:
	case <-time.After(3 * time.Second):
		t.Fatal("Atender nao terminou depois que o cliente fechou")
	}
}

func TestPipeRecusaPIDDiferente(t *testing.T) {
	nome, _ := NovoNome()
	p, err := NovoPipe(nome, meuSID(t))
	if err != nil {
		t.Fatal(err)
	}
	defer p.Fechar()
	res := make(chan error, 1)
	go func() {
		_, err := p.Aceitar(context.Background(), uint32(os.Getpid())+4, 5*time.Second)
		res <- err
	}()
	cx, err := Conectar(nome)
	if err != nil {
		t.Fatal(err)
	}
	defer cx.Close()
	if err := <-res; err == nil || !strings.Contains(err.Error(), "recusado") {
		t.Fatalf("PID diferente deveria ser recusado: %v", err)
	}
}

func TestPipeAceitarTemPrazoECancela(t *testing.T) {
	nome, _ := NovoNome()
	p, err := NovoPipe(nome, "")
	if err != nil {
		t.Fatal(err)
	}
	defer p.Fechar()
	ini := time.Now()
	if _, err := p.Aceitar(context.Background(), 1, 200*time.Millisecond); err == nil {
		t.Fatal("sem cliente deveria dar timeout")
	}
	if time.Since(ini) > 3*time.Second {
		t.Fatal("o prazo nao foi respeitado")
	}
	ctx, cancel := context.WithCancel(context.Background())
	nome2, _ := NovoNome()
	p2, _ := NovoPipe(nome2, "")
	defer p2.Fechar()
	go func() { time.Sleep(100 * time.Millisecond); cancel() }()
	if _, err := p2.Aceitar(ctx, 1, 10*time.Second); err == nil {
		t.Fatal("contexto cancelado deveria abortar")
	}
}

func TestSegundoPipeComMesmoNomeEhRecusado(t *testing.T) {
	nome, _ := NovoNome()
	p, err := NovoPipe(nome, "")
	if err != nil {
		t.Fatal(err)
	}
	defer p.Fechar()
	if p2, err := NovoPipe(nome, ""); err == nil {
		p2.Fechar()
		t.Fatal("FIRST_PIPE_INSTANCE: outro processo nao pode ocupar o nome")
	}
}

func TestConectarRecusaNomeForaDoFormato(t *testing.T) {
	for _, n := range []string{"", `..\..\x`, "reipair-remoto-zz", `\\.\pipe\outro`, "reipair-remoto-" + strings.Repeat("g", 32)} {
		if _, err := Conectar(n); err == nil {
			t.Errorf("%q deveria ser recusado", n)
		}
	}
}

func abrirClienteTeste(t *testing.T, nome string) windows.Handle {
	t.Helper()
	pn, _ := windows.UTF16PtrFromString(prefixoPipe + nome)
	// Entre uma conexao e outra o pipe fica "ocupado" ate o servidor chamar ConnectNamedPipe de novo: o cliente real tambem tenta mais de uma vez.
	for i := 0; i < 100; i++ {
		h, err := windows.CreateFile(pn, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING,
			windows.FILE_FLAG_OVERLAPPED|windows.SECURITY_SQOS_PRESENT|windows.SECURITY_IDENTIFICATION, 0)
		if err == nil {
			return h
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("nao consegui conectar ao pipe")
	return 0
}

// A7: o usuario alvo tem so leitura e escrita (GRGW), nunca controle total; SYSTEM segue com GA.
func TestPipeDoUsuarioNaoTemControleTotal(t *testing.T) {
	s := sddlDoPipe("S-1-5-21-1-2-3-1001")
	if !strings.Contains(s, "(A;;GRGW;;;S-1-5-21-1-2-3-1001)") || strings.Contains(s, "GA;;;S-1-5-21") || !strings.Contains(s, "(A;;GA;;;SY)") {
		t.Fatalf("sddl: %s", s)
	}
}

// A4: um unico pipe atende varias conexoes seguidas e o nome nunca fica livre entre elas.
func TestPipeReutilizavelAtendeVariasConexoes(t *testing.T) {
	nome, _ := NovoNome()
	p, err := NovoPipeReutilizavel(nome, meuSID(t))
	if err != nil {
		t.Fatal(err)
	}
	defer p.Fechar()
	for i := 0; i < 3; i++ {
		res := make(chan error, 1)
		go func() {
			rw, err := p.AceitarSe(context.Background(), 5*time.Second, func(uint32) error { return nil })
			if err != nil {
				res <- err
				return
			}
			buf := make([]byte, 5)
			if _, err := io.ReadFull(rw, buf); err != nil || string(buf) != "ola!!" {
				res <- errors.New("leitura do servidor")
				return
			}
			_, err = rw.Write([]byte("ok"))
			rw.Close() // desconecta; o pipe continua nosso
			res <- err
		}()
		h := abrirClienteTeste(t, nome)
		cli := EmbrulharCliente(h)
		if _, err := cli.Write([]byte("ola!!")); err != nil {
			t.Fatal(err)
		}
		b := make([]byte, 2)
		if _, err := io.ReadFull(cli, b); err != nil || string(b) != "ok" {
			t.Fatalf("conexao %d: %q %v", i, b, err)
		}
		if err := <-res; err != nil {
			t.Fatalf("conexao %d: %v", i, err)
		}
		if n, err := cli.Read(make([]byte, 1)); err != io.EOF {
			t.Fatalf("depois do Close do servidor o cliente deve ver EOF: %d %v", n, err)
		}
		cli.Close()
		// o nome continua ocupado por nos: ninguem consegue cria-lo entre uma conexao e outra
		if q, err := NovoPipe(nome, ""); err == nil {
			q.Fechar()
			t.Fatal("o nome do pipe ficou livre entre duas conexoes")
		}
	}
}

// A6: Close de OUTRA goroutine com Read pendente nao trava e nao fecha o handle debaixo da leitura.
func TestCloseDeOutraGoroutineLiberaLeituraPendente(t *testing.T) {
	nome, _ := NovoNome()
	p, err := NovoPipeReutilizavel(nome, meuSID(t))
	if err != nil {
		t.Fatal(err)
	}
	defer p.Fechar()
	conn := make(chan io.ReadWriteCloser, 1)
	go func() {
		rw, err := p.AceitarSe(context.Background(), 5*time.Second, func(uint32) error { return nil })
		if err != nil {
			conn <- nil
			return
		}
		conn <- rw
	}()
	cli := EmbrulharCliente(abrirClienteTeste(t, nome))
	defer cli.Close()
	rw := <-conn
	if rw == nil {
		t.Fatal("nao aceitou")
	}
	leu := make(chan error, 1)
	go func() { _, err := rw.Read(make([]byte, 16)); leu <- err }() // ninguem escreve: fica pendente
	time.Sleep(100 * time.Millisecond)
	fechou := make(chan struct{})
	go func() { rw.Close(); close(fechou) }()
	select {
	case err := <-leu:
		if err != io.EOF {
			t.Fatalf("Read pendente deveria terminar com EOF, veio %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Close de outra goroutine nao liberou o Read pendente")
	}
	select {
	case <-fechou:
	case <-time.After(3 * time.Second):
		t.Fatal("Close travou")
	}
	if _, err := rw.Write([]byte("x")); err == nil {
		t.Fatal("escreveu depois do Close")
	}
	// o mesmo pipe aceita a conexao seguinte
	go func() {
		rw2, err := p.AceitarSe(context.Background(), 5*time.Second, func(uint32) error { return nil })
		if err == nil {
			rw2.Close()
		}
		conn <- rw2
	}()
	cli2 := EmbrulharCliente(abrirClienteTeste(t, nome))
	defer cli2.Close()
	if <-conn == nil {
		t.Fatal("segunda conexao nao foi aceita")
	}
}

// Um cliente que conecta e nao e aprovado por valida e desconectado, e o MESMO pipe segue servindo.
func TestPipeReutilizavelRecusaEContinua(t *testing.T) {
	nome, _ := NovoNome()
	p, err := NovoPipeReutilizavel(nome, meuSID(t))
	if err != nil {
		t.Fatal(err)
	}
	defer p.Fechar()
	res := make(chan error, 1)
	go func() {
		_, err := p.AceitarSe(context.Background(), 5*time.Second, func(uint32) error { return errors.New("nao") })
		res <- err
	}()
	cli := EmbrulharCliente(abrirClienteTeste(t, nome))
	if err := <-res; err == nil {
		t.Fatal("deveria recusar")
	}
	cli.Close()
	go func() {
		rw, err := p.AceitarSe(context.Background(), 5*time.Second, func(uint32) error { return nil })
		if err == nil {
			rw.Close()
		}
		res <- err
	}()
	cli2 := EmbrulharCliente(abrirClienteTeste(t, nome))
	defer cli2.Close()
	if err := <-res; err != nil {
		t.Fatal(err)
	}
}

// R4: um segundo Close (ou concorrente) so volta depois que o primeiro terminou aoFechar; nunca deixa o chamador seguir com o pipe ainda conectado.
func TestSegundoCloseEsperaAoFechar(t *testing.T) {
	var terminou atomic.Bool
	e := &esAssincrona{aoFechar: func() { time.Sleep(200 * time.Millisecond); terminou.Store(true) }}
	primeiro := make(chan struct{})
	go func() { e.Close(); close(primeiro) }()
	time.Sleep(50 * time.Millisecond) // o primeiro ja entrou e esta dentro de aoFechar
	e.Close()
	if !terminou.Load() {
		t.Fatal("o segundo Close voltou antes de aoFechar terminar")
	}
	<-primeiro
	e.Close() // idempotente depois de fechado
}

//go:build windows

package canal

import (
	"context"
	"os"
	"strings"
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

package canal

import (
	"context"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

type verifFalso struct {
	mu       sync.Mutex
	certa    string
	erros    int
	chamadas int
	limite   int
}

func (v *verifFalso) Conferir(senha, totp string) Resultado {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.chamadas++
	if senha == v.certa && totp == "123456" {
		return Resultado{OK: true}
	}
	v.erros++
	if v.erros >= v.limite {
		return Resultado{Bloqueado: true, BloqueadoAte: time.Unix(1_800_000_900, 0)}
	}
	return Resultado{Restantes: v.limite - v.erros}
}

type relFalso struct {
	mu            sync.Mutex
	erradas, cert int
}

func (r *relFalso) SenhaErrada() { r.mu.Lock(); r.erradas++; r.mu.Unlock() }
func (r *relFalso) SenhaCerta()  { r.mu.Lock(); r.cert++; r.mu.Unlock() }

var cfg = Config{Sessao: "sess-0001-aaaa", Ticket: "rr1.payload.assinatura-bem-longa", Sinal: "wss://reipair-remoto-sinal.reipairconsulting.workers.dev/ws",
	DispositivoID: "d1", Entrada: true, TelaPreta: true, ExigeTOTP: true}

func par(t *testing.T, v Verificador, rel Relator, autenticou func()) (*Cliente, <-chan error, func()) {
	t.Helper()
	srv, cli := net.Pipe()
	fim := make(chan error, 1)
	ctx, cancel := context.WithCancel(context.Background())
	go func() { fim <- Atender(ctx, srv, cfg, v, rel, autenticou) }()
	return NovoCliente(cli), fim, func() { cancel(); cli.Close(); srv.Close() }
}

func TestConfigChegaPeloCanalENaoPorArgv(t *testing.T) {
	c, _, fechar := par(t, &verifFalso{certa: "s", limite: 5}, &relFalso{}, nil)
	defer fechar()
	got, err := c.LerConfig()
	if err != nil || got != cfg {
		t.Fatalf("config: %+v %v", got, err)
	}
}

func TestFluxoSenhaErradaDepoisCerta(t *testing.T) {
	rel := &relFalso{}
	autenticou := make(chan struct{}, 2)
	c, _, fechar := par(t, &verifFalso{certa: "senha-boa", limite: 5}, rel, func() { autenticou <- struct{}{} })
	defer fechar()
	if _, err := c.LerConfig(); err != nil {
		t.Fatal(err)
	}
	r, err := c.Conferir("errada", "123456")
	if err != nil || r.OK || r.Restantes != 4 {
		t.Fatalf("errada: %+v %v", r, err)
	}
	select {
	case <-autenticou:
		t.Fatal("nao pode autenticar com senha errada")
	default:
	}
	r, err = c.Conferir("senha-boa", "123456")
	if err != nil || !r.OK {
		t.Fatalf("certa: %+v %v", r, err)
	}
	<-autenticou
	// Depois de autenticado, conferir de novo so repete ok (e nao chama o verificador nem o relator).
	r, _ = c.Conferir("qualquer", "")
	if !r.OK {
		t.Fatal("depois de autenticado continua ok")
	}
	if rel.erradas != 1 || rel.cert != 1 {
		t.Fatalf("o servidor deve ser avisado 1 erro e 1 acerto: %+v", rel)
	}
}

func TestBloqueioFechaOCanal(t *testing.T) {
	v := &verifFalso{certa: "s", limite: 2}
	c, fim, fechar := par(t, v, &relFalso{}, nil)
	defer fechar()
	_, _ = c.LerConfig()
	_, _ = c.Conferir("x", "")
	r, err := c.Conferir("y", "")
	if err != nil || !r.Bloqueado || r.BloqueadoAte.Unix() != 1_800_000_900 {
		t.Fatalf("bloqueio: %+v %v", r, err)
	}
	select {
	case err := <-fim:
		if err == nil || !strings.Contains(err.Error(), "bloqueado") {
			t.Fatalf("Atender deveria sair por bloqueio: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("o canal nao fechou apos o bloqueio")
	}
}

func TestLimiteDeTentativasPorCanal(t *testing.T) {
	v := &verifFalso{certa: "s", limite: 1000}
	c, fim, fechar := par(t, v, &relFalso{}, nil)
	defer fechar()
	_, _ = c.LerConfig()
	for i := 0; i < MaxTentativasPorCanal; i++ {
		if _, err := c.Conferir("x", ""); err != nil {
			t.Fatalf("tentativa %d: %v", i, err)
		}
	}
	go func() { _, _ = c.Conferir("x", "") }()
	select {
	case err := <-fim:
		if err == nil {
			t.Fatal("deveria falhar por tentativas demais")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("o canal deveria fechar")
	}
	if v.chamadas != MaxTentativasPorCanal {
		t.Fatalf("o verificador nao pode ser chamado alem do limite: %d", v.chamadas)
	}
}

func TestMensagemGrandeEVersaoErradaSaoRecusadas(t *testing.T) {
	srv, cli := net.Pipe()
	defer cli.Close()
	fim := make(chan error, 1)
	go func() { fim <- Atender(context.Background(), srv, cfg, &verifFalso{limite: 5}, &relFalso{}, nil) }()
	buf := make([]byte, 4096)
	_, _ = cli.Read(buf) // descarta a config
	go func() { _, _ = cli.Write([]byte(strings.Repeat("a", TamanhoMaxLinha+10) + "\n")) }()
	if err := <-fim; err == nil {
		t.Fatal("mensagem grande demais deveria derrubar o canal")
	}
	srv2, cli2 := net.Pipe()
	defer cli2.Close()
	go func() { fim <- Atender(context.Background(), srv2, cfg, &verifFalso{limite: 5}, &relFalso{}, nil) }()
	_, _ = cli2.Read(buf)
	go func() { _, _ = cli2.Write([]byte(`{"v":9,"tipo":"conferir"}` + "\n")) }()
	if err := <-fim; err == nil {
		t.Fatal("versao desconhecida deveria derrubar o canal")
	}
}

func TestNovoNomeUnico(t *testing.T) {
	a, _ := NovoNome()
	b, _ := NovoNome()
	if a == b || len(a) != len("reipair-remoto-")+32 {
		t.Fatalf("nomes: %s %s", a, b)
	}
}

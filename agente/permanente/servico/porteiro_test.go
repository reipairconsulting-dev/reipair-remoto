package servico

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/reipair/reipair-remoto/agente/ajudante"
	"github.com/reipair/reipair-remoto/agente/backend"
	"github.com/reipair/reipair-remoto/agente/permanente/lancador"
	"github.com/reipair/reipair-remoto/agente/permanente/servidor"
)

const (
	computadorTeste = "11111111-1111-4111-8111-111111111111"
	sidUsuarioTeste = "S-1-5-21-1-2-3-1001"
)

// pedidoAssinado gera chave e pedido de verdade (o Autorizador e o real, para provar o "pedido repetido").
func pedidoAssinado(t *testing.T, agora time.Time, nonceByte byte) (map[string]string, json.RawMessage) {
	t.Helper()
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	p := servidor.Pedido{Kid: "k1", Computador: computadorTeste, IDPublico: "123456789",
		Sessao: "22222222-2222-4222-8222-222222222222", LojaID: "33333333-3333-4333-8333-333333333333", Loja: "Loja X", Tecnico: "Tec",
		Modo: "com_aceite", Perfil: "controle=1", Nonce: base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{nonceByte}, 32)),
		Emitido: agora.Unix() - 5, Expira: agora.Unix() + 55}
	m, err := p.Mensagem()
	if err != nil {
		t.Fatal(err)
	}
	p.Assinatura = base64.RawURLEncoding.EncodeToString(ed25519.Sign(priv, m))
	carga, _ := json.Marshal(ajudante.Ola{Pedido: p, Avisos: true})
	return map[string]string{"k1": base64.RawURLEncoding.EncodeToString(pub)}, carga
}

// pipeLocalFalso entrega, a cada AceitarSe, a ponta do servico de um net.Pipe.
type pipeLocalFalso struct {
	fecho  chan struct{}
	um     sync.Once
	canais chan io.ReadWriteCloser
}

func (p *pipeLocalFalso) AceitarSe(ctx context.Context, _ time.Duration, valida func(uint32) error) (io.ReadWriteCloser, error) {
	select {
	case c := <-p.canais:
		if err := valida(77); err != nil {
			c.Close()
			return nil, err
		}
		return c, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-p.fecho:
		return nil, errors.New("pipe fechado")
	}
}
func (p *pipeLocalFalso) Fechar() { p.um.Do(func() { close(p.fecho) }) }

type cenarioPorteiro struct {
	p     *Porteiro
	l     *lancadorFalso
	ctrl  *canalFalso
	aut   *ajudante.Autorizador
	carga json.RawMessage
}

func novoPorteiro(t *testing.T) *cenarioPorteiro {
	t.Helper()
	agora := time.Now()
	pubs, carga := pedidoAssinado(t, agora, 7)
	dir := filepath.Join(`C:\`, "Program Files", "ReiPair Remoto")
	if filepath.Separator == '/' {
		dir = "/opt/rp"
	}
	l := &lancadorFalso{}
	ctrl := novoCanalFalso(true)
	aut := &ajudante.Autorizador{Publicas: pubs, Folga: ajudante.FolgaLancamento, Duracao: ajudante.DuracaoMaximaBackend}
	p := &Porteiro{
		Lancador: l, DirInstalacao: dir, Exe: ExeDoAjudante(dir),
		AbrirControle:    func() (CanalLocal, error) { return ctrl, nil },
		NomePipePrograma: func() (string, error) { return "reipair-remoto-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", nil },
		ConferirCliente:  func(uint32, uint32) error { return nil },
		Autorizador:      aut,
		Computador:       func(string) (string, error) { return computadorTeste, nil },
		PrazoPronto:      time.Second,
	}
	return &cenarioPorteiro{p: p, l: l, ctrl: ctrl, aut: aut, carga: carga}
}

var alvoTeste = ajudante.Alvo{Sessao: 1, SID: sidUsuarioTeste, Ok: true}

// conectar liga um "programa" a atender(); devolve a ponta do programa e um canal que fecha quando atender volta.
func (c *cenarioPorteiro) conectar(ctx context.Context) (io.ReadWriteCloser, <-chan struct{}) {
	srv, cli := net.Pipe()
	feito := make(chan struct{})
	go func() { defer close(feito); c.p.atender(ctx, srv, 77, alvoTeste) }()
	return cli, feito
}

func (c *cenarioPorteiro) ola(cli io.Writer) {
	go func() { _ = backend.Escrever(cli, backend.Msg{T: backend.TOla, Carga: c.carga}) }() // net.Pipe e sem buffer: quem recusa sem ler o Ola nao pode travar o teste
}

// backendFalso faz o papel do backend no pipe de controle: le a config e responde pronto (ou erro).
func (c *cenarioPorteiro) backendFalso(t *testing.T, responder backend.Msg) <-chan backend.Msg {
	t.Helper()
	cfg := make(chan backend.Msg, 1)
	go func() {
		crw := <-c.ctrl.cliente
		l := backend.NovoLeitor(crw)
		m, err := l.Ler()
		if err != nil {
			return
		}
		cfg <- m
		_ = backend.Escrever(crw, responder)
	}()
	return cfg
}

func lerDoPorteiro(t *testing.T, cli io.Reader) backend.Msg {
	t.Helper()
	m, err := backend.NovoLeitor(cli).Ler()
	if err != nil {
		t.Fatalf("resposta do porteiro: %v", err)
	}
	return m
}

func TestPorteiroCaminhoFelizLancaBackendComoSistemaEEntregaConfig(t *testing.T) {
	c := novoPorteiro(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cfg := c.backendFalso(t, backend.Msg{T: backend.TPronto})
	cli, feito := c.conectar(ctx)
	c.ola(cli)
	resp := lerDoPorteiro(t, cli)
	if resp.T != backend.TPronto || resp.PidBackend != 4242 || resp.Pipe != "reipair-remoto-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" {
		t.Fatalf("resposta: %+v", resp)
	}
	m := <-cfg
	if m.T != backend.TConfig || m.PidPrograma != 77 || m.Sid != sidUsuarioTeste || m.Pipe != resp.Pipe || len(m.Carga) == 0 {
		t.Fatalf("config do backend: %+v", m)
	}
	if len(c.l.pedidos) != 1 {
		t.Fatalf("lancamentos: %d", len(c.l.pedidos))
	}
	ped := c.l.pedidos[0]
	if ped.Modo != lancador.ModoSistema || len(ped.Args) != 2 || ped.Args[0] != ArgBackend || ped.Args[1] != "-canal="+c.ctrl.Nome() {
		t.Fatalf("pedido de lancamento: %+v", ped)
	}
	// O programa fecha o pipe (acabou ou caiu): o porteiro derruba o backend.
	_ = cli.Close()
	select {
	case <-feito:
	case <-time.After(3 * time.Second):
		t.Fatal("o porteiro nao reagiu ao fechamento do pipe do programa")
	}
	select {
	case <-c.l.proc.encerrou:
	default:
		t.Fatal("o backend deveria ter sido encerrado")
	}
}

func TestPorteiroPedidoRepetidoOutroComputadorSemVinculoOcupadoEIntegridade(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	motivo := func(c *cenarioPorteiro) string {
		cli, feito := c.conectar(ctx)
		c.ola(cli)
		m := lerDoPorteiro(t, cli)
		<-feito
		cli.Close()
		if m.T != backend.TRecusado {
			t.Fatalf("deveria recusar: %+v", m)
		}
		return m.Erro
	}
	t.Run("pedido repetido", func(t *testing.T) {
		c := novoPorteiro(t)
		cfg := c.backendFalso(t, backend.Msg{T: backend.TPronto})
		cli, feito := c.conectar(ctx)
		c.ola(cli)
		_ = lerDoPorteiro(t, cli)
		<-cfg
		_ = cli.Close()
		<-feito
		c.l.pedidos = nil
		if got := motivo(c); got != "nao_autorizado" {
			t.Fatalf("o mesmo pedido assinado nao vale duas vezes: %q", got)
		}
		if len(c.l.pedidos) != 0 {
			t.Fatal("nada pode ser lancado")
		}
	})
	t.Run("computador vinculado e outro", func(t *testing.T) {
		c := novoPorteiro(t)
		c.p.Computador = func(string) (string, error) { return "99999999-9999-4999-8999-999999999999", nil }
		if got := motivo(c); got != "nao_autorizado" {
			t.Fatalf("%q", got)
		}
	})
	t.Run("sem vinculo", func(t *testing.T) {
		c := novoPorteiro(t)
		c.p.Computador = func(string) (string, error) { return "", ajudante.ErrSemVinculo }
		if got := motivo(c); got != "sem_vinculo" {
			t.Fatalf("%q", got)
		}
	})
	t.Run("integridade falhou", func(t *testing.T) {
		c := novoPorteiro(t)
		c.p.ConferirIntegridade = func() error { return errors.New("exe adulterado") }
		if got := motivo(c); got != "instalacao_nao_confiavel" {
			t.Fatalf("%q", got)
		}
		if len(c.l.pedidos) != 0 {
			t.Fatal("com integridade falha nada e lancado")
		}
	})
	t.Run("ocupado", func(t *testing.T) {
		c := novoPorteiro(t)
		cfg := c.backendFalso(t, backend.Msg{T: backend.TPronto})
		cli1, feito1 := c.conectar(ctx)
		c.ola(cli1)
		_ = lerDoPorteiro(t, cli1)
		<-cfg
		if got := motivo(c); got != "ocupado" { // segundo programa enquanto o primeiro tem backend
			t.Fatalf("%q", got)
		}
		if len(c.l.pedidos) != 1 {
			t.Fatalf("so um backend por vez: %d", len(c.l.pedidos))
		}
		cli1.Close()
		<-feito1
	})
	t.Run("backend recusa", func(t *testing.T) {
		c := novoPorteiro(t)
		c.backendFalso(t, backend.Msg{T: backend.TErro, Erro: "recusado"})
		if got := motivo(c); got != "falha_ao_lancar" {
			t.Fatalf("%q", got)
		}
	})
	t.Run("falha ao lancar", func(t *testing.T) {
		c := novoPorteiro(t)
		c.l.err = errors.New("sem token")
		if got := motivo(c); got != "falha_ao_lancar" {
			t.Fatalf("%q", got)
		}
	})
}

func TestPorteiroDerrubaOBackendNaTrocaDeAlvoENaParada(t *testing.T) {
	for _, nome := range []string{"troca de usuario", "parada do servico"} {
		t.Run(nome, func(t *testing.T) {
			c := novoPorteiro(t)
			pipe := &pipeLocalFalso{fecho: make(chan struct{}), canais: make(chan io.ReadWriteCloser, 1)}
			var sids []string
			c.p.AbrirPorteiro = func(sid string) (PipeLocal, error) {
				sids = append(sids, sid)
				if len(sids) > 1 { // pipe novo para o usuario novo
					return &pipeLocalFalso{fecho: make(chan struct{}), canais: make(chan io.ReadWriteCloser, 1)}, nil
				}
				return pipe, nil
			}
			c.p.Passo() // abre o pipe do porteiro para o usuario do console
			cfg := c.backendFalso(t, backend.Msg{T: backend.TPronto})
			srv, cli := net.Pipe()
			pipe.canais <- srv
			c.ola(cli)
			if m := lerDoPorteiro(t, cli); m.T != backend.TPronto {
				t.Fatalf("%+v", m)
			}
			<-cfg
			if nome == "troca de usuario" {
				c.l.sidTroca("S-1-5-21-9-9-9-1002")
				c.p.Passo()
				if len(sids) != 2 || sids[0] != "S-1-5-21-1-2-3-1001" || sids[1] != "S-1-5-21-9-9-9-1002" {
					t.Fatalf("pipes do porteiro: %v", sids)
				}
			} else {
				c.p.Parar()
			}
			select {
			case <-c.l.proc.encerrou:
			case <-time.After(3 * time.Second):
				t.Fatal("o backend nao foi derrubado")
			}
			cli.Close()
		})
	}
}

// I5: o alvo (sessao do console + usuario) pode mudar durante as conferencias. Logo antes de lancar e antes do "pronto" o porteiro confere de novo
// (sem bloquear) e aborta se o alvo mudou, o contexto acabou ou veio pedido de queda.
func TestPorteiroAbortaSeOAlvoMudaAntesDeLancarOuAntesDoPronto(t *testing.T) {
	t.Run("alvo mudou antes de lancar", func(t *testing.T) {
		c := novoPorteiro(t)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		c.l.sidTroca("S-1-5-21-9-9-9-1002") // outro usuario assumiu o console durante as conferencias
		cli, feito := c.conectar(ctx)
		c.ola(cli)
		if m := lerDoPorteiro(t, cli); m.T != backend.TRecusado || m.Erro != "sessao_mudou" {
			t.Fatalf("resposta: %+v", m)
		}
		<-feito
		if len(c.l.pedidos) != 0 {
			t.Fatalf("nenhum backend pode ser lancado para o alvo antigo: %d", len(c.l.pedidos))
		}
	})
	t.Run("contexto acabou antes de lancar", func(t *testing.T) {
		c := novoPorteiro(t)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		cli, feito := c.conectar(ctx)
		c.ola(cli)
		if m := lerDoPorteiro(t, cli); m.T != backend.TRecusado || m.Erro != "sessao_mudou" {
			t.Fatalf("resposta: %+v", m)
		}
		<-feito
		if len(c.l.pedidos) != 0 {
			t.Fatalf("lancamentos: %d", len(c.l.pedidos))
		}
	})
	t.Run("alvo mudou depois de lancar e antes do pronto", func(t *testing.T) {
		c := novoPorteiro(t)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go func() { // backend falso: ao ler a config o console troca de usuario, e so entao ele responde "pronto"
			crw := <-c.ctrl.cliente
			if _, err := backend.NovoLeitor(crw).Ler(); err != nil {
				return
			}
			c.l.sidTroca("S-1-5-21-9-9-9-1002")
			_ = backend.Escrever(crw, backend.Msg{T: backend.TPronto})
		}()
		cli, feito := c.conectar(ctx)
		c.ola(cli)
		if m := lerDoPorteiro(t, cli); m.T != backend.TRecusado || m.Erro != "sessao_mudou" {
			t.Fatalf("o pronto nao pode ser entregue para o alvo antigo: %+v", m)
		}
		<-feito
		select {
		case <-c.l.proc.encerrou:
		default:
			t.Fatal("o backend lancado deveria ter sido derrubado")
		}
	})
}

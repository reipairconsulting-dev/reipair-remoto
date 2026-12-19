package servico

import (
	"context"
	"errors"
	"io"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/reipair/reipair-remoto/agente/permanente/canal"
	"github.com/reipair/reipair-remoto/agente/permanente/conta"
	"github.com/reipair/reipair-remoto/agente/permanente/destinos"
	"github.com/reipair/reipair-remoto/agente/permanente/lancador"
)

// ---- dublês ----

type procFalso struct {
	pid      uint32
	sai      chan uint32
	encerrou chan struct{}
	once     sync.Once
}

func novoProc() *procFalso {
	return &procFalso{pid: 4242, sai: make(chan uint32, 1), encerrou: make(chan struct{})}
}
func (p *procFalso) PID() uint32 { return p.pid }
func (p *procFalso) Esperar(parar <-chan struct{}) (uint32, bool) {
	select {
	case c := <-p.sai:
		return c, true
	case <-p.encerrou:
		return 0, false
	case <-parar:
		return 0, false
	}
}
func (p *procFalso) Encerrar() error { p.once.Do(func() { close(p.encerrou) }); return nil }
func (p *procFalso) Fechar()         { _ = p.Encerrar() }

type lancadorFalso struct {
	mu      sync.Mutex
	pedidos []lancador.Pedido
	proc    *procFalso
	err     error
	sidErr  error
	sid     string
}

func (l *lancadorFalso) SessaoAtiva() (uint32, bool) { return 1, true }
func (l *lancadorFalso) SidDoAlvo(lancador.Modo) (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.sid != "" {
		return l.sid, l.sidErr
	}
	return "S-1-5-21-1-2-3-1001", l.sidErr
}

// sidTroca muda o usuario logado no console (troca de usuario).
func (l *lancadorFalso) sidTroca(sid string) { l.mu.Lock(); l.sid = sid; l.mu.Unlock() }
func (l *lancadorFalso) Iniciar(p lancador.Pedido) (lancador.Processo, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.err != nil {
		return nil, l.err
	}
	l.pedidos = append(l.pedidos, p)
	l.proc = novoProc()
	return l.proc, nil
}

// canalFalso entrega, no Aceitar, a ponta do servico de um net.Pipe; o teste fala pela outra ponta.
type canalFalso struct {
	nome    string
	cliente chan io.ReadWriteCloser
	aceita  bool
}

func novoCanalFalso(aceita bool) *canalFalso {
	return &canalFalso{nome: "reipair-remoto-0123456789abcdef0123456789abcdef", cliente: make(chan io.ReadWriteCloser, 1), aceita: aceita}
}
func (c *canalFalso) Nome() string { return c.nome }
func (c *canalFalso) Aceitar(ctx context.Context, pid uint32, prazo time.Duration) (io.ReadWriteCloser, error) {
	if !c.aceita {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(prazo):
			return nil, errors.New("nao conectou")
		}
	}
	srv, cli := net.Pipe()
	c.cliente <- cli
	return srv, nil
}
func (c *canalFalso) Fechar() {}

type verifFalso struct{ certa string }

func (v verifFalso) Conferir(senha, totp string) canal.Resultado {
	if senha == v.certa {
		return canal.Resultado{OK: true}
	}
	return canal.Resultado{Restantes: 4}
}

type relFalso struct {
	mu       sync.Mutex
	err, cer int
}

func (r *relFalso) SenhaErrada() { r.mu.Lock(); r.err++; r.mu.Unlock() }
func (r *relFalso) SenhaCerta()  { r.mu.Lock(); r.cer++; r.mu.Unlock() }

type ctxGerente struct {
	g   *Gerente
	l   *lancadorFalso
	can *canalFalso
	rel *relFalso
}

func novoGerente(t *testing.T, info conta.Info, infoErr error) *ctxGerente {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "ReiPair Remoto")
	l := &lancadorFalso{}
	can := novoCanalFalso(true)
	rel := &relFalso{}
	g := &Gerente{
		Lancador: l, DirInstalacao: dir, ExeCaptura: filepath.Join(dir, "agente.exe"),
		SinalURL: "wss://reipair-remoto-sinal.reipairconsulting.workers.dev/ws",
		Info:     func() (conta.Info, error) { return info, infoErr },
		AbrirCanal: func(sid string) (CanalLocal, error) {
			if !strings.HasPrefix(sid, "S-1-5-") {
				t.Errorf("SID alvo estranho: %s", sid)
			}
			return can, nil
		},
		Verificador: verifFalso{certa: "senha-boa"}, Relator: rel,
		PrazoAutenticacao: 300 * time.Millisecond, PrazoConexao: 300 * time.Millisecond,
	}
	return &ctxGerente{g: g, l: l, can: can, rel: rel}
}

const ticketOK = "rr1.abcdefghijklmnopqrstuvwxyz0123456789-_.assinatura"

func pedidoOK() Msg {
	return Msg{V: 1, Tipo: TipoPedidoSessao, Sessao: "sess-0001-aaaa", Ticket: ticketOK, Perfil: &Perfil{Controle: true}}
}

// ---- Gerente ----

func TestGerenteNaoPoeSegredoNemUrlNaLinhaDeComando(t *testing.T) {
	c := novoGerente(t, conta.Info{DispositivoID: "d1", TOTPAtivo: true}, nil)
	if r := c.g.Iniciar(pedidoOK()); !r.Aceito {
		t.Fatalf("pedido valido recusado: %+v", r)
	}
	args := strings.Join(c.l.pedidos[0].Args, " ")
	if strings.Contains(args, ticketOK) || strings.Contains(args, "rr1") || strings.Contains(args, "wss://") || strings.Contains(args, "-ticket") || strings.Contains(args, "-sinal") {
		t.Fatalf("B5: ticket/sinal nao podem ir por argv: %s", args)
	}
	quer := "-sessao-permanente -canal=" + c.can.nome + " -entrada"
	if args != quer {
		t.Fatalf("args:\n got %s\nwant %s", args, quer)
	}
	if c.l.pedidos[0].Modo != lancador.ModoUsuario {
		t.Fatal("B3: o modo padrao e ModoUsuario")
	}
	// O ticket, o sinal FIXO e o dispositivo chegam pelo canal local.
	cli := canal.NovoCliente(<-c.can.cliente)
	cfg, err := cli.LerConfig()
	if err != nil || cfg.Ticket != ticketOK || cfg.Sinal != c.g.SinalURL || cfg.DispositivoID != "d1" || !cfg.Entrada || !cfg.ExigeTOTP {
		t.Fatalf("config pelo canal: %+v %v", cfg, err)
	}
	c.g.EncerrarTudo("cliente_encerrou")
}

func TestGerenteSenhaConfirmadaPeloCanalEAvisaOServidor(t *testing.T) {
	c := novoGerente(t, conta.Info{DispositivoID: "d1"}, nil)
	if r := c.g.Iniciar(pedidoOK()); !r.Aceito {
		t.Fatal(r)
	}
	cli := canal.NovoCliente(<-c.can.cliente)
	_, _ = cli.LerConfig()
	if r, err := cli.Conferir("errada", ""); err != nil || r.OK {
		t.Fatalf("errada: %+v %v", r, err)
	}
	if r, err := cli.Conferir("senha-boa", ""); err != nil || !r.OK {
		t.Fatalf("certa: %+v %v", r, err)
	}
	time.Sleep(500 * time.Millisecond) // passa do PrazoAutenticacao: autenticada nao pode cair
	if !c.g.Ocupado() {
		t.Fatal("a sessao autenticada nao pode ser derrubada pelo prazo")
	}
	if c.rel.err != 1 || c.rel.cer != 1 {
		t.Fatalf("avisos ao servidor: %+v", c.rel)
	}
	c.g.EncerrarTudo("cliente_encerrou")
}

func TestGerenteDerrubaQuemNaoConfirmaASenhaNoPrazo(t *testing.T) {
	c := novoGerente(t, conta.Info{DispositivoID: "d1"}, nil)
	avisos := make(chan Msg, 2)
	c.g.DefinirNotificar(func(m Msg) { avisos <- m })
	if r := c.g.Iniciar(pedidoOK()); !r.Aceito {
		t.Fatal(r)
	}
	cli := canal.NovoCliente(<-c.can.cliente)
	_, _ = cli.LerConfig() // conecta mas nunca manda a senha
	select {
	case m := <-avisos:
		if m.Motivo != "senha_nao_confirmada" {
			t.Fatalf("motivo: %+v", m)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("B7: o filho sem senha confirmada tem que ser derrubado")
	}
	select {
	case <-c.l.proc.encerrou:
	case <-time.After(time.Second):
		t.Fatal("o processo de captura nao foi derrubado")
	}
}

func TestGerenteDerrubaSeOFilhoNaoConectaAoCanal(t *testing.T) {
	c := novoGerente(t, conta.Info{DispositivoID: "d1"}, nil)
	c.can.aceita = false
	avisos := make(chan Msg, 2)
	c.g.DefinirNotificar(func(m Msg) { avisos <- m })
	if r := c.g.Iniciar(pedidoOK()); !r.Aceito {
		t.Fatal(r)
	}
	select {
	case m := <-avisos:
		if m.Motivo != "canal_local_falhou" {
			t.Fatalf("motivo: %+v", m)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("sem canal, a sessao tem que cair")
	}
}

func TestGerenteUmaSessaoPorDispositivo(t *testing.T) {
	c := novoGerente(t, conta.Info{DispositivoID: "d1"}, nil)
	if r := c.g.Iniciar(pedidoOK()); !r.Aceito {
		t.Fatal(r)
	}
	p2 := pedidoOK()
	p2.Sessao = "sess-0002-bbbb"
	if r := c.g.Iniciar(p2); r.Aceito || r.Erro != ErroOcupado {
		t.Fatalf("segunda sessao deveria ser recusada: %+v", r)
	}
	if len(c.l.pedidos) != 1 {
		t.Fatal("nao pode lancar a segunda captura")
	}
	c.g.EncerrarTudo("cliente_encerrou")
}

func TestGerenteRecusas(t *testing.T) {
	futuro := time.Now().Add(time.Hour)
	casos := []struct {
		nome string
		info conta.Info
		erro error
		mut  func(*Msg)
		quer string
	}{
		{"sem conta", conta.Info{}, conta.ErrSemConta, nil, ErroSemConta},
		{"bloqueado localmente", conta.Info{BloqueadoAte: futuro}, nil, nil, ErroBloqueado},
		{"ticket com espaco", conta.Info{}, nil, func(m *Msg) { m.Ticket = "tem espaco no ticket valido 123" }, ErroPedidoInvalid},
		{"ticket injetando argumento", conta.Info{}, nil, func(m *Msg) { m.Ticket = "aaaaaaaaaaaaaaaaaaaa -entrada" }, ErroPedidoInvalid},
		{"ticket curto", conta.Info{}, nil, func(m *Msg) { m.Ticket = "curto" }, ErroPedidoInvalid},
		{"sessao invalida", conta.Info{}, nil, func(m *Msg) { m.Sessao = "x" }, ErroPedidoInvalid},
	}
	for _, k := range casos {
		c := novoGerente(t, k.info, k.erro)
		m := pedidoOK()
		if k.mut != nil {
			k.mut(&m)
		}
		if r := c.g.Iniciar(m); r.Aceito || r.Erro != k.quer {
			t.Errorf("%s: esperava erro %s, veio %+v", k.nome, k.quer, r)
		}
		if len(c.l.pedidos) != 0 {
			t.Errorf("%s: nao podia lancar nada", k.nome)
		}
	}
}

func TestGerenteIntegridadeFalhaNaoLanca(t *testing.T) {
	c := novoGerente(t, conta.Info{DispositivoID: "d1"}, nil)
	c.g.ConferirIntegridade = func() error { return errors.New("o exe tem dono estranho") }
	if r := c.g.Iniciar(pedidoOK()); r.Aceito || r.Erro != ErroIntegridade || len(c.l.pedidos) != 0 {
		t.Fatalf("B4: sem integridade nao lanca: %+v", r)
	}
	// Conferida a CADA lancamento: depois de corrigido, passa.
	chamadas := 0
	c.g.ConferirIntegridade = func() error { chamadas++; return nil }
	if r := c.g.Iniciar(pedidoOK()); !r.Aceito || chamadas != 1 {
		t.Fatalf("%+v chamadas=%d", r, chamadas)
	}
	c.g.EncerrarTudo("x")
}

func TestGerentePrivacidadeSoComLojaEDono(t *testing.T) {
	m := pedidoOK()
	m.Perfil = &Perfil{Privacidade: true}
	m.LojaPermitePrivacidade = true

	c := novoGerente(t, conta.Info{TelaPretaPermitida: false}, nil)
	if r := c.g.Iniciar(m); r.Aceito || r.Erro != ErroPrivacidade || len(c.l.pedidos) != 0 {
		t.Fatalf("dono nao permitiu: deveria recusar (%+v)", r)
	}
	c = novoGerente(t, conta.Info{TelaPretaPermitida: true}, nil)
	m2 := m
	m2.LojaPermitePrivacidade = false
	if r := c.g.Iniciar(m2); r.Aceito || r.Erro != ErroPrivacidade {
		t.Fatalf("loja nao permitiu: deveria recusar (%+v)", r)
	}
	if r := c.g.Iniciar(m); !r.Aceito {
		t.Fatalf("loja e dono permitindo: deveria aceitar (%+v)", r)
	}
	if !strings.Contains(strings.Join(c.l.pedidos[0].Args, " "), ArgTelaPreta) {
		t.Fatal("a flag da tela preta deveria ir ao processo de captura")
	}
	c.g.EncerrarTudo("cliente_encerrou")
}

func TestGerenteFalhasDoLancador(t *testing.T) {
	c := novoGerente(t, conta.Info{}, nil)
	c.l.err = lancador.ErrSemSessao
	if r := c.g.Iniciar(pedidoOK()); r.Erro != ErroSemSessao || c.g.Ocupado() {
		t.Fatalf("sem sessao: %+v ocupado=%v", r, c.g.Ocupado())
	}
	c.l.err = errors.New("privilegio")
	if r := c.g.Iniciar(pedidoOK()); r.Erro != ErroLancamento || c.g.Ocupado() {
		t.Fatalf("falha generica: %+v", r)
	}
	c.l.err = nil
	if r := c.g.Iniciar(pedidoOK()); !r.Aceito {
		t.Fatalf("apos a falha deveria aceitar: %+v", r)
	}
	c.g.EncerrarTudo("x")
}

func TestGerenteExeForaDaPastaOuSemExtensaoNaoLanca(t *testing.T) {
	c := novoGerente(t, conta.Info{}, nil)
	c.g.ExeCaptura = filepath.Join(filepath.Dir(c.g.DirInstalacao), "malicioso.exe")
	if r := c.g.Iniciar(pedidoOK()); r.Aceito || len(c.l.pedidos) != 0 {
		t.Fatalf("exe fora da pasta nao pode ser lancado: %+v", r)
	}
	c.g.ExeCaptura = filepath.Join(c.g.DirInstalacao, "agente")
	if r := c.g.Iniciar(pedidoOK()); r.Aceito || len(c.l.pedidos) != 0 {
		t.Fatalf("B14: exe sem extensao nao pode ser lancado: %+v", r)
	}
}

func TestGerenteNotificaFimDaSessaoEMotivo(t *testing.T) {
	c := novoGerente(t, conta.Info{}, nil)
	avisos := make(chan Msg, 4)
	c.g.DefinirNotificar(func(m Msg) { avisos <- m })
	if r := c.g.Iniciar(pedidoOK()); !r.Aceito {
		t.Fatal(r)
	}
	cli := canal.NovoCliente(<-c.can.cliente)
	_, _ = cli.LerConfig()
	_, _ = cli.Conferir("senha-boa", "")
	c.l.proc.sai <- 0 // o processo acaba sozinho com codigo 0
	select {
	case m := <-avisos:
		if m.Tipo != TipoSessaoEncerrada || m.Sessao != "sess-0001-aaaa" || m.Motivo != "agente_fechado" {
			t.Fatalf("aviso: %+v", m)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("sem aviso de fim de sessao")
	}
	// Encerrada pelo servidor: o motivo vem dele e o processo e derrubado.
	if r := c.g.Iniciar(pedidoOK()); !r.Aceito {
		t.Fatal(r)
	}
	if !c.g.Encerrar("sess-0001-aaaa", "duracao_maxima") {
		t.Fatal("encerrar deveria achar a sessao")
	}
	select {
	case m := <-avisos:
		if m.Motivo != "duracao_maxima" {
			t.Fatalf("motivo: %+v", m)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("sem aviso")
	}
	if c.g.Encerrar("sess-9999-zzzz", "x") {
		t.Fatal("sessao inexistente nao deveria encerrar nada")
	}
}

// B9: Encerrar chamado ao mesmo tempo de varias goroutines nao pode dar panico (close duplo).
func TestEncerrarConcorrenteNaoEntraEmPanico(t *testing.T) {
	c := novoGerente(t, conta.Info{}, nil)
	if r := c.g.Iniciar(pedidoOK()); !r.Aceito {
		t.Fatal(r)
	}
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c.g.Encerrar("", "cliente_encerrou")
			c.g.EncerrarTudo("revogado")
		}()
	}
	wg.Wait()
}

// ---- Mensagens ----

func TestDecodificarERecusarVersao(t *testing.T) {
	if _, err := Decodificar([]byte(`{"v":2,"tipo":"x"}`)); err == nil {
		t.Fatal("versao 2 deveria ser recusada")
	}
	if _, err := Decodificar([]byte(`{"v":1}`)); err == nil {
		t.Fatal("sem tipo deveria ser recusada")
	}
	if _, err := Decodificar([]byte(`nao e json`)); err == nil {
		t.Fatal("lixo deveria ser recusado")
	}
	if _, err := Decodificar([]byte(strings.Repeat("a", TamanhoMaxMsg+1))); err == nil {
		t.Fatal("grande demais deveria ser recusado")
	}
	if m, err := Decodificar([]byte(`{"v":1,"tipo":"revogar"}`)); err != nil || m.Tipo != TipoRevogar {
		t.Fatal(err)
	}
	// B5: um campo "sinal" na mensagem de presenca e ignorado (a URL e fixa no binario).
	m, err := Decodificar([]byte(`{"v":1,"tipo":"pedido_sessao","sessao":"sess-0001-aaaa","ticket":"` + ticketOK + `","sinal":"wss://evil.example/ws"}`))
	if err != nil {
		t.Fatal(err)
	}
	c := novoGerente(t, conta.Info{DispositivoID: "d1"}, nil)
	if r := c.g.Iniciar(m); !r.Aceito {
		t.Fatal(r)
	}
	cli := canal.NovoCliente(<-c.can.cliente)
	cfg, _ := cli.LerConfig()
	if strings.Contains(cfg.Sinal, "evil") || cfg.Sinal != c.g.SinalURL {
		t.Fatalf("o sinal tem que ser o fixo: %s", cfg.Sinal)
	}
	c.g.EncerrarTudo("x")
}

func TestCanalWSDeProducaoRecusaHostDeFora(t *testing.T) {
	cw := CanalWS{D: destinos.Destinos{PresencaURL: "wss://evil.example/presenca"}}
	if _, err := cw.Conectar(context.Background()); err == nil {
		t.Fatal("B1: host fora da lista fixa deve ser recusado antes de abrir a conexao")
	}
}

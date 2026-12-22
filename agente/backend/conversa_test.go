package backend

import (
	"context"
	"errors"
	"net"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// uiFalsa e a interface do programa nos testes: nenhuma janela. Registra a ordem em que as chamadas chegaram.
type uiFalsa struct {
	mu      sync.Mutex
	eventos []string

	codigoResp    func(codigo string) bool
	controleResp  func() bool
	senhaResp     func(s, ct string) ResSenha
	assinar       func() ([]byte, error)
	ticket        func(ctx context.Context) (string, error)
	faixaEncerrar func()

	avisoResp func(ativo bool) bool // nulo = true na hora
	faixaOk   *bool                 // nulo = true
	vivoResp  func() bool           // nulo = true
}

// hook devolve uma copia dos ganchos (os testes os trocam enquanto goroutines do servidor ainda leem).
func (u *uiFalsa) hook() uiFalsa {
	u.mu.Lock()
	defer u.mu.Unlock()
	return uiFalsa{codigoResp: u.codigoResp, controleResp: u.controleResp, senhaResp: u.senhaResp, assinar: u.assinar, ticket: u.ticket,
		avisoResp: u.avisoResp, faixaOk: u.faixaOk, vivoResp: u.vivoResp}
}
func (u *uiFalsa) definir(f func(u *uiFalsa)) { u.mu.Lock(); f(u); u.mu.Unlock() }

func (u *uiFalsa) add(s string) { u.mu.Lock(); u.eventos = append(u.eventos, s); u.mu.Unlock() }
func (u *uiFalsa) lista() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]string(nil), u.eventos...)
}
func (u *uiFalsa) Aviso(a, c bool) bool {
	if a && c {
		u.add("aviso:ativo+controle")
	} else if a {
		u.add("aviso:ativo")
	} else {
		u.add("aviso:fora")
	}
	if f := u.hook().avisoResp; f != nil {
		return f(a)
	}
	return true
}
func (u *uiFalsa) Vivo() bool {
	if f := u.hook().vivoResp; f != nil {
		return f()
	}
	return true
}
func (u *uiFalsa) ConfirmarCodigo(c string) bool {
	u.add("codigo:" + c)
	if f := u.hook().codigoResp; f != nil {
		return f(c)
	}
	return true
}
func (u *uiFalsa) ConfirmarControle() bool {
	u.add("controle?")
	if f := u.hook().controleResp; f != nil {
		return f()
	}
	return true
}
func (u *uiFalsa) FaixaSem(loja string, enc func()) (func(), bool) {
	u.add("faixa:" + loja)
	u.mu.Lock()
	u.faixaEncerrar = enc
	u.mu.Unlock()
	ok := true
	if p := u.hook().faixaOk; p != nil {
		ok = *p
	}
	return func() { u.add("faixa-fechada") }, ok
}
func (u *uiFalsa) VerificarSenha(s, ct string) ResSenha {
	u.add("senha")
	if f := u.hook().senhaResp; f != nil {
		return f(s, ct)
	}
	return ResSenha{Res: ResOk}
}
func (u *uiFalsa) Resultado(c bool) {
	if c {
		u.add("resultado:certa")
	} else {
		u.add("resultado:errada")
	}
}
func (u *uiFalsa) AssinarImpressao(sessao, imp string, car int64) ([]byte, error) {
	u.add("assinar:" + sessao + ":" + imp)
	if f := u.hook().assinar; f != nil {
		return f()
	}
	return []byte("assinatura"), nil
}
func (u *uiFalsa) Ticket(ctx context.Context) (string, error) {
	u.add("ticket")
	if f := u.hook().ticket; f != nil {
		return f(ctx)
	}
	return "rr1.novo.ticket", nil
}
func (u *uiFalsa) Estado(t string) { u.add("estado:" + t) }

// dadosEco devolve ao tecnico, com um prefixo, cada quadro que recebe.
type dadosEco struct {
	u      *uiFalsa
	enviar func(bool, []byte) error
}

func (d dadosEco) Receber(b bool, q []byte) { _ = d.enviar(b, append([]byte("eco:"), q...)) }
func (d dadosEco) Fechar()                  { d.u.add("dados-fechado") }
func (u *uiFalsa) Dados(enviar func(bool, []byte) error) Dados {
	u.add("dados-aberto")
	return dadosEco{u, enviar}
}

type conversa struct {
	cli    *Cliente
	srv    *Servidor
	ui     *uiFalsa
	fimSrv chan error
	cancel context.CancelFunc
}

// novaConversa liga um Cliente (backend) a um Servidor (programa) por net.Pipe, ja com o iniciar trocado.
func novaConversa(t *testing.T) *conversa { return novaConversaCom(t, nil, nil) }

// novaConversaCom e novaConversa com a Ui e o Cliente ajustados ANTES do iniciar (prazos curtos, ganchos).
func novaConversaCom(t *testing.T, aUi func(*uiFalsa), aCli func(*Cliente)) *conversa {
	t.Helper()
	a, b := net.Pipe() // a = lado do backend, b = lado do programa
	ui := &uiFalsa{}
	if aUi != nil {
		aUi(ui)
	}
	srv := NovoServidor(b, ui)
	cli := NovoCliente(a)
	if aCli != nil {
		aCli(cli)
	}
	ctx, cancel := context.WithCancel(context.Background())
	c := &conversa{cli: cli, srv: srv, ui: ui, fimSrv: make(chan error, 1), cancel: cancel}
	go func() {
		if err := srv.Iniciar(Msg{Sessao: "sess-1", Ticket: "rr1.primeiro.ticket", Controle: true}); err != nil {
			t.Error(err)
		}
	}()
	ini, err := cli.LerIniciar(2 * time.Second)
	if err != nil {
		t.Fatalf("LerIniciar: %v", err)
	}
	if ini.Sessao != "sess-1" || ini.Ticket != "rr1.primeiro.ticket" || !ini.Controle {
		t.Fatalf("iniciar: %+v", ini)
	}
	go func() { c.fimSrv <- srv.Servir(ctx) }()
	t.Cleanup(func() { cancel(); cli.Fechar(); srv.Fechar() })
	return c
}

func aguardarCond(t *testing.T, cond func() bool, msg string) {
	t.Helper()
	for i := 0; i < 400; i++ {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timeout: %s", msg)
}

func TestConfirmarCodigoSimENao(t *testing.T) {
	c := novaConversa(t)
	if !c.cli.ConfirmarCodigo("123456") {
		t.Fatal("o dono disse sim: deveria ser true")
	}
	c.ui.definir(func(u *uiFalsa) { u.codigoResp = func(string) bool { return false } })
	if c.cli.ConfirmarCodigo("654321") {
		t.Fatal("o dono disse nao: deveria ser false")
	}
	if !c.cli.Confirmar() {
		t.Fatal("segunda pergunta: sim")
	}
	c.ui.definir(func(u *uiFalsa) { u.controleResp = func() bool { return false } })
	if c.cli.Confirmar() {
		t.Fatal("segunda pergunta: nao")
	}
	got := c.ui.lista()
	if len(got) != 4 || got[0] != "codigo:123456" || got[1] != "codigo:654321" {
		t.Fatalf("a Ui recebeu: %v", got)
	}
}

func TestPipeFechadoNoMeioDaPerguntaDevolveFalso(t *testing.T) {
	c := novaConversa(t)
	espera := make(chan struct{})
	c.ui.definir(func(u *uiFalsa) { u.codigoResp = func(string) bool { <-espera; return true } }) // o dono nunca responde
	t.Cleanup(func() { close(espera) })
	res := make(chan bool, 1)
	go func() { res <- c.cli.ConfirmarCodigo("111111") }()
	aguardarCond(t, func() bool { return len(c.ui.lista()) == 1 }, "pergunta chegou ao programa")
	c.srv.Fechar() // o programa caiu
	select {
	case ok := <-res:
		if ok {
			t.Fatal("pipe fechado no meio da pergunta tem de dar false")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("a pergunta ficou presa depois do fim do pipe")
	}
	select {
	case <-c.cli.Fechado():
	case <-time.After(2 * time.Second):
		t.Fatal("Fechado() deveria disparar")
	}
	// Perguntas novas depois do fim: false na hora, sem travar.
	if c.cli.ConfirmarCodigo("222222") || c.cli.Confirmar() {
		t.Fatal("depois do fim tudo e false")
	}
	if _, err := c.cli.Ticket(context.Background()); !errors.Is(err, ErrPipeFechado) {
		t.Fatalf("ticket depois do fim: %v", err)
	}
	if _, err := c.cli.AssinarImpressao("s", "AA", 1); !errors.Is(err, ErrPipeFechado) {
		t.Fatalf("assinatura depois do fim: %v", err)
	}
	if _, err := c.cli.VerificarSenha("a", ""); !errors.Is(err, ErrPipeFechado) {
		t.Fatalf("senha depois do fim: %v", err)
	}
}

func TestAssinarImpressaoTemPrazoEErroDaAssinatura(t *testing.T) {
	c := novaConversa(t)
	sig, err := c.cli.AssinarImpressao("sess-1", "AA:BB", 1700000000)
	if err != nil || string(sig) != "assinatura" {
		t.Fatalf("assinatura normal: %q %v", sig, err)
	}
	// O programa demora mais que o prazo.
	c.cli.PrazoAssinatura = 50 * time.Millisecond
	solta := make(chan struct{})
	c.ui.definir(func(u *uiFalsa) { u.assinar = func() ([]byte, error) { <-solta; return []byte("tarde"), nil } })
	t0 := time.Now()
	if _, err := c.cli.AssinarImpressao("sess-1", "AA:BB", 1700000000); !errors.Is(err, ErrPrazo) {
		t.Fatalf("prazo: %v", err)
	}
	if time.Since(t0) > time.Second {
		t.Fatal("o prazo nao foi respeitado")
	}
	close(solta) // a resposta tardia chega e e descartada sem derrubar a conversa
	time.Sleep(50 * time.Millisecond)
	select {
	case <-c.cli.Fechado():
		t.Fatal("resposta tardia nao pode derrubar o pipe")
	default:
	}
	// O programa nao consegue assinar (sem chave): erro, sem travar.
	c.ui.definir(func(u *uiFalsa) { u.assinar = func() ([]byte, error) { return nil, errors.New("sem chave") } })
	if _, err := c.cli.AssinarImpressao("sess-1", "AA:BB", 1700000000); err == nil {
		t.Fatal("sem chave deveria dar erro")
	}
}

func TestOrdemDasNotificacoesEFaixa(t *testing.T) {
	c := novaConversa(t)
	c.cli.Atualizar(true, false)
	fechar := c.cli.FaixaSem("Loja X", func() {})
	c.cli.Estado("em andamento")
	c.cli.Atualizar(true, true)
	fechar()
	fechar() // idempotente: so uma faixa_fechar
	c.cli.Resultado(true)
	c.cli.Atualizar(false, false)
	c.cli.Fim()
	select {
	case err := <-c.fimSrv:
		if err != nil {
			t.Fatalf("Servir com fim deveria devolver nil: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Servir nao terminou com o fim")
	}
	got := c.ui.lista()
	// "resultado" roda em goroutine propria (chama a rede): fora da checagem de ordem estrita.
	var seq []string
	for _, e := range got {
		if e != "resultado:certa" {
			seq = append(seq, e)
		}
	}
	esperado := []string{"aviso:ativo", "faixa:Loja X", "estado:em andamento", "aviso:ativo+controle", "faixa-fechada", "aviso:fora"}
	if len(seq) != len(esperado) {
		t.Fatalf("eventos: %v", got)
	}
	for i := range esperado {
		if seq[i] != esperado[i] {
			t.Fatalf("ordem errada na posicao %d: %v", i, got)
		}
	}
}

func TestFaixaQueFicouAbertaFechaQuandoOBackendCai(t *testing.T) {
	c := novaConversa(t)
	c.cli.FaixaSem("Loja Y", func() {})
	aguardarCond(t, func() bool { return len(c.ui.lista()) == 1 }, "faixa aberta")
	c.cli.Fechar() // o backend morreu
	select {
	case err := <-c.fimSrv:
		if !errors.Is(err, ErrFimSemAviso) {
			t.Fatalf("queda sem aviso: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Servir nao viu a queda")
	}
	got := c.ui.lista()
	if len(got) != 2 || got[1] != "faixa-fechada" {
		t.Fatalf("a faixa tem de sair quando o backend cai: %v", got)
	}
}

func TestEncerrarDoProgramaChegaAoBackend(t *testing.T) {
	c := novaConversa(t)
	var assistida atomic.Int32
	c.cli.AoEncerrar(func() { assistida.Add(1) })
	// Sem faixa: o encerrar vai para o callback geral.
	if err := c.srv.Encerrar(); err != nil {
		t.Fatal(err)
	}
	aguardarCond(t, func() bool { return assistida.Load() == 1 }, "encerrar geral")
	// Com faixa: o botao Encerrar da faixa chama o callback da faixa.
	var daFaixa atomic.Int32
	fechar := c.cli.FaixaSem("Loja Z", func() { daFaixa.Add(1) })
	aguardarCond(t, func() bool { return len(c.ui.lista()) >= 1 }, "faixa aberta")
	c.ui.mu.Lock()
	clique := c.ui.faixaEncerrar
	c.ui.mu.Unlock()
	clique() // o dono clicou em Encerrar
	aguardarCond(t, func() bool { return daFaixa.Load() == 1 }, "encerrar da faixa")
	if assistida.Load() != 1 {
		t.Fatal("com faixa aberta o callback geral nao deve rodar")
	}
	fechar()
}

func TestTicketEVerificarSenha(t *testing.T) {
	c := novaConversa(t)
	tk, err := c.cli.Ticket(context.Background())
	if err != nil || tk != "rr1.novo.ticket" {
		t.Fatalf("ticket: %q %v", tk, err)
	}
	c.ui.definir(func(u *uiFalsa) {
		u.ticket = func(context.Context) (string, error) { return "", errors.New("sem rede") }
	})
	if _, err := c.cli.Ticket(context.Background()); err == nil {
		t.Fatal("erro do programa deveria chegar")
	}
	// Senha: ok, errada (com restantes), bloqueou agora, bloqueado ate.
	ate := time.Unix(1700000900, 0)
	c.ui.definir(func(u *uiFalsa) {
		u.senhaResp = func(s, ct string) ResSenha {
			switch s {
			case "certa":
				return ResSenha{Res: ResOk}
			case "errada":
				return ResSenha{Res: ResErrada, Restantes: 3}
			case "quinta":
				return ResSenha{Res: ResErrada, Bloqueou: true}
			case "bloqueado":
				return ResSenha{Res: ResBloqueado, Ate: ate}
			}
			return ResSenha{Res: ResFalha}
		}
	})
	casos := []struct {
		s    string
		want ResSenha
	}{
		{"certa", ResSenha{Res: ResOk}},
		{"errada", ResSenha{Res: ResErrada, Restantes: 3}},
		{"quinta", ResSenha{Res: ResErrada, Bloqueou: true}},
		{"bloqueado", ResSenha{Res: ResBloqueado, Ate: ate}},
		{"x", ResSenha{Res: ResFalha}},
	}
	for _, k := range casos {
		got, err := c.cli.VerificarSenha(k.s, "123456")
		if err != nil || got.Res != k.want.Res || got.Restantes != k.want.Restantes || got.Bloqueou != k.want.Bloqueou || !got.Ate.Equal(k.want.Ate) {
			t.Fatalf("senha %q: %+v %v, queria %+v", k.s, got, err, k.want)
		}
	}
}

func TestIniciarExigeSerAPrimeiraMensagem(t *testing.T) {
	a, b := net.Pipe()
	cli := NovoCliente(a)
	srv := NovoServidor(b, &uiFalsa{})
	go func() { _ = srv.enviar(Msg{T: TFim}) }()
	if _, err := cli.LerIniciar(time.Second); !errors.Is(err, ErrAbertura) {
		t.Fatalf("primeira mensagem errada: %v", err)
	}
	select {
	case <-cli.Fechado():
	default:
		t.Fatal("abertura invalida deveria fechar o pipe")
	}
	srv.Fechar()
	// Sem nada no prazo: fecha.
	a2, b2 := net.Pipe()
	defer b2.Close()
	cli2 := NovoCliente(a2)
	if _, err := cli2.LerIniciar(30 * time.Millisecond); !errors.Is(err, ErrPrazo) {
		t.Fatalf("prazo do iniciar: %v", err)
	}
}

func TestMensagemInvalidaDoProgramaDerrubaOBackend(t *testing.T) {
	c := novaConversa(t)
	// O programa manda lixo: o backend fecha (nao tenta se ressincronizar).
	go func() {
		c.srv.wmu.Lock()
		_, _ = c.srv.rw.Write([]byte("isto nao e json\n"))
		c.srv.wmu.Unlock()
	}()
	select {
	case <-c.cli.Fechado():
	case <-time.After(2 * time.Second):
		t.Fatal("mensagem invalida deveria fechar o cliente")
	}
}

func esperarFechado(t *testing.T, cli *Cliente, msg string) {
	t.Helper()
	select {
	case <-cli.Fechado():
	case <-time.After(3 * time.Second):
		t.Fatal(msg)
	}
}

// I3: a resposta "ok" do aviso so existe depois de a janela existir: enquanto a Ui nao devolve, Atualizar nao volta.
func TestAvisoSoRetornaDepoisDoOkDaJanela(t *testing.T) {
	solta := make(chan struct{})
	c := novaConversaCom(t, func(u *uiFalsa) { u.avisoResp = func(bool) bool { <-solta; return true } }, nil)
	feito := make(chan struct{})
	go func() { c.cli.Atualizar(true, false); close(feito) }()
	select {
	case <-feito:
		t.Fatal("Atualizar voltou antes de a janela existir")
	case <-time.After(100 * time.Millisecond):
	}
	close(solta)
	select {
	case <-feito:
	case <-time.After(2 * time.Second):
		t.Fatal("Atualizar nao voltou depois do ok")
	}
	select {
	case <-c.cli.Fechado():
		t.Fatal("com ok nada deve fechar")
	default:
	}
	if !c.cli.primeiroOk.Load() {
		t.Fatal("o primeiro ok deveria estar registrado")
	}
}

// I3: interface travada (nunca responde o aviso): sem ok em PrazoOk o backend fecha o pipe (e a sessao com ele) e nada passa antes do ok.
func TestInterfaceTravadaSemOkEncerraASessaoENadaPassa(t *testing.T) {
	trava := make(chan struct{})
	t.Cleanup(func() { close(trava) })
	c := novaConversaCom(t, func(u *uiFalsa) { u.avisoResp = func(bool) bool { <-trava; return true } },
		func(cl *Cliente) { cl.PrazoOk = 100 * time.Millisecond })
	t0 := time.Now()
	c.cli.Atualizar(true, false)
	esperarFechado(t, c.cli, "sem ok o pipe deveria fechar")
	if d := time.Since(t0); d > 2*time.Second {
		t.Fatalf("demorou demais: %v", d)
	}
	if c.cli.primeiroOk.Load() {
		t.Fatal("nao houve ok")
	}
	if c.cli.ConfirmarCodigo("123456") || c.cli.Confirmar() {
		t.Fatal("nada e liberado sem o primeiro ok")
	}
	if _, err := c.cli.VerificarSenha("x", ""); err == nil {
		t.Fatal("senha nao pode ser conferida sem o primeiro ok")
	}
}

// Antes do ok (aviso pedido e ainda nao confirmado) as perguntas ao dono nao passam, mesmo com o pipe vivo.
func TestPerguntasFicamRetidasAteOPrimeiroOk(t *testing.T) {
	solta := make(chan struct{})
	c := novaConversaCom(t, func(u *uiFalsa) { u.avisoResp = func(bool) bool { <-solta; return true } }, nil)
	go c.cli.Atualizar(true, false)
	aguardarCond(t, func() bool { return c.cli.avisoPedido.Load() }, "aviso pedido")
	if c.cli.ConfirmarCodigo("111111") {
		t.Fatal("a pergunta nao pode passar antes do primeiro ok")
	}
	for _, e := range c.ui.lista() {
		if e == "codigo:111111" {
			t.Fatal("a pergunta nem pode chegar ao programa")
		}
	}
	close(solta)
	aguardarCond(t, func() bool { return c.cli.primeiroOk.Load() }, "primeiro ok")
	if !c.cli.ConfirmarCodigo("222222") {
		t.Fatal("depois do ok a pergunta passa")
	}
}

func TestJanelaQueNaoFoiCriadaEncerraASessao(t *testing.T) {
	c := novaConversaCom(t, func(u *uiFalsa) { u.avisoResp = func(bool) bool { return false } }, nil)
	c.cli.Atualizar(true, false)
	esperarFechado(t, c.cli, "aviso sem janela deveria fechar o pipe")
	c2 := novaConversaCom(t, func(u *uiFalsa) { f := false; u.faixaOk = &f }, nil)
	c2.cli.FaixaSem("Loja X", func() {})
	esperarFechado(t, c2.cli, "faixa sem janela deveria fechar o pipe")
}

// I3: o "vivo" vem a cada IntervaloVivo enquanto a interface responde; sem ele em PrazoVivo o backend encerra.
func TestVivoMantemASessaoESemVivoEncerra(t *testing.T) {
	antes := IntervaloVivo
	IntervaloVivo = 20 * time.Millisecond
	t.Cleanup(func() { IntervaloVivo = antes })
	var travada atomic.Bool
	c := novaConversaCom(t, func(u *uiFalsa) { u.vivoResp = func() bool { return !travada.Load() } },
		func(cl *Cliente) { cl.PrazoVivo = 250 * time.Millisecond })
	time.Sleep(700 * time.Millisecond) // bem mais que PrazoVivo: so o "vivo" segura a sessao
	select {
	case <-c.cli.Fechado():
		t.Fatal("com vivo regular o backend nao pode encerrar")
	default:
	}
	travada.Store(true) // a thread da interface travou: o programa para de mandar o vivo
	esperarFechado(t, c.cli, "sem vivo o backend deveria encerrar a sessao")
}

// Erro de envio nao e ignorado: se a resposta nao sai (pipe quebrado), o programa derruba a conversa.
func TestFalhaAoResponderFechaAConversa(t *testing.T) {
	a, b := net.Pipe()
	a.Close() // o outro lado sumiu: toda escrita falha
	srv := NovoServidor(b, &uiFalsa{})
	srv.responder(Msg{T: TResp, ID: 1, Ok: true})
	if !srv.fechado.Load() {
		t.Fatal("a falha ao responder deveria fechar a conversa")
	}
}

// Copiar, colar e arquivos (0.8.0): o backend so repassa os quadros, na ordem e sem mudar; fechar chega ao programa.
func TestDadosVaoEVoltamPeloProgramaSemMudar(t *testing.T) {
	c := novaConversa(t)
	type q struct {
		b bool
		s string
	}
	ch := make(chan q, 8)
	d := c.cli.Dados(func(b bool, x []byte) error { ch <- q{b, string(x)}; return nil })
	grande := strings.Repeat("\x00\xff", 2050) // 4100 bytes: o maior quadro do canal
	d.Receber(false, []byte(`{"t":"ini"}`))
	d.Receber(true, []byte(grande))
	for _, quer := range []q{{false, `eco:{"t":"ini"}`}, {true, "eco:" + grande}} {
		select {
		case r := <-ch:
			if r != quer {
				t.Fatalf("quadro mudou: binario=%v tamanho=%d", r.b, len(r.s))
			}
		case <-time.After(2 * time.Second):
			t.Fatal("quadro nao voltou")
		}
	}
	d.Fechar()
	aguardarCond(t, func() bool { return slices.Contains(c.ui.lista(), "dados-fechado") }, "fechar os dados")
}

func TestDadosFechamQuandoAConversaAcaba(t *testing.T) {
	c := novaConversa(t)
	c.cli.Dados(func(bool, []byte) error { return nil })
	aguardarCond(t, func() bool { return slices.Contains(c.ui.lista(), "dados-aberto") }, "abrir os dados")
	c.cli.Fechar()
	aguardarCond(t, func() bool { return slices.Contains(c.ui.lista(), "dados-fechado") }, "fechar os dados")
}

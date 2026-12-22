package main

import (
	"context"
	"encoding/json"
	"errors"
	"image"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"

	"github.com/reipair/reipair-remoto/agente/ajudante"
	"github.com/reipair/reipair-remoto/agente/backend"
	"github.com/reipair/reipair-remoto/agente/permanente/conta"
	"github.com/reipair/reipair-remoto/protocolo"
)

// ---- regras puras ----

func TestPlanejarBackendConfereOIniciarComOPedidoAssinado(t *testing.T) {
	au := ajudante.Autorizacao{Sessao: "sess-1", Loja: "Loja X", Controle: true}
	casos := []struct {
		nome string
		au   ajudante.Autorizacao
		ini  backend.Msg
		erro bool
		want planoBackend
	}{
		{"com aceite e controle", au, backend.Msg{Sessao: "sess-1", Controle: true}, false, planoBackend{Sessao: "sess-1", Loja: "Loja X", Controle: true}},
		{"programa reduz o controle", au, backend.Msg{Sessao: "sess-1", Controle: false}, false, planoBackend{Sessao: "sess-1", Loja: "Loja X"}},
		{"programa NAO amplia o controle", ajudante.Autorizacao{Sessao: "sess-1", Loja: "Loja X"}, backend.Msg{Sessao: "sess-1", Controle: true}, false, planoBackend{Sessao: "sess-1", Loja: "Loja X"}},
		{"outra sessao", au, backend.Msg{Sessao: "sess-2", Controle: true}, true, planoBackend{}},
		{"programa diz sem supervisao mas o pedido e com aceite", au, backend.Msg{Sessao: "sess-1", SemSup: true}, true, planoBackend{}},
		{"programa diz com aceite mas o pedido e sem supervisao", ajudante.Autorizacao{Sessao: "sess-1", Loja: "Loja X", SemSup: true}, backend.Msg{Sessao: "sess-1"}, true, planoBackend{}},
		{"sem supervisao com a loja do pedido", ajudante.Autorizacao{Sessao: "sess-1", Loja: "Loja X", SemSup: true, Controle: true}, backend.Msg{Sessao: "sess-1", SemSup: true, Controle: true, TOTP: true, Loja: "Nome Falso"}, false,
			planoBackend{Sessao: "sess-1", Loja: "Loja X", SemSup: true, Controle: true, TOTP: true}},
		{"totp so conta em sem supervisao", au, backend.Msg{Sessao: "sess-1", TOTP: true}, false, planoBackend{Sessao: "sess-1", Loja: "Loja X"}},
		{"sem supervisao sem loja assinada", ajudante.Autorizacao{Sessao: "sess-1", SemSup: true}, backend.Msg{Sessao: "sess-1", SemSup: true}, true, planoBackend{}},
	}
	for _, c := range casos {
		got, err := planejarBackend(c.au, c.ini)
		if (err != nil) != c.erro {
			t.Errorf("%s: erro=%v", c.nome, err)
			continue
		}
		if !c.erro && got != c.want {
			t.Errorf("%s: %+v, queria %+v", c.nome, got, c.want)
		}
	}
}

func TestValidarConfigBackend(t *testing.T) {
	const sid = "S-1-5-21-1-2-3-1001"
	ok := func(uint32) error { return nil }
	cfg := backend.Msg{T: backend.TConfig, Sid: sid, PidPrograma: 77}
	if err := validarConfigBackend(cfg, sid, ok); err != nil {
		t.Fatalf("config boa: %v", err)
	}
	if err := validarConfigBackend(backend.Msg{T: backend.TFim}, sid, ok); err == nil {
		t.Error("mensagem que nao e config")
	}
	if err := validarConfigBackend(cfg, "S-1-5-21-9-9-9-1001", ok); err == nil {
		t.Error("SID de outro usuario")
	}
	var pidVisto uint32
	if err := validarConfigBackend(cfg, sid, func(pid uint32) error { pidVisto = pid; return errors.New("nao e o programa instalado") }); err == nil || pidVisto != 77 {
		t.Errorf("programa recusado: %v pid=%d", err, pidVisto)
	}
}

func TestDecidirFim(t *testing.T) {
	// quem cai primeiro decide: pipe do programa, controle do porteiro ou cancelamento fecham a sessao NA HORA; o fim da sessao so encerra o processo.
	for _, c := range []struct {
		nome                       string
		sessao, pipe, ctl, cancela bool
		fechar                     bool
	}{
		{"pipe do programa", false, true, false, false, true},
		{"controle do porteiro", false, false, true, false, true},
		{"cancelado (teto de 8 h)", false, false, false, true, true},
		{"sessao acabou", true, false, false, false, false},
		{"nada", false, false, false, false, false},
	} {
		fechar, codigo := decidirFim(c.sessao, c.pipe, c.ctl, c.cancela)
		if fechar != c.fechar || codigo != saidaBackendOk {
			t.Errorf("%s: fechar=%v codigo=%d", c.nome, fechar, codigo)
		}
	}
}

func TestVerificarSenhaIdaEVoltaPreservaOsErrosDaConta(t *testing.T) {
	ate := time.Unix(1700000900, 0)
	casos := []struct {
		nome string
		err  error
	}{
		{"certa", nil},
		{"errada", &conta.ErroTentativa{Restantes: 3}},
		{"quinta errada", &conta.ErroTentativa{Bloqueou: true}},
		{"bloqueada", &conta.ErroBloqueado{Ate: ate}},
	}
	for _, c := range casos {
		r := resultadoDeVerificar(c.err)
		verificar := verificarSenhaRemota(convFalsa{res: r})
		got := verificar("x", "")
		var te, wte *conta.ErroTentativa
		var eb, web *conta.ErroBloqueado
		switch {
		case c.err == nil:
			if got != nil {
				t.Errorf("%s: %v", c.nome, got)
			}
		case errors.As(c.err, &wte):
			if !errors.As(got, &te) || te.Restantes != wte.Restantes || te.Bloqueou != wte.Bloqueou {
				t.Errorf("%s: %v", c.nome, got)
			}
		case errors.As(c.err, &web):
			if !errors.As(got, &eb) || !eb.Ate.Equal(web.Ate) {
				t.Errorf("%s: %v", c.nome, got)
			}
		}
	}
	// Erro que nao e da conta vira falha (a sessao cai sem liberar); erro do pipe chega como erro.
	if r := resultadoDeVerificar(errors.New("disco")); r.Res != backend.ResFalha {
		t.Errorf("falha: %+v", r)
	}
	if err := verificarSenhaRemota(convFalsa{res: backend.ResSenha{Res: backend.ResFalha}})("x", ""); err == nil {
		t.Error("falha tem de ser erro")
	}
	if err := verificarSenhaRemota(convFalsa{err: backend.ErrPipeFechado})("x", ""); !errors.Is(err, backend.ErrPipeFechado) {
		t.Errorf("pipe fechado: %v", err)
	}
}

const sessaoConvFalsa = "aaaaaaaa-0000-4000-8000-000000000001"

// convFalsa e um conversaBackend minimo para as regras puras.
type convFalsa struct {
	res    backend.ResSenha
	err    error
	ticket func(context.Context) (string, error)
}

func (convFalsa) Atualizar(bool, bool)           {}
func (convFalsa) ConfirmarCodigo(string) bool    { return true }
func (convFalsa) Confirmar() bool                { return true }
func (convFalsa) FaixaSem(string, func()) func() { return func() {} }
func (c convFalsa) Ticket(ctx context.Context) (string, error) {
	if c.ticket != nil {
		return c.ticket(ctx)
	}
	return tickets(sessaoConvFalsa), nil
}
func (c convFalsa) VerificarSenha(string, string) (backend.ResSenha, error) { return c.res, c.err }
func (convFalsa) Resultado(bool)                                            {}
func (convFalsa) AssinarImpressao(string, string, int64) ([]byte, error)    { return []byte("sig"), nil }
func (convFalsa) Dados(func(bool, []byte) error) backend.Dados              { return nil }

func TestFonteBackendEntregaOTicketInicialUmaVezEDepoisPedeAoPrograma(t *testing.T) {
	var pedidos atomic.Int32
	inicial, renovado := tickets(sessaoConvFalsa), tickets(strings.ToUpper(sessaoConvFalsa))
	f := &fonteBackend{sessao: sessaoConvFalsa, primeiro: inicial, conv: convFalsa{ticket: func(context.Context) (string, error) {
		pedidos.Add(1)
		return renovado, nil
	}}}
	for _, want := range []string{inicial, renovado, renovado} {
		got, err := f.Proximo(context.Background())
		if err != nil || got != want {
			t.Fatalf("ticket: %q %v, queria %q", got, err, want)
		}
	}
	if pedidos.Load() != 2 {
		t.Fatalf("o programa deveria ser consultado so a partir do segundo: %d", pedidos.Load())
	}
}

// I4: o ticket (inicial ou novo) de outra sessao, ou de forma que nao deixa ler o sid, nunca chega a ser usado.
func TestFonteBackendRecusaTicketDeOutraSessaoOuMalFormado(t *testing.T) {
	outra := tickets("bbbbbbbb-0000-4000-8000-000000000002")
	casos := []struct {
		nome    string
		sessao  string
		inicial string
		novo    string
	}{
		{"inicial de outra sessao", sessaoConvFalsa, outra, ""},
		{"inicial mal formado", sessaoConvFalsa, "rr1.inicial", ""},
		{"novo de outra sessao", sessaoConvFalsa, "", outra},
		{"novo mal formado", sessaoConvFalsa, "", "rr1.novo"},
		{"sem sessao assinada", "", tickets(sessaoConvFalsa), ""},
	}
	for _, c := range casos {
		f := &fonteBackend{sessao: c.sessao, primeiro: c.inicial, conv: convFalsa{ticket: func(context.Context) (string, error) { return c.novo, nil }}}
		if got, err := f.Proximo(context.Background()); err == nil || got != "" {
			t.Errorf("%s: deveria recusar, veio %q %v", c.nome, got, err)
		}
	}
}

// M7: sessao criada depois do cancelamento e fechada na hora (a oferta chegou no meio do fechamento).
func TestExecutarBackendFechaSessaoCriadaDepoisDoCancelamento(t *testing.T) {
	prog, ctl := make(chan struct{}), make(chan struct{})
	ctx, cancelar := context.WithCancel(context.Background())
	defer cancelar()
	s := sessaoTeste(ambienteTeste(nil, nil, &avisoFalso{}))
	var atual atomic.Pointer[Sessao]
	var amb ambiente
	amb.aoCriarSessao = func(x *Sessao) { atual.Store(x) }
	pronta, criar := make(chan struct{}), make(chan struct{})
	executar := func(ctx context.Context, _ config, a ambiente) {
		close(pronta)
		<-ctx.Done()
		<-criar // a sessao nasce com o contexto ja cancelado
		a.aoCriarSessao(s)
	}
	saida := make(chan int, 1)
	go func() { saida <- executarBackend(ctx, config{}, amb, prog, ctl, atual.Load, executar) }()
	<-pronta
	close(prog)
	time.Sleep(50 * time.Millisecond)
	close(criar)
	select {
	case <-saida:
	case <-time.After(5 * time.Second):
		t.Fatal("executarBackend nao terminou")
	}
	if !s.fechada.Load() || atual.Load() != s {
		t.Fatalf("a sessao criada apos o cancelamento deveria estar guardada e fechada (fechada=%v)", s.fechada.Load())
	}
}

func TestExecutarBackendFechaASessaoNaHoraQuandoOPipeCai(t *testing.T) {
	casos := []struct {
		nome  string
		fim   func(prog, ctl chan struct{}, cancel context.CancelFunc, feito chan struct{})
		sessF bool // a sessao tem de ter sido fechada por Fechar
	}{
		{"pipe do programa", func(prog, ctl chan struct{}, _ context.CancelFunc, _ chan struct{}) { close(prog) }, true},
		{"controle do porteiro", func(prog, ctl chan struct{}, _ context.CancelFunc, _ chan struct{}) { close(ctl) }, true},
		{"cancelamento", func(_, _ chan struct{}, c context.CancelFunc, _ chan struct{}) { c() }, true},
		{"sessao acabou sozinha", func(_, _ chan struct{}, _ context.CancelFunc, feito chan struct{}) { close(feito) }, false},
	}
	for _, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			prog, ctl, feito := make(chan struct{}), make(chan struct{}), make(chan struct{})
			ctx, cancelar := context.WithCancel(context.Background())
			defer cancelar()
			s := sessaoTeste(ambienteTeste(nil, nil, &avisoFalso{}))
			pronta := make(chan struct{})
			executar := func(ctx context.Context, _ config, _ ambiente) {
				close(pronta)
				select {
				case <-ctx.Done():
				case <-feito:
				}
			}
			saida := make(chan int, 1)
			go func() {
				saida <- executarBackend(ctx, config{}, ambiente{}, prog, ctl, func() *Sessao { return s }, executar)
			}()
			<-pronta
			c.fim(prog, ctl, cancelar, feito)
			select {
			case cod := <-saida:
				if cod != 0 {
					t.Fatalf("codigo %d", cod)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("executarBackend nao terminou")
			}
			if s.fechada.Load() != c.sessF {
				t.Fatalf("sessao fechada=%v, queria %v", s.fechada.Load(), c.sessF)
			}
		})
	}
}

// ---- integracao: sessao WebRTC real em loopback, pipe real (net.Pipe) com o programa e Ui falsa ----

type uiProgramaFalsa struct {
	mu       sync.Mutex
	eventos  []string
	codigo   string
	controle bool
}

func (u *uiProgramaFalsa) add(s string) { u.mu.Lock(); u.eventos = append(u.eventos, s); u.mu.Unlock() }
func (u *uiProgramaFalsa) tem(s string) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	for _, e := range u.eventos {
		if e == s {
			return true
		}
	}
	return false
}
func (u *uiProgramaFalsa) Aviso(a, c bool) bool {
	u.add(map[bool]string{true: "aviso:ativo", false: "aviso:fora"}[a] + map[bool]string{true: "+controle", false: ""}[c])
	return true
}
func (u *uiProgramaFalsa) Vivo() bool { return true }
func (u *uiProgramaFalsa) ConfirmarCodigo(c string) bool {
	u.mu.Lock()
	u.codigo = c
	u.mu.Unlock()
	u.add("confirmou-codigo")
	return true
}
func (u *uiProgramaFalsa) ConfirmarControle() bool { u.add("confirmou-controle"); return true }
func (u *uiProgramaFalsa) FaixaSem(loja string, _ func()) (func(), bool) {
	u.add("faixa:" + loja)
	return func() { u.add("faixa-fechada") }, true
}
func (u *uiProgramaFalsa) VerificarSenha(string, string) backend.ResSenha {
	return backend.ResSenha{Res: backend.ResOk}
}
func (u *uiProgramaFalsa) Resultado(bool) {}
func (u *uiProgramaFalsa) AssinarImpressao(string, string, int64) ([]byte, error) {
	return []byte("assinatura"), nil
}
func (u *uiProgramaFalsa) Ticket(context.Context) (string, error) {
	return tickets(sessaoConvFalsa), nil
}
func (u *uiProgramaFalsa) Estado(string)                                {}
func (u *uiProgramaFalsa) Dados(enviar func(bool, []byte) error) backend.Dados {
	if !u.tem("confirmou-controle") {
		u.add("dados-antes-do-controle")
	}
	_ = enviar(false, []byte("ola"))
	return ecoDados{u, enviar}
}

type ecoDados struct {
	u      *uiProgramaFalsa
	enviar func(bool, []byte) error
}

func (e ecoDados) Receber(b bool, q []byte) { _ = e.enviar(b, q) }
func (e ecoDados) Fechar()                  { e.u.add("dados-fechado") }

// capGradiente entrega quadros BGRA que mudam a cada chamada (VP8 real, sem tela real).
type capGradiente struct {
	w, h int
	n    byte
}

func (c *capGradiente) Capturar(int) ([]byte, int, bool, bool, error) {
	time.Sleep(15 * time.Millisecond)
	c.n++
	pix := make([]byte, c.w*c.h*4)
	for i := 0; i < len(pix); i += 4 {
		pix[i], pix[i+1], pix[i+2], pix[i+3] = c.n, byte(i/4)&0xff, 255-c.n, 255
	}
	return pix, c.w * 4, true, true, nil
}
func (c *capGradiente) Fechar() {}

func esperarCond(t *testing.T, cond func() bool, msg string) {
	t.Helper()
	for i := 0; i < 1000; i++ { // ate 10 s
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timeout: %s", msg)
}

func TestBackendSessaoCompletaEmLoopbackComUiFalsa(t *testing.T) {
	const idSessao = "aaaaaaaa-0000-4000-8000-000000000001"
	// Pipe com o programa (o real e um pipe nomeado; aqui net.Pipe) e a conversa programa <-> backend.
	pa, pb := net.Pipe()
	ui := &uiProgramaFalsa{}
	srv := backend.NovoServidor(pb, ui)
	cli := backend.NovoCliente(pa)
	ctxSrv, cancelSrv := context.WithCancel(context.Background())
	defer cancelSrv()
	servido := make(chan error, 1)
	go func() {
		if err := srv.Iniciar(backend.Msg{Sessao: idSessao, Ticket: tickets(idSessao), Controle: true}); err != nil {
			t.Error(err)
		}
		servido <- srv.Servir(ctxSrv)
	}()
	ini, err := cli.LerIniciar(3 * time.Second)
	if err != nil {
		t.Fatal(err)
	}
	au := ajudante.Autorizacao{Sessao: idSessao, Loja: "Loja X", Controle: true}
	plano, err := planejarBackend(au, ini)
	if err != nil {
		t.Fatal(err)
	}

	// "Windows" falso: entrada, area de trabalho, captura.
	hw := &hwSistemaFalso{area: "Default"}
	limites := image.Rect(0, 0, 320, 240)
	cfgBase := config{fps: 30, kbps: 800, maxLargura: 320, cpuUsed: 8, threads: 1, maxQ: 52, keepalive: time.Second, captura: "dxgi"}
	cfg, amb, inj := montarSessaoBackend(cfgBase, cli, plano, ini, hardwareBackend{
		Sistema:  hw,
		Observar: func() ajudante.Desktop { return ajudante.DesktopPadrao },
		Limites:  func() (image.Rectangle, error) { return limites, nil },
		Captura:  func(image.Rectangle, int) (Capturador, error) { return &capGradiente{w: 320, h: 240}, nil },
	})
	defer inj.Fechar()
	if inj == nil || amb.injetor == nil || amb.ctrlAltDel == nil || amb.confirmar == nil || amb.faixaSem != nil || cfg.semSup != nil {
		t.Fatal("sessao com aceite e controle: injetor, SendSAS e segunda pergunta; sem faixa nem senha")
	}
	if tk, _ := cfg.fonte.Proximo(context.Background()); tk != tickets(idSessao) {
		t.Fatalf("o ticket inicial vem do iniciar: %q", tk)
	}
	var atual atomic.Pointer[Sessao]
	amb.aoCriarSessao = func(s *Sessao) { atual.Store(s) }
	cli.AoEncerrar(func() {
		if s := atual.Load(); s != nil {
			s.Fechar()
		}
	})

	// Tecnico (navegador): recebe video e abre o DataChannel "entrada".
	tec := novoPC(t, nil)
	if _, err := tec.AddTransceiverFromKind(webrtc.RTPCodecTypeVideo, webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionRecvonly}); err != nil {
		t.Fatal(err)
	}
	dc, err := tec.CreateDataChannel(protocolo.CanalEntrada, nil)
	if err != nil {
		t.Fatal(err)
	}
	dcDados, err := tec.CreateDataChannel("dados", nil)
	if err != nil {
		t.Fatal(err)
	}
	doPrograma := make(chan string, 8)
	dcDados.OnMessage(func(m webrtc.DataChannelMessage) {
		if m.IsString {
			_ = dcDados.Send([]byte("bloco"))
		}
		doPrograma <- string(m.Data)
	})
	var recebidos sync.Mutex
	var msgs []protocolo.Mensagem
	dc.OnMessage(func(m webrtc.DataChannelMessage) {
		var pm protocolo.Mensagem
		if json.Unmarshal(m.Data, &pm) == nil {
			recebidos.Lock()
			msgs = append(msgs, pm)
			recebidos.Unlock()
		}
	})
	temMsg := func(tipo string) (protocolo.Mensagem, bool) {
		recebidos.Lock()
		defer recebidos.Unlock()
		for _, m := range msgs {
			if m.T == tipo {
				return m, true
			}
		}
		return protocolo.Mensagem{}, false
	}
	var rtp atomic.Int32
	tec.OnTrack(func(tr *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		for {
			if _, _, err := tr.ReadRTP(); err != nil {
				return
			}
			rtp.Add(1)
		}
	})
	oferta, err := tec.CreateOffer(nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := tec.SetLocalDescription(oferta); err != nil {
		t.Fatal(err)
	}
	v, err := novaVerificacao(idSessao, oferta.SDP)
	if err != nil {
		t.Fatal(err)
	}
	cfg.verif = v

	var candTec sync.Mutex
	var pendTec []webrtc.ICECandidateInit
	var respondeu atomic.Bool
	tec.OnICECandidate(func(c *webrtc.ICECandidate) {
		if c == nil {
			return
		}
		candTec.Lock()
		defer candTec.Unlock()
		pendTec = append(pendTec, c.ToJSON())
	})
	resposta := make(chan string, 1)
	var sessao *Sessao
	enviarWS := func(v any) {
		sig, ok := v.(protocolo.Sinal)
		if !ok {
			return
		}
		switch sig.Tipo {
		case protocolo.SinalResposta:
			resposta <- sig.SDP
		case protocolo.SinalCandidato:
			var c webrtc.ICECandidateInit
			if json.Unmarshal(sig.Candidato, &c) == nil && respondeu.Load() {
				_ = tec.AddICECandidate(c)
			}
		}
	}
	sessao, err = NovaSessao(cfg, amb, enviarWS)
	if err != nil {
		t.Fatal(err)
	}
	amb.aoCriarSessao(sessao)
	defer sessao.Fechar()
	if err := sessao.TratarOferta(oferta.SDP); err != nil {
		t.Fatal(err)
	}
	var sdpResp string
	select {
	case sdpResp = <-resposta:
	case <-time.After(5 * time.Second):
		t.Fatal("sem resposta SDP")
	}
	if err := tec.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: sdpResp}); err != nil {
		t.Fatal(err)
	}
	respondeu.Store(true)
	go func() { // candidatos do tecnico para o backend, e os do backend ja sao entregues por enviarWS
		for i := 0; i < 600; i++ {
			candTec.Lock()
			lote := pendTec
			pendTec = nil
			candTec.Unlock()
			for _, c := range lote {
				b, _ := json.Marshal(c)
				sessao.AdicionarCandidato(b)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()

	// O backend revela o nonce, o PROGRAMA (Ui falsa) recebe o codigo pelo pipe, o dono diz sim, a pagina recebe "liberado".
	esperarCond(t, func() bool { _, ok := temMsg(protocolo.SASRevelar); return ok }, "nonce revelado ao tecnico")
	esperarCond(t, func() bool { _, ok := temMsg(protocolo.Liberado); return ok }, "liberado ao tecnico")
	sas, _ := temMsg(protocolo.SASRevelar)
	impT, impA, err := v.impressoes()
	if err != nil {
		t.Fatal(err)
	}
	_ = impT
	_ = impA
	ui.mu.Lock()
	codigoDoDono := ui.codigo
	ui.mu.Unlock()
	if want := protocolo.CodigoVerificacao(idSessao, v.impTecnico, v.impAgente, sas.N); codigoDoDono != want || codigoDoDono == "" {
		t.Fatalf("o codigo mostrado ao dono (%q) tem de ser o que a pagina calcula (%q)", codigoDoDono, want)
	}
	// Video real: VP8 -> RTP chega ao tecnico.
	esperarCond(t, func() bool { return rtp.Load() > 0 }, "pacote RTP de video no tecnico")
	// Controle: segunda pergunta ao dono (pelo pipe), aviso com controle, entrada injetada pelo injetor do SYSTEM.
	esperarCond(t, func() bool { return ui.tem("confirmou-controle") && ui.tem("aviso:ativo+controle") }, "segunda pergunta e aviso com controle")
	if err := dc.SendText(`{"v":1,"t":"kd","c":"KeyA"}`); err != nil {
		t.Fatal(err)
	}
	esperarCond(t, func() bool {
		for _, e := range hw.lista() {
			if e == "tk 1e true" {
				return true
			}
		}
		return false
	}, "tecla injetada pelo backend")
	// Copiar, colar e arquivos: tecnico -> WebRTC -> backend -> pipe -> programa e de volta, so depois da segunda pergunta.
	for _, quer := range []string{"ola", "bloco"} {
		select {
		case s := <-doPrograma:
			if s != quer {
				t.Fatalf("canal de dados: %q, queria %q", s, quer)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("canal de dados: %q nao chegou", quer)
		}
	}
	if ui.tem("dados-antes-do-controle") {
		t.Fatal("o canal de dados abriu antes de o dono liberar o controle")
	}
	// Sem o aviso inicial "aviso:ativo" antes do controle o dono nao saberia da sessao.
	if !ui.tem("aviso:ativo") {
		t.Fatal("o aviso de sessao ativa deveria ter subido")
	}

	// Invariante: o pipe do programa fechou => a sessao WebRTC fecha NA HORA.
	srv.Fechar()
	if sessao.fechada.Load() {
		t.Fatal("a sessao so fecha por regra do executarBackend (ou pelo fim do WebRTC), nao pelo programa em si")
	}
	prog := cli.Fechado()
	ctlFechou := make(chan struct{})
	saida := make(chan int, 1)
	go func() {
		saida <- executarBackend(context.Background(), cfg, amb, prog, ctlFechou, atual.Load, func(ctx context.Context, _ config, _ ambiente) { <-ctx.Done() })
	}()
	select {
	case <-saida:
	case <-time.After(5 * time.Second):
		t.Fatal("executarBackend nao reagiu ao pipe fechado")
	}
	if !sessao.fechada.Load() {
		t.Fatal("o pipe do programa fechou: a sessao tinha de fechar")
	}
	esperarCond(t, func() bool { return ui.tem("dados-fechado") }, "canal de dados fechado com a sessao")
	select {
	case err := <-servido:
		if err == nil {
			t.Log("Servir terminou")
		}
	case <-time.After(2 * time.Second):
	}
	if strings.Contains(strings.Join(hw.lista(), ","), "tk 1e true") && !strings.Contains(strings.Join(hw.lista(), ","), "tk 1e false") {
		// o despachante solta tudo ao encerrar a sessao; o injetor aplica a fila ao fechar
		inj.Fechar()
		if !strings.Contains(strings.Join(hw.lista(), ","), "tk 1e false") {
			t.Fatal("a tecla apertada nao foi solta ao fim da sessao")
		}
	}
}

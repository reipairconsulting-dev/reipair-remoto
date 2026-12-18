package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"github.com/pion/webrtc/v4"
	"image"
	"io"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/reipair/reipair-remoto/agente/ajudante"
	"github.com/reipair/reipair-remoto/agente/permanente/servidor"
	"github.com/reipair/reipair-remoto/protocolo"
)

type hwFalso struct {
	mu       sync.Mutex
	desk     ajudante.Desktop
	nome     string
	anexos   int
	injecoes []ajudante.Injecao
	sas      int
	capturas int
	bloq     bool

	jan          ajudante.Janela
	anexosPadrao int
	anexo        string // nome da area em que a thread esta de fato presa quando JanelaPadrao le a janela (vazio = o nome vivo)
}

func (h *hwFalso) Desktop() ajudante.Desktop { h.mu.Lock(); defer h.mu.Unlock(); return h.desk }
func (h *hwFalso) Nome() string              { h.mu.Lock(); defer h.mu.Unlock(); return h.nome }
func (h *hwFalso) Anexar() error             { h.mu.Lock(); h.anexos++; h.mu.Unlock(); return nil }
func (h *hwFalso) NovaCaptura(b image.Rectangle) (Capturador, error) {
	h.mu.Lock()
	h.capturas++
	h.mu.Unlock()
	return capturaFalsa{w: b.Dx(), h: b.Dy()}, nil
}
func (h *hwFalso) Injetar(i ajudante.Injecao) {
	h.mu.Lock()
	h.injecoes = append(h.injecoes, i)
	h.mu.Unlock()
}
func (h *hwFalso) AnexarPadrao() error {
	h.mu.Lock()
	h.anexosPadrao++
	h.mu.Unlock()
	return nil
}

// JanelaPadrao modela o real: devolve a janela lida e o nome da area ANEXADA; se ela nao for "default", Janela{} (como hwWindows).
func (h *hwFalso) JanelaPadrao() (ajudante.Janela, string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	nome := h.anexo
	if nome == "" {
		nome = h.nome
	}
	if !strings.EqualFold(nome, "default") {
		return ajudante.Janela{}, nome
	}
	return h.jan, nome
}
func (h *hwFalso) SessaoConsole() uint32 { return 1 }
func (h *hwFalso) setJan(j ajudante.Janela, d ajudante.Desktop, nome string) {
	h.mu.Lock()
	h.jan, h.desk, h.nome, h.anexo = j, d, nome, ""
	h.mu.Unlock()
}
func (h *hwFalso) SAS() error            { h.mu.Lock(); h.sas++; h.mu.Unlock(); return nil }
func (h *hwFalso) SessaoBloqueada() bool { h.mu.Lock(); defer h.mu.Unlock(); return h.bloq }
func (h *hwFalso) setBloq(b bool)        { h.mu.Lock(); h.bloq = b; h.mu.Unlock() }
func (h *hwFalso) set(d ajudante.Desktop, nome string) {
	h.mu.Lock()
	h.desk, h.nome = d, nome
	h.mu.Unlock()
}

type capturaFalsa struct{ w, h int }

func (c capturaFalsa) Capturar(int) ([]byte, int, bool, bool, error) {
	p := make([]byte, c.w*c.h*4)
	p[0] = 0xAB
	return p, c.w * 4, true, true, nil
}
func (capturaFalsa) Fechar() {}

func pedidoParaAjudante(t *testing.T, perfil string) (map[string]string, servidor.Pedido) {
	t.Helper()
	return pedidoParaAjudanteModo(t, perfil, "com_aceite")
}

func pedidoParaAjudanteModo(t *testing.T, perfil, modo string) (map[string]string, servidor.Pedido) {
	t.Helper()
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	agora := time.Now()
	p := servidor.Pedido{Kid: "k1", Computador: "11111111-1111-4111-8111-111111111111", IDPublico: "123456789",
		Sessao: "22222222-2222-4222-8222-222222222222", LojaID: "33333333-3333-4333-8333-333333333333", Loja: "Loja", Tecnico: "Tec",
		Modo: modo, Perfil: perfil, Nonce: base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{9}, 32)), Emitido: agora.Unix() - 1, Expira: agora.Unix() + 50}
	m, err := p.Mensagem()
	if err != nil {
		t.Fatal(err)
	}
	p.Assinatura = base64.RawURLEncoding.EncodeToString(ed25519.Sign(priv, m))
	return map[string]string{"k1": base64.RawURLEncoding.EncodeToString(pub)}, p
}

// subirAjudante liga um ajudante falso a um pipe em memoria e devolve o cliente conectado.
func subirAjudante(t *testing.T, perfil string, hw *hwFalso) (*clienteAjudante, <-chan error) {
	t.Helper()
	return subirAjudanteModo(t, perfil, "com_aceite", hw)
}

func subirAjudanteModo(t *testing.T, perfil, modo string, hw *hwFalso) (*clienteAjudante, <-chan error) {
	t.Helper()
	pubs, ped := pedidoParaAjudanteModo(t, perfil, modo)
	srv, cli := net.Pipe()
	fim := make(chan error, 1)
	// o computador CONFIAVEL (vinculo do usuario) e o do pedido; o programa nao informa nada
	go func() {
		fim <- servirAjudante(srv, &ajudante.Autorizador{Publicas: pubs}, hw, time.Now, ped.Computador)
	}()
	c, err := conectarAjudante(func() (io.ReadWriteCloser, error) { return cli, nil }, ped)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Fechar)
	return c, fim
}

func TestAjudanteCapturaEInjeta(t *testing.T) {
	hw := &hwFalso{desk: ajudante.DesktopSeguro, nome: "Winlogon"}
	c, _ := subirAjudante(t, "controle=1", hw)
	b := image.Rect(0, 0, 8, 4)
	cap := novaCapturaAjudante(c, b)
	pix, stride, bgra, mudou, err := cap.Capturar(30)
	if err != nil || stride != 32 || !bgra || !mudou || pix[0] != 0xAB || len(pix) != 8*4*4 {
		t.Fatalf("quadro: %v stride=%d mudou=%v", err, stride, mudou)
	}
	// o ajudante so recria a captura quando o desktop muda: Winlogon -> protetor de tela (tambem area protegida)
	hw.set(ajudante.DesktopProtetor, "Screen-saver")
	if _, _, _, _, err := cap.Capturar(30); err != nil {
		t.Fatal(err)
	}
	if hw.capturas != 2 {
		t.Fatalf("esperava recriar a captura na troca de desktop, capturas=%d", hw.capturas)
	}
	// entrada
	if !c.injetar(ajudante.Injecao{Op: ajudante.OpTecla, Scan: 0x1c, Baixo: true}) || !c.CtrlAltDel() {
		t.Fatal("escrita falhou")
	}
	if _, _, _, _, err := cap.Capturar(30); err != nil { // sincroniza: o ajudante e sequencial
		t.Fatal(err)
	}
	hw.mu.Lock()
	defer hw.mu.Unlock()
	if len(hw.injecoes) != 1 || hw.injecoes[0].Scan != 0x1c || hw.sas != 1 {
		t.Fatalf("injecoes=%+v sas=%d", hw.injecoes, hw.sas)
	}
}

func TestAjudanteSemControleIgnoraEntrada(t *testing.T) {
	hw := &hwFalso{desk: ajudante.DesktopSeguro, nome: "Winlogon"}
	c, _ := subirAjudante(t, "controle=0", hw) // o PEDIDO ASSINADO nao concede controle
	c.injetar(ajudante.Injecao{Op: ajudante.OpBotao, Botao: 0, Baixo: true})
	c.CtrlAltDel()
	cap := novaCapturaAjudante(c, image.Rect(0, 0, 4, 2))
	if _, _, _, _, err := cap.Capturar(30); err != nil {
		t.Fatal(err)
	}
	hw.mu.Lock()
	defer hw.mu.Unlock()
	if len(hw.injecoes) != 0 || hw.sas != 0 {
		t.Fatalf("o ajudante obedeceu sem controle: %+v sas=%d", hw.injecoes, hw.sas)
	}
}

func TestAjudanteRecusaPedidoInvalido(t *testing.T) {
	pubs, ped := pedidoParaAjudante(t, "controle=0")
	ped.Perfil = "controle=1" // adulterado depois de assinado
	srv, cli := net.Pipe()
	go servirAjudante(srv, &ajudante.Autorizador{Publicas: pubs}, &hwFalso{}, time.Now, ped.Computador)
	if _, err := conectarAjudante(func() (io.ReadWriteCloser, error) { return cli, nil }, ped); err == nil {
		t.Fatal("o ajudante aceitou pedido adulterado")
	}
}

func TestAjudanteRecusaCapturarAntesDoOla(t *testing.T) {
	srv, cli := net.Pipe()
	fim := make(chan error, 1)
	go func() {
		fim <- servirAjudante(srv, &ajudante.Autorizador{Publicas: map[string]string{"k": "x"}}, &hwFalso{}, time.Now, "11111111-1111-4111-8111-111111111111")
	}()
	_ = ajudante.Escrever(cli, ajudante.TCapturar, ajudante.PedidoQuadro{L: 10, A: 10}.Bytes())
	tipo, _, _ := ajudante.LerDoAjudante(cli)
	if tipo != ajudante.TErro {
		t.Fatalf("tipo %d", tipo)
	}
	if err := <-fim; err == nil {
		t.Fatal("esperava erro")
	}
}

func TestAjudanteCaiu(t *testing.T) {
	hw := &hwFalso{desk: ajudante.DesktopSeguro, nome: "Winlogon"}
	c, _ := subirAjudante(t, "controle=1", hw)
	cap := novaCapturaAjudante(c, image.Rect(0, 0, 4, 2))
	c.rw.Close() // o ajudante some
	_, _, _, _, err := cap.Capturar(30)
	if err == nil || !errorsIs(err, errRecriarCaptura) {
		t.Fatalf("esperava errRecriarCaptura, veio %v", err)
	}
	if c.Vivo() {
		t.Fatal("conexao deveria estar marcada como morta")
	}
}

func errorsIs(err, alvo error) bool {
	for e := err; e != nil; {
		if e == alvo {
			return true
		}
		u, ok := e.(interface{ Unwrap() error })
		if !ok {
			return false
		}
		e = u.Unwrap()
	}
	return false
}

type injFalso struct{ ev []string }

func (i *injFalso) MoverAbsoluto(int32, int32) { i.ev = append(i.ev, "mover") }
func (i *injFalso) BotaoMouse(b int, baixo bool) {
	i.ev = append(i.ev, map[bool]string{true: "bd", false: "bu"}[baixo])
}
func (i *injFalso) Rolar(bool, int32) { i.ev = append(i.ev, "rolar") }
func (i *injFalso) Tecla(t protocolo.Tecla, baixo bool) {
	i.ev = append(i.ev, map[bool]string{true: "kd", false: "ku"}[baixo])
}

func TestSeguidorEInjetorRoteado(t *testing.T) {
	hw := &hwFalso{desk: ajudante.DesktopSeguro, nome: "Winlogon"}
	c, _ := subirAjudante(t, "controle=1", hw)
	desk := ajudante.DesktopPadrao
	var avisos []string
	seg := novoSeguidor(func() ajudante.Desktop { return desk }, func(e string) { avisos = append(avisos, e) })
	seg.log = nil
	loc := &injFalso{}
	inj := novoInjetorRoteado(loc, seg)

	seg.Passo() // area comum
	inj.Tecla(protocolo.Tecla{Scan: 0x1d}, true)
	if len(loc.ev) != 1 {
		t.Fatalf("area comum deve ir ao SendInput local: %v", loc.ev)
	}
	seg.DefinirAjudante(c)
	seg.LiberarEntrada() // o despachante foi ligado (so entao a entrada pode ir ao ajudante)
	desk = ajudante.DesktopSeguro
	if d := seg.Passo(); d.Fonte != ajudante.FonteAjudante || !d.Recriar {
		t.Fatalf("%+v", d)
	}
	inj.Tecla(protocolo.Tecla{Scan: 0x1c}, true) // apertada na tela segura: vai ao ajudante
	desk = ajudante.DesktopPadrao
	seg.Passo()
	seg.Passo()                                            // confirma a volta
	inj.Tecla(protocolo.Tecla{Scan: 0x1c}, false)          // solta de volta na area comum: o "soltar" nao pode ir ao SendInput local de uma tecla que o local nunca apertou
	inj.Tecla(protocolo.Tecla{Scan: 0x1d}, false)          // esta o local apertou: solta local
	if got := len(loc.ev); got != 2 || loc.ev[1] != "ku" { // [kd local da 0x1d, ku local da 0x1d]; o soltar da 0x1c foi ao ajudante
		t.Fatalf("eventos locais: %v", loc.ev)
	}
	if len(avisos) != 2 || avisos[0] != protocolo.EstSeguroAjudante || avisos[1] != protocolo.EstNormal {
		t.Fatalf("avisos ao tecnico: %v", avisos)
	}
}

func TestSeguidorSemAjudanteAvisa(t *testing.T) {
	desk := ajudante.DesktopSeguro
	var avisos []string
	seg := novoSeguidor(func() ajudante.Desktop { return desk }, func(e string) { avisos = append(avisos, e) })
	seg.log = nil
	d := seg.Passo()
	if d.Fonte != ajudante.FonteNenhuma || len(avisos) != 1 || avisos[0] != protocolo.EstSeguroSemAcesso {
		t.Fatalf("%+v %v", d, avisos)
	}
	// capturaParada nunca devolve pixel nem erro fatal
	if _, _, _, _, err := (capturaParada{}).Capturar(1); err != errSemQuadro {
		t.Fatal(err)
	}
}

// A troca de area de trabalho (UAC abriu/fechou) recomeca a captura na hora, sem a espera crescente dos outros erros.
func TestSupervisorTrocaDeDesktopRecomecaNaHora(t *testing.T) {
	s := sessaoTeste(ambienteTeste(nil, nil, &avisoFalso{}))
	s.espera = func() *backoff { return novoBackoff(5*time.Second, 5*time.Second) } // se a espera valesse, o teste estouraria
	var rodadas atomic.Int32
	s.ciclo = func() error {
		if n := rodadas.Add(1); n <= 3 {
			return fmt.Errorf("%w", errTrocouDesktop)
		}
		<-s.ctx.Done()
		return nil
	}
	s.estadoMudou(webrtc.PeerConnectionStateConnected)
	aguardar(t, func() bool { return rodadas.Load() == 4 }, "recomecou 3 vezes sem esperar")
	s.Fechar()
}

// A1: o ajudante usa o computador VINCULADO ao usuario, nunca o do pedido nem o que o programa diz. Pedido legitimo de OUTRO computador e recusado.
func TestAjudanteRecusaPedidoDeOutroComputador(t *testing.T) {
	pubs, ped := pedidoParaAjudante(t, "controle=1")
	vinculado := "99999999-9999-4999-8999-999999999999"
	srv, cli := net.Pipe()
	fim := make(chan error, 1)
	go func() {
		fim <- servirAjudante(srv, &ajudante.Autorizador{Publicas: pubs}, &hwFalso{}, time.Now, vinculado)
	}()
	if _, err := conectarAjudante(func() (io.ReadWriteCloser, error) { return cli, nil }, ped); err == nil {
		t.Fatal("o ajudante aceitou um pedido de outro computador")
	}
	if err := <-fim; err == nil {
		t.Fatal("esperava erro de autorizacao")
	}
	// mesmo com o programa escrevendo "computador" IGUAL ao do pedido no Ola (cliente adulterado), o vinculo manda
	srv2, cli2 := net.Pipe()
	fim2 := make(chan error, 1)
	go func() {
		fim2 <- servirAjudante(srv2, &ajudante.Autorizador{Publicas: pubs}, &hwFalso{}, time.Now, vinculado)
	}()
	corpo, _ := json.Marshal(map[string]any{"pedido": ped, "computador": ped.Computador})
	_ = ajudante.Escrever(cli2, ajudante.TOla, corpo)
	if tipo, _, _ := ajudante.LerDoAjudante(cli2); tipo != ajudante.TErro {
		t.Fatalf("tipo %d: o campo computador do programa deveria ser ignorado", tipo)
	}
	<-fim2
	// sem vinculo (computador vazio) recusa tudo
	srv3, cli3 := net.Pipe()
	go servirAjudante(srv3, &ajudante.Autorizador{Publicas: pubs}, &hwFalso{}, time.Now, "")
	if _, err := conectarAjudante(func() (io.ReadWriteCloser, error) { return cli3, nil }, ped); err == nil {
		t.Fatal("aceitou sem vinculo")
	}
}

// A2: o ajudante (SYSTEM) nao captura nem injeta na area comum; so na tela segura (Winlogon) e no protetor de tela.
func TestAjudanteNaoCapturaNemInjetaNaAreaComum(t *testing.T) {
	hw := &hwFalso{desk: ajudante.DesktopPadrao, nome: "Default"}
	c, _ := subirAjudante(t, "controle=1", hw)
	cap := novaCapturaAjudante(c, image.Rect(0, 0, 8, 4))
	if _, _, _, _, err := cap.Capturar(30); err == nil || errorsIs(err, errRecriarCaptura) {
		t.Fatalf("captura na area comum deveria ser erro pontual do ajudante: %v", err)
	}
	c.injetar(ajudante.Injecao{Op: ajudante.OpTecla, Scan: 0x1c, Baixo: true})
	if _, _, _, _, err := cap.Capturar(30); err == nil { // sincroniza (o ajudante e sequencial)
		t.Fatal("capturou na area comum")
	}
	hw.mu.Lock()
	if hw.capturas != 0 || hw.anexos != 0 || len(hw.injecoes) != 0 {
		t.Fatalf("na area comum o ajudante nao anexa, captura nem injeta: capturas=%d anexos=%d injecoes=%v", hw.capturas, hw.anexos, hw.injecoes)
	}
	hw.mu.Unlock()
	// desktop desconhecido tambem nao
	hw.set(ajudante.DesktopDesconhecido, "")
	if _, _, _, _, err := cap.Capturar(30); err == nil {
		t.Fatal("capturou com desktop desconhecido")
	}
	// na tela segura volta a funcionar; ao sair dela o capturador e solto
	hw.set(ajudante.DesktopSeguro, "Winlogon")
	if _, _, _, _, err := cap.Capturar(30); err != nil {
		t.Fatal(err)
	}
	c.injetar(ajudante.Injecao{Op: ajudante.OpTecla, Scan: 0x1d, Baixo: true})
	cap.Capturar(30)
	hw.set(ajudante.DesktopPadrao, "Default")
	c.injetar(ajudante.Injecao{Op: ajudante.OpTecla, Scan: 0x1e, Baixo: true})
	cap.Capturar(30)
	hw.mu.Lock()
	defer hw.mu.Unlock()
	if len(hw.injecoes) != 1 || hw.injecoes[0].Scan != 0x1d {
		t.Fatalf("so a tecla da tela segura pode passar: %+v", hw.injecoes)
	}
}

// Privacidade: com aceite do dono, o bloqueio (Win+L) pausa a injecao e o tecnico e avisado; UAC (sessao nao bloqueada) segue permitido; sem supervisao segue permitido.
func TestAjudantePausaInjecaoNoBloqueioSoComAceite(t *testing.T) {
	hw := &hwFalso{desk: ajudante.DesktopSeguro, nome: "Winlogon"}
	c, _ := subirAjudante(t, "controle=1", hw)
	cap := novaCapturaAjudante(c, image.Rect(0, 0, 8, 4))
	desk := ajudante.DesktopSeguro
	seg := novoSeguidor(func() ajudante.Desktop { return desk }, nil)
	seg.log = nil
	var avisos []string
	seg.DefinirAviso(func(e string) { avisos = append(avisos, e) })
	seg.DefinirAjudante(c)
	seg.LiberarEntrada()
	// UAC: sessao nao bloqueada, injecao permitida
	cap.Capturar(30)
	if d := seg.Passo(); d.Aviso != protocolo.EstSeguroAjudante {
		t.Fatalf("UAC: %+v", d)
	}
	c.injetar(ajudante.Injecao{Op: ajudante.OpTecla, Scan: 1, Baixo: true})
	cap.Capturar(30) // sincroniza: o ajudante e sequencial
	// Win+L: bloqueada
	hw.setBloq(true)
	if _, _, _, mudou, err := cap.Capturar(30); err != nil || !mudou || !c.Pausada() {
		t.Fatalf("o quadro deve avisar a pausa: %v pausada=%v", err, c.Pausada())
	}
	seg.Passo()
	if len(avisos) == 0 || avisos[len(avisos)-1] != protocolo.EstSeguroBloqueado {
		t.Fatalf("o tecnico deve ser avisado do bloqueio: %v", avisos)
	}
	c.injetar(ajudante.Injecao{Op: ajudante.OpTecla, Scan: 2, Baixo: true})
	c.CtrlAltDel()
	cap.Capturar(30)
	// desbloqueou
	hw.setBloq(false)
	cap.Capturar(30)
	if c.Pausada() {
		t.Fatal("pausa nao saiu depois do desbloqueio")
	}
	seg.Passo()
	if avisos[len(avisos)-1] != protocolo.EstSeguroAjudante {
		t.Fatalf("aviso depois do desbloqueio: %v", avisos)
	}
	c.injetar(ajudante.Injecao{Op: ajudante.OpTecla, Scan: 3, Baixo: true})
	cap.Capturar(30)
	hw.mu.Lock()
	var scans []uint16
	for _, i := range hw.injecoes {
		scans = append(scans, i.Scan)
	}
	sas := hw.sas
	hw.mu.Unlock()
	if len(scans) != 2 || scans[0] != 1 || scans[1] != 3 || sas != 0 {
		t.Fatalf("injecoes=%v sas=%d: a tecla 2 e o Ctrl+Alt+Del do bloqueio deviam ser descartados", scans, sas)
	}

	// acesso sem supervisao: o dono quer exatamente isso (o tecnico digita a senha do computador no bloqueio)
	hw2 := &hwFalso{desk: ajudante.DesktopSeguro, nome: "Winlogon", bloq: true}
	c2, _ := subirAjudanteModo(t, "controle=1", "sem_supervisao", hw2)
	cap2 := novaCapturaAjudante(c2, image.Rect(0, 0, 8, 4))
	c2.injetar(ajudante.Injecao{Op: ajudante.OpTecla, Scan: 9, Baixo: true})
	cap2.Capturar(30)
	hw2.mu.Lock()
	defer hw2.mu.Unlock()
	if c2.Pausada() || len(hw2.injecoes) != 1 {
		t.Fatalf("sem supervisao a injecao no bloqueio e permitida: pausada=%v injecoes=%v", c2.Pausada(), hw2.injecoes)
	}
}

// A3: a entrada so vai ao ajudante com o despachante liberado; antes disso nunca.
func TestInjetorSoUsaAjudanteComEntradaLiberada(t *testing.T) {
	hw := &hwFalso{desk: ajudante.DesktopSeguro, nome: "Winlogon"}
	c, _ := subirAjudante(t, "controle=1", hw)
	seg := novoSeguidor(func() ajudante.Desktop { return ajudante.DesktopSeguro }, nil)
	seg.log = nil
	seg.DefinirAjudante(c)
	seg.Passo()
	loc := &injFalso{}
	inj := novoInjetorRoteado(loc, seg)
	inj.Tecla(protocolo.Tecla{Scan: 0x1c}, true)
	cap := novaCapturaAjudante(c, image.Rect(0, 0, 4, 2))
	cap.Capturar(30)
	hw.mu.Lock()
	n := len(hw.injecoes)
	hw.mu.Unlock()
	if n != 0 {
		t.Fatalf("o ajudante recebeu entrada antes de a entrada ser liberada: %d", n)
	}
	seg.LiberarEntrada()
	inj.Tecla(protocolo.Tecla{Scan: 0x1d}, true)
	cap.Capturar(30)
	hw.mu.Lock()
	defer hw.mu.Unlock()
	if len(hw.injecoes) != 1 || hw.injecoes[0].Scan != 0x1d {
		t.Fatalf("%+v", hw.injecoes)
	}
}

// A3: o programa so conecta ao ajudante depois de retido=false (codigo confirmado); sem o Sim nunca conecta.
func TestAjudanteSoConectaDepoisDeLiberado(t *testing.T) {
	_, ped := pedidoParaAjudante(t, "controle=1")
	var aberturas atomic.Int32
	abrir := func() (io.ReadWriteCloser, error) {
		aberturas.Add(1)
		return nil, fmt.Errorf("sem ajudante neste teste")
	}

	v := verifTeste(t)
	gate := make(chan bool)
	perguntado := make(chan string, 1)
	amb := ambienteTeste(nil, func() bool { return true }, &avisoFalso{})
	fim := prepararTelaSeguraCom(&amb, false, &injFalso{}, &ped, abrir)
	defer fim()
	amb.confirmarCodigo = func(c string) bool { perguntado <- c; return <-gate }
	s := novaSessaoBase(config{fps: 30, verif: v}, amb, func(any) {})
	s.ciclo = func() error { <-s.ctx.Done(); return nil }
	defer s.Fechar()
	s.iniciar()
	go s.confirmarCodigo((&canalFalso{}).enviar)
	<-perguntado
	time.Sleep(50 * time.Millisecond)
	if aberturas.Load() != 0 || !s.retido.Load() {
		t.Fatalf("conectou ao ajudante antes do Sim: aberturas=%d", aberturas.Load())
	}
	gate <- true
	aguardar(t, func() bool { return aberturas.Load() == 1 }, "conexao ao ajudante depois do Sim")

	// sem o Sim: nunca
	var n2 atomic.Int32
	amb2 := ambienteTeste(nil, func() bool { return true }, &avisoFalso{})
	fim2 := prepararTelaSeguraCom(&amb2, false, &injFalso{}, &ped, func() (io.ReadWriteCloser, error) { n2.Add(1); return nil, fmt.Errorf("x") })
	defer fim2()
	amb2.confirmarCodigo = func(string) bool { return false }
	s2 := novaSessaoBase(config{fps: 30, verif: verifTeste(t)}, amb2, func(any) {})
	s2.iniciar()
	s2.confirmarCodigo(func(string) {})
	time.Sleep(50 * time.Millisecond)
	if n2.Load() != 0 {
		t.Fatalf("conectou ao ajudante sem o dono confirmar: %d", n2.Load())
	}
}

// A5: a sessao termina enquanto a conexao com o ajudante esta sendo feita: a conexao e fechada na hora, nao fica orfa.
func TestAjudanteConexaoOrfaFechada(t *testing.T) {
	pubs, ped := pedidoParaAjudante(t, "controle=1")
	hw := &hwFalso{desk: ajudante.DesktopSeguro, nome: "Winlogon"}
	srv, cli := net.Pipe()
	fimSrv := make(chan error, 1)
	go func() {
		fimSrv <- servirAjudante(srv, &ajudante.Autorizador{Publicas: pubs}, hw, time.Now, ped.Computador)
	}()
	liberaAbrir := make(chan struct{})
	abrir := func() (io.ReadWriteCloser, error) { <-liberaAbrir; return cli, nil }
	amb := ambienteTeste(nil, func() bool { return true }, &avisoFalso{})
	fim := prepararTelaSeguraCom(&amb, false, &injFalso{}, &ped, abrir)
	amb.aoLiberar() // video liberado: a goroutine comeca a abrir (bloqueada em liberaAbrir)
	fim()           // ... e a sessao termina antes de a conexao ficar pronta
	close(liberaAbrir)
	select {
	case <-fimSrv: // o ajudante viu a conexao cair
	case <-time.After(3 * time.Second):
		t.Fatal("a conexao orfa com o ajudante continuou aberta")
	}
	if amb.seguidor.conexao.Load() != nil {
		t.Fatal("o seguidor guardou uma conexao depois do fim da sessao")
	}
	// e uma conexao nova depois do fim e recusada
	if amb.seguidor.DefinirAjudante(&clienteAjudante{rw: cli}) {
		t.Fatal("aceitou ajudante depois do fim da sessao")
	}
}

// R5: um ajudante que aceita o pedido e nunca responde nao prende o programa.
func TestConectarAjudanteTemPrazoNoOlaOk(t *testing.T) {
	antigo := prazoOlaOk
	prazoOlaOk = 150 * time.Millisecond
	defer func() { prazoOlaOk = antigo }()
	_, ped := pedidoParaAjudante(t, "controle=0")
	srv, cli := net.Pipe()
	defer srv.Close()
	go io.Copy(io.Discard, srv) // le o Ola e nao responde nunca
	feito := make(chan error, 1)
	go func() {
		_, err := conectarAjudante(func() (io.ReadWriteCloser, error) { return cli, nil }, ped)
		feito <- err
	}()
	select {
	case err := <-feito:
		if err == nil || !strings.Contains(err.Error(), "prazo") {
			t.Fatalf("esperava erro de prazo: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("conectarAjudante nao tem prazo para o OlaOk")
	}
}

func comValidadeZero(t *testing.T) {
	a, b := validadeJanelaAjudante, validadeElevada
	validadeJanelaAjudante, validadeElevada = 0, 0
	t.Cleanup(func() { validadeJanelaAjudante, validadeElevada = a, b })
}

// Janela de administrador em primeiro plano na area comum: o ajudante injeta; com janela comum descarta (teste negativo); sessao 0 e outra sessao descartam.
func TestAjudanteInjetaEmJanelaElevadaDaAreaComum(t *testing.T) {
	comValidadeZero(t)
	hw := &hwFalso{desk: ajudante.DesktopPadrao, nome: "Default"}
	c, _ := subirAjudante(t, "controle=1", hw)
	cap := novaCapturaAjudante(c, image.Rect(0, 0, 4, 2))
	n := func() int { cap.Capturar(30); hw.mu.Lock(); defer hw.mu.Unlock(); return len(hw.injecoes) }
	tecla := func(s uint16, baixo bool) {
		c.injetar(ajudante.Injecao{Op: ajudante.OpTecla, Scan: s, Baixo: baixo})
	}
	elev := ajudante.Janela{Valida: true, Integ: ajudante.IntegAlta, Sessao: 1}

	hw.setJan(ajudante.Janela{Valida: true, Integ: ajudante.IntegMedia, Sessao: 1}, ajudante.DesktopPadrao, "Default")
	tecla(0x1c, true)
	if n() != 0 || hw.anexosPadrao != 0 {
		t.Fatal("injetou com janela comum em primeiro plano")
	}
	for _, j := range []ajudante.Janela{{Valida: true, Integ: ajudante.IntegSistema, Sessao: 0}, {Valida: true, Integ: ajudante.IntegAlta, Sessao: 7}, {}} {
		hw.setJan(j, ajudante.DesktopPadrao, "Default")
		tecla(0x1c, true)
		if n() != 0 {
			t.Fatalf("injetou para %+v", j)
		}
	}
	// JanelaPadrao lida com a thread ainda presa em "Winlogon" (logo apos o UAC), mesmo com o nome vivo ja "Default" e uma janela elevada: a leitura nao vale
	// para a area comum e nao pode autorizar a injecao nela
	hw.setJan(elev, ajudante.DesktopPadrao, "Default")
	hw.mu.Lock()
	hw.anexo = "Winlogon"
	hw.mu.Unlock()
	tecla(0x1c, true)
	if n() != 0 {
		t.Fatal("injetou na area comum com a janela lida na area anterior")
	}
	hw.setJan(elev, ajudante.DesktopPadrao, "Default")
	tecla(0x1d, true)
	if n() != 1 || hw.anexosPadrao != 1 {
		t.Fatalf("nao injetou na janela elevada: %d", n())
	}
	// area criada por outro programa: nunca, mesmo com janela elevada
	hw.setJan(elev, ajudante.DesktopDesconhecido, "Teste")
	tecla(0x1e, true)
	if n() != 1 {
		t.Fatal("injetou em area desconhecida")
	}
	// o "soltar" do que o ajudante apertou passa mesmo depois de a janela deixar de ser elevada; o de uma tecla que ele nao apertou nao passa
	hw.setJan(ajudante.Janela{Valida: true, Integ: ajudante.IntegMedia, Sessao: 1}, ajudante.DesktopPadrao, "Default")
	tecla(0x1d, false)
	tecla(0x2c, false)
	if n() != 2 {
		t.Fatalf("soltar deveria passar so para a tecla apertada pelo ajudante: %d", n())
	}
}

// O clique que sai da janela elevada: apertar na elevada (ajudante), soltar mesmo com o primeiro plano ja mudado (ajudante); depois volta ao SendInput local.
func TestRoteamentoJanelaElevadaTransicao(t *testing.T) {
	comValidadeZero(t)
	hw := &hwFalso{desk: ajudante.DesktopPadrao, nome: "Default"}
	c, _ := subirAjudante(t, "controle=1", hw)
	elev := false
	seg := novoSeguidor(func() ajudante.Desktop { return ajudante.DesktopPadrao }, nil)
	var logs []string
	seg.log = func(f string, a ...any) { logs = append(logs, fmt.Sprintf(f, a...)) }
	seg.elevada = func() bool { return elev }
	seg.DefinirAjudante(c)
	seg.LiberarEntrada()
	seg.Passo()
	loc := &injFalso{}
	inj := novoInjetorRoteado(loc, seg)
	cap := novaCapturaAjudante(c, image.Rect(0, 0, 4, 2))
	nAj := func() int { cap.Capturar(30); hw.mu.Lock(); defer hw.mu.Unlock(); return len(hw.injecoes) }

	inj.Tecla(protocolo.Tecla{Scan: 0x1}, true) // comum: local
	if len(loc.ev) != 1 || nAj() != 0 {
		t.Fatalf("local=%v", loc.ev)
	}
	elev = true
	hw.setJan(ajudante.Janela{Valida: true, Integ: ajudante.IntegAlta, Sessao: 1}, ajudante.DesktopPadrao, "Default")
	inj.MoverAbsoluto(10, 10)
	inj.BotaoMouse(0, true) // apertar na janela elevada
	if nAj() != 2 || len(loc.ev) != 1 {
		t.Fatalf("aju=%d local=%v", nAj(), loc.ev)
	}
	// o primeiro plano muda no meio do clique: a janela passa a ser comum
	elev = false
	hw.setJan(ajudante.Janela{Valida: true, Integ: ajudante.IntegMedia, Sessao: 1}, ajudante.DesktopPadrao, "Default")
	inj.BotaoMouse(0, false) // soltar: vai ao ajudante (que apertou) e ele aceita
	if nAj() != 3 || len(loc.ev) != 1 {
		t.Fatalf("soltar: aju=%d local=%v", nAj(), loc.ev)
	}
	inj.MoverAbsoluto(20, 20) // de volta ao local
	if len(loc.ev) != 2 && nAj() != 3 {
		t.Fatal("nao voltou ao SendInput local")
	}
	if len(logs) != 2 || logs[0] != "entrada: janela de administrador em primeiro plano, usando o ajudante" || logs[1] != "entrada: de volta ao SendInput local" {
		t.Fatalf("logs: %q", logs)
	}
}

// Sem entrada liberada ou sem ajudante vivo, a janela elevada nao leva a entrada a lugar nenhum alem do SendInput local.
func TestRoteamentoJanelaElevadaExigeLiberacao(t *testing.T) {
	seg := novoSeguidor(func() ajudante.Desktop { return ajudante.DesktopPadrao }, nil)
	seg.log = nil
	seg.elevada = func() bool { return true }
	seg.Passo()
	loc := &injFalso{}
	inj := novoInjetorRoteado(loc, seg)
	inj.Tecla(protocolo.Tecla{Scan: 1}, true)
	seg.LiberarEntrada()
	inj.Tecla(protocolo.Tecla{Scan: 2}, true) // sem conexao: local
	if len(loc.ev) != 2 {
		t.Fatalf("%v", loc.ev)
	}
}

func aguardarCond(t *testing.T, o string, cond func() bool) {
	t.Helper()
	fim := time.Now().Add(2 * time.Second)
	for !cond() {
		if time.Now().After(fim) {
			t.Fatalf("tempo esgotado esperando: %s", o)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// I1: tecla/botao apertado LOCAL e solto depois que a janela em primeiro plano virou elevada (Alt+Tab): o soltar vai ao local E ao ajudante.
func TestSoltarLocalChegaAoAjudanteQuandoAJanelaVirouElevada(t *testing.T) {
	hw := &hwFalso{desk: ajudante.DesktopPadrao, nome: "Default"}
	c, _ := subirAjudante(t, "controle=1", hw)
	elev := false
	seg := novoSeguidor(func() ajudante.Desktop { return ajudante.DesktopPadrao }, nil)
	seg.log = nil
	seg.elevada = func() bool { return elev }
	seg.DefinirAjudante(c)
	seg.LiberarEntrada()
	seg.Passo()
	loc := &injFalso{}
	inj := novoInjetorRoteado(loc, seg) // cache de 200 ms valendo: o soltar tem de consultar SEM cache
	cap := novaCapturaAjudante(c, image.Rect(0, 0, 4, 2))
	nAj := func() int { cap.Capturar(30); hw.mu.Lock(); defer hw.mu.Unlock(); return len(hw.injecoes) }

	alt := protocolo.Tecla{Scan: 0x38}
	inj.Tecla(alt, true)    // Alt apertado no local
	inj.BotaoMouse(0, true) // e o botao
	if len(loc.ev) != 2 || nAj() != 0 {
		t.Fatalf("local=%v", loc.ev)
	}
	elev = true // Alt+Tab: o primeiro plano virou a janela elevada
	hw.setJan(ajudante.Janela{Valida: true, Integ: ajudante.IntegAlta, Sessao: 1}, ajudante.DesktopPadrao, "Default")
	inj.Tecla(alt, false)
	inj.BotaoMouse(0, false)
	if len(loc.ev) != 4 {
		t.Fatalf("o soltar tambem tem de ir ao local: %v", loc.ev)
	}
	if nAj() != 2 {
		t.Fatalf("o soltar deveria chegar ao ajudante: %d", nAj())
	}
	hw.mu.Lock()
	defer hw.mu.Unlock()
	if hw.injecoes[0].Op != ajudante.OpTecla || hw.injecoes[0].Scan != 0x38 || hw.injecoes[0].Baixo || hw.injecoes[1].Op != ajudante.OpBotao || hw.injecoes[1].Baixo {
		t.Fatalf("%+v", hw.injecoes)
	}
}

// I1 (negativos): janela comum, entrada nao liberada e ajudante morto nao levam o soltar ao ajudante.
func TestSoltarLocalNaoVaiAoAjudanteSemCondicoes(t *testing.T) {
	hw := &hwFalso{desk: ajudante.DesktopPadrao, nome: "Default"}
	c, _ := subirAjudante(t, "controle=1", hw)
	hw.setJan(ajudante.Janela{Valida: true, Integ: ajudante.IntegAlta, Sessao: 1}, ajudante.DesktopPadrao, "Default")
	cap := novaCapturaAjudante(c, image.Rect(0, 0, 4, 2))
	nAj := func() int { cap.Capturar(30); hw.mu.Lock(); defer hw.mu.Unlock(); return len(hw.injecoes) }
	elev := false
	seg := novoSeguidor(func() ajudante.Desktop { return ajudante.DesktopPadrao }, nil)
	seg.log = nil
	seg.elevada = func() bool { return elev }
	seg.DefinirAjudante(c)
	seg.Passo()
	inj := novoInjetorRoteado(&injFalso{}, seg)
	elev = true
	inj.Tecla(protocolo.Tecla{Scan: 1}, false) // entrada nao liberada
	if nAj() != 0 {
		t.Fatal("soltar foi ao ajudante sem a entrada liberada")
	}
	seg.LiberarEntrada()
	elev = false
	inj.Tecla(protocolo.Tecla{Scan: 1}, false) // janela comum
	if nAj() != 0 {
		t.Fatal("soltar foi ao ajudante com janela comum")
	}
	c.Fechar()
	elev = true
	inj.Tecla(protocolo.Tecla{Scan: 1}, false) // ajudante morto: nao panica nem trava
}

// I2: ao sair (conexao fechada) o ajudante solta o que apertou na area comum, anexando a area comum.
func TestAjudanteSoltaTudoAoSair(t *testing.T) {
	comValidadeZero(t)
	hw := &hwFalso{desk: ajudante.DesktopPadrao, nome: "Default"}
	c, fim := subirAjudante(t, "controle=1", hw)
	hw.setJan(ajudante.Janela{Valida: true, Integ: ajudante.IntegAlta, Sessao: 1}, ajudante.DesktopPadrao, "Default")
	cap := novaCapturaAjudante(c, image.Rect(0, 0, 4, 2))
	c.injetar(ajudante.Injecao{Op: ajudante.OpTecla, Scan: 0x38, Baixo: true})
	c.injetar(ajudante.Injecao{Op: ajudante.OpTecla, Scan: 0x4d, Estendida: true, Baixo: true})
	c.injetar(ajudante.Injecao{Op: ajudante.OpBotao, Botao: 1, Baixo: true})
	cap.Capturar(30) // sincroniza
	hw.mu.Lock()
	antes, ap := len(hw.injecoes), hw.anexosPadrao
	hw.mu.Unlock()
	if antes != 3 {
		t.Fatalf("injecoes antes: %d", antes)
	}
	c.Fechar()
	if err := <-fim; err == nil {
		t.Fatal("esperava erro de leitura")
	}
	hw.mu.Lock()
	defer hw.mu.Unlock()
	soltas := map[string]bool{}
	for _, i := range hw.injecoes[antes:] {
		if i.Baixo {
			t.Fatalf("injecao de saida deveria ser soltar: %+v", i)
		}
		switch {
		case i.Op == ajudante.OpTecla && i.Scan == 0x38 && !i.Estendida:
			soltas["alt"] = true
		case i.Op == ajudante.OpTecla && i.Scan == 0x4d && i.Estendida:
			soltas["dir"] = true
		case i.Op == ajudante.OpBotao && i.Botao == 1:
			soltas["btn"] = true
		}
	}
	if len(soltas) != 3 || len(hw.injecoes) != 6 {
		t.Fatalf("soltou %v, injecoes=%+v", soltas, hw.injecoes)
	}
	if hw.anexosPadrao <= ap {
		t.Fatal("ao sair deveria anexar a area comum para soltar")
	}
}

// I2: se a entrada ja nao esta na area comum ao sair, usa o Anexar normal; falha ao anexar so e logada (nada de panico).
func TestAjudanteSoltaTudoAoSairEmOutraArea(t *testing.T) {
	comValidadeZero(t)
	hw := &hwFalso{desk: ajudante.DesktopPadrao, nome: "Default"}
	c, fim := subirAjudante(t, "controle=1", hw)
	hw.setJan(ajudante.Janela{Valida: true, Integ: ajudante.IntegAlta, Sessao: 1}, ajudante.DesktopPadrao, "Default")
	cap := novaCapturaAjudante(c, image.Rect(0, 0, 4, 2))
	c.injetar(ajudante.Injecao{Op: ajudante.OpTecla, Scan: 0x38, Baixo: true})
	cap.Capturar(30)
	hw.mu.Lock()
	hw.desk, hw.nome = ajudante.DesktopSeguro, "Winlogon"
	ax, ap := hw.anexos, hw.anexosPadrao
	hw.mu.Unlock()
	c.Fechar()
	<-fim
	hw.mu.Lock()
	defer hw.mu.Unlock()
	if hw.anexos != ax+1 || hw.anexosPadrao != ap || len(hw.injecoes) != 2 || hw.injecoes[1].Baixo {
		t.Fatalf("anexos=%d padrao=%d inj=%+v", hw.anexos, hw.anexosPadrao, hw.injecoes)
	}
}

// I3: janela nao elevada na area comum: o ajudante descarta e AVISA; o programa volta ao SendInput local por um tempo e depois tenta o ajudante de novo.
func TestAjudanteAvisaJanelaNaoElevadaEProgramaVoltaAoLocal(t *testing.T) {
	comValidadeZero(t)
	d, i := duracaoRecusaAjudante, intervaloAvisoAjudante
	duracaoRecusaAjudante, intervaloAvisoAjudante = 150*time.Millisecond, time.Hour
	t.Cleanup(func() { duracaoRecusaAjudante, intervaloAvisoAjudante = d, i })
	hw := &hwFalso{desk: ajudante.DesktopPadrao, nome: "Default"}
	c, _ := subirAjudante(t, "controle=1", hw)
	// janela de outro usuario: acesso negado ao ler; o programa a trata como elevada, o ajudante nao a aceita
	hw.setJan(ajudante.Janela{Valida: true, Integ: ajudante.IntegMedia, Sessao: 2}, ajudante.DesktopPadrao, "Default")
	seg := novoSeguidor(func() ajudante.Desktop { return ajudante.DesktopPadrao }, nil)
	seg.log = nil
	seg.elevada = func() bool { return true }
	seg.DefinirAjudante(c)
	seg.LiberarEntrada()
	seg.Passo()
	loc := &injFalso{}
	inj := novoInjetorRoteado(loc, seg)

	inj.MoverAbsoluto(1, 1) // vai ao ajudante, que descarta e avisa
	aguardarCond(t, "aviso do ajudante", c.Recusando)
	inj.MoverAbsoluto(2, 2)
	inj.Tecla(protocolo.Tecla{Scan: 9}, true)
	if len(loc.ev) != 2 {
		t.Fatalf("durante a recusa a entrada tem de ir ao SendInput local: %v", loc.ev)
	}
	time.Sleep(200 * time.Millisecond)
	if c.Recusando() {
		t.Fatal("a recusa deveria ter vencido")
	}
	inj.MoverAbsoluto(3, 3) // tenta o ajudante de novo
	if len(loc.ev) != 2 {
		t.Fatalf("depois da recusa o programa deveria tentar o ajudante: %v", loc.ev)
	}
}

// I3: o ajudante manda no maximo um aviso por intervalo.
func TestAjudanteLimitaAvisos(t *testing.T) {
	comValidadeZero(t)
	i := intervaloAvisoAjudante
	intervaloAvisoAjudante = 80 * time.Millisecond
	t.Cleanup(func() { intervaloAvisoAjudante = i })
	hw := &hwFalso{desk: ajudante.DesktopPadrao, nome: "Default"}
	c, _ := subirAjudante(t, "controle=1", hw)
	hw.setJan(ajudante.Janela{Valida: true, Integ: ajudante.IntegMedia, Sessao: 1}, ajudante.DesktopPadrao, "Default")
	cap := novaCapturaAjudante(c, image.Rect(0, 0, 4, 2))
	for n := 0; n < 20; n++ {
		c.injetar(ajudante.Injecao{Op: ajudante.OpMover, AX: int32(n), AY: 1})
	}
	cap.Capturar(30) // sincroniza: todas as 20 foram processadas
	aguardarCond(t, "primeiro aviso", func() bool { return c.avisos.Load() >= 1 })
	if n := c.avisos.Load(); n != 1 {
		t.Fatalf("avisos em rajada: %d", n)
	}
	time.Sleep(120 * time.Millisecond)
	c.injetar(ajudante.Injecao{Op: ajudante.OpMover, AX: 1, AY: 1})
	aguardarCond(t, "segundo aviso", func() bool { return c.avisos.Load() >= 2 })
	if n := c.avisos.Load(); n != 2 {
		t.Fatalf("avisos: %d", n)
	}
}

// I3 (compatibilidade): programa antigo (Ola sem "avisos") nunca recebe TAviso; o proximo quadro e a resposta normal.
func TestAjudanteNaoAvisaProgramaAntigo(t *testing.T) {
	pubs, ped := pedidoParaAjudanteModo(t, "controle=1", "com_aceite")
	hw := &hwFalso{desk: ajudante.DesktopPadrao, nome: "Default", jan: ajudante.Janela{Valida: true, Integ: ajudante.IntegMedia, Sessao: 1}}
	srv, cli := net.Pipe()
	defer cli.Close()
	go servirAjudante(srv, &ajudante.Autorizador{Publicas: pubs}, hw, time.Now, ped.Computador)
	corpo, _ := json.Marshal(map[string]any{"pedido": ped})
	_ = ajudante.Escrever(cli, ajudante.TOla, corpo)
	if tipo, _, _ := ajudante.LerDoAjudante(cli); tipo != ajudante.TOlaOk {
		t.Fatalf("tipo %d", tipo)
	}
	_ = ajudante.Escrever(cli, ajudante.TInjetar, ajudante.CodificarInjecao(ajudante.Injecao{Op: ajudante.OpMover, AX: 1, AY: 1}))
	_ = ajudante.Escrever(cli, ajudante.TCapturar, ajudante.PedidoQuadro{L: 4, A: 2}.Bytes())
	if tipo, _, err := ajudante.LerDoAjudante(cli); err != nil || tipo != ajudante.TErro {
		t.Fatalf("programa antigo deveria receber so a resposta ao pedido: tipo=%d err=%v", tipo, err)
	}
}

// M1: JanelaPadrao e o nome anexado andam juntos; leitura feita com a thread em outra area nao autoriza a comum, mesmo com o nome vivo "Default".
func TestJanelaPadraoNomeAnexadoCaseInsensitive(t *testing.T) {
	comValidadeZero(t)
	hw := &hwFalso{desk: ajudante.DesktopPadrao, nome: "DEFAULT"}
	c, _ := subirAjudante(t, "controle=1", hw)
	cap := novaCapturaAjudante(c, image.Rect(0, 0, 4, 2))
	hw.setJan(ajudante.Janela{Valida: true, Integ: ajudante.IntegAlta, Sessao: 1}, ajudante.DesktopPadrao, "DEFAULT")
	c.injetar(ajudante.Injecao{Op: ajudante.OpTecla, Scan: 5, Baixo: true})
	cap.Capturar(30)
	hw.mu.Lock()
	n := len(hw.injecoes)
	hw.mu.Unlock()
	if n != 1 {
		t.Fatalf("nome em maiusculas deveria valer: %d", n)
	}
}

// M3: ao anexar a thread a area comum o capturador atual e fechado: ao voltar a tela segura (mesmo nome) o proximo TCapturar recria e anexa de novo.
func TestAnexarPadraoFechaOCapturador(t *testing.T) {
	comValidadeZero(t)
	hw := &hwFalso{desk: ajudante.DesktopSeguro, nome: "Winlogon"}
	c, _ := subirAjudante(t, "controle=1", hw)
	cap := novaCapturaAjudante(c, image.Rect(0, 0, 4, 2))
	if _, _, _, _, err := cap.Capturar(30); err != nil {
		t.Fatal(err)
	}
	hw.mu.Lock()
	cap0, ax0 := hw.capturas, hw.anexos
	hw.mu.Unlock()
	if cap0 != 1 {
		t.Fatalf("capturas=%d", cap0)
	}
	// a entrada passa a area comum com janela elevada: o ajudante injeta (anexando a thread a ela)
	hw.setJan(ajudante.Janela{Valida: true, Integ: ajudante.IntegAlta, Sessao: 1}, ajudante.DesktopPadrao, "Default")
	c.injetar(ajudante.Injecao{Op: ajudante.OpTecla, Scan: 5, Baixo: true})
	cap.Capturar(30)
	// volta a tela segura com o MESMO nome de antes: sem o fechamento o capturador velho seria reaproveitado com a thread em outra area
	hw.set(ajudante.DesktopSeguro, "Winlogon")
	if _, _, _, _, err := cap.Capturar(30); err != nil {
		t.Fatal(err)
	}
	hw.mu.Lock()
	defer hw.mu.Unlock()
	if hw.capturas != cap0+1 || hw.anexos != ax0+1 {
		t.Fatalf("o capturador deveria ter sido recriado e a thread anexada de novo: capturas=%d anexos=%d (antes %d/%d)", hw.capturas, hw.anexos, cap0, ax0)
	}
}

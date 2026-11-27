package main

import (
	"fmt"
	"image"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"

	"github.com/reipair/reipair-remoto/agente/entrada"
	"github.com/reipair/reipair-remoto/protocolo"
)

// injetorFalso registra os eventos (seguro para varias goroutines).
type injetorFalso struct {
	mu      sync.Mutex
	eventos []string
}

func (f *injetorFalso) add(s string) { f.mu.Lock(); f.eventos = append(f.eventos, s); f.mu.Unlock() }
func (f *injetorFalso) lista() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.eventos...)
}
func (f *injetorFalso) MoverAbsoluto(ax, ay int32) { f.add(fmt.Sprintf("mv %d %d", ax, ay)) }
func (f *injetorFalso) BotaoMouse(b int, baixo bool) {
	f.add(fmt.Sprintf("bt %d %v", b, baixo))
}
func (f *injetorFalso) Rolar(h bool, d int32) { f.add(fmt.Sprintf("rl %v %d", h, d)) }
func (f *injetorFalso) Tecla(t protocolo.Tecla, baixo bool) {
	f.add(fmt.Sprintf("tk %x %v", t.Scan, baixo))
}

// avisoFalso guarda o historico do indicador.
type avisoFalso struct {
	mu   sync.Mutex
	hist []string
}

func (a *avisoFalso) Atualizar(ativo, controle bool) {
	a.mu.Lock()
	a.hist = append(a.hist, fmt.Sprintf("%v/%v", ativo, controle))
	a.mu.Unlock()
}
func (a *avisoFalso) ultimo() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.hist) == 0 {
		return ""
	}
	return a.hist[len(a.hist)-1]
}

var monitorTeste = image.Rect(0, 0, 1920, 1080)

func ambienteTeste(inj entrada.Injetor, confirmar func() bool, aviso indicador) ambiente {
	return ambiente{
		injetor:   inj,
		confirmar: confirmar,
		aviso:     aviso,
		limites:   func() (image.Rectangle, error) { return monitorTeste, nil },
		geometria: geometriaDe,
	}
}

func aguardar(t *testing.T, cond func() bool, msg string) {
	t.Helper()
	for i := 0; i < 400; i++ {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timeout: %s", msg)
}

func msgTecla(c string) []byte { return []byte(`{"v":1,"t":"kd","c":"` + c + `"}`) }

func sessaoTeste(amb ambiente) *Sessao {
	s := novaSessaoBase(config{fps: 30}, amb, func(any) {})
	s.ciclo = func() error { <-s.ctx.Done(); return nil }
	s.espera = func() *backoff { return novoBackoff(time.Millisecond, 5*time.Millisecond) }
	return s
}

func TestEntradaSoLigaDepoisDoSimLocal(t *testing.T) {
	inj := &injetorFalso{}
	liberar := make(chan bool)
	av := &avisoFalso{}
	s := sessaoTeste(ambienteTeste(inj, func() bool { return <-liberar }, av))
	s.iniciar()
	if av.ultimo() != "true/false" {
		t.Fatalf("aviso de sessao ativa deveria subir sem controle: %v", av.hist)
	}
	// antes da resposta: ignorada
	s.tratarMensagem(msgTecla("KeyA"), func(string) {})
	if len(inj.lista()) != 0 {
		t.Fatalf("entrada antes do 'Sim' nao pode ser injetada: %v", inj.lista())
	}
	liberar <- true
	aguardar(t, func() bool { return s.desp.Load() != nil }, "despachante apos o Sim")
	aguardar(t, func() bool { return av.ultimo() == "true/true" }, "aviso com controle")
	s.tratarMensagem(msgTecla("KeyA"), func(string) {})
	if len(inj.lista()) != 1 {
		t.Fatalf("depois do Sim deve injetar: %v", inj.lista())
	}
	s.Fechar()
	if av.ultimo() != "false/false" {
		t.Fatalf("o aviso deve sumir ao fechar: %v", av.hist)
	}
}

func TestRespostaNaoMantemEntradaDesligada(t *testing.T) {
	inj := &injetorFalso{}
	respondeu := make(chan struct{})
	av := &avisoFalso{}
	s := sessaoTeste(ambienteTeste(inj, func() bool { defer close(respondeu); return false }, av))
	s.iniciar()
	<-respondeu
	time.Sleep(20 * time.Millisecond)
	s.tratarMensagem(msgTecla("KeyA"), func(string) {})
	if s.desp.Load() != nil || len(inj.lista()) != 0 {
		t.Fatal("com 'Nao' nada pode ser injetado")
	}
	if av.ultimo() != "true/false" {
		t.Fatalf("o aviso deve dizer que nao ha controle: %v", av.hist)
	}
	s.Fechar()
}

func TestSemFlagEntradaNuncaPerguntaNemInjeta(t *testing.T) {
	perguntou := false
	s := sessaoTeste(ambienteTeste(nil, func() bool { perguntou = true; return true }, &avisoFalso{}))
	s.iniciar()
	time.Sleep(20 * time.Millisecond)
	s.tratarMensagem(msgTecla("KeyA"), func(string) {})
	if perguntou || s.desp.Load() != nil {
		t.Fatal("sem -entrada nao ha pergunta nem despachante")
	}
	s.Fechar()
}

func TestSimDepoisDeFecharNaoLigaNada(t *testing.T) {
	inj := &injetorFalso{}
	liberar := make(chan bool)
	av := &avisoFalso{}
	s := sessaoTeste(ambienteTeste(inj, func() bool { return <-liberar }, av))
	s.iniciar()
	s.Fechar() // a sessao acaba com a caixa ainda aberta
	liberar <- true
	time.Sleep(50 * time.Millisecond)
	d := s.desp.Load()
	if d != nil {
		d.Tratar(protocolo.Mensagem{T: protocolo.TeclaBaixo, C: "KeyA"})
	}
	if len(inj.lista()) != 0 {
		t.Fatalf("sessao ja fechada: nada de entrada: %v", inj.lista())
	}
	if av.ultimo() != "false/false" {
		t.Fatalf("o aviso nao pode reaparecer depois de fechar: %v", av.hist)
	}
}

func TestPingResponderPongEVersaoDesconhecidaRecusada(t *testing.T) {
	s := sessaoTeste(ambienteTeste(nil, nil, &avisoFalso{}))
	var resp string
	s.tratarMensagem([]byte(`{"v":1,"t":"ping","ts":42.5}`), func(x string) { resp = x })
	if !strings.Contains(resp, `"t":"pong"`) || !strings.Contains(resp, `"ts":42.5`) || !strings.Contains(resp, `"v":1`) {
		t.Fatalf("pong: %s", resp)
	}
	resp = ""
	s.tratarMensagem([]byte(`{"t":"ping","ts":1}`), func(x string) { resp = x })
	s.tratarMensagem([]byte(`{"v":2,"t":"ping","ts":1}`), func(x string) { resp = x })
	if resp != "" {
		t.Fatalf("versao desconhecida nao pode ser respondida: %s", resp)
	}
	s.Fechar()
}

func TestLogDeEntradaRecusadaTemLimiteDeFrequencia(t *testing.T) {
	s := sessaoTeste(ambienteTeste(nil, nil, &avisoFalso{}))
	var n atomic.Int32
	s.logEntrada = novoLogLimitado(time.Hour)
	s.logEntrada.saida = func(string) { n.Add(1) }
	for i := 0; i < 1000; i++ {
		s.tratarMensagem([]byte(`lixo`), func(string) {})
	}
	if n.Load() != 1 {
		t.Fatalf("1000 mensagens ruins deveriam gerar 1 linha, geraram %d", n.Load())
	}
	s.Fechar()
}

func sessaoComEntrada(t *testing.T) (*Sessao, *injetorFalso) {
	t.Helper()
	inj := &injetorFalso{}
	s := sessaoTeste(ambienteTeste(inj, func() bool { return true }, &avisoFalso{}))
	s.iniciar()
	aguardar(t, func() bool { return s.desp.Load() != nil }, "despachante")
	return s, inj
}

func TestDisconnectedSoPausaELiberaTeclasConnectedRetoma(t *testing.T) {
	s, inj := sessaoComEntrada(t)
	defer s.Fechar()
	s.tratarMensagem(msgTecla("ShiftLeft"), func(string) {})
	s.estadoMudou(webrtc.PeerConnectionStateConnected)
	aguardar(t, func() bool { s.mu.Lock(); defer s.mu.Unlock(); return s.capRodando }, "captura iniciada")

	s.estadoMudou(webrtc.PeerConnectionStateDisconnected)
	if !s.pausada.Load() {
		t.Fatal("Disconnected deve pausar")
	}
	if s.ctx.Err() != nil || s.fechada.Load() {
		t.Fatal("Disconnected NAO pode cancelar a sessao (R2)")
	}
	ev := inj.lista()
	if len(ev) != 2 || ev[1] != "tk 2a false" {
		t.Fatalf("Disconnected deve soltar o Shift: %v", ev)
	}
	// com o canal pausado, entrada atrasada e ignorada
	s.tratarMensagem(msgTecla("KeyA"), func(string) {})
	if len(inj.lista()) != 2 {
		t.Fatalf("entrada durante Disconnected deve ser ignorada: %v", inj.lista())
	}

	s.estadoMudou(webrtc.PeerConnectionStateConnected)
	if s.pausada.Load() || !s.forcarChave.Load() {
		t.Fatal("Connected retoma e pede quadro-chave")
	}
	s.tratarMensagem(msgTecla("KeyA"), func(string) {})
	if len(inj.lista()) != 3 {
		t.Fatalf("depois de reconectar a entrada volta: %v", inj.lista())
	}
}

func TestFailedEncerraASessao(t *testing.T) {
	s, _ := sessaoComEntrada(t)
	s.estadoMudou(webrtc.PeerConnectionStateConnected)
	s.estadoMudou(webrtc.PeerConnectionStateFailed)
	aguardar(t, func() bool { return s.ctx.Err() != nil && s.fechada.Load() }, "Failed deve encerrar")
}

func TestFecharOrdemPeerConnectionDepoisLiberarTudoEEsperaACaptura(t *testing.T) {
	s, inj := sessaoComEntrada(t)
	var ordem []string
	var cicloTerminou atomic.Bool
	s.fecharPC = func() {
		// no momento de fechar o PC o despachante ainda NAO foi encerrado
		s.desp.Load().Tratar(protocolo.Mensagem{T: protocolo.TeclaBaixo, C: "KeyQ"})
		ordem = append(ordem, fmt.Sprintf("pc(%d eventos)", len(inj.lista())))
	}
	var entrou atomic.Bool
	s.ciclo = func() error {
		entrou.Store(true)
		<-s.ctx.Done()
		time.Sleep(60 * time.Millisecond) // a captura demora a perceber
		cicloTerminou.Store(true)
		return nil
	}
	s.estadoMudou(webrtc.PeerConnectionStateConnected)
	aguardar(t, entrou.Load, "rodada de captura iniciada")
	s.Fechar()
	if !cicloTerminou.Load() {
		t.Fatal("Fechar deve esperar a goroutine de captura terminar (WaitGroup)")
	}
	ev := inj.lista()
	if len(ordem) != 1 || len(ev) != 2 || ev[0] != "tk 10 true" || ev[1] != "tk 10 false" {
		t.Fatalf("PC fecha primeiro e depois LiberarTudo solta a tecla: ordem=%v eventos=%v", ordem, ev)
	}
	s.desp.Load().Tratar(protocolo.Mensagem{T: protocolo.TeclaBaixo, C: "KeyA"})
	if len(inj.lista()) != 2 {
		t.Fatal("despachante encerrado ignora tudo")
	}
	s.Fechar() // idempotente
}

func TestSupervisorRecomecaCapturaDepoisDeErro(t *testing.T) {
	s := sessaoTeste(ambienteTeste(nil, nil, &avisoFalso{}))
	var rodadas atomic.Int32
	s.ciclo = func() error {
		n := rodadas.Add(1)
		if n <= 3 {
			return fmt.Errorf("%w: simulado %d", errRecriarCaptura, n)
		}
		<-s.ctx.Done()
		return nil
	}
	s.estadoMudou(webrtc.PeerConnectionStateConnected)
	aguardar(t, func() bool { return rodadas.Load() == 4 }, "3 falhas e a 4a rodada")
	s.Fechar()
	if rodadas.Load() != 4 {
		t.Fatalf("rodadas: %d", rodadas.Load())
	}
}

func TestIniciarCapturaNaoDuplica(t *testing.T) {
	s := sessaoTeste(ambienteTeste(nil, nil, &avisoFalso{}))
	var rodando atomic.Int32
	var maximo atomic.Int32
	s.ciclo = func() error {
		n := rodando.Add(1)
		for {
			m := maximo.Load()
			if n <= m || maximo.CompareAndSwap(m, n) {
				break
			}
		}
		<-s.ctx.Done()
		rodando.Add(-1)
		return nil
	}
	for i := 0; i < 20; i++ {
		s.estadoMudou(webrtc.PeerConnectionStateConnected)
	}
	time.Sleep(30 * time.Millisecond)
	s.Fechar()
	if maximo.Load() != 1 {
		t.Fatalf("so uma captura por sessao, vieram %d", maximo.Load())
	}
}

func TestDefinirLimitesAtualizaAGeometriaDoMouse(t *testing.T) {
	s, inj := sessaoComEntrada(t)
	defer s.Fechar()
	s.definirLimites(image.Rect(0, 0, 1921, 1081))
	s.tratarMensagem([]byte(`{"v":1,"t":"mm","x":1,"y":1}`), func(string) {})
	ev := inj.lista()
	if len(ev) != 1 || !strings.HasPrefix(ev[0], "mv ") {
		t.Fatalf("%v", ev)
	}
}

// Roda com -race: Fechar, estados da conexao, entrada e troca de limites ao mesmo tempo.
func TestConcorrenciaFecharEstadosEEntrada(t *testing.T) {
	for rodada := 0; rodada < 20; rodada++ {
		s, _ := sessaoComEntrada(t)
		var wg sync.WaitGroup
		estados := []webrtc.PeerConnectionState{webrtc.PeerConnectionStateConnected, webrtc.PeerConnectionStateDisconnected, webrtc.PeerConnectionStateConnected}
		for g := 0; g < 4; g++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := 0; i < 50; i++ {
					s.estadoMudou(estados[i%len(estados)])
					s.tratarMensagem(msgTecla("KeyA"), func(string) {})
					s.definirLimites(monitorTeste)
				}
			}()
		}
		wg.Add(1)
		go func() { defer wg.Done(); time.Sleep(2 * time.Millisecond); s.Fechar() }()
		wg.Wait()
		s.Fechar()
	}
}

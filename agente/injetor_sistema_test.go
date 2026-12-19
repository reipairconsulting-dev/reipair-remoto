package main

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/reipair/reipair-remoto/agente/ajudante"
	"github.com/reipair/reipair-remoto/protocolo"
)

// hwSistemaFalso registra tudo o que o injetor pediu ao "Windows".
type hwSistemaFalso struct {
	mu        sync.Mutex
	eventos   []string
	area      string // area de entrada agora
	anexada   string
	errAnexo  error
	errSAS    error
	bloqueada bool
	trava     chan struct{} // se nao nulo, Injetar espera aqui (fila cheia)
}

func (h *hwSistemaFalso) add(s string) { h.mu.Lock(); h.eventos = append(h.eventos, s); h.mu.Unlock() }
func (h *hwSistemaFalso) lista() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.eventos...)
}
func (h *hwSistemaFalso) mudarArea(a string) { h.mu.Lock(); h.area = a; h.mu.Unlock() }
func (h *hwSistemaFalso) NomeDesktop() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.area
}
func (h *hwSistemaFalso) AnexarArea() (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.errAnexo != nil {
		return "", h.errAnexo
	}
	h.anexada = h.area
	h.eventos = append(h.eventos, "anexar:"+h.area)
	return h.area, nil
}
func (h *hwSistemaFalso) Injetar(i ajudante.Injecao) {
	h.mu.Lock()
	t := h.trava
	h.mu.Unlock()
	if t != nil {
		<-t
	}
	switch i.Op {
	case ajudante.OpMover:
		h.add(fmt.Sprintf("mv %d %d", i.AX, i.AY))
	case ajudante.OpBotao:
		h.add(fmt.Sprintf("bt %d %v", i.Botao, i.Baixo))
	case ajudante.OpRolar:
		h.add(fmt.Sprintf("rl %v %d", i.Horizontal, i.Delta))
	case ajudante.OpTecla:
		h.add(fmt.Sprintf("tk %x %v", i.Scan, i.Baixo))
	}
}
func (h *hwSistemaFalso) SAS() error { h.add("sas"); return h.errSAS }
func (h *hwSistemaFalso) SessaoBloqueada() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.bloqueada
}

// relogioTeste anda so quando o teste manda (seguro para a goroutine do injetor).
type relogioTeste struct{ ns atomic.Int64 }

func (r *relogioTeste) agora() time.Time        { return time.Unix(0, r.ns.Load()) }
func (r *relogioTeste) avancar(d time.Duration) { r.ns.Add(int64(d)) }

func novoInjetorDeTeste(hw *hwSistemaFalso, pausada func() bool) (*injetorSistema, *relogioTeste) {
	r := &relogioTeste{}
	r.ns.Store(time.Unix(5000, 0).UnixNano())
	i := novoInjetorSistemaCom(hw, pausada, r.agora)
	i.log = func(string, ...any) {}
	return i, r
}

func esperarEventos(t *testing.T, hw *hwSistemaFalso, n int) []string {
	t.Helper()
	for k := 0; k < 400; k++ {
		if l := hw.lista(); len(l) >= n {
			return l
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timeout esperando %d eventos: %v", n, hw.lista())
	return nil
}

func tecla(s uint16) protocolo.Tecla { return protocolo.Tecla{Scan: s} }

func TestInjetorSistemaAnexaAntesDoPrimeiroEventoEMantemAOrdem(t *testing.T) {
	hw := &hwSistemaFalso{area: "Default"}
	i, _ := novoInjetorDeTeste(hw, nil)
	defer i.Fechar()
	i.MoverAbsoluto(10, 20)
	i.BotaoMouse(0, true)
	i.BotaoMouse(0, false)
	i.Rolar(false, 120)
	i.Tecla(tecla(0x1e), true)
	i.Tecla(tecla(0x1e), false)
	got := esperarEventos(t, hw, 7)
	want := []string{"anexar:Default", "mv 10 20", "bt 0 true", "bt 0 false", "rl false 120", "tk 1e true", "tk 1e false"}
	for k := range want {
		if got[k] != want[k] {
			t.Fatalf("eventos: %v", got)
		}
	}
}

func TestInjetorSistemaTrocaDeAreaReanexaESoltaOQueEstavaApertado(t *testing.T) {
	hw := &hwSistemaFalso{area: "Default"}
	i, rel := novoInjetorDeTeste(hw, nil)
	defer i.Fechar()
	i.Tecla(tecla(0x1d), true) // Ctrl apertado
	i.BotaoMouse(0, true)      // botao apertado
	esperarEventos(t, hw, 3)
	hw.mudarArea("Winlogon") // UAC abriu
	// Dentro do cache de 100 ms a troca ainda nao e vista.
	i.MoverAbsoluto(1, 1)
	got := esperarEventos(t, hw, 4)
	if got[3] != "mv 1 1" {
		t.Fatalf("dentro do cache: %v", got)
	}
	rel.avancar(150 * time.Millisecond)
	i.MoverAbsoluto(2, 2)
	got = esperarEventos(t, hw, 8)
	// reanexa na area nova, solta o que estava apertado (ordem de mapa nao importa) e so entao aplica o evento novo.
	if got[4] != "anexar:Winlogon" || got[7] != "mv 2 2" {
		t.Fatalf("troca de area: %v", got)
	}
	soltos := strings.Join(got[5:7], ",")
	if !strings.Contains(soltos, "tk 1d false") || !strings.Contains(soltos, "bt 0 false") {
		t.Fatalf("deveria soltar tecla e botao: %v", got)
	}
	// Maiusculas nao contam como troca.
	hw.mudarArea("WINLOGON")
	rel.avancar(150 * time.Millisecond)
	i.MoverAbsoluto(3, 3)
	got = esperarEventos(t, hw, 9)
	if got[8] != "mv 3 3" {
		t.Fatalf("mesma area com outra caixa: %v", got)
	}
}

func TestInjetorSistemaPausaEmSessaoComAceiteBloqueadaMasSoltarPassa(t *testing.T) {
	hw := &hwSistemaFalso{area: "Winlogon"}
	var bloq atomic.Bool
	semSup := false
	pausada := func() bool { return !semSup && bloq.Load() }
	i, rel := novoInjetorDeTeste(hw, pausada)
	defer i.Fechar()
	i.Tecla(tecla(0x1e), true)
	esperarEventos(t, hw, 2) // anexar + tecla
	bloq.Store(true)         // Win+L
	rel.avancar(300 * time.Millisecond)
	i.MoverAbsoluto(5, 5)
	i.Tecla(tecla(0x1f), true)
	i.CtrlAltDel()
	i.Tecla(tecla(0x1e), false) // soltar o que ja estava apertado SEMPRE passa
	got := esperarEventos(t, hw, 3)
	time.Sleep(50 * time.Millisecond)
	got = hw.lista()
	if len(got) != 3 || got[2] != "tk 1e false" {
		t.Fatalf("pausada: so o soltar passa: %v", got)
	}
	// Sem supervisao nao pausa, mesmo bloqueada (o dono ja autorizou a loja e a senha foi conferida).
	semSup = true
	rel.avancar(300 * time.Millisecond)
	i.Tecla(tecla(0x20), true)
	i.CtrlAltDel()
	got = esperarEventos(t, hw, 5)
	if got[3] != "tk 20 true" || got[4] != "sas" {
		t.Fatalf("sem supervisao deveria injetar: %v", got)
	}
}

func TestInjetorSistemaCtrlAltDelChamaSASEDescartaSeNaoAnexa(t *testing.T) {
	hw := &hwSistemaFalso{area: "Default", errSAS: errors.New("politica")}
	i, _ := novoInjetorDeTeste(hw, nil)
	defer i.Fechar()
	i.CtrlAltDel()
	got := esperarEventos(t, hw, 2)
	if got[1] != "sas" {
		t.Fatalf("SAS: %v", got)
	}
	// Falha ao anexar: o evento e descartado e o injetor segue vivo para tentar de novo.
	hw2 := &hwSistemaFalso{area: "Default", errAnexo: errors.New("acesso negado")}
	i2, rel2 := novoInjetorDeTeste(hw2, nil)
	defer i2.Fechar()
	i2.MoverAbsoluto(1, 1)
	time.Sleep(50 * time.Millisecond)
	if l := hw2.lista(); len(l) != 0 {
		t.Fatalf("sem anexo nada pode ser injetado: %v", l)
	}
	hw2.mu.Lock()
	hw2.errAnexo = nil
	hw2.mu.Unlock()
	rel2.avancar(300 * time.Millisecond)
	i2.MoverAbsoluto(2, 2)
	got = esperarEventos(t, hw2, 2)
	if got[1] != "mv 2 2" {
		t.Fatalf("depois de anexar: %v", got)
	}
}

func TestInjetorSistemaFecharSoltaTudoEDepoisIgnoraEventos(t *testing.T) {
	hw := &hwSistemaFalso{area: "Default"}
	i, _ := novoInjetorDeTeste(hw, nil)
	i.Tecla(tecla(0x2a), true) // Shift
	i.Tecla(protocolo.Tecla{Scan: 0x38, Estendida: true}, true)
	i.BotaoMouse(2, true)
	esperarEventos(t, hw, 4) // anexar + 3 baixos ja aplicados (o que ainda estiver na fila ao fechar e descartado, I2)
	i.Fechar()               // solta
	got := hw.lista()
	soltos := strings.Join(got, ",")
	for _, s := range []string{"tk 2a false", "tk 38 false", "bt 2 false"} {
		if !strings.Contains(soltos, s) {
			t.Fatalf("Fechar deveria soltar %q: %v", s, got)
		}
	}
	n := len(got)
	i.Tecla(tecla(0x1e), true)
	i.MoverAbsoluto(9, 9)
	i.Fechar() // idempotente
	time.Sleep(20 * time.Millisecond)
	if len(hw.lista()) != n {
		t.Fatalf("depois de Fechar nada mais e injetado: %v", hw.lista())
	}
}

// I2: ao fechar, um "baixo" que ainda esta na fila nao pode ser aplicado (ficaria preso): so o "soltar" passa.
func TestInjetorSistemaFecharDescartaBaixoPendenteESoSoltaPassa(t *testing.T) {
	hw := &hwSistemaFalso{area: "Default", trava: make(chan struct{})}
	i, _ := novoInjetorDeTeste(hw, nil)
	i.MoverAbsoluto(5, 5)       // a goroutine fica presa dentro de Injetar (trava)
	i.Tecla(tecla(0x1e), true)  // baixo na fila
	i.BotaoMouse(1, true)       // baixo na fila
	i.Tecla(tecla(0x30), false) // soltar na fila: este passa
	feito := make(chan struct{})
	go func() { i.Fechar(); close(feito) }()
	select {
	case <-i.fechando:
	case <-time.After(2 * time.Second):
		t.Fatal("Fechar nao sinalizou")
	}
	close(hw.trava)
	select {
	case <-feito:
	case <-time.After(3 * time.Second):
		t.Fatal("Fechar nao terminou")
	}
	got := strings.Join(hw.lista(), ",")
	if strings.Contains(got, "tk 1e true") || strings.Contains(got, "bt 1 true") {
		t.Fatalf("baixo pendente nao pode ser aplicado ao fechar: %s", got)
	}
	if !strings.Contains(got, "tk 30 false") {
		t.Fatalf("o soltar da fila deveria passar: %s", got)
	}
	for _, e := range hw.lista() {
		if strings.HasPrefix(e, "tk ") || strings.HasPrefix(e, "bt ") {
			if !strings.HasSuffix(e, " false") {
				t.Fatalf("so soltar chega ao falso: %s", got)
			}
		}
	}
}

// M3: ao trocar de area a pausa e reavaliada no proximo evento (o cache de 200 ms nao vale para a area nova).
func TestInjetorSistemaTrocaDeAreaZeraOCacheDaPausa(t *testing.T) {
	hw := &hwSistemaFalso{area: "Default"}
	var bloq atomic.Bool
	i, rel := novoInjetorDeTeste(hw, bloq.Load)
	defer i.Fechar()
	i.MoverAbsoluto(1, 1)
	esperarEventos(t, hw, 2)
	hw.mudarArea("Winlogon")
	bloq.Store(true)                    // a area nova esta bloqueada, mas o cache de pausa ainda diz "nao pausada"
	rel.avancar(150 * time.Millisecond) // vence o cache da area (100 ms) e nao o da pausa (200 ms)
	i.MoverAbsoluto(2, 2)
	time.Sleep(50 * time.Millisecond)
	for _, e := range hw.lista() {
		if e == "mv 2 2" {
			t.Fatalf("evento da area nova passou com a pausa em cache: %v", hw.lista())
		}
	}
}

func TestInjetorSistemaFilaDe256DescartaMovimentoSemTravarQuemEnvia(t *testing.T) {
	hw := &hwSistemaFalso{area: "Default", trava: make(chan struct{})}
	i, _ := novoInjetorDeTeste(hw, nil)
	feito := make(chan struct{})
	go func() {
		for k := 0; k < 1000; k++ {
			i.MoverAbsoluto(int32(k), 0) // o "Windows" esta travado: a fila enche e o excesso e descartado
		}
		close(feito)
	}()
	select {
	case <-feito:
	case <-time.After(3 * time.Second):
		t.Fatal("quem envia movimento nao pode travar com a fila cheia")
	}
	if d := i.Descartados(); d < 1000-filaInjetorSistema-2 {
		t.Fatalf("descartados: %d", d)
	}
	close(hw.trava)
	i.Fechar()
}

func TestSessaoCtrlAltDelChamaOBackendSoComControleLiberado(t *testing.T) {
	inj := &injetorFalso{}
	liberar := make(chan bool, 1)
	var chamadas atomic.Int32
	amb := ambienteTeste(inj, func() bool { return <-liberar }, &avisoFalso{})
	amb.ctrlAltDel = func() { chamadas.Add(1) }
	s := sessaoTeste(amb)
	s.iniciar()
	cad := []byte(`{"v":1,"t":"cad"}`)
	s.tratarMensagem(cad, func(string) {})
	if chamadas.Load() != 0 {
		t.Fatal("antes do Sim do dono o Ctrl+Alt+Del nao pode sair")
	}
	liberar <- true
	aguardar(t, func() bool { return s.desp.Load() != nil }, "controle liberado")
	s.tratarMensagem(cad, func(string) {})
	if chamadas.Load() != 1 {
		t.Fatalf("com controle liberado deveria chamar o backend: %d", chamadas.Load())
	}
	s.Fechar()
	// Sem amb.ctrlAltDel (programa portatil) nada acontece e nada quebra.
	amb2 := ambienteTeste(inj, func() bool { return true }, &avisoFalso{})
	s2 := sessaoTeste(amb2)
	s2.iniciar()
	aguardar(t, func() bool { return s2.desp.Load() != nil }, "controle liberado 2")
	s2.tratarMensagem(cad, func(string) {})
	s2.Fechar()
}

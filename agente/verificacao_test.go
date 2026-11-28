package main

import (
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/reipair/reipair-remoto/protocolo"
)

type canalFalso struct {
	mu    sync.Mutex
	texto []string
}

func (c *canalFalso) enviar(t string) { c.mu.Lock(); c.texto = append(c.texto, t); c.mu.Unlock() }
func (c *canalFalso) tipos() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []string
	for _, t := range c.texto {
		var m protocolo.Mensagem
		_ = json.Unmarshal([]byte(t), &m)
		out = append(out, m.T)
	}
	return out
}
func (c *canalFalso) primeira() protocolo.Mensagem {
	c.mu.Lock()
	defer c.mu.Unlock()
	var m protocolo.Mensagem
	if len(c.texto) > 0 {
		_ = json.Unmarshal([]byte(c.texto[0]), &m)
	}
	return m
}

func verifTeste(t *testing.T) *verificacao {
	t.Helper()
	v, err := novaVerificacao(sidTeste, sdpImp(impTec))
	if err != nil {
		t.Fatal(err)
	}
	if err := v.Responder(sdpImp(impAg)); err != nil {
		t.Fatal(err)
	}
	return v
}

func sessaoComCodigo(t *testing.T, v *verificacao, confirmar func(string) bool, inj *injetorFalso) *Sessao {
	t.Helper()
	amb := ambienteTeste(nil, func() bool { return true }, &avisoFalso{})
	if inj != nil {
		amb.injetor = inj
	}
	amb.confirmarCodigo = confirmar
	s := novaSessaoBase(config{fps: 30, verif: v}, amb, func(any) {})
	s.ciclo = func() error { <-s.ctx.Done(); return nil }
	s.espera = func() *backoff { return novoBackoff(time.Millisecond, 5*time.Millisecond) }
	return s
}

// A2: video e entrada ficam retidos ate o "Sim"; o nonce so sai antes da pergunta; "liberado" so depois.
func TestCodigoSoLiberaVideoEEntradaDepoisDoSim(t *testing.T) {
	v := verifTeste(t)
	gate := make(chan bool)
	perguntado := make(chan string, 1)
	inj := &injetorFalso{}
	s := sessaoComCodigo(t, v, func(c string) bool { perguntado <- c; return <-gate }, inj)
	defer s.Fechar()
	if !s.retido.Load() {
		t.Fatal("a sessao com codigo nasce retida")
	}
	s.iniciar()
	s.iniciarCaptura()
	s.mu.Lock()
	rodando := s.capRodando
	s.mu.Unlock()
	if rodando {
		t.Fatal("a captura nao pode iniciar antes do Sim")
	}
	canal := &canalFalso{}
	go s.confirmarCodigo(canal.enviar)
	if c := <-perguntado; c != v.Codigo() {
		t.Fatalf("a caixa deveria mostrar o codigo da sessao, mostrou %q", c)
	}
	if m := canal.primeira(); m.T != protocolo.SASRevelar || m.N != v.nonce {
		t.Fatalf("o nonce tem de ser revelado antes da pergunta: %+v", m)
	}
	s.tratarMensagem(msgTecla("KeyA"), func(string) {})
	if len(inj.lista()) != 0 || !s.retido.Load() {
		t.Fatal("entrada e video continuam retidos ate o Sim")
	}
	gate <- true
	aguardar(t, func() bool { return !s.retido.Load() }, "liberado depois do Sim")
	aguardar(t, func() bool { s.mu.Lock(); defer s.mu.Unlock(); return s.capRodando }, "captura depois do Sim")
	aguardar(t, func() bool { return s.desp.Load() != nil }, "controle perguntado e ligado depois do Sim")
	got := canal.tipos()
	if len(got) != 2 || got[0] != protocolo.SASRevelar || got[1] != protocolo.Liberado {
		t.Fatalf("mensagens no canal = %v", got)
	}
}

func TestCodigoNaoConfirmadoEncerraSemLiberarNada(t *testing.T) {
	v := verifTeste(t)
	s := sessaoComCodigo(t, v, func(string) bool { return false }, &injetorFalso{})
	canal := &canalFalso{}
	s.iniciar()
	s.confirmarCodigo(canal.enviar)
	if !s.fechada.Load() || !s.retido.Load() || s.desp.Load() != nil {
		t.Fatal("sem o Sim a sessao encerra e nada e liberado")
	}
	for _, tp := range canal.tipos() {
		if tp == protocolo.Liberado {
			t.Fatal("nao pode avisar 'liberado' sem o Sim")
		}
	}
}

func TestSemCodigoOuSemCaixaEncerra(t *testing.T) {
	v := &verificacao{sid: sidTeste, nonce: nonceTeste} // codigo vazio
	s := sessaoComCodigo(t, v, func(string) bool { return true }, nil)
	s.confirmarCodigo(func(string) {})
	if !s.fechada.Load() {
		t.Fatal("sem codigo calculado a sessao encerra")
	}
	s2 := sessaoComCodigo(t, verifTeste(t), nil, nil)
	s2.confirmarCodigo(func(string) {})
	if !s2.fechada.Load() {
		t.Fatal("sem caixa de confirmacao (ex.: plataforma sem janela) a sessao encerra")
	}
}

func TestPrazoParaConfirmarEncerra(t *testing.T) {
	antes := prazoConfirmacao
	prazoConfirmacao = 20 * time.Millisecond
	defer func() { prazoConfirmacao = antes }()
	s := sessaoComCodigo(t, verifTeste(t), func(string) bool { select {} }, nil)
	s.iniciar()
	aguardar(t, func() bool { return s.fechada.Load() }, "sessao encerrada pelo prazo")
}

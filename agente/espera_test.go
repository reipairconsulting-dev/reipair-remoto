package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/reipair/reipair-remoto/agente/permanente/servidor"
)

func fechou(c <-chan struct{}, d time.Duration) bool {
	select {
	case <-c:
		return true
	case <-time.After(d):
		return false
	}
}

func TestEsperaSoTerminaSemTecnico(t *testing.T) {
	e := novaEspera(time.Hour)
	e.Ausente() // ele ainda nem entrou
	if e.Interromper() {
		t.Fatal("antes de o tecnico entrar nao ha espera pela volta")
	}
	if !e.Presente() || e.Interromper() || e.Acabou() {
		t.Fatal("tecnico conectado: o pedido novo nao pode encerrar")
	}
	e.Ausente()
	if !e.Presente() || e.Interromper() {
		t.Fatal("o tecnico voltou: o pedido novo nao pode encerrar")
	}
	e.Ausente()
	if !e.Interromper() || !e.Acabou() || e.Presente() || !fechou(e.fim, time.Second) {
		t.Fatal("so esperando: o pedido novo encerra e a volta e recusada")
	}
	e.Descartar()
}

func TestEsperaVenceNoPrazoEAVoltaZeraAContagem(t *testing.T) {
	e := novaEspera(80 * time.Millisecond)
	e.Presente()
	e.Ausente()
	e.Presente()
	if fechou(e.fim, 200*time.Millisecond) {
		t.Fatal("o tecnico voltou: o prazo antigo nao vale mais")
	}
	e.Ausente()
	if !fechou(e.fim, 2*time.Second) {
		t.Fatal("sem volta no prazo a sessao acaba")
	}
}

func TestVoltaEPedidoNovoJuntosSoUmVence(t *testing.T) {
	for i := 0; i < 500; i++ {
		e := novaEspera(time.Hour)
		e.Presente()
		e.Ausente()
		var voltou, caiu bool
		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); voltou = e.Presente() }()
		go func() { defer wg.Done(); caiu = e.Interromper() }()
		wg.Wait()
		if voltou == caiu {
			t.Fatalf("voltou=%v caiu=%v", voltou, caiu)
		}
		e.Descartar()
	}
}

// sinalFalso e uma sinalizacao em 127.0.0.1: entrega cada conexao do programa ao teste.
func sinalFalso(t *testing.T) (url string, conexoes <-chan *websocket.Conn) {
	t.Helper()
	c := make(chan *websocket.Conn, 4)
	up := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		c <- ws
		for {
			if _, _, err := ws.ReadMessage(); err != nil {
				return
			}
		}
	}))
	t.Cleanup(srv.Close)
	return "ws" + strings.TrimPrefix(srv.URL, "http"), c
}

func par(t *testing.T, ws *websocket.Conn, presente bool) {
	t.Helper()
	if err := ws.WriteJSON(map[string]any{"v": 1, "tipo": "par", "presente": presente}); err != nil {
		t.Fatal(err)
	}
}

func (e *esperaTecnico) estado() (visto, esperando bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.visto, e.esperando
}

func sessaoNoSinalFalso(t *testing.T, prazo time.Duration) (esp *esperaTecnico, conexoes <-chan *websocket.Conn, fim <-chan struct{}) {
	t.Helper()
	url, conexoes := sinalFalso(t)
	esp = novaEspera(prazo)
	ctx, cancelar := context.WithCancel(context.Background())
	t.Cleanup(cancelar)
	feito := make(chan struct{})
	go func() {
		defer close(feito)
		executarSessao(ctx, config{sinal: url, sala: "teste", sessaoUnica: true, espera: esp}, ambiente{aviso: semAviso{}})
	}()
	return esp, conexoes, feito
}

func TestSessaoLocalSoAcabaPorPedidoNovoDepoisDeOTecnicoSair(t *testing.T) {
	esp, conexoes, fim := sessaoNoSinalFalso(t, time.Hour)
	ws := <-conexoes
	par(t, ws, true)
	aguardar(t, func() bool { v, _ := esp.estado(); return v }, "tecnico presente")
	if esp.Interromper() || fechou(fim, 100*time.Millisecond) {
		t.Fatal("com o tecnico conectado a sessao nao pode cair")
	}
	par(t, ws, false)
	aguardar(t, func() bool { _, e := esp.estado(); return e }, "esperando a volta")
	if !esp.Interromper() || !fechou(fim, 2*time.Second) {
		t.Fatal("a sessao que so espera tem de acabar na hora")
	}
}

func TestQuedaDaSinalizacaoNaoFazASessaoEsperarParaSempre(t *testing.T) {
	esp, conexoes, fim := sessaoNoSinalFalso(t, 300*time.Millisecond)
	ws := <-conexoes
	par(t, ws, true)
	aguardar(t, func() bool { v, _ := esp.estado(); return v }, "tecnico presente")
	_ = ws.Close() // caiu com o tecnico dentro
	var ws2 *websocket.Conn
	select {
	case ws2 = <-conexoes:
	case <-time.After(5 * time.Second):
		t.Fatal("o programa nao reconectou")
	}
	par(t, ws2, false) // ele saiu durante a queda
	if !fechou(fim, 3*time.Second) {
		t.Fatal("o tecnico nao esta mais la: a espera tem prazo tambem depois da reconexao")
	}
}

const nonceNovoTeste = "AQIDBAUGBwgJCgsMDQ4PEBESExQVFhcYGRobHB0eHyA"

// atendedorEmEspera poe uma sessao em curso (que dura ate a espera acabar) e devolve o pedido novo, assinado, e a contagem de sessoes iniciadas.
func atendedorEmEspera(t *testing.T, mod func(*servidor.Pedido)) (a *Atendedor, esp *esperaTecnico, novo servidor.Pedido, primeiro servidor.Pedido, inicios *atomic.Int32, janelas *atomic.Int32) {
	t.Helper()
	e := novaEdgeAnyDesk(t)
	primeiro, pubs := pedidoAssinado(t, nil)
	a, _, _ = novoAtendedor(t, e, pubs, respAceitou)
	esp = novaEspera(time.Hour)
	inicios, janelas = &atomic.Int32{}, &atomic.Int32{}
	a.Confirmar = func(string, time.Duration) respostaPedido { janelas.Add(1); return respAceitou }
	a.Iniciar = func(string, string, bool) {
		if inicios.Add(1) == 1 {
			a.DefinirEspera(esp.Interromper)
			<-esp.fim
		}
	}
	t.Cleanup(esp.Descartar)
	go a.Tratar(context.Background(), primeiro)
	aguardar(t, func() bool { return inicios.Load() == 1 }, "primeira sessao")
	esp.Presente()
	novo, _ = pedidoAssinado(t, func(q *servidor.Pedido) {
		q.Nonce = nonceNovoTeste
		if mod != nil {
			mod(q)
		}
	})
	return
}

func TestPedidoNovoEAtendidoEnquantoSoEsperaAVolta(t *testing.T) {
	a, esp, novo, _, inicios, janelas := atendedorEmEspera(t, nil)
	a.Tratar(context.Background(), novo)
	if inicios.Load() != 1 || janelas.Load() != 1 || esp.Acabou() {
		t.Fatal("tecnico conectado: o pedido novo nao derruba a sessao nem abre janela")
	}
	esp.Ausente()
	a.Tratar(context.Background(), novo)
	if !esp.Acabou() || inicios.Load() != 2 || janelas.Load() != 2 {
		t.Fatalf("esperando: o pedido novo tem de ser atendido, com a janela Aceitar (inicios=%d janelas=%d)", inicios.Load(), janelas.Load())
	}
}

func TestPedidoInvalidoOuRepetidoNaoEncerraAEspera(t *testing.T) {
	for nome, mod := range map[string]func(*servidor.Pedido){
		"vencido":               func(q *servidor.Pedido) { q.Emitido -= 300; q.Expira -= 300 },
		"outro computador":      func(q *servidor.Pedido) { q.Computador = "99999999-2222-4333-8444-555555555555" },
		"loja sem autorizacao":  func(q *servidor.Pedido) { q.Modo = "sem_supervisao" },
		"assinatura adulterada": nil,
	} {
		a, esp, novo, _, inicios, _ := atendedorEmEspera(t, mod)
		if mod == nil {
			novo.Loja = "Banco Falso"
		}
		esp.Ausente()
		a.Tratar(context.Background(), novo)
		if esp.Acabou() || inicios.Load() != 1 {
			t.Errorf("%s: nao pode encerrar a espera", nome)
		}
	}
	a, esp, _, primeiro, inicios, _ := atendedorEmEspera(t, nil)
	esp.Ausente()
	a.Tratar(context.Background(), primeiro) // replay do pedido que abriu a sessao
	if esp.Acabou() || inicios.Load() != 1 {
		t.Error("pedido repetido nao pode encerrar a espera")
	}
}

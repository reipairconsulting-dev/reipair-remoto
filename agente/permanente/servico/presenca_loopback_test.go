//go:build reipair_teste

package servico

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/reipair/reipair-remoto/agente/permanente/conta"
	"github.com/reipair/reipair-remoto/agente/permanente/destinos"
	"github.com/reipair/reipair-remoto/agente/permanente/dispositivo"
)

type servidorFalso struct {
	srv        *httptest.Server
	nonce      []byte
	recebidas  chan Msg
	enviar     chan Msg
	presencaOK atomic.Bool
	hostServ   string
	agora      int64
}

func novoServidorFalso(t *testing.T, pub []byte, dispositivoID string, agora int64) *servidorFalso {
	t.Helper()
	s := &servidorFalso{recebidas: make(chan Msg, 16), enviar: make(chan Msg, 16), agora: agora}
	s.nonce = make([]byte, 32)
	_, _ = rand.Read(s.nonce)
	up := websocket.Upgrader{}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close()
		lerMsg := func() Msg {
			_, b, err := ws.ReadMessage()
			if err != nil {
				return Msg{}
			}
			m, _ := Decodificar(b)
			return m
		}
		escrever := func(m Msg) {
			m.V = 1
			b, _ := json.Marshal(m)
			_ = ws.WriteMessage(websocket.TextMessage, b)
		}
		if m := lerMsg(); m.Tipo != TipoPresenca || m.Dispositivo != dispositivoID {
			return
		}
		escrever(Msg{Tipo: TipoDesafio, Nonce: base64.RawURLEncoding.EncodeToString(s.nonce)})
		m := lerMsg()
		sig, _ := base64.RawURLEncoding.DecodeString(m.Assinatura)
		pk, _ := dispositivo.PublicaDoTexto(dispositivo.TextoDaPublica(pub))
		// O servidor confere com o SEU host, o SEU relogio e o nonce que ELE emitiu (uso unico).
		dentro := m.Carimbo >= s.agora-60 && m.Carimbo <= s.agora+60
		if !dentro || !dispositivo.Verificar(pk, dispositivo.ContextoPresenca, dispositivoID, s.hostServ, m.Carimbo, s.nonce, sig) {
			return // sem prova de posse valida: derruba
		}
		s.presencaOK.Store(true)
		escrever(Msg{Tipo: TipoPresencaOK})
		go func() {
			for m := range s.enviar {
				escrever(m)
			}
		}()
		for {
			m := lerMsg()
			if m.Tipo == "" {
				return
			}
			s.recebidas <- m
		}
	}))
	t.Cleanup(s.srv.Close)
	s.hostServ = strings.TrimPrefix(s.srv.URL, "http://")
	return s
}

func presencaPara(s *servidorFalso, chave Assinador, g *Gerente, agora int64) *Presenca {
	d := destinos.ParaTeste(s.srv.URL)
	return &Presenca{
		Canal: CanalWS{D: d}, Host: d.HostPresencaV(), Agora: func() time.Time { return time.Unix(agora, 0) },
		Chave: chave, DispositivoID: "d1", Gerente: g,
		EsperaMin: 10 * time.Millisecond, EsperaMax: 20 * time.Millisecond, PrazoHandshake: 300 * time.Millisecond,
	}
}

const agoraTeste = int64(1_800_000_000)

func TestPresencaPontaAPonta(t *testing.T) {
	chave, _ := dispositivo.Gerar(rand.Reader)
	s := novoServidorFalso(t, chave.Publica(), "d1", agoraTeste)
	c := novoGerente(t, conta.Info{DispositivoID: "d1"}, nil)
	revogado := make(chan struct{}, 1)
	p := presencaPara(s, chave, c.g, agoraTeste)
	p.AoRevogar = func() { revogado <- struct{}{} }
	ctx, cancel := context.WithCancel(context.Background())
	feito := make(chan error, 1)
	go func() { feito <- p.Rodar(ctx) }()

	ped := pedidoOK()
	s.enviar <- ped
	if r := esperarMsg(t, s.recebidas, TipoRespostaPedido); !r.Aceito || r.Sessao != ped.Sessao {
		t.Fatalf("resposta: %+v", r)
	}
	if len(c.l.pedidos) != 1 {
		t.Fatal("deveria ter lancado a captura")
	}
	s.enviar <- Msg{Tipo: TipoEncerrarSessao, Sessao: ped.Sessao, Motivo: "duracao_maxima"}
	if r := esperarMsg(t, s.recebidas, TipoSessaoEncerrada); r.Motivo != "duracao_maxima" {
		t.Fatalf("aviso de fim: %+v", r)
	}
	s.enviar <- Msg{Tipo: TipoRevogar}
	select {
	case <-revogado:
	case <-time.After(2 * time.Second):
		t.Fatal("AoRevogar nao foi chamado")
	}
	cancel()
	select {
	case err := <-feito:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Rodar deveria sair por cancelamento: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Rodar nao terminou")
	}
	if c.g.Ocupado() {
		t.Fatal("ao parar o servico nao pode sobrar captura")
	}
}

func esperarMsg(t *testing.T, ch <-chan Msg, tipo string) Msg {
	t.Helper()
	limite := time.After(3 * time.Second)
	for {
		select {
		case m := <-ch:
			if m.Tipo == tipo {
				return m
			}
		case <-limite:
			t.Fatalf("nao chegou mensagem do tipo %s", tipo)
		}
	}
}

func rodarAteExpirar(p *Presenca) {
	ctx, cancel := context.WithTimeout(context.Background(), 700*time.Millisecond)
	defer cancel()
	_ = p.Rodar(ctx)
}

func TestPresencaComChaveErradaNaoEntra(t *testing.T) {
	dona, _ := dispositivo.Gerar(rand.Reader)
	impostora, _ := dispositivo.Gerar(rand.Reader)
	s := novoServidorFalso(t, dona.Publica(), "d1", agoraTeste)
	c := novoGerente(t, conta.Info{}, nil)
	rodarAteExpirar(presencaPara(s, impostora, c.g, agoraTeste))
	if s.presencaOK.Load() {
		t.Fatal("o servidor aceitou uma assinatura de outra chave")
	}
}

// B6: prova feita para outro host, ou com carimbo velho, nao entra.
func TestPresencaComHostOuCarimboErradoNaoEntra(t *testing.T) {
	chave, _ := dispositivo.Gerar(rand.Reader)
	s := novoServidorFalso(t, chave.Publica(), "d1", agoraTeste)
	c := novoGerente(t, conta.Info{}, nil)
	p := presencaPara(s, chave, c.g, agoraTeste)
	p.Host = "outro.host.exemplo"
	rodarAteExpirar(p)
	if s.presencaOK.Load() {
		t.Fatal("prova assinada para outro host nao pode valer")
	}
	p2 := presencaPara(s, chave, c.g, agoraTeste-600)
	rodarAteExpirar(p2)
	if s.presencaOK.Load() {
		t.Fatal("carimbo de 10 minutos atras nao pode valer")
	}
	// e a configuracao certa entra
	rodarAteExpirar(presencaPara(s, chave, c.g, agoraTeste))
	if !s.presencaOK.Load() {
		t.Fatal("a prova correta deveria entrar")
	}
}

func TestPresencaNaoLancaAntesDoPresencaOK(t *testing.T) {
	up := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, _ := up.Upgrade(w, r, nil)
		defer ws.Close()
		_, _, _ = ws.ReadMessage()
		b, _ := json.Marshal(Msg{V: 1, Tipo: TipoDesafio, Nonce: base64.RawURLEncoding.EncodeToString(make([]byte, 32))})
		_ = ws.WriteMessage(websocket.TextMessage, b)
		_, _, _ = ws.ReadMessage()
		b, _ = json.Marshal(Msg{V: 1, Tipo: TipoPedidoSessao, Sessao: "sess-0001-aaaa", Ticket: ticketOK})
		_ = ws.WriteMessage(websocket.TextMessage, b)
		time.Sleep(200 * time.Millisecond)
	}))
	defer srv.Close()
	chave, _ := dispositivo.Gerar(rand.Reader)
	c := novoGerente(t, conta.Info{}, nil)
	d := destinos.ParaTeste(srv.URL)
	p := &Presenca{Canal: CanalWS{D: d}, Host: d.HostPresencaV(), Chave: chave, DispositivoID: "d1", Gerente: c.g,
		EsperaMin: 10 * time.Millisecond, EsperaMax: 20 * time.Millisecond, PrazoHandshake: 300 * time.Millisecond}
	rodarAteExpirar(p)
	if len(c.l.pedidos) != 0 {
		t.Fatal("pedido de sessao antes do presenca_ok nao pode lancar nada")
	}
}

func TestCanalWSRecusaHostForaDaLista(t *testing.T) {
	cw := CanalWS{D: destinos.Destinos{PresencaURL: "ws://evil.example/presenca"}}
	if _, err := cw.Conectar(context.Background()); err == nil {
		t.Fatal("host externo deveria ser recusado antes de abrir a conexao")
	}
}

package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func conectar(t *testing.T, srv *httptest.Server, sala, papel string) *websocket.Conn {
	t.Helper()
	url := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws?sala=" + sala + "&papel=" + papel
	c, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		t.Fatalf("dial %s: %v", papel, err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func ler(t *testing.T, c *websocket.Conn) string {
	t.Helper()
	_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, d, err := c.ReadMessage()
	if err != nil {
		t.Fatalf("leitura: %v", err)
	}
	return string(d)
}

func TestRepassaOfertaRespostaECandidato(t *testing.T) {
	hub := NovoHub()
	mux := http.NewServeMux()
	mux.HandleFunc("/ws", hub.ServeWS)
	srv := httptest.NewServer(mux)
	defer srv.Close()

	ag := conectar(t, srv, "sala-teste", "agente")
	if m := ler(t, ag); !strings.Contains(m, `"presente":false`) {
		t.Fatalf("agente deveria ver par ausente: %s", m)
	}
	tec := conectar(t, srv, "sala-teste", "tecnico")
	if m := ler(t, tec); !strings.Contains(m, `"presente":true`) {
		t.Fatalf("tecnico deveria ver par presente: %s", m)
	}
	if m := ler(t, ag); !strings.Contains(m, `"presente":true`) {
		t.Fatalf("agente deveria ser avisado da entrada: %s", m)
	}

	oferta := `{"tipo":"oferta","sdp":"v=0"}`
	_ = tec.WriteMessage(websocket.TextMessage, []byte(oferta))
	if m := ler(t, ag); m != oferta {
		t.Fatalf("oferta nao repassada: %s", m)
	}
	resposta := `{"tipo":"resposta","sdp":"v=0 resp"}`
	_ = ag.WriteMessage(websocket.TextMessage, []byte(resposta))
	if m := ler(t, tec); m != resposta {
		t.Fatalf("resposta nao repassada: %s", m)
	}
	cand := `{"tipo":"candidato","candidato":{"candidate":"x"}}`
	_ = ag.WriteMessage(websocket.TextMessage, []byte(cand))
	if m := ler(t, tec); m != cand {
		t.Fatalf("candidato nao repassado: %s", m)
	}
}

func TestNaoRepassaTiposDesconhecidosNemEntreSalas(t *testing.T) {
	hub := NovoHub()
	mux := http.NewServeMux()
	mux.HandleFunc("/ws", hub.ServeWS)
	srv := httptest.NewServer(mux)
	defer srv.Close()

	ag := conectar(t, srv, "sala-a", "agente")
	ler(t, ag)
	tec := conectar(t, srv, "sala-a", "tecnico")
	ler(t, tec)
	ler(t, ag)
	outra := conectar(t, srv, "sala-b", "tecnico")
	ler(t, outra)

	_ = tec.WriteMessage(websocket.TextMessage, []byte(`{"tipo":"video","dados":"x"}`))
	_ = tec.WriteMessage(websocket.TextMessage, []byte(`{"tipo":"oferta","sdp":"ok"}`))
	if m := ler(t, ag); !strings.Contains(m, `"oferta"`) {
		t.Fatalf("tipo desconhecido deveria ser descartado, veio: %s", m)
	}
	_ = outra.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
	if _, _, err := outra.ReadMessage(); err == nil {
		t.Fatal("sala-b nao deveria receber nada da sala-a")
	}
}

func TestRecusaSalaOuPapelInvalido(t *testing.T) {
	hub := NovoHub()
	srv := httptest.NewServer(http.HandlerFunc(hub.ServeWS))
	defer srv.Close()
	for _, q := range []string{"?sala=ab&papel=agente", "?sala=sala-ok&papel=admin", ""} {
		url := "ws" + strings.TrimPrefix(srv.URL, "http") + "/" + q
		if _, resp, err := websocket.DefaultDialer.Dial(url, nil); err == nil {
			t.Errorf("%q deveria ser recusado", q)
		} else if resp == nil || resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%q: esperava 400", q)
		}
	}
}

func TestSaidaAvisaOPareLimpaSala(t *testing.T) {
	hub := NovoHub()
	srv := httptest.NewServer(http.HandlerFunc(hub.ServeWS))
	defer srv.Close()
	ag := conectar(t, srv, "sala-x1", "agente")
	ler(t, ag)
	tec := conectar(t, srv, "sala-x1", "tecnico")
	ler(t, tec)
	ler(t, ag)
	tec.Close()
	if m := ler(t, ag); !strings.Contains(m, `"presente":false`) {
		t.Fatalf("agente deveria saber que o tecnico saiu: %s", m)
	}
	ag.Close()
	time.Sleep(200 * time.Millisecond)
	if n := hub.QuantidadeSalas(); n != 0 {
		t.Fatalf("sala vazia deveria ser removida, restam %d", n)
	}
}

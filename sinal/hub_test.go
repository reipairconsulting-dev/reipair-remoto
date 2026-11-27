package main

import (
	"bytes"
	"encoding/json"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/reipair/reipair-remoto/protocolo"
)

const salaA = "sala-teste-0123456789"
const salaB = "sala-outra-9876543210"

func novoServidor(t *testing.T) (*Hub, *httptest.Server) {
	t.Helper()
	hub := NovoHub()
	hub.limite = novoLimitador(100000, time.Minute, time.Now) // os testes de limite criam o proprio
	srv := httptest.NewServer(http.HandlerFunc(hub.ServeWS))
	t.Cleanup(srv.Close)
	return hub, srv
}

func urlWS(srv *httptest.Server, papel string) string {
	return "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws?papel=" + papel
}

// abrir conecta sem mandar "entrar".
func abrir(t *testing.T, srv *httptest.Server, papel string) *websocket.Conn {
	t.Helper()
	c, _, err := websocket.DefaultDialer.Dial(urlWS(srv, papel), nil)
	if err != nil {
		t.Fatalf("dial %s: %v", papel, err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func entrarMsg(sala string) []byte {
	b, _ := json.Marshal(protocolo.Sinal{V: protocolo.Versao, Tipo: protocolo.SinalEntrar, Sala: sala})
	return b
}

func conectar(t *testing.T, srv *httptest.Server, sala, papel string) *websocket.Conn {
	t.Helper()
	c := abrir(t, srv, papel)
	if err := c.WriteMessage(websocket.TextMessage, entrarMsg(sala)); err != nil {
		t.Fatalf("entrar: %v", err)
	}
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

func semMensagem(t *testing.T, c *websocket.Conn, espera time.Duration) {
	t.Helper()
	_ = c.SetReadDeadline(time.Now().Add(espera))
	if _, d, err := c.ReadMessage(); err == nil {
		t.Fatalf("nao deveria receber nada, veio: %s", d)
	}
}

func TestRepassaOfertaRespostaECandidato(t *testing.T) {
	_, srv := novoServidor(t)

	ag := conectar(t, srv, salaA, "agente")
	if m := ler(t, ag); !strings.Contains(m, `"presente":false`) || !strings.Contains(m, `"v":1`) {
		t.Fatalf("agente deveria ver par ausente: %s", m)
	}
	tec := conectar(t, srv, salaA, "tecnico")
	if m := ler(t, tec); !strings.Contains(m, `"presente":true`) {
		t.Fatalf("tecnico deveria ver par presente: %s", m)
	}
	if m := ler(t, ag); !strings.Contains(m, `"presente":true`) {
		t.Fatalf("agente deveria ser avisado da entrada: %s", m)
	}

	oferta := `{"v":1,"tipo":"oferta","sdp":"v=0"}`
	_ = tec.WriteMessage(websocket.TextMessage, []byte(oferta))
	if m := ler(t, ag); m != oferta {
		t.Fatalf("oferta nao repassada: %s", m)
	}
	resposta := `{"v":1,"tipo":"resposta","sdp":"v=0 resp"}`
	_ = ag.WriteMessage(websocket.TextMessage, []byte(resposta))
	if m := ler(t, tec); m != resposta {
		t.Fatalf("resposta nao repassada: %s", m)
	}
	cand := `{"v":1,"tipo":"candidato","candidato":{"candidate":"x"}}`
	_ = ag.WriteMessage(websocket.TextMessage, []byte(cand))
	if m := ler(t, tec); m != cand {
		t.Fatalf("candidato nao repassado: %s", m)
	}
}

func TestNaoRepassaTiposDesconhecidosVersaoErradaNemEntreSalas(t *testing.T) {
	_, srv := novoServidor(t)

	ag := conectar(t, srv, salaA, "agente")
	ler(t, ag)
	tec := conectar(t, srv, salaA, "tecnico")
	ler(t, tec)
	ler(t, ag)
	outra := conectar(t, srv, salaB, "tecnico")
	ler(t, outra)

	_ = tec.WriteMessage(websocket.TextMessage, []byte(`{"v":1,"tipo":"video","dados":"x"}`))
	_ = tec.WriteMessage(websocket.TextMessage, []byte(`{"tipo":"oferta","sdp":"sem versao"}`))
	_ = tec.WriteMessage(websocket.TextMessage, []byte(`{"v":2,"tipo":"oferta","sdp":"futura"}`))
	_ = tec.WriteMessage(websocket.TextMessage, []byte(`{"v":1,"tipo":"par","presente":false}`)) // o cliente nao fabrica "par"
	_ = tec.WriteMessage(websocket.TextMessage, []byte(`{"v":1,"tipo":"oferta","sdp":"ok"}`))
	if m := ler(t, ag); !strings.Contains(m, `"sdp":"ok"`) {
		t.Fatalf("so a oferta valida deveria passar, veio: %s", m)
	}
	semMensagem(t, outra, 300*time.Millisecond)
}

func TestRecusaEntradaInvalida(t *testing.T) {
	_, srv := novoServidor(t)
	casos := map[string][]byte{
		"codigo curto":       entrarMsg("abcdefgh"),
		"codigo com simbolo": entrarMsg("sala/../x-0123456789"),
		"sem versao":         []byte(`{"tipo":"entrar","sala":"` + salaA + `"}`),
		"tipo errado":        []byte(`{"v":1,"tipo":"oferta","sdp":"x"}`),
		"json ruim":          []byte(`nao e json`),
	}
	var motivos []string
	for nome, msg := range casos {
		c := abrir(t, srv, "agente")
		_ = c.WriteMessage(websocket.TextMessage, msg)
		m := ler(t, c)
		if !strings.Contains(m, `"tipo":"erro"`) || !strings.Contains(m, protocolo.MotivoRecusa) {
			t.Errorf("%s: esperava erro generico, veio %s", nome, m)
		}
		motivos = append(motivos, m)
		_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
		if _, _, err := c.ReadMessage(); err == nil {
			t.Errorf("%s: a conexao deveria ser fechada", nome)
		}
	}
	for _, m := range motivos {
		if m != motivos[0] {
			t.Errorf("a recusa deve ser identica em todos os casos: %q x %q", m, motivos[0])
		}
	}
}

func TestRecusaPapelInvalidoESemEntrar(t *testing.T) {
	hub := NovoHub()
	hub.prazoEntrar = 200 * time.Millisecond
	hub.limite = novoLimitador(1000, time.Minute, time.Now)
	srv := httptest.NewServer(http.HandlerFunc(hub.ServeWS))
	defer srv.Close()
	for _, q := range []string{"?papel=admin", "", "?sala=" + salaA} { // o codigo na URL nao vale
		url := "ws" + strings.TrimPrefix(srv.URL, "http") + "/" + q
		if _, resp, err := websocket.DefaultDialer.Dial(url, nil); err == nil {
			t.Errorf("%q deveria ser recusado", q)
		} else if resp == nil || resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%q: esperava 400", q)
		}
	}
	// conecta e fica calado: cai no prazo de "entrar"
	c, _, err := websocket.DefaultDialer.Dial(urlWS(srv, "agente"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, _, err := c.ReadMessage(); err == nil {
		t.Fatal("conexao muda deveria ser fechada pelo servidor")
	}
	if n := hub.QuantidadeSalas(); n != 0 {
		t.Fatalf("nenhuma sala deveria existir: %d", n)
	}
}

func TestSegundoOcupanteDoMesmoPapelERecusadoENaoSubstitui(t *testing.T) {
	hub, srv := novoServidor(t)
	ag := conectar(t, srv, salaA, "agente")
	ler(t, ag)
	tec := conectar(t, srv, salaA, "tecnico")
	ler(t, tec)
	ler(t, ag)

	intruso := conectar(t, srv, salaA, "agente")
	m := ler(t, intruso)
	if !strings.Contains(m, `"tipo":"erro"`) || !strings.Contains(m, protocolo.MotivoRecusa) {
		t.Fatalf("esperava recusa generica: %s", m)
	}
	// o intruso nao disse se a sala existe, e quem estava la continua la
	_ = intruso.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, _, err := intruso.ReadMessage(); err == nil {
		t.Fatal("intruso deveria ser desconectado")
	}
	// o tecnico ainda fala com o agente ORIGINAL e nenhum aviso de saida chegou
	_ = tec.WriteMessage(websocket.TextMessage, []byte(`{"v":1,"tipo":"oferta","sdp":"x"}`))
	if m := ler(t, ag); !strings.Contains(m, `"oferta"`) {
		t.Fatalf("agente original deveria continuar na sala: %s", m)
	}
	semMensagem(t, tec, 300*time.Millisecond) // sem par:false do intruso (R1)
	if hub.par(salaA, "tecnico") == nil {
		t.Fatal("o agente original deveria seguir como ocupante")
	}

	// o mesmo vale para o tecnico
	intruso2 := conectar(t, srv, salaA, "tecnico")
	if m := ler(t, intruso2); !strings.Contains(m, `"tipo":"erro"`) {
		t.Fatalf("tecnico intruso: %s", m)
	}
}

func TestSaidaDoOcupanteAtualAvisaOParELiberaOPapel(t *testing.T) {
	hub, srv := novoServidor(t)
	ag := conectar(t, srv, salaA, "agente")
	ler(t, ag)
	tec := conectar(t, srv, salaA, "tecnico")
	ler(t, tec)
	ler(t, ag)
	tec.Close()
	if m := ler(t, ag); !strings.Contains(m, `"presente":false`) {
		t.Fatalf("agente deveria saber que o tecnico saiu: %s", m)
	}
	// o papel liberado pode ser ocupado de novo
	tec2 := conectar(t, srv, salaA, "tecnico")
	if m := ler(t, tec2); !strings.Contains(m, `"presente":true`) {
		t.Fatalf("o tecnico deveria poder voltar: %s", m)
	}
	ler(t, ag)
	tec2.Close()
	ler(t, ag)
	ag.Close()
	time.Sleep(200 * time.Millisecond)
	if n := hub.QuantidadeSalas(); n != 0 {
		t.Fatalf("sala vazia deveria ser removida, restam %d", n)
	}
}

func TestSairIgnoraQuemNaoEOOcupante(t *testing.T) {
	hub := NovoHub()
	atual, velho := &participante{}, &participante{}
	tec := &participante{}
	if _, ok := hub.entrar(salaA, papelAgente, atual); !ok {
		t.Fatal("primeiro agente deve entrar")
	}
	hub.entrar(salaA, papelTecnico, tec)
	if o := hub.sair(salaA, papelAgente, velho); o != nil {
		t.Fatal("quem nao e o ocupante nao gera aviso")
	}
	if hub.par(salaA, papelTecnico) != atual {
		t.Fatal("o ocupante atual deveria permanecer")
	}
	if o := hub.sair(salaA, papelAgente, atual); o != tec {
		t.Fatal("o ocupante atual avisa o par")
	}
}

// Roda com -race: varias conexoes disputam o mesmo papel da mesma sala; so uma entra.
func TestConcorrenciaApenasUmOcupantePorPapel(t *testing.T) {
	hub, srv := novoServidor(t)
	const n = 20
	var aceitos, recusados atomic.Int32
	var wg sync.WaitGroup
	conns := make([]*websocket.Conn, n)
	for i := 0; i < n; i++ {
		c, _, err := websocket.DefaultDialer.Dial(urlWS(srv, "agente"), nil)
		if err != nil {
			t.Fatal(err)
		}
		conns[i] = c
		defer c.Close()
	}
	start := make(chan struct{})
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(c *websocket.Conn) {
			defer wg.Done()
			<-start
			_ = c.WriteMessage(websocket.TextMessage, entrarMsg(salaA))
			_ = c.SetReadDeadline(time.Now().Add(3 * time.Second))
			_, d, err := c.ReadMessage()
			switch {
			case err != nil:
			case strings.Contains(string(d), `"tipo":"erro"`):
				recusados.Add(1)
			case strings.Contains(string(d), `"tipo":"par"`):
				aceitos.Add(1)
			}
		}(conns[i])
	}
	close(start)
	wg.Wait()
	if aceitos.Load() != 1 || recusados.Load() != n-1 {
		t.Fatalf("esperava 1 aceito e %d recusados, veio %d e %d", n-1, aceitos.Load(), recusados.Load())
	}
	if hub.QuantidadeSalas() != 1 {
		t.Fatalf("salas: %d", hub.QuantidadeSalas())
	}
}

// Roda com -race: salas diferentes e mensagens cruzadas ao mesmo tempo.
func TestConcorrenciaSalasEMensagens(t *testing.T) {
	_, srv := novoServidor(t)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			sala := strings.Repeat(string(rune('a'+i)), 20)
			ag := conectar(t, srv, sala, "agente")
			ler(t, ag)
			tec := conectar(t, srv, sala, "tecnico")
			ler(t, tec)
			ler(t, ag)
			for k := 0; k < 20; k++ {
				_ = tec.WriteMessage(websocket.TextMessage, []byte(`{"v":1,"tipo":"candidato","candidato":{"candidate":"x"}}`))
				_ = ag.WriteMessage(websocket.TextMessage, []byte(`{"v":1,"tipo":"candidato","candidato":{"candidate":"y"}}`))
			}
			for k := 0; k < 20; k++ {
				if m := ler(t, ag); !strings.Contains(m, `"x"`) {
					t.Errorf("sala %d: %s", i, m)
				}
				if m := ler(t, tec); !strings.Contains(m, `"y"`) {
					t.Errorf("sala %d: %s", i, m)
				}
			}
		}(i)
	}
	wg.Wait()
}

func TestLimiteDeTentativasPorIP(t *testing.T) {
	hub := NovoHub() // limite padrao: 30 por minuto por IP
	srv := httptest.NewServer(http.HandlerFunc(hub.ServeWS))
	defer srv.Close()
	var bloqueado bool
	for i := 0; i < 40 && !bloqueado; i++ {
		c, resp, err := websocket.DefaultDialer.Dial(urlWS(srv, "tecnico"), nil)
		if err != nil {
			if resp != nil && resp.StatusCode == http.StatusTooManyRequests {
				bloqueado = true
			}
			continue
		}
		_ = c.WriteMessage(websocket.TextMessage, entrarMsg("curto")) // recusas custam mais
		c.Close()
	}
	if !bloqueado {
		t.Fatal("o IP deveria ser barrado com 429 depois de muitas tentativas")
	}
}

func TestLimitadorJanelaECusto(t *testing.T) {
	agora := time.Unix(1000, 0)
	l := novoLimitador(5, time.Minute, func() time.Time { return agora })
	for i := 0; i < 5; i++ {
		if !l.consumir("a", 1) {
			t.Fatalf("tentativa %d deveria passar", i)
		}
	}
	if l.consumir("a", 1) {
		t.Fatal("a sexta deveria ser barrada")
	}
	if !l.consumir("b", 1) {
		t.Fatal("outro IP nao e afetado")
	}
	agora = agora.Add(61 * time.Second)
	if !l.consumir("a", 1) {
		t.Fatal("a janela venceu, deveria liberar")
	}
	if l.consumir("a", 10) {
		t.Fatal("custo alto estoura o limite")
	}
}

func TestLimitadorConcorrente(t *testing.T) {
	l := novoLimitador(100, time.Minute, time.Now)
	var ok atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for k := 0; k < 20; k++ {
				if l.consumir("x", 1) {
					ok.Add(1)
				}
			}
		}()
	}
	wg.Wait()
	if ok.Load() != 100 {
		t.Fatalf("deveriam passar exatamente 100, passaram %d", ok.Load())
	}
}

func TestConexaoMortaELiberadaPorPingPong(t *testing.T) {
	hub, srv := novoServidor(t)
	hub.pingIntervalo = 50 * time.Millisecond
	hub.pongEspera = 300 * time.Millisecond

	tec := conectar(t, srv, salaA, "tecnico")
	ler(t, tec)
	// o agente "morre": conecta, entra e nunca mais le (nao responde ping)
	morto := conectar(t, srv, salaA, "agente")
	_ = morto
	ler(t, tec) // par:true

	// o tecnico vivo precisa ler para responder pings e receber o aviso de saida do agente morto
	if m := ler(t, tec); !strings.Contains(m, `"presente":false`) {
		t.Fatalf("o hub deveria derrubar o agente morto e avisar: %s", m)
	}
	// o papel foi liberado: um agente novo entra
	novo := conectar(t, srv, salaA, "agente")
	if m := ler(t, novo); !strings.Contains(m, `"presente":true`) {
		t.Fatalf("agente novo deveria entrar: %s", m)
	}
}

// bufferSeguro e um bytes.Buffer protegido por mutex (o log escreve de varias goroutines).
type bufferSeguro struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *bufferSeguro) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *bufferSeguro) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func TestLogNaoTemOCodigoDaSala(t *testing.T) {
	buf := &bufferSeguro{}
	antigo := log.Writer()
	log.SetOutput(buf)
	defer log.SetOutput(antigo)

	_, srv := novoServidor(t)
	ag := conectar(t, srv, salaA, "agente")
	ler(t, ag)
	ag.Close()
	time.Sleep(200 * time.Millisecond)
	if buf.String() == "" {
		t.Fatal("esperava alguma linha de log")
	}
	if strings.Contains(buf.String(), salaA) {
		t.Fatalf("o codigo da sala vazou no log: %s", buf.String())
	}
}

func TestPaginaSaiComCSPEFrameAncestors(t *testing.T) {
	h := cabecalhosSeguros(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) }))
	req := httptest.NewRequest("GET", "http://exemplo.test:8787/", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	csp := rec.Header().Get("Content-Security-Policy")
	for _, quer := range []string{"default-src 'none'", "script-src 'self'", "frame-ancestors 'none'", "wss://exemplo.test:8787", "object-src 'none'"} {
		if !strings.Contains(csp, quer) {
			t.Errorf("CSP sem %q: %s", quer, csp)
		}
	}
	if strings.Contains(csp, "unsafe-inline") || strings.Contains(csp, "unsafe-eval") {
		t.Errorf("CSP nao pode liberar inline/eval: %s", csp)
	}
	if rec.Header().Get("X-Frame-Options") != "DENY" || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Error("faltam X-Frame-Options/nosniff")
	}
}

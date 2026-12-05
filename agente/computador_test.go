package main

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/reipair/reipair-remoto/agente/permanente/dispositivo"
	"github.com/reipair/reipair-remoto/agente/permanente/servidor"
)

// Servidor falso da Edge publica: confere as assinaturas EXATAMENTE como a Edge real (host, carimbo, nonce, contexto) e responde com o contrato do
// documento (2.3.65.25). Mostra que o programa monta as mensagens no formato que o servidor espera.

const (
	idTeste    = "482915303"
	compTeste  = "11111111-2222-4333-8444-555555555555"
	sessTeste  = "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee"
	nonceDoPedido = "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8"
)

type edgeAnyDesk struct {
	t        *testing.T
	srv      *httptest.Server
	mu       sync.Mutex
	pub      ed25519.PublicKey
	chamadas map[string]int
	credN    int
	expCred  int64
	hostEsp  string
	ctxAceite  string // contexto de assinatura com que o ultimo aceitar_pedido foi aceito pela prova
	ultimoCorpo map[string]any
}

const lojaRefTeste = "cccccccc-bbbb-4ccc-8ddd-eeeeeeeeeeee"

func tickets(sessao string) string {
	p := base64.RawURLEncoding.EncodeToString([]byte(`{"sid":"` + sessao + `"}`))
	return "rr1." + p + ".assinatura"
}

func credTeste(exp int64) string {
	p, _ := json.Marshal(map[string]any{"v": 1, "kid": "s1", "cid": compTeste, "exp": exp})
	return "rc1." + base64.RawURLEncoding.EncodeToString(p) + ".sig"
}

func novaEdgeAnyDesk(t *testing.T) *edgeAnyDesk {
	e := &edgeAnyDesk{t: t, chamadas: map[string]int{}, expCred: time.Now().Add(7 * 24 * time.Hour).Unix()}
	e.srv = httptest.NewServer(http.HandlerFunc(e.servir))
	e.hostEsp = hostDaBase(e.srv.URL)
	t.Cleanup(e.srv.Close)
	return e
}

func (e *edgeAnyDesk) prova(c map[string]any, contexto, id string, desafio string) bool {
	bytes, err := base64.RawURLEncoding.DecodeString(desafio)
	if err != nil {
		return false
	}
	sig, _ := base64.RawURLEncoding.DecodeString(c["assinatura"].(string))
	carimbo := int64(c["carimbo"].(float64))
	if c["host"] != e.hostEsp || absInt(time.Now().Unix()-carimbo) > 60 {
		return false
	}
	return dispositivo.Verificar(e.pub, contexto, id, e.hostEsp, carimbo, bytes, sig)
}

func absInt(x int64) int64 {
	if x < 0 {
		return -x
	}
	return x
}

func (e *edgeAnyDesk) servir(w http.ResponseWriter, r *http.Request) {
	var c map[string]any
	_ = json.NewDecoder(r.Body).Decode(&c)
	acao, _ := c["acao"].(string)
	e.mu.Lock()
	e.chamadas[acao]++
	e.ultimoCorpo = c
	e.mu.Unlock()
	resp := map[string]any{"ok": false, "erro": "link_invalido"}
	switch acao {
	case "registrar_computador":
		pub, _ := base64.RawURLEncoding.DecodeString(c["chave_publica"].(string))
		e.pub = pub
		if e.prova(c, "registro", "-", c["chave_publica"].(string)) {
			resp = map[string]any{"ok": true, "computador_id": compTeste, "id_publico": idTeste, "credencial": credTeste(e.expCred)}
		}
	case "desafio_computador":
		resp = map[string]any{"ok": true, "desafio": nonceDoPedido, "validade_s": 120}
	case "renovar_credencial":
		if e.prova(c, "renovar-credencial", compTeste, c["desafio"].(string)) {
			e.credN++
			resp = map[string]any{"ok": true, "credencial": credTeste(time.Now().Add(7*24*time.Hour).Unix() + int64(e.credN))}
		}
	case "ticket_sessao":
		if e.prova(c, "sessao-computador", compTeste, c["desafio"].(string)) && c["sessao_id"] == sessTeste {
			resp = map[string]any{"ok": true, "ticket": tickets(sessTeste)}
		}
	case "aceitar_pedido":
		for _, cx := range []string{"aceite", "aceite-permitindo", "aceite-sem-supervisao"} {
			if e.prova(c, cx, compTeste, c["desafio"].(string)) && c["sessao_id"] == sessTeste && c["versao_texto"] == versaoTextoPedido {
				e.ctxAceite = cx
				resp = map[string]any{"ok": true, "perfil": map[string]any{"controle": true}, "ticket": tickets(sessTeste), "loja_ref": lojaRefTeste}
				break
			}
		}
	case "config_senha":
		if e.prova(c, "senha-definida", compTeste, c["desafio"].(string)) || e.prova(c, "senha-removida", compTeste, c["desafio"].(string)) {
			resp = map[string]any{"ok": true}
		}
	case "retirar_loja":
		if e.prova(c, "retirar-loja", compTeste, c["desafio"].(string)) && c["loja_ref"] == lojaRefTeste {
			resp = map[string]any{"ok": true}
		}
	case "senha_resultado":
		if (e.prova(c, "senha-errada", compTeste, c["desafio"].(string)) || e.prova(c, "senha-correta", compTeste, c["desafio"].(string))) && c["sessao_id"] == sessTeste {
			resp = map[string]any{"ok": true}
		}
	case "recusar_pedido":
		if e.prova(c, "recusa", compTeste, c["desafio"].(string)) {
			resp = map[string]any{"ok": true}
		}
	}
	_ = json.NewEncoder(w).Encode(resp)
}

func novoComputador(t *testing.T, e *edgeAnyDesk, pasta string) *Computador {
	chave, err := dispositivo.Gerar(strings.NewReader(strings.Repeat("\x05", 64)))
	if err != nil {
		t.Fatal(err)
	}
	return &Computador{Edge: &clienteEdge{Base: e.srv.URL, HTTP: e.srv.Client()}, Chave: chave, Pasta: pasta, Versao: "teste", HostAPI: e.hostEsp}
}

func TestRegistrarMostraIDFormatadoEMantemAoReabrir(t *testing.T) {
	e := novaEdgeAnyDesk(t)
	pasta := t.TempDir()
	c := novoComputador(t, e, pasta)
	if err := c.Registrar(context.Background()); err != nil {
		t.Fatal(err)
	}
	if c.IDPublico() != idTeste || FormatarID(c.IDPublico()) != "482 915 303" || c.ComputadorID() != compTeste {
		t.Fatalf("id: %q", c.IDPublico())
	}
	// fechar e abrir de novo: a mesma chave e o registro local mantem o mesmo ID, sem nova chamada ao servidor
	c2 := novoComputador(t, e, pasta)
	if err := c2.Registrar(context.Background()); err != nil {
		t.Fatal(err)
	}
	if c2.IDPublico() != idTeste || e.chamadas["registrar_computador"] != 1 {
		t.Fatalf("reabrir chamou o servidor de novo: %d", e.chamadas["registrar_computador"])
	}
	// registro de outra chave no mesmo arquivo nao e aceito: volta a registrar (o servidor devolve o ID da chave)
	c3 := novoComputador(t, e, pasta)
	c3.Chave, _ = dispositivo.Gerar(strings.NewReader(strings.Repeat("\x09", 64)))
	if err := c3.Registrar(context.Background()); err != nil {
		t.Fatal(err)
	}
	if e.chamadas["registrar_computador"] != 2 {
		t.Fatal("registro de outra chave deveria consultar o servidor")
	}
}

func TestRegistroRecusaRespostaForaDoContrato(t *testing.T) {
	e := novaEdgeAnyDesk(t)
	c := novoComputador(t, e, t.TempDir())
	c.HostAPI = "outro.host" // a prova nao confere: a Edge falsa responde link_invalido
	if err := c.Registrar(context.Background()); err == nil {
		t.Fatal("registro com assinatura invalida deveria falhar")
	}
	if c.IDPublico() != "" {
		t.Fatal("nao pode guardar ID sem registro")
	}
}

func TestCredencialRenovaQuandoFaltamMenosDeDoisDias(t *testing.T) {
	e := novaEdgeAnyDesk(t)
	e.expCred = time.Now().Add(24 * time.Hour).Unix() // vence em 1 dia
	c := novoComputador(t, e, t.TempDir())
	if err := c.Registrar(context.Background()); err != nil {
		t.Fatal(err)
	}
	cred, err := c.Credencial(context.Background())
	if err != nil || e.chamadas["renovar_credencial"] != 1 {
		t.Fatalf("deveria renovar: %v %d", err, e.chamadas["renovar_credencial"])
	}
	exp, _ := vencimentoCredencial(cred)
	if time.Until(exp) < 6*24*time.Hour {
		t.Fatal("credencial renovada deveria valer 7 dias")
	}
	// com a credencial nova (7 dias) nao renova de novo
	if _, err := c.Credencial(context.Background()); err != nil || e.chamadas["renovar_credencial"] != 1 {
		t.Fatal("nao deveria renovar outra vez")
	}
}

func TestTicketDeSessaoUsaProvaDeposse(t *testing.T) {
	e := novaEdgeAnyDesk(t)
	c := novoComputador(t, e, t.TempDir())
	_ = c.Registrar(context.Background())
	tk, err := c.TicketSessao(context.Background(), sessTeste)
	if err != nil || !strings.HasPrefix(tk, "rr1.") {
		t.Fatalf("ticket: %v", err)
	}
	if _, err := c.TicketSessao(context.Background(), "bbbbbbbb-bbbb-4ccc-8ddd-eeeeeeeeeeee"); err == nil {
		t.Fatal("ticket de outra sessao deveria falhar")
	}
}

// ---- Atendedor (janela Aceitar/Recusar) ----

func pedidoAssinado(t *testing.T, mod func(*servidor.Pedido)) (servidor.Pedido, map[string]string) {
	t.Helper()
	seed, _ := base64.RawURLEncoding.DecodeString("AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8")
	priv := ed25519.NewKeyFromSeed(seed)
	agora := time.Now().Unix()
	p := servidor.Pedido{Kid: "t1", Computador: compTeste, IDPublico: idTeste, Sessao: sessTeste, LojaID: lojaRefTeste, Loja: "Loja Teste", Tecnico: "Fulano",
		Modo: "com_aceite", Perfil: "controle=1", PrimeiraVez: true, Nonce: nonceDoPedido, Emitido: agora, Expira: agora + 60}
	if mod != nil {
		mod(&p)
	}
	m, err := p.Mensagem()
	if err != nil {
		t.Fatal(err)
	}
	p.Assinatura = base64.RawURLEncoding.EncodeToString(ed25519.Sign(priv, m))
	return p, map[string]string{"t1": base64.RawURLEncoding.EncodeToString(priv.Public().(ed25519.PublicKey))}
}

func novoAtendedor(t *testing.T, e *edgeAnyDesk, pubs map[string]string, resp respostaPedido) (*Atendedor, *[]string, *[]string) {
	c := novoComputador(t, e, t.TempDir())
	if err := c.Registrar(context.Background()); err != nil {
		t.Fatal(err)
	}
	var textos, sessoes []string
	a := &Atendedor{Comp: c, Publicas: pubs,
		Confirmar: func(texto string, prazo time.Duration) respostaPedido { textos = append(textos, texto); return resp },
		Iniciar: func(sessao, ticket string, controle bool) {
			sessoes = append(sessoes, sessao+"|"+ticket[:4]+"|"+map[bool]string{true: "controle", false: "ver"}[controle])
		}}
	return a, &textos, &sessoes
}

func TestAceitarMostraLojaETecnicoConferidosEIniciaASessao(t *testing.T) {
	e := novaEdgeAnyDesk(t)
	p, pubs := pedidoAssinado(t, nil)
	a, textos, sessoes := novoAtendedor(t, e, pubs, respAceitou)
	a.Tratar(context.Background(), p)
	if len(*textos) != 1 || !strings.Contains((*textos)[0], "Loja Teste") || !strings.Contains((*textos)[0], "Fulano") || !strings.Contains((*textos)[0], "primeira vez") {
		t.Fatalf("texto da janela: %v", *textos)
	}
	if len(*sessoes) != 1 || (*sessoes)[0] != sessTeste+"|rr1.|controle" || e.chamadas["aceitar_pedido"] != 1 {
		t.Fatalf("sessao: %v chamadas=%v", *sessoes, e.chamadas)
	}
}

func TestRecusarAvisaOServidorENaoIniciaNada(t *testing.T) {
	e := novaEdgeAnyDesk(t)
	p, pubs := pedidoAssinado(t, nil)
	a, _, sessoes := novoAtendedor(t, e, pubs, respRecusou)
	a.Tratar(context.Background(), p)
	if len(*sessoes) != 0 || e.chamadas["recusar_pedido"] != 1 || e.chamadas["aceitar_pedido"] != 0 {
		t.Fatalf("recusa: sessoes=%v chamadas=%v", *sessoes, e.chamadas)
	}
}

func TestSemRespostaNaoChamaNada(t *testing.T) {
	e := novaEdgeAnyDesk(t)
	p, pubs := pedidoAssinado(t, nil)
	a, _, sessoes := novoAtendedor(t, e, pubs, respSemResposta)
	a.Tratar(context.Background(), p)
	if len(*sessoes) != 0 || e.chamadas["recusar_pedido"] != 0 || e.chamadas["aceitar_pedido"] != 0 {
		t.Fatalf("sem resposta: %v", e.chamadas)
	}
}

func TestPedidoNaoConferidoNuncaApareceNaTela(t *testing.T) {
	e := novaEdgeAnyDesk(t)
	p, pubs := pedidoAssinado(t, nil)
	cenarios := map[string]func(servidor.Pedido) (servidor.Pedido, map[string]string){
		"loja trocada pelo worker": func(x servidor.Pedido) (servidor.Pedido, map[string]string) { x.Loja = "Banco Falso"; return x, pubs },
		"tecnico trocado":          func(x servidor.Pedido) (servidor.Pedido, map[string]string) { x.Tecnico = "Outro"; return x, pubs },
		"outro computador": func(x servidor.Pedido) (servidor.Pedido, map[string]string) {
			y, pb := pedidoAssinado(t, func(q *servidor.Pedido) { q.Computador = "99999999-2222-4333-8444-555555555555" })
			return y, pb
		},
		"vencido": func(x servidor.Pedido) (servidor.Pedido, map[string]string) {
			y, pb := pedidoAssinado(t, func(q *servidor.Pedido) { q.Emitido -= 300; q.Expira -= 300 })
			return y, pb
		},
		"chave desconhecida": func(x servidor.Pedido) (servidor.Pedido, map[string]string) { return x, map[string]string{} },
		"sem supervisao sem senha nem loja autorizada": func(x servidor.Pedido) (servidor.Pedido, map[string]string) {
			y, pb := pedidoAssinado(t, func(q *servidor.Pedido) { q.Modo = "sem_supervisao" })
			return y, pb
		},
	}
	for nome, f := range cenarios {
		x, pb := f(p)
		a, textos, sessoes := novoAtendedor(t, e, pb, respAceitou)
		a.Tratar(context.Background(), x)
		if len(*textos) != 0 || len(*sessoes) != 0 {
			t.Errorf("%s: a janela nao podia aparecer", nome)
		}
	}
}

func TestUmPedidoPorVez(t *testing.T) {
	e := novaEdgeAnyDesk(t)
	p, pubs := pedidoAssinado(t, nil)
	a, _, _ := novoAtendedor(t, e, pubs, respAceitou)
	entrou := make(chan struct{})
	solta := make(chan struct{})
	a.Confirmar = func(string, time.Duration) respostaPedido { close(entrou); <-solta; return respRecusou }
	go a.Tratar(context.Background(), p)
	<-entrou
	a.Tratar(context.Background(), p) // segundo pedido enquanto a janela esta aberta: ignorado, sem segunda janela
	close(solta)
}

func TestPedidoRepetidoComOMesmoNonceEDescartado(t *testing.T) {
	e := novaEdgeAnyDesk(t)
	p, pubs := pedidoAssinado(t, nil)
	a, textos, sessoes := novoAtendedor(t, e, pubs, respRecusou)
	a.Tratar(context.Background(), p)
	a.Tratar(context.Background(), p) // o mesmo pedido assinado, reenviado (replay)
	if len(*textos) != 1 || e.chamadas["recusar_pedido"] != 1 || len(*sessoes) != 0 {
		t.Fatalf("o replay devia ser descartado: janelas=%d chamadas=%v", len(*textos), e.chamadas)
	}
	// outro pedido (nonce diferente) continua valendo
	outro, pubs2 := pedidoAssinado(t, func(q *servidor.Pedido) { q.Nonce = "AQIDBAUGBwgJCgsMDQ4PEBESExQVFhcYGRobHB0eHyA" })
	a.Publicas = pubs2
	a.Tratar(context.Background(), outro)
	if len(*textos) != 2 {
		t.Fatalf("pedido novo devia aparecer: janelas=%d", len(*textos))
	}
}

func TestNonceVencidoSaiDaMemoria(t *testing.T) {
	agora := time.Unix(1_000_000, 0)
	a := &Atendedor{Agora: func() time.Time { return agora }}
	if !a.registrarNonce("n1", agora.Unix()+60) || a.registrarNonce("n1", agora.Unix()+60) {
		t.Fatal("o primeiro registro passa e o repetido nao")
	}
	agora = agora.Add(61 * time.Second)
	if !a.registrarNonce("n2", agora.Unix()+60) || len(a.vistos) != 1 {
		t.Fatalf("o vencido devia ter saido da memoria: %v", a.vistos)
	}
}

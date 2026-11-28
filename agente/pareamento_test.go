package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/reipair/reipair-remoto/agente/permanente/destinos"
)

var segredoTeste = strings.Repeat("ab", 32)

func dadosTeste() string { return sidTeste + ":" + segredoTeste }

func TestParseDadosConexao(t *testing.T) {
	s, g, err := ParseDadosConexao("  " + strings.ToUpper(sidTeste) + ":" + segredoTeste + "\r\n")
	if err != nil || s != sidTeste || g != segredoTeste {
		t.Fatalf("valido recusado: %q %q %v", s, g, err)
	}
	ruins := []string{
		"", sidTeste, ":" + segredoTeste, sidTeste + ":", sidTeste + ":" + segredoTeste[:63], sidTeste + ":" + segredoTeste + "0",
		sidTeste + ":" + strings.ToUpper(segredoTeste), sidTeste + ":" + strings.Repeat("g", 64),
		sidTeste + "::" + segredoTeste, sidTeste + ":" + segredoTeste + ":x", "x" + sidTeste + ":" + segredoTeste,
		sidTeste + ":" + segredoTeste + " extra", "rr1.abc.def", sidTeste[:35] + ":" + segredoTeste,
		sidTeste + ":" + segredoTeste + "\n" + sidTeste + ":" + segredoTeste,
	}
	for _, r := range ruins {
		if _, _, err := ParseDadosConexao(r); err == nil {
			t.Errorf("%q deveria ser recusado", r)
		}
	}
}

func TestBaseEdgeConfereComDestinos(t *testing.T) {
	if baseEdgeProducao != destinos.Producao().APIBase {
		t.Fatalf("base da Edge divergiu de destinos: %q x %q", baseEdgeProducao, destinos.Producao().APIBase)
	}
}

func TestTextoConsentimentoCarregaAVersao(t *testing.T) {
	if versaoTextoAgente != "agente-v2-2026-11-28" || !strings.Contains(textoConsentimento(infoTeste), versaoTextoAgente) {
		t.Fatal("texto e versao tem de andar juntos")
	}
}

var infoTeste = infoSessao{Loja: "Loja Exemplo", Tecnico: "Maria Tecnica", OS: "1234", Pedido: perfilAgente{Controle: true, Arquivos: true}}

// edgeFalsa imita as duas Edge Functions e guarda o que recebeu.
type edgeFalsa struct {
	mu       sync.Mutex
	corpos   map[string][]map[string]any
	cabec    http.Header
	ticketN  atomic.Int64
	consStat int
	consResp string
	tickStat int
	tickResp func() string
	infoResp string
	recStat  int
	srv      *httptest.Server
}

func novaEdgeFalsa(t *testing.T) *edgeFalsa {
	f := &edgeFalsa{corpos: map[string][]map[string]any{}, consStat: 200, tickStat: 200, recStat: 200,
		infoResp: `{"ok":true,"loja_nome":"Loja Exemplo","loja_cnpj":"12.345.678/0001-95","tecnico_nome":"Maria Tecnica","os_numero":1234,"perfil":{"controle":true,"clipboard":false,"arquivos":true,"audio":false,"bloqueioEntrada":false,"privacidade":false,"reiniciar":false}}`,
		consResp: `{"ok":true,"perfil":{"controle":true,"clipboard":false,"arquivos":false,"audio":false,"bloqueioEntrada":false,"privacidade":false,"reiniciar":false}}`}
	f.tickResp = func() string {
		return `{"ok":true,"ticket":"` + ticketTeste() + `","expira_em":"2026-11-28T00:00:00Z","sinal_url":"wss://outro.exemplo/ws"}`
	}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var c map[string]any
		_ = json.NewDecoder(r.Body).Decode(&c)
		f.mu.Lock()
		chave := r.URL.Path
		if a, _ := c["acao"].(string); a != "" {
			chave += "#" + a
		}
		f.corpos[chave] = append(f.corpos[chave], c)
		f.cabec = r.Header.Clone()
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/" + funcConsentir:
			switch c["acao"] {
			case "info_sessao":
				_, _ = w.Write([]byte(f.infoResp))
			case "recusar_agente":
				w.WriteHeader(f.recStat)
				_, _ = w.Write([]byte(`{"ok":true}`))
			default:
				w.WriteHeader(f.consStat)
				_, _ = w.Write([]byte(f.consResp))
			}
		case "/" + funcTicketAgente:
			f.ticketN.Add(1)
			w.WriteHeader(f.tickStat)
			_, _ = w.Write([]byte(f.tickResp()))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *edgeFalsa) cliente() *clienteEdge {
	return &clienteEdge{Base: f.srv.URL, HTTP: f.srv.Client()}
}

func (f *edgeFalsa) chamadas(funcao string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for k, v := range f.corpos {
		if k == "/"+funcao || strings.HasPrefix(k, "/"+funcao+"#") {
			n += len(v)
		}
	}
	return n
}

func (f *edgeFalsa) acao(funcao, acao string) []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.corpos["/"+funcao+"#"+acao]
}

func interacaoTeste(linhas []string, permitir bool) (interacao, *[]string) {
	var avisos []string
	i := 0
	return interacao{
		LerDados: func() (string, error) {
			if i >= len(linhas) {
				return "", errors.New("fim")
			}
			i++
			return linhas[i-1], nil
		},
		Consentir: func(texto string) bool {
			if !strings.Contains(texto, versaoTextoAgente) || !strings.Contains(texto, "Loja Exemplo") {
				panic("texto sem versao ou sem loja")
			}
			return permitir
		},
		Avisar: func(m string) { avisos = append(avisos, m) },
	}, &avisos
}

func TestParearRecusarSoAvisaARecusa(t *testing.T) {
	f := novaEdgeFalsa(t)
	in, _ := interacaoTeste([]string{dadosTeste()}, false)
	if _, err := Parear(context.Background(), f.cliente(), in); !errors.Is(err, errRecusadoDono) {
		t.Fatalf("esperava recusa, veio %v", err)
	}
	if len(f.acao(funcConsentir, "info_sessao")) != 1 || len(f.acao(funcConsentir, "recusar_agente")) != 1 ||
		len(f.acao(funcConsentir, "consentir")) != 0 || f.chamadas(funcTicketAgente) != 0 {
		t.Fatalf("recusar: so info_sessao e recusar_agente, nunca consentir nem ticket: %v", f.corpos)
	}
}

func TestParearRecusarFuncionaMesmoSeARecusaFalhar(t *testing.T) {
	f := novaEdgeFalsa(t)
	f.recStat = 500
	in, _ := interacaoTeste([]string{dadosTeste()}, false)
	if _, err := Parear(context.Background(), f.cliente(), in); !errors.Is(err, errRecusadoDono) {
		t.Fatalf("esperava recusa, veio %v", err)
	}
}

func TestParearSemInfoNaoPerguntaNada(t *testing.T) {
	f := novaEdgeFalsa(t)
	f.infoResp = `{"ok":false,"erro":"link_invalido"}`
	perguntou := false
	in, _ := interacaoTeste([]string{dadosTeste()}, true)
	in.Consentir = func(string) bool { perguntou = true; return true }
	if _, err := Parear(context.Background(), f.cliente(), in); !errors.Is(err, errSessaoNegada) || perguntou {
		t.Fatalf("sem info_sessao nao ha consentimento: err=%v perguntou=%v", err, perguntou)
	}
}

func TestTextoMostraLojaTecnicoOSePedido(t *testing.T) {
	txt := textoConsentimento(infoTeste)
	if strings.Contains(txt, "CNPJ") {
		t.Error("a caixa nao exibe CNPJ (decisao do Davi)")
	}
	for _, quer := range []string{"Loja Exemplo", "Maria Tecnica", "OS: 1234", "controlar mouse e teclado", "arquivos",
		"NÃO oferece", "Se você não reconhece esta loja ou não pediu este atendimento, clique NÃO"} {
		if !strings.Contains(txt, quer) {
			t.Errorf("texto sem %q:\n%s", quer, txt)
		}
	}
	sem := infoTeste
	sem.OS = ""
	if t2 := textoConsentimento(sem); strings.Contains(t2, "OS:") {
		t.Errorf("sem OS nao deve haver linha dela:\n%s", t2)
	}
}

func TestInfoSessaoLimpaTextoDoServidor(t *testing.T) {
	f := novaEdgeFalsa(t)
	f.infoResp = `{"ok":true,"loja_nome":"Loja\n\u0007Falsa\r\nPermitir? SIM","loja_cnpj":null,"tecnico_nome":"` + strings.Repeat("x", 300) + `","os_numero":"A-9","perfil":{}}`
	i, err := f.cliente().InfoSessao(context.Background(), sidTeste, segredoTeste)
	if err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(i.Loja, "\n\r\a") || i.Loja != "Loja Falsa Permitir? SIM" || len([]rune(i.Tecnico)) > 90 || i.OS != "A-9" {
		t.Fatalf("texto do servidor nao foi limpo: %+v", i)
	}
}

func TestParearPermitirEnviaConsentimentoETicketNovoACadaConexao(t *testing.T) {
	f := novaEdgeFalsa(t)
	in, _ := interacaoTeste([]string{"  " + dadosTeste() + "\n"}, true)
	r, err := Parear(context.Background(), f.cliente(), in)
	if err != nil {
		t.Fatal(err)
	}
	if !r.Perfil.Controle || r.Perfil.Clipboard || r.Sessao != sidTeste {
		t.Fatalf("perfil/sessao: %+v %q", r.Perfil, r.Sessao)
	}
	if len(f.acao(funcConsentir, "info_sessao")) != 1 {
		t.Fatal("o pareamento deve pedir info_sessao antes do consentimento")
	}
	c := f.acao(funcConsentir, "consentir")[0]
	if c["acao"] != "consentir" || c["sessao_id"] != sidTeste || c["segredo"] != segredoTeste || c["versao_texto"] != "agente-v2-2026-11-28" {
		t.Fatalf("corpo do consentimento: %v", c)
	}
	p, _ := c["perfil_concedido"].(map[string]any)
	if p["controle"] != true || p["privacidade"] != false || p["reiniciar"] != false || p["arquivos"] != false {
		t.Fatalf("perfil concedido: %v", p)
	}
	if f.chamadas(funcTicketAgente) != 0 {
		t.Fatal("o ticket so e pedido na conexao, nao no pareamento")
	}
	for i := 0; i < 3; i++ { // cada reconexao pede ticket novo
		tk, err := r.Fonte.Proximo(context.Background())
		if err != nil || tk != ticketTeste() {
			t.Fatalf("ticket %d: %q %v", i, tk, err)
		}
	}
	if f.chamadas(funcTicketAgente) != 3 {
		t.Fatalf("esperava 3 chamadas de ticket, houve %d", f.chamadas(funcTicketAgente))
	}
	if t3 := f.corpos["/"+funcTicketAgente][2]; t3["sessao_id"] != sidTeste || t3["segredo"] != segredoTeste {
		t.Fatalf("corpo do ticket: %v", t3)
	}
	if f.cabec.Get("Content-Type") != "application/json" {
		t.Fatal("falta o Content-Type")
	}
}

func TestParearDadosInvalidosTresVezes(t *testing.T) {
	f := novaEdgeFalsa(t)
	in, avisos := interacaoTeste([]string{"lixo", sidTeste, "rr1.a.b"}, true)
	if _, err := Parear(context.Background(), f.cliente(), in); !errors.Is(err, errDadosInvalidos) {
		t.Fatalf("esperava dados invalidos, veio %v", err)
	}
	if len(*avisos) != 2 || f.chamadas(funcConsentir) != 0 {
		t.Fatalf("avisos=%d chamadas=%d", len(*avisos), f.chamadas(funcConsentir))
	}
	// Erra uma vez e acerta na segunda.
	in2, _ := interacaoTeste([]string{"lixo", dadosTeste()}, true)
	if _, err := Parear(context.Background(), f.cliente(), in2); err != nil {
		t.Fatalf("segunda tentativa deveria passar: %v", err)
	}
}

func TestConsentirErrosDaEdge(t *testing.T) {
	casos := []struct {
		stat  int
		corpo string
		quer  error
		texto string
	}{
		{200, `{"ok":false,"erro":"segredo_invalido"}`, errSessaoNegada, ""},
		{200, `{"ok":false,"erro":"estado_final"}`, errSessaoIndisp, ""},
		{200, `{"ok":false,"erro":"indisponivel"}`, errSessaoIndisp, ""},
		{200, `{"ok":false,"erro":"link_invalido"}`, errSessaoNegada, ""},
		{200, `{"ok":false,"erro":"consentimento_ausente"}`, nil, "codigo de acesso"},
		{200, `{"ok":false,"erro":"texto_consentimento_nao_aceito"}`, nil, "antiga"},
		{429, `{"ok":false,"erro":"limite"}`, nil, "muitas tentativas"},
		{500, `{"ok":false,"erro":"falha"}`, errEdgeIndisponivel, ""},
		{200, `nao e json`, nil, "inesperado"},
		{200, `{"ok":true}`, nil, "inesperado"}, // sem perfil nao vale
	}
	for _, c := range casos {
		f := novaEdgeFalsa(t)
		f.consStat, f.consResp = c.stat, c.corpo
		_, err := f.cliente().Consentir(context.Background(), sidTeste, segredoTeste)
		if err == nil || (c.quer != nil && !errors.Is(err, c.quer)) || (c.texto != "" && !strings.Contains(err.Error(), c.texto)) {
			t.Errorf("%s: err=%v", c.corpo, err)
		}
	}
}

// Contrato (M4): todo codigo da lista fechada tem mensagem propria e clara; codigo novo cai em mensagem generica.
var codigosFechadosEdge = []string{"link_invalido", "indisponivel", "codigo_invalido", "codigo_invalidado", "codigo_expirado",
	"texto_consentimento_nao_aceito", "limite", "falha", "negado", "nao_configurado", "metodo", "corpo_invalido", "corpo_grande"}

func TestContratoCodigosDeErroDaEdge(t *testing.T) {
	vistas := map[string]string{}
	for _, c := range codigosFechadosEdge {
		e := mensagemErroEdge(200, c)
		if e == nil || len(e.Error()) < 20 || strings.Contains(e.Error(), "inesperado") {
			t.Errorf("codigo %q sem mensagem clara: %v", c, e)
		}
		if strings.Contains(e.Error(), c) && strings.Contains(c, "_") {
			t.Errorf("mensagem de %q vaza o codigo tecnico: %v", c, e)
		}
		vistas[c] = e.Error()
	}
	if !errors.Is(mensagemErroEdge(200, "link_invalido"), errSessaoNegada) || !errors.Is(mensagemErroEdge(200, "indisponivel"), errSessaoIndisp) {
		t.Error("link_invalido e indisponivel devem encerrar de vez")
	}
	if !errors.Is(mensagemErroEdge(200, "falha"), errEdgeIndisponivel) || errors.Is(mensagemErroEdge(200, "limite"), errSessaoNegada) {
		t.Error("falha e temporaria; limite nao e sessao negada")
	}
	if e := mensagemErroEdge(200, "codigo_novo_qualquer"); !strings.Contains(e.Error(), "inesperado") {
		t.Errorf("codigo desconhecido: %v", e)
	}
	if e := mensagemErroEdge(502, ""); !errors.Is(e, errEdgeIndisponivel) {
		t.Errorf("5xx sem codigo: %v", e)
	}
}

// Quando o repositorio do ReiPairSyS esta ao lado, a lista fechada vem do codigo da Edge: codigo novo la sem mensagem aqui falha.
func TestContratoCodigosContraAEdgeReal(t *testing.T) {
	caminho := "../../ReiPairSYS/reipairsys-app/supabase/functions/_shared/remoto-publico.ts"
	b, err := os.ReadFile(caminho)
	if err != nil {
		t.Skip("repositorio do ReiPairSyS nao esta ao lado (CI): contrato conferido so localmente")
	}
	m := regexp.MustCompile(`(?s)export type ErroPublico =(.*?);`).FindSubmatch(b)
	if m == nil {
		t.Fatal("nao achei o tipo ErroPublico na Edge")
	}
	codigos := regexp.MustCompile(`"([a-z_]+)"`).FindAllSubmatch(m[1], -1)
	if len(codigos) < 5 {
		t.Fatalf("lista de erros da Edge pequena demais: %d", len(codigos))
	}
	for _, c := range codigos {
		if _, ok := errosEdge[string(c[1])]; !ok {
			t.Errorf("a Edge devolve %q e o programa nao tem mensagem para ele", c[1])
		}
	}
}

func TestTicketErros(t *testing.T) {
	f := novaEdgeFalsa(t)
	f.tickStat, f.tickResp = 403, func() string { return `{"ok":false,"erro":"negado"}` }
	if _, err := f.cliente().Ticket(context.Background(), sidTeste, segredoTeste); !errors.Is(err, errSessaoNegada) {
		t.Fatalf("403 negado deve ser definitivo: %v", err)
	}
	f.tickStat, f.tickResp = 503, func() string { return `{"ok":false,"erro":"falha"}` }
	if _, err := f.cliente().Ticket(context.Background(), sidTeste, segredoTeste); !errors.Is(err, errEdgeIndisponivel) || errors.Is(err, errSessaoNegada) {
		t.Fatalf("503 deve ser temporario: %v", err)
	}
	// Ticket de OUTRA sessao ou malformado nunca e aceito.
	f.tickStat, f.tickResp = 200, func() string { return `{"ok":true,"ticket":"rr1.e30.x"}` }
	if _, err := f.cliente().Ticket(context.Background(), sidTeste, segredoTeste); err == nil {
		t.Fatal("ticket sem sid deveria falhar")
	}
	f.tickResp = func() string { return `{"ok":true,"ticket":""}` }
	if _, err := f.cliente().Ticket(context.Background(), sidTeste, segredoTeste); err == nil {
		t.Fatal("ticket vazio deveria falhar")
	}
}

func TestEdgeNaoSegueRedirecionamento(t *testing.T) {
	alvo := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("seguiu o redirecionamento") }))
	defer alvo.Close()
	red := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, alvo.URL, http.StatusTemporaryRedirect)
	}))
	defer red.Close()
	c := novoClienteEdgeProducao()
	c.Base = red.URL
	if _, err := c.Ticket(context.Background(), sidTeste, segredoTeste); err == nil {
		t.Fatal("redirecionamento deveria falhar")
	}
}

func TestEdgeSemConexao(t *testing.T) {
	f := novaEdgeFalsa(t)
	cli := f.cliente()
	f.srv.Close()
	if _, err := cli.Ticket(context.Background(), sidTeste, segredoTeste); !errors.Is(err, errEdgeIndisponivel) {
		t.Fatalf("sem conexao deve ser temporario: %v", err)
	}
}

func TestSegredoNaoVazaNasMensagensDeErro(t *testing.T) {
	f := novaEdgeFalsa(t)
	f.consResp = `{"ok":false,"erro":"segredo_invalido"}`
	_, err := f.cliente().Consentir(context.Background(), sidTeste, segredoTeste)
	if err == nil || strings.Contains(err.Error(), segredoTeste) || strings.Contains(err.Error(), sidTeste) {
		t.Fatalf("erro nao pode trazer segredo: %v", err)
	}
}

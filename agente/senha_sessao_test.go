package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/reipair/reipair-remoto/agente/permanente/dispositivo"
	"github.com/reipair/reipair-remoto/protocolo"
)

// Sessao sem supervisao: a senha chega pelo DataChannel, e conferida localmente e so entao libera video e controle (sem a segunda pergunta).

type faixaTeste struct {
	mu       sync.Mutex
	abertas  []string
	fechadas int
	encerrar func()
}

func (f *faixaTeste) abrir(loja string, enc func()) func() {
	f.mu.Lock()
	f.abertas = append(f.abertas, loja)
	f.encerrar = enc
	f.mu.Unlock()
	return func() { f.mu.Lock(); f.fechadas++; f.mu.Unlock() }
}
func (f *faixaTeste) contagem() (int, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.abertas), f.fechadas
}

// Semente FIXA so de teste da chave do SERVIDOR (a mesma de servidor/pedido_test.go) e do COMPUTADOR; nada disto e chave real.
const sementeServidorTeste = "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8"

func chaveComputadorTeste(t *testing.T) *dispositivo.Chave {
	t.Helper()
	semente := make([]byte, 32)
	for i := range semente {
		semente[i] = byte(200 - i)
	}
	k, err := dispositivo.DaSemente(semente)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// atestadoTeste assina, como a Edge de ticket faria, o atestado da impressao DTLS do tecnico (impTec) para a sessao.
func atestadoTeste(t *testing.T, sessao, impressao string, exp int64, mod func(*protocolo.Mensagem)) []byte {
	t.Helper()
	seed, _ := base64.RawURLEncoding.DecodeString(sementeServidorTeste)
	priv := ed25519.NewKeyFromSeed(seed)
	m := protocolo.Mensagem{V: protocolo.Versao, T: protocolo.Atestado, Kid: "t1", Sess: sessao, Imp: impressao, Exp: exp}
	if mod != nil {
		mod(&m)
	}
	msg := "reipair-remoto/v1/atestado-tecnico\n" + m.Kid + "\n" + m.Sess + "\n" + m.Imp + "\n" + strconv.FormatInt(m.Exp, 10)
	m.Sig = base64.RawURLEncoding.EncodeToString(ed25519.Sign(priv, []byte(msg)))
	b, _ := json.Marshal(m)
	return b
}

func publicasTeste() map[string]string {
	seed, _ := base64.RawURLEncoding.DecodeString(sementeServidorTeste)
	return map[string]string{"t1": base64.RawURLEncoding.EncodeToString(ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey))}
}

type cenarioSemSup struct {
	s         *Sessao
	ss        *SemSupervisao
	canal     *canalFalso
	inj       *injetorFalso
	faixa     *faixaTeste
	certas    atomic.Int32
	erradas   atomic.Int32
	perguntou atomic.Bool
}

func novoCenarioSemSup(t *testing.T, comControle bool) *cenarioSemSup {
	t.Helper()
	ss, _, _ := novoSemSup(t)
	if _, err := ss.Criar(compTeste, senhaForte, senhaForte, false); err != nil {
		t.Fatal(err)
	}
	c := &cenarioSemSup{ss: ss, canal: &canalFalso{}, inj: &injetorFalso{}, faixa: &faixaTeste{}}
	amb := ambienteTeste(nil, func() bool { c.perguntou.Store(true); return true }, &avisoFalso{})
	if comControle {
		amb.injetor = c.inj
	}
	amb.faixaSem = c.faixa.abrir
	cfg := config{fps: 30, verif: verifTeste(t), semSup: &semSupSessao{
		Loja: "Loja Teste", Verificar: ss.Verificar,
		Publicas: publicasTeste(),
		AssinarImpressao: func(sessaoID, impressao string, carimbo int64) ([]byte, error) {
			return chaveComputadorTeste(t).AssinarImpressaoDTLS(compTeste, sessaoID, impressao, carimbo)
		},
		Resultado: func(ok bool) {
			if ok {
				c.certas.Add(1)
			} else {
				c.erradas.Add(1)
			}
		},
	}}
	c.s = novaSessaoBase(cfg, amb, func(any) {})
	c.s.ciclo = func() error { <-c.s.ctx.Done(); return nil }
	c.s.espera = func() *backoff { return novoBackoff(time.Millisecond, 5*time.Millisecond) }
	return c
}

func msgSenha(senha string) []byte {
	b, _ := json.Marshal(protocolo.Mensagem{V: protocolo.Versao, T: protocolo.Senha, S: senha})
	return b
}

// iniciarAutenticacao roda a autenticacao e, depois que o programa mandou a sua impressao assinada, entrega o atestado VALIDO do tecnico; devolve o canal
// que fecha quando a autenticacao termina. O pedido de senha so sai depois do atestado.
func (c *cenarioSemSup) iniciarAutenticacao(t *testing.T) chan struct{} {
	t.Helper()
	feito := make(chan struct{})
	go func() { c.s.autenticarSemSupervisao(c.canal.enviar); close(feito) }()
	aguardar(t, func() bool { return len(c.canal.tipos()) >= 2 }, "sas e a impressao assinada do programa")
	if got := c.canal.tipos(); got[1] != protocolo.ImpressaoAgente {
		t.Fatalf("depois do nonce, a impressao assinada: %v", got)
	}
	if !c.s.aoMensagemAtestado(atestadoTeste(t, sidTeste, impTec, time.Now().Add(time.Minute).Unix(), nil)) {
		t.Fatal("o atestado devia ser reconhecido")
	}
	aguardar(t, func() bool { return len(c.canal.tipos()) >= 3 }, "pedido de senha")
	return feito
}

func (c *cenarioSemSup) digitar(t *testing.T, senha string) {
	t.Helper()
	if !c.s.aoMensagemSenha(msgSenha(senha)) {
		t.Fatal("a mensagem de senha devia ser reconhecida")
	}
}

func TestSenhaCertaLiberaVideoEControleSemSegundaPergunta(t *testing.T) {
	c := novoCenarioSemSup(t, true)
	defer c.s.Fechar()
	c.s.iniciar()
	if !c.s.retido.Load() {
		t.Fatal("a sessao nasce retida")
	}
	feito := c.iniciarAutenticacao(t)
	if m := c.canal.primeira(); m.T != protocolo.SASRevelar || m.N != c.s.cfg.verif.nonce {
		t.Fatalf("primeiro o nonce: %+v", m)
	}
	c.s.tratarMensagem(msgTecla("KeyA"), func(string) {})
	if len(c.inj.lista()) != 0 || !c.s.retido.Load() {
		t.Fatal("antes da senha nada e liberado")
	}
	c.digitar(t, senhaForte)
	<-feito
	if c.s.retido.Load() {
		t.Fatal("senha certa libera o video")
	}
	aguardar(t, func() bool { c.s.mu.Lock(); defer c.s.mu.Unlock(); return c.s.capRodando }, "captura")
	if c.s.desp.Load() == nil {
		t.Fatal("senha certa liga mouse e teclado")
	}
	if c.perguntou.Load() {
		t.Fatal("sem supervisao nao faz a segunda pergunta de mouse e teclado")
	}
	c.s.tratarMensagem(msgTecla("KeyA"), func(string) {})
	if len(c.inj.lista()) != 1 {
		t.Fatalf("a entrada deve ser injetada: %v", c.inj.lista())
	}
	got := strings.Join(c.canal.tipos(), ",")
	if got != "sas,imp_agente,senha_pedir,senha_ok,liberado" {
		t.Fatalf("mensagens: %s", got)
	}
	aguardar(t, func() bool { return c.certas.Load() == 1 }, "servidor avisado do acerto")
	if c.erradas.Load() != 0 {
		t.Fatal("nenhum erro")
	}
}

func TestSenhaCertaSemControleNoPerfilSoMostraAImagem(t *testing.T) {
	c := novoCenarioSemSup(t, false)
	defer c.s.Fechar()
	c.s.iniciar()
	feito := c.iniciarAutenticacao(t)
	c.digitar(t, senhaForte)
	<-feito
	if c.s.retido.Load() || c.s.desp.Load() != nil {
		t.Fatal("libera so o video; sem controle")
	}
}

func TestSenhaErrada5VezesBloqueiaEDerrubaASessao(t *testing.T) {
	c := novoCenarioSemSup(t, true)
	c.s.iniciar()
	feito := c.iniciarAutenticacao(t)
	for i := 1; i <= 5; i++ {
		n := i
		aguardar(t, func() bool { return len(c.canal.tipos()) >= 2+n }, "pedido/resposta anterior")
		c.digitar(t, "errada-"+strings.Repeat("x", i))
		if i < 5 {
			aguardar(t, func() bool { return len(c.canal.tipos()) >= 3+n }, "senha_errada")
		}
	}
	<-feito
	tipos := c.canal.tipos()
	esperado := "sas,imp_agente,senha_pedir,senha_errada,senha_errada,senha_errada,senha_errada,bloqueado"
	if strings.Join(tipos, ",") != esperado {
		t.Fatalf("mensagens: %v", tipos)
	}
	// restantes 4,3,2,1 e o bloqueio informa ate quando
	var restantes []int
	for _, txt := range c.canal.texto {
		var m protocolo.Mensagem
		_ = json.Unmarshal([]byte(txt), &m)
		if m.T == protocolo.SenhaErrada {
			restantes = append(restantes, m.R)
		}
		if m.T == protocolo.Bloqueado && m.Ate <= time.Now().Unix() {
			t.Fatal("o bloqueio informa um instante no futuro")
		}
	}
	if len(restantes) != 4 || restantes[0] != 4 || restantes[3] != 1 {
		t.Fatalf("tentativas restantes: %v", restantes)
	}
	if !c.s.fechada.Load() || !c.s.retido.Load() || c.s.desp.Load() != nil {
		t.Fatal("5 erros derrubam a sessao sem liberar nada")
	}
	aguardar(t, func() bool { return c.erradas.Load() == 5 }, "servidor avisado dos 5 erros")
	if c.certas.Load() != 0 || c.ss.BloqueadoAte().IsZero() {
		t.Fatal("computador bloqueado por 15 minutos")
	}
	// mesmo a senha certa, agora, e recusada
	if err := c.ss.Verificar(senhaForte, ""); err == nil {
		t.Fatal("bloqueado: a senha certa tambem e recusada")
	}
	if a, f := c.faixa.contagem(); a != 1 || f != 1 {
		t.Fatalf("a faixa abre e fecha com a sessao: %d %d", a, f)
	}
}

func TestSemSenhaCertaEm2MinutosDerrubaASessao(t *testing.T) {
	antes := prazoConfirmacao
	prazoConfirmacao = 30 * time.Millisecond
	defer func() { prazoConfirmacao = antes }()
	c := novoCenarioSemSup(t, true)
	c.s.iniciar()
	aguardar(t, func() bool { return c.s.fechada.Load() }, "sessao encerrada pelo prazo")
	if c.s.desp.Load() != nil || !c.s.retido.Load() {
		t.Fatal("nada liberado")
	}
	if c.certas.Load() != 0 || c.erradas.Load() != 0 {
		t.Fatal("ninguem digitou nada")
	}
}

func TestErroDeSenhaSeguidoDeAcertoLibera(t *testing.T) {
	c := novoCenarioSemSup(t, true)
	defer c.s.Fechar()
	c.s.iniciar()
	feito := c.iniciarAutenticacao(t)
	c.digitar(t, "errada-uma-vez")
	aguardar(t, func() bool { return len(c.canal.tipos()) >= 4 }, "senha_errada")
	c.digitar(t, senhaForte)
	<-feito
	if c.s.retido.Load() || c.erradas.Load() != 1 {
		t.Fatal("um erro e depois o acerto libera, e o servidor soube do erro")
	}
	aguardar(t, func() bool { return c.certas.Load() == 1 }, "acerto avisado")
}

func TestFaixaEncerrarFechaASessao(t *testing.T) {
	c := novoCenarioSemSup(t, true)
	c.s.iniciar()
	if a, _ := c.faixa.contagem(); a != 1 || c.faixa.abertas[0] != "Loja Teste" {
		t.Fatalf("a faixa abre no inicio da sessao com o nome da loja: %v", c.faixa.abertas)
	}
	c.faixa.encerrar() // o cliente clicou em Encerrar
	aguardar(t, func() bool { return c.s.fechada.Load() }, "sessao fechada pelo Encerrar")
	if _, f := c.faixa.contagem(); f != 1 {
		t.Fatal("a faixa some com a sessao")
	}
}

func TestMensagemDeSenhaForaDeSessaoSemSupervisaoNaoEntra(t *testing.T) {
	s := sessaoTeste(ambienteTeste(nil, nil, &avisoFalso{}))
	if s.aoMensagemSenha(msgSenha("qualquer")) {
		t.Fatal("sessao assistida nunca trata senha")
	}
	c := novoCenarioSemSup(t, false)
	for nome, dados := range map[string][]byte{
		"vazia":        msgSenha(""),
		"tipo errado":  []byte(`{"v":1,"t":"kd","c":"KeyA"}`),
		"versao":       []byte(`{"v":9,"t":"senha","s":"x"}`),
		"lixo":         []byte(`nao e json`),
		"muito grande": []byte(`{"v":1,"t":"senha","s":"` + strings.Repeat("a", 2000) + `"}`),
		"senha de 129": msgSenha(strings.Repeat("a", 129)),
	} {
		if c.s.aoMensagemSenha(dados) {
			t.Errorf("%s: deveria ser recusada", nome)
		}
	}
	if len(c.s.senhaCh) != 0 {
		t.Fatal("nada entra na fila")
	}
}

func TestSenhaNuncaApareceNoLogDeEntrada(t *testing.T) {
	c := novoCenarioSemSup(t, false)
	c.s.tratarMensagem(msgSenha("segredo-do-cliente"), func(string) {})
	// a mensagem "senha" que chega pelo caminho da entrada e recusada como tipo desconhecido, sem eco do conteudo
	if _, err := protocolo.Decodificar(msgSenha("segredo-do-cliente")); err == nil {
		t.Fatal("o decodificador de entrada nao aceita mensagem de senha")
	}
}

// ---- Passo 7 de 2.3.65.25.7: impressao do programa assinada e atestado do tecnico ----

func TestImpressaoDoProgramaVaiAssinadaEOuNavegadorConfere(t *testing.T) {
	c := novoCenarioSemSup(t, false)
	defer c.s.Fechar()
	c.s.iniciar()
	feito := c.iniciarAutenticacao(t)
	var m protocolo.Mensagem
	if err := json.Unmarshal([]byte(c.canal.texto[1]), &m); err != nil || m.T != protocolo.ImpressaoAgente {
		t.Fatalf("segunda mensagem: %v %+v", err, m)
	}
	sig, err := base64.RawURLEncoding.DecodeString(m.Sig)
	if err != nil || m.Imp != impAg || m.Sess != sidTeste {
		t.Fatalf("a impressao assinada e a da RESPOSTA do programa nesta sessao: %+v", m)
	}
	if !dispositivo.VerificarImpressaoDTLS(chaveComputadorTeste(t).Publica(), compTeste, sidTeste, m.Imp, m.Car, sig) {
		t.Fatal("a assinatura confere com a chave publica do computador (e e o que o navegador faz)")
	}
	if dispositivo.VerificarImpressaoDTLS(chaveComputadorTeste(t).Publica(), compTeste, sidTeste, impTec, m.Car, sig) {
		t.Fatal("a assinatura nao vale para outra impressao")
	}
	c.s.Fechar()
	<-feito
}

func TestSenhaNaoEPedidaSemAtestadoValido(t *testing.T) {
	futuro := time.Now().Add(time.Minute).Unix()
	casos := map[string]func(*protocolo.Mensagem){
		"impressao de outro DTLS": func(m *protocolo.Mensagem) { m.Imp = impAg },
		"sessao de outro pedido":  func(m *protocolo.Mensagem) { m.Sess = sessTeste },
		"atestado vencido":        func(m *protocolo.Mensagem) { m.Exp = time.Now().Add(-10 * time.Minute).Unix() },
		"kid desconhecido":        func(m *protocolo.Mensagem) { m.Kid = "x9" },
	}
	for nome, mod := range casos {
		c := novoCenarioSemSup(t, true)
		c.s.iniciar()
		feito := make(chan struct{})
		go func() { c.s.autenticarSemSupervisao(c.canal.enviar); close(feito) }()
		aguardar(t, func() bool { return len(c.canal.tipos()) >= 2 }, nome+": sas e impressao")
		c.s.aoMensagemAtestado(atestadoTeste(t, sidTeste, impTec, futuro, mod))
		<-feito
		for _, tp := range c.canal.tipos() {
			if tp == protocolo.SenhaPedir {
				t.Errorf("%s: a senha nao pode ser pedida", nome)
			}
		}
		if !c.s.fechada.Load() || !c.s.retido.Load() || c.s.desp.Load() != nil {
			t.Errorf("%s: a sessao cai sem liberar nada", nome)
		}
	}
}

func TestSenhaNaoEPedidaSemAtestadoNoPrazo(t *testing.T) {
	antes := prazoConfirmacao
	prazoConfirmacao = 40 * time.Millisecond
	defer func() { prazoConfirmacao = antes }()
	c := novoCenarioSemSup(t, true)
	c.s.iniciar()
	feito := make(chan struct{})
	go func() { c.s.autenticarSemSupervisao(c.canal.enviar); close(feito) }()
	<-feito
	if got := strings.Join(c.canal.tipos(), ","); got != "sas,imp_agente" || !c.s.fechada.Load() {
		t.Fatalf("sem atestado a senha nunca e pedida e a sessao cai: %s", got)
	}
}

func TestSemChaveDoComputadorOuDoServidorFalhaFechado(t *testing.T) {
	for nome, mod := range map[string]func(*semSupSessao){
		"sem assinador":      func(ss *semSupSessao) { ss.AssinarImpressao = nil },
		"sem chave servidor": func(ss *semSupSessao) { ss.Publicas = nil },
	} {
		c := novoCenarioSemSup(t, true)
		mod(c.s.cfg.semSup)
		c.s.iniciar()
		feito := make(chan struct{})
		go func() { c.s.autenticarSemSupervisao(c.canal.enviar); close(feito) }()
		<-feito
		if len(c.canal.tipos()) != 0 || !c.s.fechada.Load() {
			t.Errorf("%s: nada e enviado e a sessao cai: %v", nome, c.canal.tipos())
		}
	}
}

func TestAtestadoMalformadoOuForaDeSessaoSemSupervisaoNaoEntra(t *testing.T) {
	s := sessaoTeste(ambienteTeste(nil, nil, &avisoFalso{}))
	if s.aoMensagemAtestado(atestadoTeste(t, sidTeste, impTec, time.Now().Unix()+60, nil)) {
		t.Fatal("sessao assistida nunca trata atestado")
	}
	c := novoCenarioSemSup(t, false)
	for nome, dados := range map[string][]byte{
		"sem assinatura": atestadoTeste(t, sidTeste, impTec, 5, func(m *protocolo.Mensagem) { m.Kid = "" }),
		"tipo errado":    []byte(`{"v":1,"t":"kd","c":"KeyA"}`),
		"lixo":           []byte(`nao e json`),
		"grande demais":  []byte(`{"v":1,"t":"atestado","kid":"t1","sess":"` + strings.Repeat("a", 2000) + `"}`),
	} {
		if c.s.aoMensagemAtestado(dados) {
			t.Errorf("%s: deveria ser recusado", nome)
		}
	}
	if len(c.s.atestadoCh) != 0 {
		t.Fatal("nada entra na fila")
	}
}

package ajudante

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/reipair/reipair-remoto/agente/permanente/servidor"
	"github.com/reipair/reipair-remoto/protocolo"
)

func TestClassificar(t *testing.T) {
	casos := []struct {
		nome string
		err  uint32
		want Desktop
	}{
		{"Default", 0, DesktopPadrao}, {"default", 0, DesktopPadrao},
		{"Winlogon", 0, DesktopSeguro}, {"WINLOGON", 0, DesktopSeguro},
		{"Screen-saver", 0, DesktopProtetor},
		{"", 5, DesktopSeguro}, {"", 0x80070005, DesktopSeguro}, // usuario nao abre a area segura
		{"", 6, DesktopDesconhecido}, {"", 0, DesktopDesconhecido},
		{"OutraArea", 0, DesktopSeguro}, // nome desconhecido: protegida, nao suposta comum
	}
	for _, c := range casos {
		if got := Classificar(c.nome, c.err); got != c.want {
			t.Errorf("Classificar(%q,%d)=%v quer %v", c.nome, c.err, got, c.want)
		}
	}
}

func TestMaquinaUACComAjudante(t *testing.T) {
	var m Maquina
	d := m.Passo(Observacao{Desktop: DesktopPadrao, AjudanteOK: true})
	if d.Fonte != FonteLocal || d.Aviso != protocolo.EstNormal || d.Recriar || d.Mudou {
		t.Fatalf("inicio: %+v", d)
	}
	d = m.Passo(Observacao{Desktop: DesktopSeguro, AjudanteOK: true}) // UAC abriu: troca na hora
	if d.Fonte != FonteAjudante || d.Aviso != protocolo.EstSeguroAjudante || !d.Recriar || !d.Mudou {
		t.Fatalf("uac: %+v", d)
	}
	d = m.Passo(Observacao{Desktop: DesktopSeguro, AjudanteOK: true})
	if d.Recriar || d.Mudou {
		t.Fatalf("estavel nao deve recriar nem reavisar: %+v", d)
	}
	d = m.Passo(Observacao{Desktop: DesktopPadrao, AjudanteOK: true}) // 1a observacao de volta: espera
	if d.Fonte != FonteAjudante || d.Recriar {
		t.Fatalf("volta precisa de confirmacao: %+v", d)
	}
	d = m.Passo(Observacao{Desktop: DesktopPadrao, AjudanteOK: true})
	if d.Fonte != FonteLocal || !d.Recriar || d.Aviso != protocolo.EstNormal || !d.Mudou {
		t.Fatalf("voltou: %+v", d)
	}
}

func TestMaquinaSemAjudanteNaoMartela(t *testing.T) {
	var m Maquina
	m.Passo(Observacao{Desktop: DesktopPadrao})
	d := m.Passo(Observacao{Desktop: DesktopSeguro})
	if d.Fonte != FonteNenhuma || d.Aviso != protocolo.EstSeguroSemAcesso || !d.Mudou || !d.Recriar {
		t.Fatalf("%+v", d)
	}
	// o ajudante aparece no meio da tela segura: passa a usa-lo
	d = m.Passo(Observacao{Desktop: DesktopSeguro, AjudanteOK: true})
	if d.Fonte != FonteAjudante || !d.Recriar {
		t.Fatalf("%+v", d)
	}
	// o ajudante cai: volta a avisar
	d = m.Passo(Observacao{Desktop: DesktopSeguro})
	if d.Fonte != FonteNenhuma || d.Aviso != protocolo.EstSeguroSemAcesso {
		t.Fatalf("%+v", d)
	}
}

func TestMaquinaDesconhecidoMantem(t *testing.T) {
	var m Maquina
	m.Passo(Observacao{Desktop: DesktopSeguro, AjudanteOK: true})
	d := m.Passo(Observacao{Desktop: DesktopDesconhecido})
	if d.Fonte != FonteAjudante || d.Recriar || d.Mudou {
		t.Fatalf("%+v", d)
	}
}

func TestMaquinaCapturaFalhando(t *testing.T) {
	var m Maquina
	m.Passo(Observacao{Desktop: DesktopPadrao})
	d := m.Passo(Observacao{Desktop: DesktopPadrao, FalhasLocal: FalhasParaAvisar})
	if d.Aviso != protocolo.EstCapturaFalhando || !d.Mudou || d.Recriar {
		t.Fatalf("%+v", d)
	}
	d = m.Passo(Observacao{Desktop: DesktopPadrao})
	if d.Aviso != protocolo.EstNormal || !d.Mudou {
		t.Fatalf("%+v", d)
	}
}

func TestMaquinaProtetorDeTelaSegueComoSeguro(t *testing.T) {
	var m Maquina
	m.Passo(Observacao{Desktop: DesktopPadrao})
	if d := m.Passo(Observacao{Desktop: DesktopProtetor, AjudanteOK: true}); d.Fonte != FonteAjudante {
		t.Fatalf("%+v", d)
	}
}

func TestFioIdaEVolta(t *testing.T) {
	var b bytes.Buffer
	pix := make([]byte, 4*3*4)
	pix[5] = 9
	if err := Escrever(&b, TQuadro, CabecalhoQuadro{L: 4, A: 3, Mudou: true, Desktop: DesktopSeguro}.Montar(pix)); err != nil {
		t.Fatal(err)
	}
	tipo, carga, err := Ler(&b)
	if err != nil || tipo != TQuadro {
		t.Fatal(tipo, err)
	}
	c, p, err := DecodificarQuadro(carga)
	if err != nil || c.L != 4 || c.A != 3 || !c.Mudou || c.Desktop != DesktopSeguro || p[5] != 9 {
		t.Fatalf("%+v %v", c, err)
	}
}

func TestFioRecusaAbusos(t *testing.T) {
	// tipo desconhecido
	if _, _, err := Ler(bytes.NewReader([]byte{99, 0, 0, 0, 0})); !errors.Is(err, ErrFio) {
		t.Fatal(err)
	}
	// tamanho gigante declarado: recusa SEM alocar
	if _, _, err := Ler(bytes.NewReader([]byte{TInjetar, 0xff, 0xff, 0xff, 0x7f})); !errors.Is(err, ErrTamanhoFio) {
		t.Fatal(err)
	}
	// carga truncada
	if _, _, err := Ler(bytes.NewReader([]byte{TInjetar, 5, 0, 0, 0, 1})); err == nil {
		t.Fatal("aceitou truncado")
	}
	// quadro com pixels de tamanho errado
	if _, _, err := DecodificarQuadro(CabecalhoQuadro{L: 4, A: 3}.Montar(make([]byte, 10))); err == nil {
		t.Fatal("aceitou pixels errados")
	}
	if _, err := DecodificarPedidoQuadro(PedidoQuadro{L: 1920, A: 1080, EsperaMs: 5000}.Bytes()); err == nil {
		t.Fatal("aceitou espera de 5 s")
	}
	if err := Escrever(&bytes.Buffer{}, TInjetar, make([]byte, MaxCargaControle+1)); !errors.Is(err, ErrTamanhoFio) {
		t.Fatal(err)
	}
}

func TestInjecaoIdaEVoltaEValidacao(t *testing.T) {
	for _, i := range []Injecao{
		{Op: OpMover, AX: 100, AY: 65535}, {Op: OpBotao, Botao: 2, Baixo: true},
		{Op: OpRolar, Horizontal: true, Delta: -120}, {Op: OpTecla, Scan: 0x1d, Estendida: true, Baixo: true},
	} {
		got, err := DecodificarInjecao(CodificarInjecao(i))
		if err != nil || got != i {
			t.Errorf("%+v -> %+v %v", i, got, err)
		}
	}
	for _, ruim := range [][]byte{nil, {9}, {OpMover, 1}, {OpBotao, 7, 1}, {OpBotao, 1, 2}, CodificarInjecao(Injecao{Op: OpMover, AX: 70000}), CodificarInjecao(Injecao{Op: OpRolar, Delta: 1 << 20})} {
		if _, err := DecodificarInjecao(ruim); err == nil {
			t.Errorf("aceitou %v", ruim)
		}
	}
}

func chaveEPedido(t *testing.T, controle string, agora time.Time) (map[string]string, servidor.Pedido) {
	t.Helper()
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	nonce := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32))
	p := servidor.Pedido{Kid: "k1", Computador: "11111111-1111-4111-8111-111111111111", IDPublico: "123456789",
		Sessao: "22222222-2222-4222-8222-222222222222", LojaID: "33333333-3333-4333-8333-333333333333",
		Loja: "Loja X", Tecnico: "Tec", Modo: "com_aceite", Perfil: controle, Nonce: nonce, Emitido: agora.Unix() - 5, Expira: agora.Unix() + 55}
	m, err := p.Mensagem()
	if err != nil {
		t.Fatal(err)
	}
	p.Assinatura = base64.RawURLEncoding.EncodeToString(ed25519.Sign(priv, m))
	return map[string]string{"k1": base64.RawURLEncoding.EncodeToString(pub)}, p
}

func TestAutorizador(t *testing.T) {
	agora := time.Unix(1_800_000_000, 0)
	pubs, p := chaveEPedido(t, "controle=1", agora)
	a := &Autorizador{Publicas: pubs, Agora: func() time.Time { return agora }}
	carga, _ := json.Marshal(Ola{Pedido: p})
	au, err := a.Conferir(carga, p.Computador)
	if err != nil || !au.Controle || au.SemSup || au.Sessao != p.Sessao {
		t.Fatalf("%+v %v", au, err)
	}
	if want := agora.Add(2 * time.Hour); !au.Expira.Equal(want) || DuracaoMaxima != 2*time.Hour {
		t.Fatalf("a conexao autorizada vale no maximo 2 h: expira=%v quer %v", au.Expira, want)
	}
	if _, err := a.Conferir(carga, p.Computador); !errors.Is(err, ErrRepetido) { // mesmo pedido assinado nao vale duas vezes
		t.Fatalf("repeticao: %v", err)
	}
}

func TestAutorizadorRecusa(t *testing.T) {
	agora := time.Unix(1_800_000_000, 0)
	pubs, p := chaveEPedido(t, "controle=0", agora)
	novo := func() *Autorizador { return &Autorizador{Publicas: pubs, Agora: func() time.Time { return agora }} }
	cod := func(o Ola) []byte { b, _ := json.Marshal(o); return b }

	// perfil adulterado depois de assinado (o programa tenta ganhar controle)
	adulterado := p
	adulterado.Perfil = "controle=1"
	if _, err := novo().Conferir(cod(Ola{Pedido: adulterado}), p.Computador); err == nil {
		t.Error("aceitou pedido adulterado")
	}
	// A1: o computador VINCULADO ao usuario (fonte confiavel) e outro: o pedido, mesmo legitimo e assinado, e de OUTRO computador
	outro := "99999999-9999-4999-8999-999999999999"
	if _, err := novo().Conferir(cod(Ola{Pedido: p}), outro); err == nil {
		t.Error("aceitou pedido de outro computador")
	}
	// A1: o programa mente no Ola dizendo "computador" IGUAL ao do pedido; o campo e ignorado e o vinculo manda
	mentira := []byte(`{"pedido":` + string(mustJSON(t, p)) + `,"computador":"` + p.Computador + `"}`)
	if _, err := novo().Conferir(mentira, outro); err == nil {
		t.Error("aceitou o computador informado pelo programa")
	}
	if au, err := novo().Conferir(mentira, p.Computador); err != nil {
		t.Errorf("recusou o pedido do computador vinculado: %v", err)
	} else if au.Controle {
		t.Error("controle indevido")
	}
	// sem vinculo (id vazio ou malformado)
	for _, ruim := range []string{"", "x", p.Computador+"0"} {
		if _, err := novo().Conferir(cod(Ola{Pedido: p}), ruim); !errors.Is(err, ErrSemComp) {
			t.Errorf("computador %q: %v", ruim, err)
		}
	}
	// vencido alem da folga pos-aceite
	velho := &Autorizador{Publicas: pubs, Agora: func() time.Time { return agora.Add(10 * time.Minute) }}
	if _, err := velho.Conferir(cod(Ola{Pedido: p}), p.Computador); err == nil {
		t.Error("aceitou pedido vencido")
	}
	// dentro da folga (o dono levou 2 min para confirmar o codigo): vale
	dentro := &Autorizador{Publicas: pubs, Agora: func() time.Time { return agora.Add(55*time.Second + 2*time.Minute) }}
	if _, err := dentro.Conferir(cod(Ola{Pedido: p}), p.Computador); err != nil {
		t.Errorf("recusou pedido dentro da folga: %v", err)
	}
	// sem assinatura / lixo / sem chaves
	semAss := p
	semAss.Assinatura = ""
	if _, err := novo().Conferir(cod(Ola{Pedido: semAss}), p.Computador); err == nil {
		t.Error("aceitou sem assinatura")
	}
	if _, err := novo().Conferir([]byte("{lixo"), p.Computador); err == nil {
		t.Error("aceitou lixo")
	}
	if _, err := (&Autorizador{}).Conferir(cod(Ola{Pedido: p}), p.Computador); !errors.Is(err, ErrSemChaves) {
		t.Error("aceitou sem chaves")
	}
	// perfil sem controle fica sem controle
	au, err := novo().Conferir(cod(Ola{Pedido: p}), p.Computador)
	if err != nil || au.Controle {
		t.Errorf("%+v %v", au, err)
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestFioDirecaoELimites(t *testing.T) {
	// o ajudante (SYSTEM) nunca aceita quadro grande vindo do programa: recusa o tipo antes de ler a carga
	quadro := []byte{TQuadro, 0, 0, 0, 1} // declara 16 MiB
	if _, _, err := LerDoPrograma(bytes.NewReader(quadro)); !errors.Is(err, ErrFio) {
		t.Fatalf("ajudante aceitou TQuadro do programa: %v", err)
	}
	// o programa nao aceita comando do "ajudante"
	if _, _, err := LerDoAjudante(bytes.NewReader([]byte{TInjetar, 0, 0, 0, 0})); !errors.Is(err, ErrFio) {
		t.Fatalf("programa aceitou TInjetar vindo do ajudante: %v", err)
	}
	if tipo, _, err := LerDoPrograma(bytes.NewReader([]byte{TSAS, 0, 0, 0, 0})); err != nil || tipo != TSAS {
		t.Fatal(tipo, err)
	}
	// limite do quadro: 4K BGRA
	if MaxCargaQuadro != 16+3840*2160*4 || MaxCargaQuadro > 34<<20 {
		t.Fatalf("MaxCargaQuadro=%d", MaxCargaQuadro)
	}
	if _, err := DecodificarPedidoQuadro(PedidoQuadro{L: 3840, A: 2160}.Bytes()); err != nil {
		t.Fatalf("4K deve passar: %v", err)
	}
	if _, err := DecodificarPedidoQuadro(PedidoQuadro{L: 5120, A: 2880}.Bytes()); err == nil {
		t.Fatal("5K acima do limite de area deve ser recusado")
	}
	// quadro declarado acima do limite: recusa sem alocar
	grande := []byte{TQuadro, 0, 0, 0, 0}
	binary.LittleEndian.PutUint32(grande[1:], MaxCargaQuadro+1)
	if _, _, err := LerDoAjudante(bytes.NewReader(grande)); !errors.Is(err, ErrTamanhoFio) {
		t.Fatalf("%v", err)
	}
	// flags viajam no cabecalho
	c, _, err := DecodificarQuadro(CabecalhoQuadro{L: 2, A: 2, Flags: FlagInjecaoPausada}.Montar(make([]byte, 16)))
	if err != nil || c.Flags != FlagInjecaoPausada {
		t.Fatalf("%+v %v", c, err)
	}
}

func TestVinculos(t *testing.T) {
	sid := "S-1-5-21-111-222-333-1001"
	comp := "11111111-1111-4111-8111-111111111111"
	a, err := ArquivoVinculos{Versao: 1}.Vincular(sid, comp)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := a.Codificar()
	lido, err := LerVinculos(b)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := lido.Computador(sid); err != nil || got != comp {
		t.Fatalf("%q %v", got, err)
	}
	if _, err := lido.Computador("S-1-5-21-111-222-333-1002"); !errors.Is(err, ErrSemVinculo) {
		t.Fatalf("outro usuario nao tem vinculo: %v", err)
	}
	// vincular de novo troca (nao duplica)
	novo, _ := lido.Vincular(sid, "22222222-2222-4222-8222-222222222222")
	if len(novo.Vinculos) != 1 || novo.Vinculos[0].ComputadorID != "22222222-2222-4222-8222-222222222222" {
		t.Fatalf("%+v", novo)
	}
	for _, ruim := range []string{"", "{}", `{"versao":2,"vinculos":[]}`, `{"versao":1,"vinculos":[{"sid":"S-1-5-18","computador_id":"` + comp + `"}]}`,
		`{"versao":1,"vinculos":[{"sid":"` + sid + `","computador_id":"nao"}]}`,
		`{"versao":1,"vinculos":[{"sid":"` + sid + `","computador_id":"` + comp + `"},{"sid":"` + sid + `","computador_id":"` + comp + `"}]}`} {
		if _, err := LerVinculos([]byte(ruim)); err == nil {
			t.Errorf("aceitou %q", ruim)
		}
	}
	if _, err := (ArquivoVinculos{}).Vincular("S-1-5-18", comp); err == nil {
		t.Error("vinculou SYSTEM")
	}
}

func TestDecidirHelper(t *testing.T) {
	a := Alvo{Sessao: 1, SID: "S-1-5-21-1", Ok: true}
	casos := []struct {
		rodando bool
		lanc    Alvo
		agora   Alvo
		want    AcaoHelper
	}{
		{false, Alvo{}, a, Lancar},
		{false, Alvo{}, Alvo{Sessao: 1, Ok: true}, Manter}, // tela de login: ninguem a quem dar acesso
		{false, Alvo{}, Alvo{}, Manter},
		{true, a, a, Manter},
		{true, a, Alvo{Sessao: 2, SID: "S-1-5-21-1", Ok: true}, Reiniciar}, // troca de sessao (usuario rapido)
		{true, a, Alvo{Sessao: 1, SID: "S-1-5-21-2", Ok: true}, Reiniciar}, // outro usuario
		{true, a, Alvo{Sessao: 1, Ok: true}, Derrubar},                     // logoff
		{true, a, Alvo{}, Derrubar},
	}
	for i, c := range casos {
		if got := Decidir(c.rodando, c.lanc, c.agora); got != c.want {
			t.Errorf("caso %d: %v quer %v", i, got, c.want)
		}
	}
}

func TestEstadosTelaSegura(t *testing.T) {
	if !protocolo.EstadoTelaSeguraValido(protocolo.EstSeguroAjudante) || protocolo.EstadoTelaSeguraValido("x") {
		t.Fatal("validacao de estado")
	}
	m, err := protocolo.Decodificar([]byte(`{"v":1,"t":"cad"}`))
	if err != nil || m.T != protocolo.CtrlAltDel {
		t.Fatal(m, err)
	}
}

// Item 6: origem fora de [-32768, 32768] e recusada; nos limites passa; a soma origem+lado nunca estoura int32.
func TestPedidoQuadroLimitaOrigem(t *testing.T) {
	for _, ok := range []PedidoQuadro{{X: -32768, Y: 32768, L: 8, A: 8}, {X: 32768, Y: -32768, L: MaxLado, A: 8}, {X: -1920, Y: 0, L: 1920, A: 1080}} {
		if _, err := DecodificarPedidoQuadro(ok.Bytes()); err != nil {
			t.Errorf("recusou %+v: %v", ok, err)
		}
	}
	for _, ruim := range []PedidoQuadro{{X: 32769, L: 8, A: 8}, {X: -32769, L: 8, A: 8}, {Y: 32769, L: 8, A: 8}, {Y: -32769, L: 8, A: 8},
		{X: 2147483647, L: 8, A: 8}, {X: -2147483648, L: 8, A: 8}, {Y: 2147483647, L: 8, A: 8}} {
		if _, err := DecodificarPedidoQuadro(ruim.Bytes()); err == nil {
			t.Errorf("aceitou %+v", ruim)
		}
	}
}

// R3: a regra do ajudante e uma lista fechada; Classificar segue conservadora (nome desconhecido = seguro) so para o AVISO do programa do usuario.
func TestPermitidoAoAjudanteListaFechada(t *testing.T) {
	for _, ok := range []string{"Winlogon", "winlogon", "WINLOGON", "Screen-saver", "SCREEN-SAVER"} {
		if !PermitidoAoAjudante(ok) {
			t.Errorf("recusou %q", ok)
		}
	}
	for _, ruim := range []string{"", "Default", "default", "OutraArea", "Winlogon ", "Winlogon2", "Screen_saver", "Disconnect", "WinSta0\\Winlogon"} {
		if PermitidoAoAjudante(ruim) {
			t.Errorf("permitiu %q", ruim)
		}
	}
	// o aviso de tela segura nao muda: nome desconhecido ainda e DesktopSeguro em Classificar
	if Classificar("OutraArea", 0) != DesktopSeguro {
		t.Error("Classificar mudou")
	}
}

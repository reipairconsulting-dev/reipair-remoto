package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/reipair/reipair-remoto/agente/permanente/conta"
	"github.com/reipair/reipair-remoto/agente/permanente/senha"
	"github.com/reipair/reipair-remoto/agente/permanente/servidor"
)

// Acesso sem supervisao no modo portatil (2.3.65.25.8): senha local, lojas autorizadas, inicio com o Windows, pedido sem_supervisao e a sessao com senha.

const senhaForte = "Chave-do-Cliente-2026!"

// cofreFalso "protege" invertendo os bytes (so para os testes; em producao e a DPAPI do usuario).
type cofreFalso struct{}

func (cofreFalso) Proteger(b []byte) ([]byte, error) {
	o := make([]byte, len(b))
	for i := range b {
		o[len(b)-1-i] = b[i] ^ 0x5a
	}
	return o, nil
}
func (c cofreFalso) Desproteger(b []byte) ([]byte, error) { return c.Proteger(b) }

type inicioFalso struct {
	mu     sync.Mutex
	ligado bool
	erro   error
}

func (i *inicioFalso) Ligado() bool { i.mu.Lock(); defer i.mu.Unlock(); return i.ligado }
func (i *inicioFalso) Ligar() error {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.erro != nil {
		return i.erro
	}
	i.ligado = true
	return nil
}
func (i *inicioFalso) Desligar() error { i.mu.Lock(); defer i.mu.Unlock(); i.ligado = false; return nil }

func novoSemSup(t *testing.T) (*SemSupervisao, *inicioFalso, *time.Time) {
	t.Helper()
	ini := &inicioFalso{}
	ss := novaSemSupervisao(t.TempDir(), cofreFalso{}, ini)
	ss.Auth.Params = senha.Parametros{MemoriaKiB: 64, Passadas: 1, Faixas: 1, TamSal: 16, TamChave: 32} // rapido nos testes
	agora := time.Unix(1_800_000_000, 0)
	ss.Auth.Agora = func() time.Time { return agora }
	ss.Agora = func() time.Time { return agora }
	return ss, ini, &agora
}

func TestCriarSenhaExigeDuasDigitacoesIguaisEForte(t *testing.T) {
	ss, _, _ := novoSemSup(t)
	if _, err := ss.Criar(compTeste, senhaForte, senhaForte+"x", false); !errors.Is(err, errSenhasDiferentes) {
		t.Fatalf("senhas diferentes: %v", err)
	}
	if _, err := ss.Criar(compTeste, "curta", "curta", false); !errors.Is(err, senha.ErrCurta) {
		t.Fatalf("senha curta: %v", err)
	}
	if ss.TemSenha() {
		t.Fatal("nao pode haver senha depois de recusas")
	}
	if _, err := ss.Criar(compTeste, senhaForte, senhaForte, false); err != nil || !ss.TemSenha() {
		t.Fatalf("senha valida: %v", err)
	}
	if err := ss.Verificar(senhaForte, ""); err != nil {
		t.Fatalf("a senha criada deve conferir: %v", err)
	}
}

func TestSenhaFicaCifradaNoDiscoENuncaEmClaro(t *testing.T) {
	ss, _, _ := novoSemSup(t)
	if _, err := ss.Criar(compTeste, senhaForte, senhaForte, false); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(ss.Pasta, "senha.dat"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), senhaForte) || strings.Contains(string(b), "argon2id") {
		t.Fatal("o arquivo da senha deve estar cifrado pelo cofre (nem o hash aparece)")
	}
}

// Senha errada 5 vezes bloqueia por 15 minutos; a senha CERTA durante o bloqueio tambem e recusada; depois do prazo volta a valer.
func TestSenhaErrada5VezesBloqueiaPor15Minutos(t *testing.T) {
	ss, _, agora := novoSemSup(t)
	if _, err := ss.Criar(compTeste, senhaForte, senhaForte, false); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 5; i++ {
		err := ss.Verificar("senha-errada-qualquer", "")
		var te *conta.ErroTentativa
		if !errors.As(err, &te) || te.Restantes != 5-i || te.Bloqueou != (i == 5) {
			t.Fatalf("tentativa %d: %v", i, err)
		}
	}
	var eb *conta.ErroBloqueado
	if err := ss.Verificar(senhaForte, ""); !errors.As(err, &eb) {
		t.Fatalf("a senha certa durante o bloqueio tem de ser recusada: %v", err)
	}
	if ss.BloqueadoAte().IsZero() {
		t.Fatal("deve informar ate quando esta bloqueado")
	}
	*agora = agora.Add(15*time.Minute + time.Second)
	if err := ss.Verificar(senhaForte, ""); err != nil {
		t.Fatalf("passados 15 minutos a senha volta a valer: %v", err)
	}
	if !ss.BloqueadoAte().IsZero() {
		t.Fatal("o bloqueio acaba")
	}
}

func TestBloqueioSobreviveAFecharEAbrirOPrograma(t *testing.T) {
	ss, _, agora := novoSemSup(t)
	if _, err := ss.Criar(compTeste, senhaForte, senhaForte, false); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		_ = ss.Verificar("errada", "")
	}
	// "reabre" o programa: novo objeto sobre a mesma pasta
	ss2 := novaSemSupervisao(ss.Pasta, cofreFalso{}, &inicioFalso{})
	ss2.Auth.Params, ss2.Auth.Agora, ss2.Agora = ss.Auth.Params, ss.Auth.Agora, ss.Agora
	var eb *conta.ErroBloqueado
	if err := ss2.Verificar(senhaForte, ""); !errors.As(err, &eb) {
		t.Fatalf("fechar e abrir nao pode zerar o bloqueio: %v", err)
	}
	_ = agora
}

func TestLojasAutorizadasFicamNoComputadorESaemComASenha(t *testing.T) {
	ss, _, _ := novoSemSup(t)
	ss.Autorizar("Loja Teste", lojaRefTeste) // sem senha: nao grava nada
	if ss.Autorizada(lojaRefTeste) {
		t.Fatal("sem senha nenhuma loja pode estar autorizada")
	}
	if _, err := ss.Criar(compTeste, senhaForte, senhaForte, false); err != nil {
		t.Fatal(err)
	}
	ss.Autorizar("Loja Teste", lojaRefTeste)
	if !ss.Autorizada(lojaRefTeste) || ss.Autorizada("aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee") || ss.Autorizada("") || ss.Autorizada("Loja Teste") {
		t.Fatal("so a loja autorizada vale")
	}
	// reabrir
	ss2 := novaSemSupervisao(ss.Pasta, cofreFalso{}, nil)
	if !ss2.Autorizada(lojaRefTeste) {
		t.Fatal("a lista fica gravada no computador")
	}
	ref, achou := ss.Tirar("Loja Teste")
	if !achou || ref != lojaRefTeste || ss.Autorizada(lojaRefTeste) {
		t.Fatalf("tirar a loja: %q %v", ref, achou)
	}
	ss.Autorizar("Loja Teste", lojaRefTeste)
	if err := ss.Remover(); err != nil || ss.TemSenha() || ss.Autorizada(lojaRefTeste) || len(ss.Lojas()) != 0 {
		t.Fatalf("remover a senha limpa tudo: %v", err)
	}
}

// O nome pode ser trocado ou repetido por outra loja: so o identificador (uuid assinado no pedido) vale, e sem identificador valido nada e gravado.
func TestAutorizacaoPorIdentificadorNaoPorNome(t *testing.T) {
	ss, _, _ := novoSemSup(t)
	if _, err := ss.Criar(compTeste, senhaForte, senhaForte, false); err != nil {
		t.Fatal(err)
	}
	ss.Autorizar("Loja Teste", "") // sem identificador: nao grava
	ss.Autorizar("Loja Teste", "nao-e-uuid")
	if len(ss.Lojas()) != 0 {
		t.Fatalf("sem identificador valido nada e gravado: %+v", ss.Lojas())
	}
	ss.Autorizar("Loja Teste", lojaRefTeste)
	// outra loja com o MESMO nome, mas outro identificador, nao herda a autorizacao
	if ss.Autorizada("dddddddd-bbbb-4ccc-8ddd-eeeeeeeeeeee") || !ss.Autorizada(strings.ToUpper(lojaRefTeste)) {
		t.Fatal("vale o identificador (sem diferenciar caixa), nunca o nome")
	}
}

func TestListaEditadaPorForaNaoAutorizaNinguem(t *testing.T) {
	ss, _, _ := novoSemSup(t)
	if _, err := ss.Criar(compTeste, senhaForte, senhaForte, false); err != nil {
		t.Fatal(err)
	}
	// arquivo escrito em claro (sem o cofre do usuario): ilegivel, entao vazio
	if err := os.WriteFile(ss.arquivoLojas(), []byte(`{"versao":1,"lojas":[{"loja":"Loja Falsa","ref":"x","quando":1}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if ss.Autorizada("Loja Falsa") || ss.Autorizada("x") {
		t.Fatal("lista editada por fora nao pode autorizar")
	}
}

// Inicio junto com o Windows: marcado ao criar a senha, o cliente pode desmarcar, e a opcao fica na janela; remover a senha desliga o que ela ligou.
func TestInicioAutomaticoLigaEDesliga(t *testing.T) {
	ss, ini, _ := novoSemSup(t)
	if _, err := ss.Criar(compTeste, senhaForte, senhaForte, true); err != nil || !ini.Ligado() || !ss.InicioLigado() {
		t.Fatalf("a caixa marcada liga o inicio: %v", err)
	}
	if err := ss.DefinirInicio(false); err != nil || ini.Ligado() {
		t.Fatalf("pela janela o cliente desliga: %v", err)
	}
	if err := ss.DefinirInicio(true); err != nil || !ini.Ligado() {
		t.Fatalf("e liga de novo: %v", err)
	}
	// ligado pela escolha explicita do cliente na janela: remover a senha NAO o desliga
	if err := ss.Remover(); err != nil || !ini.Ligado() {
		t.Fatalf("o que o cliente ligou por conta propria fica: %v", err)
	}
	_ = ss.DefinirInicio(false)

	ss2, ini2, _ := novoSemSup(t)
	if _, err := ss2.Criar(compTeste, senhaForte, senhaForte, true); err != nil || !ini2.Ligado() {
		t.Fatal(err)
	}
	if err := ss2.Remover(); err != nil || ini2.Ligado() {
		t.Fatalf("remover a senha desliga o inicio que ela ligou: %v", err)
	}
	ss3, ini3, _ := novoSemSup(t)
	if _, err := ss3.Criar(compTeste, senhaForte, senhaForte, false); err != nil || ini3.Ligado() {
		t.Fatal("caixa desmarcada: nada de inicio automatico")
	}
}

func TestInicioQueFalhaNaoImpedeASenha(t *testing.T) {
	ss, ini, _ := novoSemSup(t)
	ini.erro = errors.New("sem permissao no registro")
	aviso, err := ss.Criar(compTeste, senhaForte, senhaForte, true)
	if err != nil || !ss.TemSenha() || aviso == "" {
		t.Fatalf("a senha vale e o dono e avisado: aviso=%q err=%v", aviso, err)
	}
}

func TestLinhaDeInicioTemAspasEMinimizado(t *testing.T) {
	got := linhaInicio(`C:\Users\Fulano Silva\Downloads\ReiPairRemoto.exe`)
	if got != `"C:\Users\Fulano Silva\Downloads\ReiPairRemoto.exe" -minimizado` {
		t.Fatalf("linha de inicio: %s", got)
	}
	if strings.Count(linhaInicio(`C:\a"b\x.exe`), `"`) != 2 {
		t.Fatal("aspas dentro do caminho nao podem quebrar a linha")
	}
}

// ---- Pedido sem_supervisao no Atendedor ----

func atendedorSemSup(t *testing.T, e *edgeAnyDesk, pubs map[string]string, ss *SemSupervisao) (*Atendedor, *[]string, *[]string) {
	t.Helper()
	a, textos, sessoes := novoAtendedor(t, e, pubs, respRecusou)
	a.SemSup = ss
	a.IniciarSemSup = func(sessao, ticket string, controle bool, loja string) {
		*sessoes = append(*sessoes, sessao+"|"+loja+"|"+map[bool]string{true: "controle", false: "ver"}[controle])
	}
	return a, textos, sessoes
}

func pedidoSemSup(t *testing.T, mod func(*servidor.Pedido)) (servidor.Pedido, map[string]string) {
	return pedidoAssinado(t, func(q *servidor.Pedido) {
		q.Modo = "sem_supervisao"
		if mod != nil {
			mod(q)
		}
	})
}

func TestPedidoSemSupervisaoDeLojaNaoAutorizadaEIgnorado(t *testing.T) {
	e := novaEdgeAnyDesk(t)
	ss, _, _ := novoSemSup(t)
	if _, err := ss.Criar(compTeste, senhaForte, senhaForte, false); err != nil {
		t.Fatal(err)
	}
	ss.Autorizar("Outra Loja", "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee") // a loja do pedido (lojaRefTeste) NAO foi autorizada
	p, pubs := pedidoSemSup(t, nil)
	a, textos, sessoes := atendedorSemSup(t, e, pubs, ss)
	a.Tratar(context.Background(), p)
	if len(*textos) != 0 || len(*sessoes) != 0 || e.chamadas["aceitar_pedido"] != 0 || e.chamadas["recusar_pedido"] != 0 {
		t.Fatalf("loja nao autorizada: nada pode acontecer (janela=%d sessoes=%v chamadas=%v)", len(*textos), *sessoes, e.chamadas)
	}
}

func TestPedidoSemSupervisaoSemSenhaOuSemSemSupEIgnorado(t *testing.T) {
	e := novaEdgeAnyDesk(t)
	ss, _, _ := novoSemSup(t) // sem senha
	p, pubs := pedidoSemSup(t, nil)
	a, _, sessoes := atendedorSemSup(t, e, pubs, ss)
	a.Tratar(context.Background(), p)
	if len(*sessoes) != 0 || e.chamadas["aceitar_pedido"] != 0 {
		t.Fatalf("sem senha nao ha acesso sem supervisao: %v", e.chamadas)
	}
	a2, _, sessoes2 := atendedorSemSup(t, e, pubs, ss)
	a2.SemSup = nil
	a2.Tratar(context.Background(), p)
	if len(*sessoes2) != 0 || e.chamadas["aceitar_pedido"] != 0 {
		t.Fatal("recurso desligado: ignora")
	}
}

func TestAceiteAutomaticoSoComAssinaturaValidaDoServidor(t *testing.T) {
	ss, _, _ := novoSemSup(t)
	if _, err := ss.Criar(compTeste, senhaForte, senhaForte, false); err != nil {
		t.Fatal(err)
	}
	ss.Autorizar("Loja Teste", lojaRefTeste)

	e := novaEdgeAnyDesk(t)
	p, pubs := pedidoSemSup(t, nil)
	a, textos, sessoes := atendedorSemSup(t, e, pubs, ss)
	a.Tratar(context.Background(), p)
	if len(*textos) != 0 {
		t.Fatal("sem supervisao nao mostra a janela Aceitar")
	}
	if len(*sessoes) != 1 || (*sessoes)[0] != sessTeste+"|Loja Teste|controle" || e.chamadas["aceitar_pedido"] != 1 || e.ctxAceite != "aceite-sem-supervisao" {
		t.Fatalf("aceite automatico: sessoes=%v chamadas=%v contexto=%q", *sessoes, e.chamadas, e.ctxAceite)
	}

	// adulterados: nada de aceite automatico
	cenarios := map[string]func() (servidor.Pedido, map[string]string){
		"loja trocada": func() (servidor.Pedido, map[string]string) { x := p; x.Loja = "Loja Falsa"; return x, pubs },
		"modo trocado para sem_supervisao num pedido com_aceite assinado": func() (servidor.Pedido, map[string]string) {
			y, pb := pedidoAssinado(t, nil)
			y.Modo = "sem_supervisao"
			return y, pb
		},
		"chave desconhecida": func() (servidor.Pedido, map[string]string) { return p, map[string]string{} },
		"vencido": func() (servidor.Pedido, map[string]string) {
			return pedidoSemSup(t, func(q *servidor.Pedido) { q.Emitido -= 300; q.Expira -= 300 })
		},
		"outro computador": func() (servidor.Pedido, map[string]string) {
			return pedidoSemSup(t, func(q *servidor.Pedido) { q.Computador = "99999999-2222-4333-8444-555555555555" })
		},
	}
	for nome, f := range cenarios {
		e2 := novaEdgeAnyDesk(t)
		x, pb := f()
		a2, _, sessoes2 := atendedorSemSup(t, e2, pb, ss)
		a2.Tratar(context.Background(), x)
		if len(*sessoes2) != 0 || e2.chamadas["aceitar_pedido"] != 0 {
			t.Errorf("%s: nao podia aceitar sozinho", nome)
		}
	}
}

func TestPedidoSemSupervisaoRepetidoNaoAceitaDuasVezes(t *testing.T) {
	ss, _, _ := novoSemSup(t)
	if _, err := ss.Criar(compTeste, senhaForte, senhaForte, false); err != nil {
		t.Fatal(err)
	}
	ss.Autorizar("Loja Teste", lojaRefTeste)
	e := novaEdgeAnyDesk(t)
	p, pubs := pedidoSemSup(t, nil)
	a, _, sessoes := atendedorSemSup(t, e, pubs, ss)
	a.Tratar(context.Background(), p)
	a.Tratar(context.Background(), p) // replay do mesmo pedido assinado
	if len(*sessoes) != 1 || e.chamadas["aceitar_pedido"] != 1 {
		t.Fatalf("o replay devia ser descartado: %v %v", *sessoes, e.chamadas)
	}
}

func TestSemControleNoPedidoOuNoPerfilNaoLiberaMouse(t *testing.T) {
	ss, _, _ := novoSemSup(t)
	if _, err := ss.Criar(compTeste, senhaForte, senhaForte, false); err != nil {
		t.Fatal(err)
	}
	ss.Autorizar("Loja Teste", lojaRefTeste)
	e := novaEdgeAnyDesk(t)
	p, pubs := pedidoSemSup(t, func(q *servidor.Pedido) { q.Perfil = "controle=0" })
	a, _, sessoes := atendedorSemSup(t, e, pubs, ss)
	a.Tratar(context.Background(), p)
	if len(*sessoes) != 1 || !strings.HasSuffix((*sessoes)[0], "|ver") {
		t.Fatalf("pedido sem controle: so ver a tela: %v", *sessoes)
	}
}

// Aceite normal com a caixa "Permitir que esta loja acesse sem supervisao": so se ha senha, assinado em contexto proprio, e a loja entra na lista.
func TestAceiteComPermissaoAutorizaALojaDepoisDoServidorConfirmar(t *testing.T) {
	ss, _, _ := novoSemSup(t)
	if _, err := ss.Criar(compTeste, senhaForte, senhaForte, false); err != nil {
		t.Fatal(err)
	}
	e := novaEdgeAnyDesk(t)
	p, pubs := pedidoAssinado(t, nil)
	a, _, sessoes := novoAtendedor(t, e, pubs, respAceitou)
	a.SemSup = ss
	var perguntas atomic.Int32
	a.PerguntarPermitir = func(loja string) bool { perguntas.Add(1); return true }
	a.Tratar(context.Background(), p)
	if perguntas.Load() != 1 || e.ctxAceite != "aceite-permitindo" || e.ultimoCorpo["permitir_sem_supervisao"] != true || len(*sessoes) != 1 {
		t.Fatalf("aceite permitindo: perguntas=%d contexto=%q corpo=%v", perguntas.Load(), e.ctxAceite, e.ultimoCorpo)
	}
	if !ss.Autorizada(lojaRefTeste) {
		t.Fatal("a loja devia entrar na lista local depois do aceite confirmado pelo servidor")
	}
	if l := ss.Lojas(); len(l) != 1 || l[0].Ref != lojaRefTeste {
		t.Fatalf("a lista guarda o identificador devolvido pelo servidor: %+v", l)
	}
	// loja ja autorizada: nao pergunta de novo
	perguntas.Store(0)
	a.registrarNonce("zera", 0)
	p2, pubs2 := pedidoAssinado(t, func(q *servidor.Pedido) { q.Nonce = "AQIDBAUGBwgJCgsMDQ4PEBESExQVFhcYGRobHB0eHyA" })
	a.Publicas = pubs2
	a.Tratar(context.Background(), p2)
	if perguntas.Load() != 0 {
		t.Fatal("loja ja autorizada nao pergunta de novo")
	}
}

func TestAceiteNegadoNaoAutorizaMesmoComSenhaECaixaMarcada(t *testing.T) {
	ss, _, _ := novoSemSup(t)
	if _, err := ss.Criar(compTeste, senhaForte, senhaForte, false); err != nil {
		t.Fatal(err)
	}
	e := novaEdgeAnyDesk(t)
	p, pubs := pedidoAssinado(t, nil)
	a, _, _ := novoAtendedor(t, e, pubs, respRecusou)
	a.SemSup = ss
	a.PerguntarPermitir = func(string) bool { t.Fatal("recusou o Aceitar: nem pergunta"); return true }
	a.Tratar(context.Background(), p)
	if ss.Autorizada(lojaRefTeste) {
		t.Fatal("recusar nao autoriza")
	}
	// sem senha, nem pergunta
	ss2, _, _ := novoSemSup(t)
	e2 := novaEdgeAnyDesk(t)
	p2, pubs2 := pedidoAssinado(t, nil)
	a2, _, _ := novoAtendedor(t, e2, pubs2, respAceitou)
	a2.SemSup = ss2
	a2.PerguntarPermitir = func(string) bool { t.Fatal("sem senha nao pergunta"); return true }
	a2.Tratar(context.Background(), p2)
}

// ---- Computador: acoes assinadas ----

func TestAcoesAssinadasDaSenhaAteOServidor(t *testing.T) {
	e := novaEdgeAnyDesk(t)
	c := novoComputador(t, e, t.TempDir())
	if err := c.Registrar(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := c.ConfigurarSenha(ctx, true); err != nil || e.chamadas["config_senha"] != 1 {
		t.Fatalf("config senha definida: %v", err)
	}
	if err := c.ConfigurarSenha(ctx, false); err != nil {
		t.Fatalf("config senha removida: %v", err)
	}
	if err := c.RetirarLoja(ctx, lojaRefTeste); err != nil {
		t.Fatalf("retirar loja: %v", err)
	}
	if err := c.RetirarLoja(ctx, "nao-e-uuid"); err == nil {
		t.Fatal("identificador invalido nao vai ao servidor")
	}
	if err := c.SenhaResultado(ctx, sessTeste, false); err != nil {
		t.Fatalf("senha errada: %v", err)
	}
	if err := c.SenhaResultado(ctx, sessTeste, true); err != nil {
		t.Fatalf("senha certa: %v", err)
	}
	if e.chamadas["retirar_loja"] != 1 || e.chamadas["senha_resultado"] != 2 {
		t.Fatalf("chamadas: %v", e.chamadas)
	}
	// o corpo nunca carrega senha
	for k := range e.ultimoCorpo {
		if strings.Contains(strings.ToLower(k), "senha") && k != "sessao_id" && k != "acao" {
			t.Fatalf("campo suspeito no corpo: %s", k)
		}
	}
}

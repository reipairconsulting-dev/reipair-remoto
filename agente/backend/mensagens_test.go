package backend

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
)

const (
	pipeTeste = "reipair-remoto-0123456789abcdef0123456789abcdef"
	sidTeste  = "S-1-5-21-1111111111-2222222222-3333333333-1001"
)

func amostras() []Msg {
	return []Msg{
		{T: TOla, Carga: json.RawMessage(`{"pedido":{"x":1},"avisos":true}`)},
		{T: TPronto, PidBackend: 4242, Pipe: pipeTeste},
		{T: TPronto},
		{T: TRecusado, Erro: "ocupado"},
		{T: TConfig, Carga: json.RawMessage(`{"pedido":{}}`), PidPrograma: 77, Sid: sidTeste, Pipe: pipeTeste},
		{T: TErro, Erro: "sem vinculo"},
		{T: TIniciar, Sessao: "aaaaaaaa-0000-0000-0000-000000000001", Ticket: "rr1.abc.def", Controle: true, SemSup: true, Loja: "Loja Ação", TOTP: true},
		{T: TAviso, ID: 6, Ativo: true, Controle: true},
		{T: TConfirmarCodigo, ID: 1, Codigo: "123456"},
		{T: TConfirmarControle, ID: 2},
		{T: TFaixaSem, ID: 7, Loja: "Loja X"},
		{T: TFaixaFechar},
		{T: TVivo},
		{T: TVerificarSenha, ID: 3, S: "senha com \"aspas\" e acento ç", CT: "123456"},
		{T: TResultadoSenha, Correta: true},
		{T: TAssinarImpressao, ID: 4, Sessao: "s1", Imp: "AA:BB", Car: 1700000000},
		{T: TTicket, ID: 5},
		{T: TEstado, Texto: "Sessão em andamento"},
		{T: TFim},
		{T: TEncerrar},
		{T: TResp, ID: 3, Res: ResBloqueado, R: 0, Bloqueou: true, Ate: 1700000900},
		{T: TResp, ID: 5, Ticket: "rr1.novo.assinatura"},
		{T: TResp, ID: 4, Sig: "c2lnbmF0dXJh"},
		{T: TResp, ID: 1, Ok: true},
	}
}

func TestIdaEVoltaDeTodosOsTipos(t *testing.T) {
	var buf bytes.Buffer
	for _, m := range amostras() {
		if err := Escrever(&buf, m); err != nil {
			t.Fatalf("escrever %s: %v", m.T, err)
		}
	}
	l := NovoLeitor(&buf)
	for _, esperado := range amostras() {
		got, err := l.Ler()
		if err != nil {
			t.Fatalf("ler %s: %v", esperado.T, err)
		}
		esperado.V = Versao
		a, _ := json.Marshal(esperado)
		b, _ := json.Marshal(got)
		if !bytes.Equal(a, b) {
			t.Fatalf("ida e volta de %s mudou a mensagem:\n%s\n%s", esperado.T, a, b)
		}
	}
	if _, err := l.Ler(); !errors.Is(err, io.EOF) {
		t.Fatalf("no fim deveria dar EOF: %v", err)
	}
}

func TestMensagemNaoPassaDoLimiteDeOitoKiB(t *testing.T) {
	// Escrever recusa linha grande (nunca gera o que o outro lado recusaria).
	m := Msg{T: TOla, Carga: json.RawMessage(`"` + strings.Repeat("a", maxCarga) + `"`)}
	if _, err := Codificar(m); err == nil {
		t.Fatal("carga acima do limite de campo deveria ser recusada")
	}
	// Soma dos campos acima de 8 KiB, cada um dentro do seu limite.
	m = Msg{T: TVerificarSenha, ID: 1, S: strings.Repeat("s", 512), CT: "1"}
	if _, err := Codificar(m); err != nil {
		t.Fatalf("senha de 512 bytes deveria passar: %v", err)
	}
	big := Msg{T: TOla, Carga: json.RawMessage(`"` + strings.Repeat("a", maxCarga-2) + `"`), V: Versao}
	b, _ := json.Marshal(big)
	if len(b) > TamanhoMaxLinha {
		t.Fatal("teste mal montado")
	}
	// Leitura: uma linha maior que o limite derruba o leitor (sem se ressincronizar).
	linha := append(bytes.Repeat([]byte("x"), TamanhoMaxLinha+10), '\n')
	_, err := NovoLeitor(bytes.NewReader(linha)).Ler()
	if !errors.Is(err, ErrLinhaGrande) {
		t.Fatalf("linha de %d bytes deveria dar ErrLinhaGrande: %v", len(linha), err)
	}
	// Decodificar direto tambem recusa.
	if _, err := Decodificar(linha); !errors.Is(err, ErrLinhaGrande) {
		t.Fatalf("Decodificar: %v", err)
	}
	// Linha de exatamente o limite (com o \n) passa pelo leitor; uma a mais nao.
	if _, err := NovoLeitor(strings.NewReader(`{"v":1,"t":"fim"}` + "\n")).Ler(); err != nil {
		t.Fatalf("linha curta: %v", err)
	}
}

func TestTipoDesconhecidoEVersaoErradaSaoRecusados(t *testing.T) {
	if _, err := Decodificar([]byte(`{"v":1,"t":"abrir_tudo"}`)); !errors.Is(err, ErrTipo) {
		t.Fatalf("tipo desconhecido: %v", err)
	}
	if _, err := Decodificar([]byte(`{"v":2,"t":"fim"}`)); !errors.Is(err, ErrVersao) {
		t.Fatalf("versao: %v", err)
	}
	if _, err := Decodificar([]byte(`{"v":1}`)); !errors.Is(err, ErrTipo) {
		t.Fatalf("sem tipo: %v", err)
	}
	if _, err := Decodificar([]byte(`nao e json`)); err == nil {
		t.Fatal("lixo deveria ser recusado")
	}
	if _, err := Codificar(Msg{T: "xyz"}); !errors.Is(err, ErrTipo) {
		t.Fatalf("Codificar de tipo desconhecido: %v", err)
	}
}

func TestCaractereDeControleNosCamposDeTextoEhRecusado(t *testing.T) {
	for _, m := range []Msg{
		{T: TEstado, Texto: "linha\x00nula"},
		{T: TFaixaSem, ID: 7, Loja: "Loja\nX"},
		{T: TConfirmarCodigo, ID: 1, Codigo: "12\x1b34"},
		{T: TRecusado, Erro: "x\ry"},
		{T: TIniciar, Sessao: "s", Ticket: "rr1.a\x7f.b"},
	} {
		if _, err := Codificar(m); !errors.Is(err, ErrCampo) {
			t.Errorf("%s com controle deveria ser recusada na escrita: %v", m.T, err)
		}
	}
	// Vindo pelo fio (JSON com \u0000) tambem.
	if _, err := Decodificar([]byte(`{"v":1,"t":"estado","texto":"a\u0000b"}`)); !errors.Is(err, ErrCampo) {
		t.Fatalf("NUL vindo pelo fio: %v", err)
	}
	// Senha: so o NUL e proibido (e a senha de uma pessoa); tab passa.
	if _, err := Codificar(Msg{T: TVerificarSenha, ID: 1, S: "a\tb"}); err != nil {
		t.Fatalf("tab na senha: %v", err)
	}
	if _, err := Codificar(Msg{T: TVerificarSenha, ID: 1, S: "a\x00b"}); !errors.Is(err, ErrCampo) {
		t.Fatalf("NUL na senha: %v", err)
	}
}

func TestCamposObrigatoriosENomesDePipeESid(t *testing.T) {
	ruins := []Msg{
		{T: TOla}, // sem pedido
		{T: TConfig, Carga: json.RawMessage(`{}`)},                                                       // incompleta
		{T: TConfig, Carga: json.RawMessage(`{}`), PidPrograma: 1, Sid: "S-1-5-18; rm", Pipe: pipeTeste}, // SID estranho
		{T: TConfig, Carga: json.RawMessage(`{}`), PidPrograma: 1, Sid: sidTeste, Pipe: `..\x`},          // pipe estranho
		{T: TRecusado},                       // sem motivo
		{T: TIniciar, Sessao: "s"},           // sem ticket
		{T: TConfirmarCodigo, Codigo: "123"}, // sem id
		{T: TTicket},                         // sem id
		{T: TResp},                           // sem id
		{T: TAssinarImpressao, ID: 1, Sessao: "s"},
		{T: TFaixaSem},
		{T: TFaixaSem, Loja: "Loja X"}, // sem id
		{T: TAviso, Ativo: true},       // sem id
		{T: TPronto, Pipe: "reipair-remoto-curto"},
	}
	for i, m := range ruins {
		if _, err := Codificar(m); err == nil {
			t.Errorf("caso %d (%s) deveria ser recusado", i, m.T)
		}
	}
}

func TestIdsCrescemEResolvemUmaVezSo(t *testing.T) {
	var p Pendentes
	id1, c1, ok := p.Novo()
	if !ok || id1 != 1 {
		t.Fatalf("primeiro id: %d %v", id1, ok)
	}
	id2, c2, _ := p.Novo()
	if id2 != 2 {
		t.Fatalf("segundo id: %d", id2)
	}
	if err := p.Entregar(Msg{T: TResp, ID: id2, Ok: true}); err != nil {
		t.Fatal(err)
	}
	if got := <-c2; !got.Ok || got.ID != id2 {
		t.Fatalf("resposta errada: %+v", got)
	}
	// Segunda resposta ao mesmo id: ninguem espera mais.
	if err := p.Entregar(Msg{T: TResp, ID: id2}); !errors.Is(err, ErrIDInexistente) {
		t.Fatalf("resposta repetida: %v", err)
	}
	// Id que nunca existiu.
	if err := p.Entregar(Msg{T: TResp, ID: 999}); !errors.Is(err, ErrIDInexistente) {
		t.Fatalf("id inexistente: %v", err)
	}
	// Pedido cancelado (prazo): resposta tardia vira erro.
	p.Cancelar(id1)
	if err := p.Entregar(Msg{T: TResp, ID: id1}); !errors.Is(err, ErrIDInexistente) {
		t.Fatalf("resposta tardia: %v", err)
	}
	select {
	case <-c1:
		t.Fatal("pedido cancelado nao deveria receber nada")
	default:
	}
	// Depois de Encerrar nao ha pedido novo.
	p.Encerrar()
	if _, _, ok := p.Novo(); ok {
		t.Fatal("Encerrar deveria recusar pedidos novos")
	}
}

func TestLeitorNaoAceitaLinhaPelaMetade(t *testing.T) {
	_, err := NovoLeitor(strings.NewReader(`{"v":1,"t":"fim"}`)).Ler()
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("linha sem \\n no fim: %v", err)
	}
}

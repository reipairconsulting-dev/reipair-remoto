package conta

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/reipair/reipair-remoto/agente/permanente/senha"
	"github.com/reipair/reipair-remoto/agente/permanente/totp"
)

type cofreFalso struct{}

func (cofreFalso) Proteger(b []byte) ([]byte, error) {
	r := make([]byte, len(b))
	for i := range b {
		r[i] = ^b[i]
	}
	return r, nil
}
func (cofreFalso) Desproteger(b []byte) ([]byte, error) { return cofreFalso{}.Proteger(b) }

type relogio struct{ t time.Time }

func (r *relogio) agora() time.Time { return r.t }

func novo(t *testing.T) (*Autenticador, *relogio, *ArmazemArquivo) {
	t.Helper()
	rel := &relogio{t: time.Unix(1_800_000_000, 0)}
	arm := &ArmazemArquivo{Caminho: filepath.Join(t.TempDir(), "conta.json")}
	a := &Autenticador{Armazem: arm, Cofre: cofreFalso{}, Agora: rel.agora,
		Params: senha.Parametros{MemoriaKiB: 8, Passadas: 1, Faixas: 1, TamSal: 16, TamChave: 32}}
	return a, rel, arm
}

const senhaOK = "Minha-Senha-Forte-77"

func TestSemContaERecusaSenhaFraca(t *testing.T) {
	a, _, _ := novo(t)
	if err := a.Autenticar(senhaOK, ""); !errors.Is(err, ErrSemConta) {
		t.Fatalf("esperava ErrSemConta, veio %v", err)
	}
	if _, err := a.Configurar(Opcoes{DispositivoID: "d1", Senha: "fraca"}); !errors.Is(err, senha.ErrCurta) {
		t.Fatalf("senha curta deveria ser recusada: %v", err)
	}
	if _, err := a.Configurar(Opcoes{Senha: senhaOK}); err == nil {
		t.Fatal("sem id do dispositivo deveria falhar")
	}
}

func TestSenhaCertaEErradaComBloqueio(t *testing.T) {
	a, rel, _ := novo(t)
	if _, err := a.Configurar(Opcoes{DispositivoID: "d1", Senha: senhaOK}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Configurar(Opcoes{DispositivoID: "d1", Senha: senhaOK}); !errors.Is(err, ErrJaExiste) {
		t.Fatalf("segunda configuracao deveria dar ErrJaExiste: %v", err)
	}
	if err := a.Autenticar(senhaOK, ""); err != nil {
		t.Fatalf("senha certa recusada: %v", err)
	}
	// 4 erros: ainda nao bloqueia; restantes decresce.
	for i := 1; i <= 4; i++ {
		err := a.Autenticar("errada-errada-1A!", "")
		var et *ErroTentativa
		if !errors.As(err, &et) || et.Bloqueou || et.Restantes != MaxFalhas-i {
			t.Fatalf("erro %d: %v", i, err)
		}
	}
	// 5o erro bloqueia.
	var et *ErroTentativa
	if err := a.Autenticar("errada-errada-1A!", ""); !errors.As(err, &et) || !et.Bloqueou || et.Restantes != 0 {
		t.Fatalf("o 5o erro deveria bloquear: %v", err)
	}
	// Bloqueado: nem a senha certa entra, e o aviso traz a hora.
	var eb *ErroBloqueado
	if err := a.Autenticar(senhaOK, ""); !errors.As(err, &eb) {
		t.Fatalf("durante o bloqueio ate a senha certa deve ser recusada: %v", err)
	}
	if !eb.Ate.Equal(rel.t.Add(TempoBloqueio)) {
		t.Fatalf("bloqueio ate %v, esperava %v", eb.Ate, rel.t.Add(TempoBloqueio))
	}
	// Tentar durante o bloqueio nao estende o prazo.
	rel.t = rel.t.Add(10 * time.Minute)
	_ = a.Autenticar("outra-errada-1A!", "")
	rel.t = rel.t.Add(5*time.Minute + time.Second)
	if err := a.Autenticar(senhaOK, ""); err != nil {
		t.Fatalf("apos 15 min a senha certa deveria entrar: %v", err)
	}
	// E o contador zerou: um erro agora mostra 4 restantes.
	if err := a.Autenticar("errada-errada-1A!", ""); !errors.As(err, &et) || et.Restantes != 4 {
		t.Fatalf("contador deveria ter zerado: %v", err)
	}
}

func TestBloqueioSobreviveAReinicio(t *testing.T) {
	a, rel, arm := novo(t)
	_, _ = a.Configurar(Opcoes{DispositivoID: "d1", Senha: senhaOK})
	for i := 0; i < MaxFalhas; i++ {
		_ = a.Autenticar("errada-errada-1A!", "")
	}
	// "Reinicio": outro Autenticador sobre o mesmo arquivo.
	b := &Autenticador{Armazem: arm, Cofre: cofreFalso{}, Agora: rel.agora, Params: a.Params}
	var eb *ErroBloqueado
	if err := b.Autenticar(senhaOK, ""); !errors.As(err, &eb) {
		t.Fatalf("o bloqueio tem que ficar gravado: %v", err)
	}
}

func TestTentativaGravadaAntesDeConferir(t *testing.T) {
	// Se o processo morrer durante a conferencia, a tentativa ja foi contada.
	a, _, arm := novo(t)
	_, _ = a.Configurar(Opcoes{DispositivoID: "d1", Senha: senhaOK})
	st, _ := arm.Carregar()
	st.SenhaHash = "lixo" // a conferencia vai dar erro de formato no meio
	_ = arm.Salvar(st)
	if err := a.Autenticar(senhaOK, ""); err == nil {
		t.Fatal("hash corrompido nao pode liberar")
	}
	st2, _ := arm.Carregar()
	if st2.Falhas != 1 {
		t.Fatalf("a tentativa deveria estar gravada (falhas=%d)", st2.Falhas)
	}
}

func TestSegundoFator(t *testing.T) {
	a, rel, _ := novo(t)
	txt, err := a.Configurar(Opcoes{DispositivoID: "d1", Senha: senhaOK, ExigirTOTP: true, TelaPretaPermitida: true})
	if err != nil || txt == "" {
		t.Fatalf("configurar com TOTP: %v", err)
	}
	seg, err := totp.DecodificarSegredo(txt)
	if err != nil {
		t.Fatal(err)
	}
	// Antes de confirmar, o segundo fator ainda nao vale: so a senha entra.
	if info, _ := a.Info(); info.TOTPAtivo {
		t.Fatal("TOTP nao deveria estar ativo antes da confirmacao")
	}
	if err := a.ConfirmarTOTP("000000"); !errors.Is(err, ErrCodigoTOTP) {
		t.Fatalf("codigo errado na confirmacao: %v", err)
	}
	if err := a.ConfirmarTOTP(totp.Codigo(seg, rel.t)); err != nil {
		t.Fatalf("confirmar: %v", err)
	}
	if info, _ := a.Info(); !info.TOTPAtivo || !info.TelaPretaPermitida {
		t.Fatalf("info: %+v", info)
	}
	// O mesmo codigo da confirmacao nao pode ser reusado no login.
	var et *ErroTentativa
	if err := a.Autenticar(senhaOK, totp.Codigo(seg, rel.t)); !errors.As(err, &et) {
		t.Fatalf("codigo ja usado deveria falhar: %v", err)
	}
	// Senha certa sem codigo: recusa, e conta como tentativa.
	if err := a.Autenticar(senhaOK, ""); !errors.As(err, &et) {
		t.Fatalf("sem codigo deveria falhar: %v", err)
	}
	// Codigo certo, senha errada: recusa com o mesmo erro generico.
	rel.t = rel.t.Add(2 * totp.Passo)
	err1 := a.Autenticar("errada-errada-1A!", totp.Codigo(seg, rel.t))
	err2 := a.Autenticar(senhaOK, "000000")
	if err1 == nil || err2 == nil || err1.Error() != err2.Error() {
		t.Fatalf("os dois erros deveriam ser identicos: %v / %v", err1, err2)
	}
	// Tudo certo.
	if err := a.Autenticar(senhaOK, totp.Codigo(seg, rel.t)); err != nil {
		t.Fatalf("senha e codigo certos recusados: %v", err)
	}
	// Reuso do mesmo codigo no mesmo passo: recusado.
	if err := a.Autenticar(senhaOK, totp.Codigo(seg, rel.t)); err == nil {
		t.Fatal("replay do codigo TOTP aceito")
	}
}

func TestConfirmarTOTPSemSegundoFator(t *testing.T) {
	a, _, _ := novo(t)
	_, _ = a.Configurar(Opcoes{DispositivoID: "d1", Senha: senhaOK})
	if err := a.ConfirmarTOTP("123456"); !errors.Is(err, ErrSemTOTP) {
		t.Fatalf("esperava ErrSemTOTP: %v", err)
	}
}

func TestRevogarELimpar(t *testing.T) {
	a, _, arm := novo(t)
	_, _ = a.Configurar(Opcoes{DispositivoID: "d1", Senha: senhaOK})
	if err := a.Revogar(); err != nil {
		t.Fatal(err)
	}
	if _, err := arm.Carregar(); !errors.Is(err, ErrSemConta) {
		t.Fatalf("estado deveria ter sumido: %v", err)
	}
	if err := a.Revogar(); err != nil {
		t.Fatalf("revogar de novo deve ser silencioso: %v", err)
	}
}

func TestArquivoNaoGuardaSenhaEmClaro(t *testing.T) {
	a, _, arm := novo(t)
	_, _ = a.Configurar(Opcoes{DispositivoID: "d1", Senha: senhaOK, ExigirTOTP: true})
	st, _ := arm.Carregar()
	bruto := string(st.TOTPSegredoProtegido) + st.SenhaHash
	if strings.Contains(bruto, senhaOK) {
		t.Fatal("a senha apareceu no estado")
	}
	if !strings.HasPrefix(st.SenhaHash, "$argon2id$") {
		t.Fatal("o hash deveria ser Argon2id")
	}
}

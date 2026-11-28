package instalacao

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/reipair/reipair-remoto/agente/permanente/api"
	"github.com/reipair/reipair-remoto/agente/permanente/conta"
	"github.com/reipair/reipair-remoto/agente/permanente/dispositivo"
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

// terminalFalso responde na ordem dada e guarda tudo o que foi mostrado.
type terminalFalso struct {
	linhas []string
	senhas []string
	saida  strings.Builder
	// quando definido, devolve o codigo TOTP correto para a linha pedida
	totpDe func() string
}

func (t *terminalFalso) Escrever(s string) { t.saida.WriteString(s) }
func (t *terminalFalso) LerLinha(p string) (string, error) {
	if strings.Contains(p, "código de 6 dígitos") && t.totpDe != nil {
		return t.totpDe(), nil
	}
	if len(t.linhas) == 0 {
		return "", errors.New("sem mais respostas")
	}
	r := t.linhas[0]
	t.linhas = t.linhas[1:]
	return r, nil
}
func (t *terminalFalso) LerSenha(p string) (string, error) {
	if len(t.senhas) == 0 {
		return "", errors.New("sem mais senhas")
	}
	r := t.senhas[0]
	t.senhas = t.senhas[1:]
	return r, nil
}

type apiFalsa struct {
	visto     api.VinculoPedido
	erro      error
	conviteOK bool
	convite   api.ConviteInfo
}

func (a *apiFalsa) InfoConvite(_ context.Context, d, tok string) (api.ConviteInfo, error) {
	if a.erro != nil && a.erro.Error() == "convite" {
		return api.ConviteInfo{}, &api.ErroAPI{Status: 403, Codigo: "convite_invalido"}
	}
	return a.convite, nil
}

func (a *apiFalsa) IniciarVinculo(_ context.Context, p api.VinculoPedido) (api.VinculoResposta, error) {
	a.visto = p
	if a.erro != nil {
		return api.VinculoResposta{}, a.erro
	}
	return api.VinculoResposta{CodigoAprovacao: "482913", ImpressaoDigital: dispositivo.ImpressaoDoTexto(p.ChavePublica)}, nil
}

func montar(t *testing.T) (Deps, *terminalFalso, *apiFalsa, *dispositivo.Repositorio) {
	t.Helper()
	dir := t.TempDir()
	rep := &dispositivo.Repositorio{Caminho: filepath.Join(dir, "chave.bin"), Cofre: cofreFalso{}}
	a := &conta.Autenticador{Armazem: &conta.ArmazemArquivo{Caminho: filepath.Join(dir, "conta.json")}, Cofre: cofreFalso{},
		Params: senha.Parametros{MemoriaKiB: 8, Passadas: 1, Faixas: 1, TamSal: 16, TamChave: 32}}
	tf := &terminalFalso{}
	ap := &apiFalsa{convite: api.ConviteInfo{LojaNome: "Loja Real do Servidor", LojaCNPJ: "12.345.678/0001-90"}}
	return Deps{Chaves: rep, Conta: a, API: ap, T: tf}, tf, ap, rep
}

var opcoes = Opcoes{DispositivoID: "disp-1", TokenInstalador: "tok-1"}

const senhaBoa = "Senha-Do-Dono-2026!"

func TestConfigurarFluxoFeliz(t *testing.T) {
	d, tf, ap, rep := montar(t)
	tf.linhas = []string{"concordo"}
	tf.senhas = []string{senhaBoa, senhaBoa}
	o := opcoes
	o.TelaPreta = true
	res, err := Configurar(context.Background(), d, o)
	if err != nil {
		t.Fatal(err)
	}
	if res.CodigoAprovacao != "482913" || len(res.Impressao) != 64 {
		t.Fatalf("resultado: %+v", res)
	}
	saida := tf.saida.String()
	if !strings.Contains(saida, "482913") || !strings.Contains(saida, dispositivo.ImpressaoLegivel(res.Impressao)) || !strings.Contains(saida, "15 minutos") {
		t.Fatalf("a tela final nao mostrou codigo, impressao e validade:\n%s", saida)
	}
	if strings.Contains(saida, senhaBoa) {
		t.Fatal("a senha apareceu na tela")
	}
	if !ap.visto.SenhaDefinida || !ap.visto.PrivacidadePermitidaDono || ap.visto.Dispositivo != "disp-1" || ap.visto.TokenInstalador != "tok-1" {
		t.Fatalf("pedido de vinculo: %+v", ap.visto)
	}
	chave, err := rep.Carregar()
	if err != nil || chave.PublicaTexto() != ap.visto.ChavePublica {
		t.Fatalf("a chave registrada tem que ser a do disco: %v", err)
	}
	if err := d.Conta.Autenticar(senhaBoa, ""); err != nil {
		t.Fatalf("a senha criada deveria autenticar: %v", err)
	}
}

func TestSemConcordarNadaEInstalado(t *testing.T) {
	d, tf, _, rep := montar(t)
	tf.linhas = []string{"nao"}
	if _, err := Configurar(context.Background(), d, opcoes); !errors.Is(err, ErrNaoConcordou) {
		t.Fatalf("esperava ErrNaoConcordou: %v", err)
	}
	if rep.Existe() {
		t.Fatal("nao podia gerar chave sem consentimento")
	}
	if _, err := d.Conta.Info(); !errors.Is(err, conta.ErrSemConta) {
		t.Fatal("nao podia gravar conta sem consentimento")
	}
}

func TestSenhaFracaESenhasDiferentesPedemDeNovo(t *testing.T) {
	d, tf, _, _ := montar(t)
	tf.linhas = []string{"CONCORDO"}
	tf.senhas = []string{"curta", senhaBoa, "outra-senha-Diferente1!", senhaBoa, senhaBoa}
	if _, err := Configurar(context.Background(), d, opcoes); err != nil {
		t.Fatalf("deveria aceitar na terceira rodada: %v", err)
	}
	s := tf.saida.String()
	if !strings.Contains(s, "pelo menos 12") || !strings.Contains(s, "nao conferem") {
		t.Fatalf("faltaram as mensagens de orientacao:\n%s", s)
	}
}

func TestSenhasInvalidasDemais(t *testing.T) {
	d, tf, _, rep := montar(t)
	tf.linhas = []string{"CONCORDO"}
	tf.senhas = []string{"a", "b", "c", "d", "e"}
	if _, err := Configurar(context.Background(), d, opcoes); err == nil {
		t.Fatal("deveria desistir depois de varias senhas ruins")
	}
	if rep.Existe() {
		t.Fatal("nao pode ter chave se nao ha senha")
	}
}

func TestFalhaNaAPIDesfazTudo(t *testing.T) {
	d, tf, ap, rep := montar(t)
	tf.linhas = []string{"CONCORDO"}
	tf.senhas = []string{senhaBoa, senhaBoa}
	ap.erro = &api.ErroAPI{Status: 400, Codigo: "convite_invalido"}
	if _, err := Configurar(context.Background(), d, opcoes); err == nil {
		t.Fatal("deveria falhar")
	}
	if rep.Existe() {
		t.Fatal("a chave deveria ter sido removida depois da falha")
	}
	if _, err := d.Conta.Info(); !errors.Is(err, conta.ErrSemConta) {
		t.Fatal("a senha deveria ter sido apagada depois da falha")
	}
}

func TestSegundoFatorConfirmadoNoInstalador(t *testing.T) {
	d, tf, _, _ := montar(t)
	tf.linhas = []string{"CONCORDO"}
	tf.senhas = []string{senhaBoa, senhaBoa}
	tf.totpDe = func() string {
		// le o segredo mostrado na tela e calcula o codigo como o aplicativo faria
		s := tf.saida.String()
		i := strings.Index(s, "    ")
		seg := strings.Fields(s[i:])[0]
		b, err := totp.DecodificarSegredo(seg)
		if err != nil {
			t.Fatalf("segredo mostrado invalido: %v", err)
		}
		return totp.Codigo(b, time.Now())
	}
	o := opcoes
	o.DoisFatores = true
	if _, err := Configurar(context.Background(), d, o); err != nil {
		t.Fatal(err)
	}
	info, _ := d.Conta.Info()
	if !info.TOTPAtivo {
		t.Fatal("o segundo fator deveria estar ativo")
	}
	if !strings.Contains(tf.saida.String(), "otpauth://totp/") {
		t.Fatal("deveria mostrar o endereco otpauth")
	}
}

func TestJaConfiguradoERecusado(t *testing.T) {
	d, tf, _, _ := montar(t)
	tf.linhas = []string{"CONCORDO"}
	tf.senhas = []string{senhaBoa, senhaBoa}
	if _, err := Configurar(context.Background(), d, opcoes); err != nil {
		t.Fatal(err)
	}
	if _, err := Configurar(context.Background(), d, opcoes); !errors.Is(err, ErrJaConfigurado) {
		t.Fatalf("segunda configuracao: %v", err)
	}
}

func TestSemDadosDoConvite(t *testing.T) {
	d, _, _, _ := montar(t)
	if _, err := Configurar(context.Background(), d, Opcoes{}); err == nil {
		t.Fatal("sem convite deveria falhar antes de perguntar qualquer coisa")
	}
}

// B1: o nome e o CNPJ mostrados ao dono vem da resposta do servidor.
func TestConsentimentoUsaNomeECNPJDoServidor(t *testing.T) {
	d, tf, _, _ := montar(t)
	tf.linhas = []string{"CONCORDO"}
	tf.senhas = []string{senhaBoa, senhaBoa}
	if _, err := Configurar(context.Background(), d, opcoes); err != nil {
		t.Fatal(err)
	}
	s := tf.saida.String()
	if !strings.Contains(s, "Loja Real do Servidor") || !strings.Contains(s, "12.345.678/0001-90") {
		t.Fatalf("o consentimento deveria mostrar nome e CNPJ do servidor: %s", s)
	}
}

func TestTokenInvalidoNoServidorNaoPerguntaNada(t *testing.T) {
	d, tf, ap, rep := montar(t)
	ap.erro = errors.New("convite")
	if _, err := Configurar(context.Background(), d, opcoes); err == nil {
		t.Fatal("convite invalido deveria falhar")
	}
	if tf.saida.Len() != 0 || rep.Existe() {
		t.Fatal("sem convite valido nao mostra texto, nao pede senha e nao gera chave")
	}
}

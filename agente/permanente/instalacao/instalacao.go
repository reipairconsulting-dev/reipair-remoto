// Package instalacao e o passo "configurar" que o instalador executa no
// computador do cliente (2.3.65.8 e 2.3.65.23): explica em linguagem simples o
// que e o acesso permanente, gera a chave do dispositivo, pede a senha ao dono
// (duas vezes, sem eco), oferece o segundo fator e a tela preta, registra a
// chave publica na API e mostra o codigo de aprovacao e a impressao digital
// para o dono confirmar na pagina aberta pelo link do contato cadastrado.
// Nao existe parametro que pule o consentimento (trava 10 de 2.3.65.9): a
// senha SO entra pelo terminal, nunca por argumento de linha de comando.
package instalacao

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/reipair/reipair-remoto/agente/permanente/api"
	"github.com/reipair/reipair-remoto/agente/permanente/conta"
	"github.com/reipair/reipair-remoto/agente/permanente/dispositivo"
	"github.com/reipair/reipair-remoto/agente/permanente/senha"
	"github.com/reipair/reipair-remoto/agente/permanente/totp"
)

// Terminal e a conversa com o dono (console no Windows; falso nos testes).
type Terminal interface {
	Escrever(texto string)
	LerLinha(pergunta string) (string, error)
	LerSenha(pergunta string) (string, error) // sem eco
}

// Vinculador fala com a API (endereco fixo no binario, B1).
type Vinculador interface {
	// InfoConvite valida o token do instalador NO SERVIDOR e devolve nome e CNPJ da loja:
	// o texto de consentimento nunca usa nome vindo de parametro do instalador.
	InfoConvite(ctx context.Context, dispositivoID, token string) (api.ConviteInfo, error)
	IniciarVinculo(ctx context.Context, p api.VinculoPedido) (api.VinculoResposta, error)
}

// Deps reune as portas.
type Deps struct {
	Chaves *dispositivo.Repositorio
	Conta  *conta.Autenticador
	API    Vinculador
	T      Terminal
}

// Opcoes que chegam do instalador (nenhuma e segredo).
type Opcoes struct {
	DispositivoID   string // do convite (link do contato cadastrado)
	TokenInstalador string // do convite
	DoisFatores     bool
	TelaPreta       bool // o dono PERMITE (nao liga): so vale se a loja tambem permitir
	Emissor         string
}

// Resultado do que foi mostrado ao dono.
type Resultado struct {
	CodigoAprovacao string
	Impressao       string
}

// Erros.
var (
	ErrNaoConcordou  = errors.New("o dono nao concordou com o acesso permanente; nada foi instalado")
	ErrJaConfigurado = errors.New("este computador ja tem acesso permanente configurado; remova o acesso antes de configurar de novo")
)

// Texto mostrado antes de qualquer coisa: linguagem simples, sem jargao.
func textoConsentimento(c api.ConviteInfo) string {
	loja := c.LojaNome + " (CNPJ " + c.LojaCNPJ + ")"
	return strings.Join([]string{
		"",
		"ACESSO PERMANENTE (ReiPair Remoto)",
		"----------------------------------",
		"Ao continuar, " + loja + " poderá ver a tela deste computador e, se você",
		"permitir, controlar o mouse e o teclado, mesmo quando você não estiver",
		"na frente dele, SEMPRE com a sua senha (que só você vai criar agora).",
		"",
		"Você será avisado a cada acesso (aviso na tela e mensagem ao contato",
		"cadastrado) e uma faixa ficará visível durante toda a sessão.",
		"Você pode remover o acesso a qualquer momento no ícone da bandeja",
		"(Remover acesso) ou desinstalando o programa.",
		"",
		"ATENÇÃO: bancos e órgãos públicos NUNCA pedem acesso remoto ao seu computador.",
		"Continue só se foi você quem pediu este acesso.",
		"",
	}, "\n")
}

// Configurar roda o passo a passo. Se qualquer etapa falhar depois de criar
// algo, desfaz (chave e senha) para nao deixar vinculo pela metade.
func Configurar(ctx context.Context, d Deps, o Opcoes) (res Resultado, err error) {
	if o.DispositivoID == "" || o.TokenInstalador == "" {
		return res, errors.New("faltam os dados do convite (dispositivo e token do instalador)")
	}
	if _, err := d.Conta.Info(); err == nil {
		return res, ErrJaConfigurado
	}
	// B1: nome e CNPJ vem do SERVIDOR, depois de ele validar o token. Se o token
	// for invalido (ou o servidor, falso), nada e perguntado nem instalado.
	convite, err := d.API.InfoConvite(ctx, o.DispositivoID, o.TokenInstalador)
	if err != nil {
		return res, fmt.Errorf("conferir o convite no servidor: %w", err)
	}
	d.T.Escrever(textoConsentimento(convite))
	resp, err := d.T.LerLinha("Digite CONCORDO para continuar: ")
	if err != nil {
		return res, err
	}
	if !strings.EqualFold(strings.TrimSpace(resp), "CONCORDO") {
		return res, ErrNaoConcordou
	}

	senhaEscolhida, err := pedirSenha(d.T)
	if err != nil {
		return res, err
	}

	chave, criou, err := d.Chaves.CriarSeAusente()
	if err != nil {
		return res, fmt.Errorf("gerar a chave do dispositivo: %w", err)
	}
	desfazer := func() {
		_ = d.Conta.Revogar()
		if criou {
			_ = d.Chaves.Remover()
		}
	}
	defer func() {
		if err != nil {
			desfazer()
		}
	}()

	segredo, err := d.Conta.Configurar(conta.Opcoes{
		DispositivoID: o.DispositivoID, Senha: senhaEscolhida, ExigirTOTP: o.DoisFatores, TelaPretaPermitida: o.TelaPreta,
	})
	if err != nil {
		return res, err
	}
	if o.DoisFatores {
		if err := confirmarTOTP(d, o, segredo); err != nil {
			return res, err
		}
	}

	vr, err := d.API.IniciarVinculo(ctx, api.VinculoPedido{
		Dispositivo: o.DispositivoID, TokenInstalador: o.TokenInstalador, ChavePublica: chave.PublicaTexto(),
		SenhaDefinida: true, PrivacidadePermitidaDono: o.TelaPreta,
	})
	if err != nil {
		return res, fmt.Errorf("registrar o dispositivo: %w", err)
	}
	res = Resultado{CodigoAprovacao: vr.CodigoAprovacao, Impressao: chave.Impressao()}
	d.T.Escrever(textoAprovacao(res))
	return res, nil
}

func pedirSenha(t Terminal) (string, error) {
	for tentativa := 0; tentativa < 5; tentativa++ {
		s1, err := t.LerSenha("Crie a senha do acesso permanente (12 caracteres ou mais): ")
		if err != nil {
			return "", err
		}
		if err := senha.Validar(s1); err != nil {
			t.Escrever("  " + err.Error() + "\n")
			continue
		}
		s2, err := t.LerSenha("Repita a senha: ")
		if err != nil {
			return "", err
		}
		if senha.Normalizar(s1) != senha.Normalizar(s2) {
			t.Escrever("  As senhas nao conferem. Tente de novo.\n")
			continue
		}
		return s1, nil
	}
	return "", errors.New("muitas tentativas de criar a senha; nada foi instalado")
}

func confirmarTOTP(d Deps, o Opcoes, segredo string) error {
	emissor := o.Emissor
	if emissor == "" {
		emissor = "ReiPair Remoto"
	}
	d.T.Escrever("\nSEGUNDO FATOR (aplicativo autenticador)\n" +
		"No aplicativo (Google Authenticator, Microsoft Authenticator, Authy...) escolha\n" +
		"\"inserir chave de configuração\" e digite:\n\n    " + segredo + "\n\n" +
		"ou use este endereço otpauth (para quem lê QR code por outro meio):\n    " +
		totp.URI(emissor, o.DispositivoID, segredo) + "\n\n")
	for i := 0; i < 5; i++ {
		c, err := d.T.LerLinha("Digite o código de 6 dígitos que o aplicativo mostra agora: ")
		if err != nil {
			return err
		}
		if err := d.Conta.ConfirmarTOTP(c); err == nil {
			d.T.Escrever("Segundo fator confirmado.\n")
			return nil
		}
		d.T.Escrever("  Código incorreto. Confira o horário do computador e tente de novo.\n")
	}
	return errors.New("o segundo fator nao foi confirmado; nada foi instalado")
}

func textoAprovacao(r Resultado) string {
	return "\n=============================================================\n" +
		"  CÓDIGO DE APROVAÇÃO:  " + r.CodigoAprovacao + "   (vale por 15 minutos)\n\n" +
		"  IMPRESSÃO DIGITAL DA CHAVE DESTE COMPUTADOR:\n    " + dispositivo.ImpressaoLegivel(r.Impressao) + "\n\n" +
		"  Agora abra o link que a loja enviou ao seu contato cadastrado,\n" +
		"  digite este código e CONFIRA que a impressão digital na página é igual\n" +
		"  à de cima. Só depois de aprovar na página o acesso passa a valer.\n" +
		"=============================================================\n"
}

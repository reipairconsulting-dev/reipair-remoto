package dispositivo

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"time"
)

// Contextos de assinatura: cada um e um dominio separado, para que uma
// assinatura feita para um fim nunca valha para outro.
const (
	ContextoSenhaErrada = "senha-errada" // M10: antes de fn_registrar_senha_errada
	ContextoSenhaCerta  = "senha-correta"
	ContextoPresenca    = "presenca"
	ContextoSessao      = "sessao-permanente"
	ContextoRevogado    = "revogado-localmente"
	ContextoImpressao   = "dtls-impressao"
)

const prefixoMensagem = "reipair-remoto/v2/"

// JanelaCarimbo e quanto o servidor tolera de diferenca entre o carimbo
// assinado e o relogio dele. Documentado para quem escreve a Edge Function.
const JanelaCarimbo = 60 * time.Second

func semQuebra(v string) bool { return v != "" && !strings.ContainsAny(v, "\n\r") }

// Mensagem monta os bytes assinados (B6): prefixo v2, contexto, id do
// dispositivo, HOST do servidor a quem a prova se destina, carimbo de tempo
// (segundos Unix) e o desafio em base64url, separados por quebra de linha.
//
//	reipair-remoto/v2/<contexto>\n<dispositivo>\n<host em minusculas>\n<carimbo>\n<desafio base64url sem preenchimento>
//
// O host impede que uma prova feita para um servidor valha em outro; o
// carimbo, junto com o nonce, limita a vida da prova. O SERVIDOR deve:
//  1. emitir um nonce novo por tentativa: aleatorio (16 bytes ou mais), de uso
//     unico e com validade curta;
//  2. remontar esta mesma sequencia com o SEU host;
//  3. recusar carimbo fora de +-JanelaCarimbo do relogio dele;
//  4. marcar o nonce como usado ANTES de aceitar (repetir a mesma prova falha).
func Mensagem(contexto, dispositivoID, host string, carimbo int64, desafio []byte) ([]byte, error) {
	switch {
	case !semQuebra(contexto):
		return nil, errors.New("contexto invalido")
	case !semQuebra(dispositivoID):
		return nil, errors.New("id do dispositivo invalido")
	case !semQuebra(host):
		return nil, errors.New("host invalido")
	case carimbo <= 0:
		return nil, errors.New("carimbo invalido")
	case len(desafio) < 16:
		return nil, errors.New("desafio curto demais (minimo 16 bytes)")
	}
	return []byte(prefixoMensagem + contexto + "\n" + dispositivoID + "\n" + strings.ToLower(host) + "\n" +
		strconv.FormatInt(carimbo, 10) + "\n" + base64.RawURLEncoding.EncodeToString(desafio)), nil
}

// Assinar prova a posse da chave privada para o desafio dado.
func (c *Chave) Assinar(contexto, dispositivoID, host string, carimbo int64, desafio []byte) ([]byte, error) {
	m, err := Mensagem(contexto, dispositivoID, host, carimbo, desafio)
	if err != nil {
		return nil, err
	}
	return ed25519.Sign(c.priv, m), nil
}

// Verificar confere uma prova de posse (o lado do servidor; aqui para teste e como referencia).
func Verificar(pub ed25519.PublicKey, contexto, dispositivoID, host string, carimbo int64, desafio, assinatura []byte) bool {
	m, err := Mensagem(contexto, dispositivoID, host, carimbo, desafio)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return false
	}
	return ed25519.Verify(pub, m, assinatura)
}

// ---- Impressao DTLS assinada (B7) ----
//
// O navegador SO envia a senha ao agente depois de conferir que a impressao
// DTLS da conexao WebRTC (a=fingerprint do SDP do agente) foi assinada pela
// chave Ed25519 do dispositivo (a chave publica vem do banco, lida pelo
// ReiPairSyS, nao da sinalizacao). Assim, um intermediario na sinalizacao nao
// consegue se passar pelo agente para roubar a senha.

// NormalizarImpressaoDTLS aceita "sha-256 AB:CD:..." ou so os 32 bytes em hex
// (com ou sem dois-pontos, qualquer caixa) e devolve AB:CD:... em maiusculas.
func NormalizarImpressaoDTLS(fp string) (string, error) {
	fp = strings.TrimSpace(fp)
	if i := strings.IndexByte(fp, ' '); i >= 0 {
		if !strings.EqualFold(fp[:i], "sha-256") {
			return "", errors.New("so sha-256 e aceito")
		}
		fp = strings.TrimSpace(fp[i+1:])
	}
	b, err := hex.DecodeString(strings.ReplaceAll(fp, ":", ""))
	if err != nil || len(b) != 32 {
		return "", errors.New("impressao DTLS invalida")
	}
	partes := make([]string, len(b))
	for i, x := range b {
		partes[i] = strings.ToUpper(hex.EncodeToString([]byte{x}))
	}
	return strings.Join(partes, ":"), nil
}

// MensagemImpressaoDTLS e o texto assinado:
//
//	reipair-remoto/v2/dtls-impressao\n<dispositivo>\n<sessao>\n<AB:CD:...>\n<carimbo>
//
// A mesma conta deve ser feita no navegador (pagina/regras.js); o vetor de
// teste fixo em assinatura_test.go serve aos dois lados.
func MensagemImpressaoDTLS(dispositivoID, sessaoID, impressao string, carimbo int64) ([]byte, error) {
	fp, err := NormalizarImpressaoDTLS(impressao)
	if err != nil {
		return nil, err
	}
	switch {
	case !semQuebra(dispositivoID):
		return nil, errors.New("dispositivo invalido")
	case !semQuebra(sessaoID):
		return nil, errors.New("sessao invalida")
	case carimbo <= 0:
		return nil, errors.New("carimbo invalido")
	}
	return []byte(prefixoMensagem + ContextoImpressao + "\n" + dispositivoID + "\n" + sessaoID + "\n" + fp + "\n" +
		strconv.FormatInt(carimbo, 10)), nil
}

// AssinarImpressaoDTLS assina a impressao DTLS da sessao com a chave do dispositivo.
func (c *Chave) AssinarImpressaoDTLS(dispositivoID, sessaoID, impressao string, carimbo int64) ([]byte, error) {
	m, err := MensagemImpressaoDTLS(dispositivoID, sessaoID, impressao, carimbo)
	if err != nil {
		return nil, err
	}
	return ed25519.Sign(c.priv, m), nil
}

// VerificarImpressaoDTLS e o que o navegador faz antes de enviar a senha.
// O navegador tambem confere que o carimbo e recente (JanelaCarimbo).
func VerificarImpressaoDTLS(pub ed25519.PublicKey, dispositivoID, sessaoID, impressao string, carimbo int64, assinatura []byte) bool {
	m, err := MensagemImpressaoDTLS(dispositivoID, sessaoID, impressao, carimbo)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return false
	}
	return ed25519.Verify(pub, m, assinatura)
}

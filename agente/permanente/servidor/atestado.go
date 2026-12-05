package servidor

import (
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// PrefixoAtestado e o dominio da assinatura do atestado do tecnico.
const PrefixoAtestado = "reipair-remoto/v1/atestado-tecnico"

// Atestado e o que o SERVIDOR afirma, assinado: "a impressao DTLS Impressao pertence ao tecnico autorizado da Sessao". O navegador o recebe da Edge
// reipairsys-remoto-ticket e o manda pelo DataChannel; o programa so pede a senha do acesso sem supervisao depois de conferi-lo contra o DTLS real
// (2.3.65.25.7 passo 7). Sem ele, quem controla a sinalizacao poderia se colocar no meio do DTLS e capturar a senha.
type Atestado struct {
	Kid        string
	Sessao     string
	Impressao  string // AA:BB:... maiusculas, 32 pares
	Exp        int64  // segundos Unix
	Assinatura string // base64url (64 bytes)
}

var reImpressao = regexp.MustCompile(`^([0-9A-F]{2}:){31}[0-9A-F]{2}$`)

// ImpressaoValida diz se o texto e uma impressao DTLS no formato exato AA:BB:... (maiusculas, 32 pares).
func ImpressaoValida(s string) bool { return reImpressao.MatchString(s) }

// Mensagem monta os bytes assinados:
//
//	reipair-remoto/v1/atestado-tecnico\n<kid>\n<sessao>\n<impressao>\n<exp>
func (a Atestado) Mensagem() ([]byte, error) {
	if !limpo(a.Kid, 16) || !reUUID.MatchString(a.Sessao) || !reImpressao.MatchString(a.Impressao) || a.Exp <= 0 {
		return nil, errors.New("atestado malformado")
	}
	return []byte(strings.Join([]string{PrefixoAtestado, a.Kid, a.Sessao, a.Impressao, strconv.FormatInt(a.Exp, 10)}, "\n")), nil
}

// Verificar confere a assinatura (chave publica fixa do kid), que o atestado e DESTA sessao, que a impressao atestada e a do DTLS real da conexao
// (impressaoReal, vinda do SDP que o Pion conferiu no handshake) e a validade (o ticket do tecnico dura 120 s; ha folga de relogio).
func (a Atestado) Verificar(publicas map[string]string, sessao, impressaoReal string, agora time.Time) error {
	pubTxt, ok := publicas[a.Kid]
	if !ok {
		return errors.New("chave do servidor desconhecida")
	}
	pub, err := base64.RawURLEncoding.DecodeString(pubTxt)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return errors.New("chave do servidor invalida")
	}
	sig, err := base64.RawURLEncoding.DecodeString(a.Assinatura)
	if err != nil || len(sig) != ed25519.SignatureSize {
		return errors.New("assinatura invalida")
	}
	m, err := a.Mensagem()
	if err != nil {
		return err
	}
	if !ed25519.Verify(ed25519.PublicKey(pub), m, sig) {
		return errors.New("assinatura do servidor nao confere")
	}
	if a.Sessao != strings.ToLower(sessao) {
		return errors.New("atestado de outra sessao")
	}
	if !reImpressao.MatchString(impressaoReal) || a.Impressao != impressaoReal {
		return errors.New("a impressao atestada nao e a da conexao")
	}
	t := agora.Unix()
	if t >= a.Exp+int64(Tolerancia/time.Second) || a.Exp-t > 5*60 {
		return errors.New("atestado vencido")
	}
	return nil
}

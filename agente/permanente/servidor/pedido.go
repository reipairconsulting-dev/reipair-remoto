// Package servidor confere o que o SERVIDOR do ReiPair assina (2.3.65.25, D7). A chave publica fica fixa no
// binario (chaves.go); nada que venha do Worker ou da rede e mostrado ao dono sem passar por aqui.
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

// PrefixoPedido e o dominio da assinatura do pedido de conexao.
const PrefixoPedido = "reipair-remoto/v1/pedido"

// Validade maxima de um pedido (o servidor assina 60 s) e tolerancia de relogio.
const (
	ValidadeMax = 90 * time.Second
	Tolerancia  = 60 * time.Second
)

// Pedido e o pedido de conexao assinado pelo servidor.
type Pedido struct {
	Kid         string `json:"kid"`
	Computador  string `json:"computador"`
	IDPublico   string `json:"id_publico"`
	Sessao      string `json:"sessao"`
	LojaID      string `json:"loja_id"` // uuid da loja (e este valor, nao o nome, que o programa guarda e compara)
	Loja        string `json:"loja"`
	Tecnico     string `json:"tecnico"`
	Modo        string `json:"modo"`   // com_aceite | sem_supervisao
	Perfil      string `json:"perfil"` // canonico: "controle=0" ou "controle=1"
	PrimeiraVez bool   `json:"primeira_vez"`
	Nonce       string `json:"nonce"` // base64url, 32 bytes
	Emitido     int64  `json:"emitido"`
	Expira      int64  `json:"expira"`
	Assinatura  string `json:"assinatura"` // base64url (64 bytes)
}

var (
	reUUID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	reID   = regexp.MustCompile(`^[1-9][0-9]{8}$`)
	reB64  = regexp.MustCompile(`^[A-Za-z0-9_-]{22,128}$`)
)

func limpo(s string, max int) bool {
	if s == "" || len([]rune(s)) > max {
		return false
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

// Mensagem monta os bytes assinados pelo servidor:
//
//	reipair-remoto/v1/pedido\n<kid>\n<computador>\n<id_publico>\n<sessao>\n<loja>\n<tecnico>\n<modo>\n<perfil>\n<primeira_vez 0|1>\n<nonce>\n<emitido>\n<expira>
func (p Pedido) Mensagem() ([]byte, error) {
	switch {
	case !limpo(p.Kid, 16), !reUUID.MatchString(p.Computador), !reID.MatchString(p.IDPublico), !reUUID.MatchString(p.Sessao), !reUUID.MatchString(p.LojaID),
		!limpo(p.Loja, 120), !limpo(p.Tecnico, 120), p.Modo != "com_aceite" && p.Modo != "sem_supervisao",
		p.Perfil != "controle=0" && p.Perfil != "controle=1", !reB64.MatchString(p.Nonce), p.Emitido <= 0, p.Expira <= p.Emitido:
		return nil, errors.New("pedido malformado")
	}
	pv := "0"
	if p.PrimeiraVez {
		pv = "1"
	}
	return []byte(strings.Join([]string{PrefixoPedido, p.Kid, p.Computador, p.IDPublico, p.Sessao, p.LojaID, p.Loja, p.Tecnico, p.Modo, p.Perfil, pv,
		p.Nonce, strconv.FormatInt(p.Emitido, 10), strconv.FormatInt(p.Expira, 10)}, "\n")), nil
}

// Verificar confere assinatura (com a chave publica fixa do kid), validade e que o pedido e para ESTE computador.
func (p Pedido) Verificar(publicas map[string]string, meuComputador string, agora time.Time) error {
	return p.VerificarComFolga(publicas, meuComputador, agora, 0)
}

// VerificarComFolga e Verificar com uma folga APOS o vencimento. So o ajudante da tela segura a usa: ele recebe o pedido depois que o dono aceitou e confirmou o
// codigo (minutos depois de assinado); a folga cobre esse tempo. A assinatura, o computador e o limite de 90 s de validade assinada continuam valendo; o nonce
// de uso unico fica por conta de quem chama.
func (p Pedido) VerificarComFolga(publicas map[string]string, meuComputador string, agora time.Time, folga time.Duration) error {
	pubTxt, ok := publicas[p.Kid]
	if !ok {
		return errors.New("chave do servidor desconhecida")
	}
	pub, err := base64.RawURLEncoding.DecodeString(pubTxt)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return errors.New("chave do servidor invalida")
	}
	sig, err := base64.RawURLEncoding.DecodeString(p.Assinatura)
	if err != nil || len(sig) != ed25519.SignatureSize {
		return errors.New("assinatura invalida")
	}
	m, err := p.Mensagem()
	if err != nil {
		return err
	}
	if !ed25519.Verify(ed25519.PublicKey(pub), m, sig) {
		return errors.New("assinatura do servidor nao confere")
	}
	if p.Computador != meuComputador {
		return errors.New("pedido de outro computador")
	}
	t := agora.Unix()
	if t >= p.Expira+int64(folga/time.Second) || p.Emitido-t > int64(Tolerancia/time.Second) || p.Expira-p.Emitido > int64(ValidadeMax/time.Second) {
		return errors.New("pedido vencido")
	}
	return nil
}

// PerfilControle diz se o pedido (ja verificado) pede controle de mouse e teclado.
func (p Pedido) PerfilControle() bool { return p.Perfil == "controle=1" }

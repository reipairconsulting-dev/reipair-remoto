// Package dispositivo guarda a identidade do computador no acesso permanente
// (2.3.65.23): um par Ed25519 gerado na instalacao. A chave privada nunca sai
// do computador; ela e protegida por um Cofre (DPAPI no Windows) e por
// permissoes de arquivo restritas. A prova de posse e a assinatura de um
// desafio, com separacao de dominio, para as chamadas do agente (M10).
package dispositivo

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"
)

// Chave e o par Ed25519 do dispositivo.
type Chave struct {
	priv ed25519.PrivateKey
}

// Gerar cria uma chave nova com a fonte de aleatoriedade dada (crypto/rand em producao).
func Gerar(aleatorio io.Reader) (*Chave, error) {
	_, priv, err := ed25519.GenerateKey(aleatorio)
	if err != nil {
		return nil, fmt.Errorf("gerar chave: %w", err)
	}
	return &Chave{priv: priv}, nil
}

// DaSemente reconstroi a chave da semente de 32 bytes (o que o Cofre guarda).
func DaSemente(semente []byte) (*Chave, error) {
	if len(semente) != ed25519.SeedSize {
		return nil, errors.New("semente de tamanho invalido")
	}
	return &Chave{priv: ed25519.NewKeyFromSeed(semente)}, nil
}

// Semente devolve os 32 bytes secretos. So o repositorio chama isto, para proteger.
func (c *Chave) Semente() []byte { return c.priv.Seed() }

// Publica devolve a chave publica (32 bytes).
func (c *Chave) Publica() ed25519.PublicKey { return c.priv.Public().(ed25519.PublicKey) }

// PublicaTexto e a forma que vai ao banco (`remoto.dispositivos.chave_publica`,
// 32 a 128 caracteres): base64url sem preenchimento, 43 caracteres.
func (c *Chave) PublicaTexto() string { return TextoDaPublica(c.Publica()) }

// TextoDaPublica codifica uma chave publica como o banco guarda.
func TextoDaPublica(pub ed25519.PublicKey) string {
	return base64.RawURLEncoding.EncodeToString(pub)
}

// PublicaDoTexto faz o caminho de volta (o navegador e a Edge Function usam o mesmo formato).
func PublicaDoTexto(t string) (ed25519.PublicKey, error) {
	b, err := base64.RawURLEncoding.DecodeString(t)
	if err != nil || len(b) != ed25519.PublicKeySize {
		return nil, errors.New("chave publica invalida")
	}
	return ed25519.PublicKey(b), nil
}

// Impressao e a impressao digital que o dono confere: SHA-256, em hexadecimal
// minusculo, DO TEXTO da chave publica. E exatamente o que
// `remoto.fn_impressao_digital` calcula no banco, entao o instalador e a
// pagina de aprovacao mostram o mesmo valor.
func (c *Chave) Impressao() string { return ImpressaoDoTexto(c.PublicaTexto()) }

// ImpressaoDoTexto calcula a impressao digital de um texto de chave publica.
func ImpressaoDoTexto(texto string) string {
	h := sha256.Sum256([]byte(texto))
	return hex.EncodeToString(h[:])
}

// ImpressaoLegivel agrupa a impressao em blocos de 8 caracteres para leitura
// em voz alta ou comparacao a olho (a pagina mostra o valor corrido; os blocos
// sao so espacos).
func ImpressaoLegivel(imp string) string {
	var b strings.Builder
	for i := 0; i < len(imp); i += 8 {
		if i > 0 {
			b.WriteByte(' ')
		}
		fim := i + 8
		if fim > len(imp) {
			fim = len(imp)
		}
		b.WriteString(imp[i:fim])
	}
	return b.String()
}

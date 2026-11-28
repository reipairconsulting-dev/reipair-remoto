// Package totp implementa a senha de uso unico por tempo (RFC 6238, sobre o
// HOTP da RFC 4226) com a biblioteca padrao do Go: HMAC-SHA1, passo de 30 s e
// 6 digitos, que e o que os aplicativos autenticadores (Google Authenticator,
// Microsoft Authenticator, Authy, 2FAS) esperam. Sem dependencia externa.
package totp

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // SHA-1 e o algoritmo padrao do TOTP dos autenticadores; usado so como HMAC.
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// Passo e o periodo de validade de cada codigo.
const Passo = 30 * time.Second

// Digitos do codigo exibido pelo autenticador.
const Digitos = 6

// TamSegredo em bytes (160 bits, o recomendado pela RFC 4226 para SHA-1).
const TamSegredo = 20

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// NovoSegredo sorteia um segredo e devolve os bytes e o texto em base32 (o que
// o dono digita ou le no QR code).
func NovoSegredo() ([]byte, string, error) {
	s := make([]byte, TamSegredo)
	if _, err := rand.Read(s); err != nil {
		return nil, "", err
	}
	return s, b32.EncodeToString(s), nil
}

// DecodificarSegredo aceita base32 com ou sem espacos, hifens e minusculas.
func DecodificarSegredo(txt string) ([]byte, error) {
	t := strings.ToUpper(strings.NewReplacer(" ", "", "-", "", "=", "").Replace(txt))
	b, err := b32.DecodeString(t)
	if err != nil || len(b) < 10 {
		return nil, errors.New("segredo TOTP invalido")
	}
	return b, nil
}

// URI monta o otpauth:// que vira QR code (formato do Google Authenticator).
func URI(emissor, conta, segredoBase32 string) string {
	rotulo := url.PathEscape(emissor + ":" + conta)
	q := url.Values{}
	q.Set("secret", segredoBase32)
	q.Set("issuer", emissor)
	q.Set("algorithm", "SHA1")
	q.Set("digits", fmt.Sprint(Digitos))
	q.Set("period", fmt.Sprint(int(Passo.Seconds())))
	return "otpauth://totp/" + rotulo + "?" + q.Encode()
}

// PassoDe converte um instante no contador T da RFC 6238.
func PassoDe(t time.Time) int64 { return t.Unix() / int64(Passo.Seconds()) }

// hotp e a RFC 4226 com truncamento dinamico; digitos entre 6 e 8.
func hotp(segredo []byte, contador uint64, digitos int) string {
	var c [8]byte
	binary.BigEndian.PutUint64(c[:], contador)
	m := hmac.New(sha1.New, segredo)
	m.Write(c[:])
	h := m.Sum(nil)
	off := h[len(h)-1] & 0x0f
	bin := (uint32(h[off])&0x7f)<<24 | uint32(h[off+1])<<16 | uint32(h[off+2])<<8 | uint32(h[off+3])
	mod := uint32(1)
	for i := 0; i < digitos; i++ {
		mod *= 10
	}
	return fmt.Sprintf("%0*d", digitos, bin%mod)
}

// Codigo devolve o codigo do instante dado (6 digitos).
func Codigo(segredo []byte, t time.Time) string {
	return hotp(segredo, uint64(PassoDe(t)), Digitos)
}

// Verificar confere o codigo digitado aceitando `janela` passos para cada lado
// (1 = tolera 30 s de relogio desencontrado). So aceita passos MAIORES que
// `ultimoPasso`, o que impede reusar um codigo ja usado (anti-replay); quando
// valida, devolve o passo para o chamador gravar como novo ultimoPasso.
func Verificar(segredo []byte, codigo string, agora time.Time, janela int, ultimoPasso int64) (int64, bool) {
	codigo = strings.ReplaceAll(strings.TrimSpace(codigo), " ", "")
	if len(codigo) != Digitos {
		return 0, false
	}
	centro := PassoDe(agora)
	var achado int64
	ok := false
	// Percorre toda a janela sem parar no primeiro acerto, para o tempo nao
	// revelar em qual passo o codigo caiu.
	for d := -janela; d <= janela; d++ {
		p := centro + int64(d)
		if p < 0 {
			continue
		}
		esperado := hotp(segredo, uint64(p), Digitos)
		if subtle.ConstantTimeCompare([]byte(esperado), []byte(codigo)) == 1 && p > ultimoPasso {
			achado, ok = p, true
		}
	}
	return achado, ok
}

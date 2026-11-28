// Package senha trata a senha do acesso permanente, definida pelo dono no
// computador (2.3.65.8). Guardada so como hash Argon2id (RFC 9106,
// golang.org/x/crypto/argon2, BSD-3-Clause) com sal proprio; a senha em claro
// nunca e gravada nem registrada. O servidor nunca a ve.
package senha

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/crypto/argon2"
	"golang.org/x/text/unicode/norm"
)

// Parametros do Argon2id. 64 MiB, 3 passadas, 2 faixas: acima do minimo da
// OWASP (19 MiB, t=2, p=1) e ainda ~100 ms em um PC de loja. Ficam gravados no
// proprio hash, entao podem subir depois (PrecisaRehash).
type Parametros struct {
	MemoriaKiB uint32
	Passadas   uint32
	Faixas     uint8
	TamSal     int
	TamChave   uint32
}

// Padrao e o que a instalacao usa.
var Padrao = Parametros{MemoriaKiB: 64 * 1024, Passadas: 3, Faixas: 2, TamSal: 16, TamChave: 32}

// Erros de politica da senha.
var (
	ErrCurta      = errors.New("a senha precisa ter pelo menos 12 caracteres")
	ErrLonga      = errors.New("a senha pode ter no maximo 128 caracteres")
	ErrFraca      = errors.New("senha fraca: misture letras maiusculas, minusculas, numeros e simbolos, ou use uma frase longa (20 caracteres ou mais)")
	ErrComum      = errors.New("senha comum demais; escolha outra")
	ErrRepetida   = errors.New("a senha nao pode ser so repeticao ou sequencia")
	ErrFormato    = errors.New("hash de senha em formato desconhecido")
	ErrSenhaVazia = errors.New("senha vazia")
)

var comuns = map[string]bool{
	"123456789012": true, "1234567890123": true, "qwertyuiop12": true, "password1234": true,
	"senha1234567": true, "senhasenha12": true, "administrador": true, "reipair12345": true,
	"reipairremoto": true, "acessoremoto": true, "mudar123456": true,
}

// Normalizar devolve a senha em Unicode NFC (B13). Sem isso, a mesma senha
// digitada com acento composto ou decomposto (teclados e sistemas diferentes)
// geraria hashes diferentes e o dono ficaria trancado fora. Hash, Conferir e
// Validar normalizam sozinhos; quem quiser comparar texto deve usar esta funcao.
func Normalizar(s string) string { return norm.NFC.String(s) }

// Validar aplica a politica de senha forte conferida no computador.
// Regras: 12 a 128 caracteres; ou 20+ (frase), ou 3 das 4 classes
// (minuscula, maiuscula, numero, simbolo); nao pode ser repeticao nem sequencia
// nem constar da lista de senhas comuns.
func Validar(s string) error {
	s = Normalizar(s)
	n := len([]rune(s))
	switch {
	case n < 12:
		return ErrCurta
	case n > 128:
		return ErrLonga
	}
	if comuns[strings.ToLower(s)] {
		return ErrComum
	}
	if repeticaoOuSequencia(s) {
		return ErrRepetida
	}
	if n >= 20 {
		return nil
	}
	var mi, ma, nu, si bool
	for _, r := range s {
		switch {
		case unicode.IsLower(r):
			mi = true
		case unicode.IsUpper(r):
			ma = true
		case unicode.IsDigit(r):
			nu = true
		default:
			si = true
		}
	}
	classes := 0
	for _, b := range []bool{mi, ma, nu, si} {
		if b {
			classes++
		}
	}
	if classes < 3 {
		return ErrFraca
	}
	return nil
}

func repeticaoOuSequencia(s string) bool {
	r := []rune(s)
	distintos := map[rune]bool{}
	for _, c := range r {
		distintos[c] = true
	}
	if len(distintos) <= 3 {
		return true
	}
	// sequencia continua (abcdef..., 123456...) por mais de 8 passos seguidos
	seq := 1
	for i := 1; i < len(r); i++ {
		if r[i]-r[i-1] == 1 || r[i-1]-r[i] == 1 {
			seq++
			if seq > 8 {
				return true
			}
		} else {
			seq = 1
		}
	}
	return false
}

// Hash calcula o hash Argon2id no formato PHC:
// $argon2id$v=19$m=65536,t=3,p=2$<sal>$<hash> (base64 sem preenchimento).
func Hash(senha string, p Parametros) (string, error) {
	senha = Normalizar(senha)
	if senha == "" {
		return "", ErrSenhaVazia
	}
	sal := make([]byte, p.TamSal)
	if _, err := rand.Read(sal); err != nil {
		return "", err
	}
	h := argon2.IDKey([]byte(senha), sal, p.Passadas, p.MemoriaKiB, p.Faixas, p.TamChave)
	enc := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version,
		p.MemoriaKiB, p.Passadas, p.Faixas, enc.EncodeToString(sal), enc.EncodeToString(h)), nil
}

type decodificado struct {
	p    Parametros
	sal  []byte
	hash []byte
}

func decodificar(h string) (decodificado, error) {
	var d decodificado
	partes := strings.Split(h, "$")
	if len(partes) != 6 || partes[0] != "" || partes[1] != "argon2id" || partes[2] != "v=19" {
		return d, ErrFormato
	}
	for _, kv := range strings.Split(partes[3], ",") {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			return d, ErrFormato
		}
		n, err := strconv.ParseUint(v, 10, 32)
		if err != nil {
			return d, ErrFormato
		}
		switch k {
		case "m":
			d.p.MemoriaKiB = uint32(n)
		case "t":
			d.p.Passadas = uint32(n)
		case "p":
			if n == 0 || n > 255 {
				return d, ErrFormato
			}
			d.p.Faixas = uint8(n)
		default:
			return d, ErrFormato
		}
	}
	enc := base64.RawStdEncoding
	var err error
	if d.sal, err = enc.DecodeString(partes[4]); err != nil || len(d.sal) < 8 {
		return d, ErrFormato
	}
	if d.hash, err = enc.DecodeString(partes[5]); err != nil || len(d.hash) < 16 {
		return d, ErrFormato
	}
	// Teto contra um arquivo adulterado pedir memoria absurda (negacao de servico).
	if d.p.MemoriaKiB == 0 || d.p.MemoriaKiB > 1024*1024 || d.p.Passadas == 0 || d.p.Passadas > 20 {
		return d, ErrFormato
	}
	d.p.TamSal = len(d.sal)
	d.p.TamChave = uint32(len(d.hash))
	return d, nil
}

// Conferir compara a senha com o hash em tempo constante.
func Conferir(senha, hash string) (bool, error) {
	d, err := decodificar(hash)
	if err != nil {
		return false, err
	}
	h := argon2.IDKey([]byte(Normalizar(senha)), d.sal, d.p.Passadas, d.p.MemoriaKiB, d.p.Faixas, d.p.TamChave)
	return subtle.ConstantTimeCompare(h, d.hash) == 1, nil
}

// PrecisaRehash diz se o hash gravado usa parametros mais fracos que os atuais
// (depois de Conferir com sucesso, o chamador regrava com Hash).
func PrecisaRehash(hash string, atual Parametros) bool {
	d, err := decodificar(hash)
	if err != nil {
		return true
	}
	return d.p.MemoriaKiB < atual.MemoriaKiB || d.p.Passadas < atual.Passadas || d.p.Faixas < atual.Faixas
}

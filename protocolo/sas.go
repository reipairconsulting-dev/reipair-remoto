package protocolo

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// Item S2 da revisao Opus (com a correcao A1: compromisso estilo ZRTP).
//
//  1. O Worker de sinalizacao fixa a impressao (a=fingerprint sha-256) de cada conexao autenticada
//     pelo ticket e recusa troca no meio.
//  2. O AGENTE sorteia um nonce, manda na resposta so o COMPROMISSO H(nonce) e revela o nonce depois que o
//     DTLS subiu, pelo DataChannel. O tecnico confere H(nonce) contra o compromisso e so entao calcula o
//     codigo de 6 digitos = H(sid | impressao do tecnico | impressao do agente | nonce). Quem controla a
//     sinalizacao precisa fixar as impressoes ANTES de ver o nonce, entao nao consegue buscar impressoes
//     que deem o mesmo codigo nos dois lados. O tecnico le o codigo ao cliente por voz e o cliente confirma
//     na caixa do agente (A2).
//
// A pagina (pagina/regras.js) implementa a MESMA conta; Go, pagina e (a fazer) a TS do ReiPairSyS usam o
// mesmo vetor de teste (protocolo/sas_test.go).

// PrefixoTicket e o prefixo do ticket de sessao (formato v1, secao 2.3.65.19).
const PrefixoTicket = "rr1"

var (
	// ErrTicketFormato: o ticket nao tem a forma rr1.<payload>.<assinatura>.
	ErrTicketFormato = errors.New("ticket de sessao em formato invalido")
	// ErrImpressao: o SDP nao tem uma impressao DTLS sha-256 unica e valida.
	ErrImpressao = errors.New("impressao DTLS ausente, ambigua, mal formada ou de outro algoritmo")

	reLinhaImpressao = regexp.MustCompile(`^a=fingerprint:(?i:sha-256) (([0-9A-Fa-f]{2}:){31}[0-9A-Fa-f]{2})$`)
	reNonce          = regexp.MustCompile(`^[0-9a-f]{32}$`)
	reHex64          = regexp.MustCompile(`^[0-9a-f]{64}$`)
	reUUID           = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
)

// SidDoTicket le o sid (sessao) do payload do ticket SEM verificar a assinatura: quem verifica e o
// Worker. O cliente so precisa do sid para escolher a sala e entrar no calculo do codigo.
func SidDoTicket(ticket string) (string, error) {
	partes := strings.Split(ticket, ".")
	if len(partes) != 3 || partes[0] != PrefixoTicket || len(ticket) > 1024 {
		return "", ErrTicketFormato
	}
	bruto, err := base64.RawURLEncoding.DecodeString(partes[1])
	if err != nil {
		return "", ErrTicketFormato
	}
	var p struct {
		SID string `json:"sid"`
	}
	if json.Unmarshal(bruto, &p) != nil || !reUUID.MatchString(p.SID) {
		return "", ErrTicketFormato
	}
	return strings.ToLower(p.SID), nil
}

// ImpressaoDoSDP extrai "sha-256 AA:BB:..." (algoritmo em minusculas, hex em maiusculas) do SDP.
// A7: QUALQUER linha a=fingerprint fora do formato exato "a=fingerprint:sha-256 XX:...:XX" (32 pares) faz
// o parser recusar (ErrImpressao); todas as linhas validas precisam ser iguais e pelo menos uma tem de existir.
func ImpressaoDoSDP(sdp string) (string, error) {
	achada := ""
	for _, l := range strings.Split(sdp, "\n") {
		l = strings.TrimSuffix(l, "\r")
		if !strings.HasPrefix(strings.TrimLeft(l, " \t"), "a=fingerprint:") {
			continue
		}
		m := reLinhaImpressao.FindStringSubmatch(l)
		if m == nil {
			return "", ErrImpressao
		}
		v := "sha-256 " + strings.ToUpper(m[1])
		if achada != "" && achada != v {
			return "", ErrImpressao
		}
		achada = v
	}
	if achada == "" {
		return "", ErrImpressao
	}
	return achada, nil
}

// Compromisso devolve H(nonce): SHA-256 em hex minusculo de "reipair-remoto-nonce-v1|<nonce em hex>".
func Compromisso(nonceHex string) string {
	h := sha256.Sum256([]byte("reipair-remoto-nonce-v1|" + nonceHex))
	return hex.EncodeToString(h[:])
}

// NonceValido: 32 caracteres hex minusculos (16 bytes).
func NonceValido(s string) bool { return reNonce.MatchString(s) }

// CompromissoValido: 64 caracteres hex minusculos.
func CompromissoValido(s string) bool { return reHex64.MatchString(s) }

// CodigoVerificacao devolve 6 digitos derivados de
// SHA-256("reipair-remoto-sas-v2|sid|impressao do tecnico|impressao do agente|nonce em hex"), com as
// impressoes como devolvidas por ImpressaoDoSDP. Os 4 primeiros bytes em big-endian, modulo 10^6.
func CodigoVerificacao(sid, impressaoTecnico, impressaoAgente, nonceHex string) string {
	h := sha256.Sum256([]byte("reipair-remoto-sas-v2|" + strings.ToLower(sid) + "|" + impressaoTecnico + "|" + impressaoAgente + "|" + nonceHex))
	return fmt.Sprintf("%06d", binary.BigEndian.Uint32(h[:4])%1000000)
}

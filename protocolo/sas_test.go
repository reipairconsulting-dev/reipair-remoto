package protocolo

import (
	"encoding/base64"
	"strings"
	"testing"
)

// Vetor calculado de forma independente em Node (crypto.createHash). O MESMO vetor esta em
// sinal-worker/test/regras.test.mjs (pagina) e em agente/ticket_test.go. Anotacao para o ReiPairSyS:
// quando a tela do tecnico em TypeScript calcular o codigo, tem de reproduzir este vetor.
const (
	vetorSID         = "123e4567-e89b-42d3-a456-426614174000"
	vetorTec         = "sha-256 00:07:0E:15:1C:23:2A:31:38:3F:46:4D:54:5B:62:69:70:77:7E:85:8C:93:9A:A1:A8:AF:B6:BD:C4:CB:D2:D9"
	vetorAgente      = "sha-256 FF:FA:F5:F0:EB:E6:E1:DC:D7:D2:CD:C8:C3:BE:B9:B4:AF:AA:A5:A0:9B:96:91:8C:87:82:7D:78:73:6E:69:64"
	vetorNonce       = "00112233445566778899aabbccddeeff"
	vetorCompromisso = "5584e1992937e0ba46764819f1181df7ac209a6173c34f9b3169ddb5787b18d4"
	vetorCodigo      = "054085"
)

func TestCompromissoEConferencia(t *testing.T) {
	if got := Compromisso(vetorNonce); got != vetorCompromisso {
		t.Fatalf("compromisso = %s", got)
	}
	if !NonceValido(vetorNonce) || NonceValido(strings.ToUpper(vetorNonce)) || NonceValido(vetorNonce[:30]) {
		t.Fatal("NonceValido")
	}
	if !CompromissoValido(vetorCompromisso) || CompromissoValido(vetorCompromisso[:63]) || CompromissoValido("zz"+vetorCompromisso[2:]) {
		t.Fatal("CompromissoValido")
	}
}

func TestCodigoVerificacaoVetor(t *testing.T) {
	if got := CodigoVerificacao(vetorSID, vetorTec, vetorAgente, vetorNonce); got != vetorCodigo {
		t.Fatalf("codigo = %s, quer %s", got, vetorCodigo)
	}
	if CodigoVerificacao(strings.ToUpper(vetorSID), vetorTec, vetorAgente, vetorNonce) != vetorCodigo {
		t.Fatal("o sid deve valer sem diferenciar maiusculas")
	}
	// Trocar uma impressao, a ordem, o sid ou o nonce muda o codigo: e isso que denuncia o intruso.
	for nome, c := range map[string]string{
		"ordem": CodigoVerificacao(vetorSID, vetorAgente, vetorTec, vetorNonce),
		"sid":   CodigoVerificacao("00000000-0000-4000-8000-000000000000", vetorTec, vetorAgente, vetorNonce),
		"nonce": CodigoVerificacao(vetorSID, vetorTec, vetorAgente, "ffeeddccbbaa99887766554433221100"),
	} {
		if c == vetorCodigo {
			t.Errorf("%s tem de mudar o codigo", nome)
		}
	}
}

func sdpCom(linhas ...string) string {
	return "v=0\r\nm=video 9 UDP/TLS/RTP/SAVPF 96\r\n" + strings.Join(linhas, "\r\n") + "\r\n"
}

func TestImpressaoDoSDP(t *testing.T) {
	hex := strings.TrimPrefix(vetorTec, "sha-256 ")
	imp, err := ImpressaoDoSDP(sdpCom("a=fingerprint:SHA-256 "+strings.ToLower(hex), "a=fingerprint:sha-256 "+hex))
	if err != nil || imp != vetorTec {
		t.Fatalf("imp=%q err=%v", imp, err)
	}
	outra := strings.TrimPrefix(vetorAgente, "sha-256 ")
	ruins := map[string]string{
		"sem impressao":        sdpCom(),
		"algoritmo fraco":      sdpCom("a=fingerprint:sha-1 " + hex[:59]),
		"tamanho errado":       sdpCom("a=fingerprint:sha-256 AA:BB"),
		"duas diferentes":      sdpCom("a=fingerprint:sha-256 "+hex, "a=fingerprint:sha-256 "+outra),
		"espaco no fim":        sdpCom("a=fingerprint:sha-256 " + hex + " "),
		"espaco duplo":         sdpCom("a=fingerprint:sha-256  " + hex),
		"token a mais":         sdpCom("a=fingerprint:sha-256 " + hex + " extra"),
		"sem valor":            sdpCom("a=fingerprint:sha-256"),
		"recuo":                sdpCom(" a=fingerprint:sha-256 " + hex),
		"valida e uma lixo":    sdpCom("a=fingerprint:sha-256 "+hex, "a=fingerprint:sha-512 "+hex),
		"valida e outra vazia": sdpCom("a=fingerprint:sha-256 "+hex, "a=fingerprint:"),
		"hex invalido":         sdpCom("a=fingerprint:sha-256 " + strings.Replace(hex, "00", "ZZ", 1)),
	}
	for nome, s := range ruins {
		if _, err := ImpressaoDoSDP(s); err == nil {
			t.Errorf("%s deveria falhar", nome)
		}
	}
}

func TestSidDoTicket(t *testing.T) {
	p := base64.RawURLEncoding.EncodeToString([]byte(`{"v":1,"sid":"` + strings.ToUpper(vetorSID) + `"}`))
	sid, err := SidDoTicket("rr1." + p + ".assinatura")
	if err != nil || sid != vetorSID {
		t.Fatalf("sid=%q err=%v", sid, err)
	}
	for _, ruim := range []string{"", "rr2." + p + ".x", "rr1." + p, "rr1.@@@.x", "rr1." + base64.RawURLEncoding.EncodeToString([]byte(`{"sid":"nao-uuid"}`)) + ".x"} {
		if _, err := SidDoTicket(ruim); err == nil {
			t.Errorf("%q deveria falhar", ruim)
		}
	}
}

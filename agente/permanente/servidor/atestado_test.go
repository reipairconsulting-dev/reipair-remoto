package servidor

import (
	"crypto/ed25519"
	"encoding/base64"
	"testing"
	"time"
)

const impTeste = "00:01:02:03:04:05:06:07:08:09:0A:0B:0C:0D:0E:0F:10:11:12:13:14:15:16:17:18:19:1A:1B:1C:1D:1E:1F"

func atestadoTeste() Atestado {
	return Atestado{Kid: "t1", Sessao: "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee", Impressao: impTeste, Exp: 1800000090}
}

func assinarAtestado(a Atestado) (Atestado, map[string]string) {
	seed, _ := base64.RawURLEncoding.DecodeString(sementeTeste)
	priv := ed25519.NewKeyFromSeed(seed)
	m, _ := a.Mensagem()
	a.Assinatura = base64.RawURLEncoding.EncodeToString(ed25519.Sign(priv, m))
	return a, map[string]string{"t1": base64.RawURLEncoding.EncodeToString(priv.Public().(ed25519.PublicKey))}
}

// O mesmo vetor e conferido no teste TS (scripts/testar-acesso-remoto-anydesk.ts): Ed25519 e deterministico.
func TestAtestadoVetorFixo(t *testing.T) {
	a, pubs := assinarAtestado(atestadoTeste())
	m, _ := a.Mensagem()
	const esperado = "reipair-remoto/v1/atestado-tecnico\nt1\naaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee\n" + impTeste + "\n1800000090"
	if string(m) != esperado {
		t.Fatalf("mensagem mudou:\n%q", m)
	}
	const sigEsperada = "SnphJo9-o9Es8x7A4tCbU1OaRprr6mFvfMSrNJyj5s2AqrDW7cWXzyCVabYXb0oS3-xFSkrBqkuWskYaN1gEBw"
	if a.Assinatura != sigEsperada {
		t.Fatalf("assinatura mudou: %s", a.Assinatura)
	}
	if err := a.Verificar(pubs, a.Sessao, impTeste, time.Unix(1800000010, 0)); err != nil {
		t.Fatal(err)
	}
}

func TestAtestadoRecusas(t *testing.T) {
	a, pubs := assinarAtestado(atestadoTeste())
	agora := time.Unix(1800000010, 0)
	casos := map[string]func() error{
		"impressao real diferente": func() error {
			return a.Verificar(pubs, a.Sessao, "FF"+impTeste[2:], agora)
		},
		"outra sessao": func() error {
			return a.Verificar(pubs, "cccccccc-bbbb-4ccc-8ddd-eeeeeeeeeeee", impTeste, agora)
		},
		"vencido": func() error { return a.Verificar(pubs, a.Sessao, impTeste, time.Unix(1800000200, 0)) },
		"kid desconhecido": func() error {
			return a.Verificar(map[string]string{}, a.Sessao, impTeste, agora)
		},
		"assinatura adulterada": func() error {
			x := a
			x.Assinatura = "A" + a.Assinatura[1:]
			return x.Verificar(pubs, a.Sessao, impTeste, agora)
		},
		"exp adulterado": func() error {
			x := a
			x.Exp++
			return x.Verificar(pubs, a.Sessao, impTeste, agora)
		},
		"impressao atestada adulterada": func() error {
			x := a
			x.Impressao = "FF" + impTeste[2:]
			return x.Verificar(pubs, a.Sessao, x.Impressao, agora)
		},
		"validade longa demais": func() error {
			x, p := assinarAtestado(Atestado{Kid: "t1", Sessao: a.Sessao, Impressao: impTeste, Exp: 1800009999})
			return x.Verificar(p, a.Sessao, impTeste, agora)
		},
		"impressao real malformada": func() error { return a.Verificar(pubs, a.Sessao, "sha-256 "+impTeste, agora) },
	}
	for nome, f := range casos {
		if f() == nil {
			t.Errorf("deveria recusar: %s", nome)
		}
	}
}

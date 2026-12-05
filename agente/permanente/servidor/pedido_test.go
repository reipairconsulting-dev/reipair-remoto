package servidor

import (
	"crypto/ed25519"
	"encoding/base64"
	"strings"
	"testing"
	"time"
)

// Semente FIXA so de teste (nao e a do servidor). O vetor abaixo e conferido tambem em Deno/Node (remoto-servidor-assinatura) e no Worker.
const sementeTeste = "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8"

func pedidoTeste() Pedido {
	return Pedido{Kid: "t1", Computador: "11111111-2222-4333-8444-555555555555", IDPublico: "482915307",
		Sessao: "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee", LojaID: "bbbbbbbb-cccc-4ddd-8eee-ffffffffffff", Loja: "Loja Teste", Tecnico: "Fulano", Modo: "com_aceite", Perfil: "controle=1",
		PrimeiraVez: true, Nonce: "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8", Emitido: 1800000000, Expira: 1800000060}
}

func assinar(p Pedido) (Pedido, ed25519.PublicKey) {
	seed, _ := base64.RawURLEncoding.DecodeString(sementeTeste)
	priv := ed25519.NewKeyFromSeed(seed)
	m, _ := p.Mensagem()
	p.Assinatura = base64.RawURLEncoding.EncodeToString(ed25519.Sign(priv, m))
	return p, priv.Public().(ed25519.PublicKey)
}

func TestVetorFixo(t *testing.T) {
	p, pub := assinar(pedidoTeste())
	m, _ := p.Mensagem()
	const esperado = "reipair-remoto/v1/pedido\nt1\n11111111-2222-4333-8444-555555555555\n482915307\naaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee\nbbbbbbbb-cccc-4ddd-8eee-ffffffffffff\nLoja Teste\nFulano\ncom_aceite\ncontrole=1\n1\nAAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8\n1800000000\n1800000060"
	if string(m) != esperado {
		t.Fatalf("mensagem mudou:\n%q", m)
	}
	// vetor de assinatura (Ed25519 e deterministico): o mesmo valor e conferido no teste TS.
	const sigEsperada = "m_jpvcQ1qHRzPTln2AK2rSa8axbW2OR8IHQhrxwCTrwQtYlXkSPqp1OP3n3pQgcQiUw-gOmiWZdBxrNRwtYhBQ"
	if p.Assinatura != sigEsperada {
		t.Fatalf("assinatura mudou: %s", p.Assinatura)
	}
	pubs := map[string]string{"t1": base64.RawURLEncoding.EncodeToString(pub)}
	if err := p.Verificar(pubs, p.Computador, time.Unix(1800000010, 0)); err != nil {
		t.Fatal(err)
	}
}

func TestRecusas(t *testing.T) {
	p, pub := assinar(pedidoTeste())
	pubs := map[string]string{"t1": base64.RawURLEncoding.EncodeToString(pub)}
	agora := time.Unix(1800000010, 0)
	if p.Verificar(pubs, "99999999-2222-4333-8444-555555555555", agora) == nil {
		t.Fatal("outro computador")
	}
	if p.Verificar(pubs, p.Computador, time.Unix(1800000100, 0)) == nil {
		t.Fatal("vencido")
	}
	if p.Verificar(map[string]string{}, p.Computador, agora) == nil {
		t.Fatal("kid desconhecido")
	}
	x := p
	x.Loja = "Banco Falso"
	if x.Verificar(pubs, p.Computador, agora) == nil {
		t.Fatal("loja adulterada")
	}
	x = p
	x.Tecnico = "Fulano\nloja"
	if x.Verificar(pubs, p.Computador, agora) == nil {
		t.Fatal("quebra de linha")
	}
	x = p
	x.Assinatura = strings.Repeat("A", 86)
	if x.Verificar(pubs, p.Computador, agora) == nil {
		t.Fatal("assinatura falsa")
	}
}

func TestChaveFixaDoBinario(t *testing.T) {
	pub, err := base64.RawURLEncoding.DecodeString(Publicas[KidAtual])
	if err != nil || len(pub) != ed25519.PublicKeySize {
		t.Fatal("chave publica do servidor invalida no binario")
	}
}

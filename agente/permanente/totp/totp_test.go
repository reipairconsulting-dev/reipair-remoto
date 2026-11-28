package totp

import (
	"net/url"
	"strings"
	"testing"
	"time"
)

// Vetores do Apendice B da RFC 6238 (SHA-1, segredo ASCII "12345678901234567890"),
// os de 8 digitos; os 6 digitos sao os 6 ultimos (mesmo truncamento, modulo 10^6).
func TestVetoresRFC6238(t *testing.T) {
	seg := []byte("12345678901234567890")
	casos := []struct {
		unix int64
		oito string
	}{
		{59, "94287082"},
		{1111111109, "07081804"},
		{1111111111, "14050471"},
		{1234567890, "89005924"},
		{2000000000, "69279037"},
		{20000000000, "65353130"},
	}
	for _, c := range casos {
		got8 := hotp(seg, uint64(c.unix/30), 8)
		if got8 != c.oito {
			t.Errorf("T=%d 8 digitos: esperava %s, veio %s", c.unix, c.oito, got8)
		}
		if got6 := Codigo(seg, time.Unix(c.unix, 0)); got6 != c.oito[2:] {
			t.Errorf("T=%d 6 digitos: esperava %s, veio %s", c.unix, c.oito[2:], got6)
		}
	}
}

// Vetores da RFC 4226 Apendice D (HOTP, mesmo segredo).
func TestVetoresRFC4226(t *testing.T) {
	seg := []byte("12345678901234567890")
	quer := []string{"755224", "287082", "359152", "969429", "338314", "254676", "287922", "162583", "399871", "520489"}
	for i, q := range quer {
		if g := hotp(seg, uint64(i), 6); g != q {
			t.Errorf("contador %d: esperava %s, veio %s", i, q, g)
		}
	}
}

func TestVerificarJanelaEAntiReplay(t *testing.T) {
	seg := []byte("12345678901234567890")
	agora := time.Unix(1111111109, 0)
	cod := Codigo(seg, agora)

	p, ok := Verificar(seg, cod, agora, 1, 0)
	if !ok || p != PassoDe(agora) {
		t.Fatalf("codigo atual recusado (ok=%v p=%d)", ok, p)
	}
	// Reuso do mesmo codigo depois de gravar o passo: recusado.
	if _, ok := Verificar(seg, cod, agora, 1, p); ok {
		t.Fatal("o mesmo codigo nao pode valer duas vezes")
	}
	// Codigo do passo anterior, dentro da janela de 1: aceito se ainda nao usado.
	ant := Codigo(seg, agora.Add(-Passo))
	if _, ok := Verificar(seg, ant, agora, 1, 0); !ok {
		t.Fatal("codigo do passo anterior deveria valer com janela 1")
	}
	// Mas nao depois que um passo mais novo ja foi usado.
	if _, ok := Verificar(seg, ant, agora, 1, p); ok {
		t.Fatal("codigo mais antigo que o ultimo usado nao pode valer")
	}
	// Fora da janela.
	longe := Codigo(seg, agora.Add(-5*Passo))
	if _, ok := Verificar(seg, longe, agora, 1, 0); ok {
		t.Fatal("codigo de 2,5 minutos atras nao pode valer")
	}
	for _, ruim := range []string{"", "12345", "1234567", "abcdef", "000000x"} {
		if _, ok := Verificar(seg, ruim, agora, 1, 0); ok && ruim != cod {
			t.Errorf("%q nao deveria ser aceito", ruim)
		}
	}
	// Espacos digitados pelo dono ("123 456") sao tolerados.
	com := cod[:3] + " " + cod[3:]
	if _, ok := Verificar(seg, com, agora, 1, 0); !ok {
		t.Fatal("espaco no meio do codigo deveria ser tolerado")
	}
}

func TestSegredoEURI(t *testing.T) {
	bytesSeg, txt, err := NovoSegredo()
	if err != nil || len(bytesSeg) != TamSegredo {
		t.Fatalf("segredo: %v", err)
	}
	if strings.ContainsAny(txt, "= ") || len(txt) != 32 {
		t.Fatalf("base32 inesperado: %q", txt)
	}
	volta, err := DecodificarSegredo(strings.ToLower(txt[:8]) + " " + txt[8:])
	if err != nil || string(volta) != string(bytesSeg) {
		t.Fatalf("decodificar com espaco e minuscula: %v", err)
	}
	if _, err := DecodificarSegredo("!!!"); err == nil {
		t.Fatal("segredo invalido deveria falhar")
	}
	u, err := url.Parse(URI("ReiPair Remoto", "Loja X (PC 1)", txt))
	if err != nil || u.Scheme != "otpauth" || u.Host != "totp" {
		t.Fatalf("uri: %v %v", u, err)
	}
	q := u.Query()
	if q.Get("secret") != txt || q.Get("issuer") != "ReiPair Remoto" || q.Get("digits") != "6" || q.Get("period") != "30" || q.Get("algorithm") != "SHA1" {
		t.Fatalf("parametros da uri: %v", q)
	}
}

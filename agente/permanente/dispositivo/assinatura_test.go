package dispositivo

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"testing"
)

const hostTeste = "reipair-remoto-sinal.reipairconsulting.workers.dev"

func TestProvaDePosseComHostCarimboEDominio(t *testing.T) {
	c, _ := Gerar(rand.Reader)
	desafio := bytes.Repeat([]byte{7}, 32)
	const t0 = int64(1_800_000_000)
	sig, err := c.Assinar(ContextoSenhaErrada, "disp-1", hostTeste, t0, desafio)
	if err != nil {
		t.Fatal(err)
	}
	if !Verificar(c.Publica(), ContextoSenhaErrada, "disp-1", hostTeste, t0, desafio, sig) {
		t.Fatal("assinatura valida recusada")
	}
	if !Verificar(c.Publica(), ContextoSenhaErrada, "disp-1", "REIPAIR-REMOTO-SINAL.reipairconsulting.workers.dev", t0, desafio, sig) {
		t.Fatal("o host e comparado em minusculas")
	}
	casos := []struct {
		nome, ctx, id, host string
		t                   int64
		desafio             []byte
	}{
		{"outro contexto", ContextoSenhaCerta, "disp-1", hostTeste, t0, desafio},
		{"outro dispositivo", ContextoSenhaErrada, "disp-2", hostTeste, t0, desafio},
		{"outro host (B6)", ContextoSenhaErrada, "disp-1", "evil.example", t0, desafio},
		{"outro carimbo (B6)", ContextoSenhaErrada, "disp-1", hostTeste, t0 + 1, desafio},
		{"outro desafio", ContextoSenhaErrada, "disp-1", hostTeste, t0, bytes.Repeat([]byte{8}, 32)},
	}
	for _, k := range casos {
		if Verificar(c.Publica(), k.ctx, k.id, k.host, k.t, k.desafio, sig) {
			t.Errorf("%s: a assinatura nao pode valer", k.nome)
		}
	}
	outra, _ := Gerar(rand.Reader)
	if Verificar(outra.Publica(), ContextoSenhaErrada, "disp-1", hostTeste, t0, desafio, sig) {
		t.Error("chave de outro dispositivo nao pode validar")
	}
	if Verificar(ed25519.PublicKey{1, 2}, ContextoSenhaErrada, "disp-1", hostTeste, t0, desafio, sig) {
		t.Error("chave publica de tamanho errado deve falhar")
	}
	invalidos := []struct {
		nome, ctx, id, host string
		t                   int64
		d                   []byte
	}{
		{"desafio curto", ContextoSenhaErrada, "d", hostTeste, t0, []byte("curto")},
		{"contexto com quebra", "a\nb", "d", hostTeste, t0, desafio},
		{"id com quebra", ContextoSenhaErrada, "x\ny", hostTeste, t0, desafio},
		{"host vazio", ContextoSenhaErrada, "d", "", t0, desafio},
		{"host com quebra", ContextoSenhaErrada, "d", "a\nb", t0, desafio},
		{"carimbo zero", ContextoSenhaErrada, "d", hostTeste, 0, desafio},
	}
	for _, k := range invalidos {
		if _, err := c.Assinar(k.ctx, k.id, k.host, k.t, k.d); err == nil {
			t.Errorf("%s: deveria ser recusado", k.nome)
		}
	}
}

func TestFormatoDaMensagemEstavel(t *testing.T) {
	m, err := Mensagem("presenca", "disp-1", "Host.Exemplo", 1_800_000_000, bytes.Repeat([]byte{0xAB}, 16))
	if err != nil {
		t.Fatal(err)
	}
	quer := "reipair-remoto/v2/presenca\ndisp-1\nhost.exemplo\n1800000000\nq6urq6urq6urq6urq6urqw"
	if string(m) != quer {
		t.Fatalf("formato mudou (o servidor remonta igual):\n got %q\nwant %q", m, quer)
	}
}

func TestNormalizarImpressaoDTLS(t *testing.T) {
	hexa := "00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff"
	quer := "00:11:22:33:44:55:66:77:88:99:AA:BB:CC:DD:EE:FF:00:11:22:33:44:55:66:77:88:99:AA:BB:CC:DD:EE:FF"
	for _, in := range []string{hexa, "sha-256 " + quer, "SHA-256 " + hexa, quer, "  " + quer + " "} {
		got, err := NormalizarImpressaoDTLS(in)
		if err != nil || got != quer {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	for _, ruim := range []string{"", "sha-1 " + quer, "zz", hexa[:62], hexa + "00"} {
		if _, err := NormalizarImpressaoDTLS(ruim); err == nil {
			t.Errorf("%q deveria ser recusada", ruim)
		}
	}
}

// Vetor fixo para o navegador (pagina/regras.js): semente de 32 bytes 0x01..0x20.
func TestImpressaoDTLSAssinadaVetorFixo(t *testing.T) {
	semente := make([]byte, 32)
	for i := range semente {
		semente[i] = byte(i + 1)
	}
	c, err := DaSemente(semente)
	if err != nil {
		t.Fatal(err)
	}
	const (
		disp = "5f1c0f3e-0000-4000-8000-000000000001"
		sid  = "9a2b7c10-0000-4000-8000-000000000002"
		fp   = "sha-256 00:11:22:33:44:55:66:77:88:99:AA:BB:CC:DD:EE:FF:00:11:22:33:44:55:66:77:88:99:AA:BB:CC:DD:EE:FF"
		t0   = int64(1_800_000_000)
	)
	m, err := MensagemImpressaoDTLS(disp, sid, fp, t0)
	if err != nil {
		t.Fatal(err)
	}
	quer := "reipair-remoto/v2/dtls-impressao\n" + disp + "\n" + sid + "\n" +
		"00:11:22:33:44:55:66:77:88:99:AA:BB:CC:DD:EE:FF:00:11:22:33:44:55:66:77:88:99:AA:BB:CC:DD:EE:FF\n1800000000"
	if string(m) != quer {
		t.Fatalf("mensagem assinada mudou:\n%q", m)
	}
	sig, err := c.AssinarImpressaoDTLS(disp, sid, fp, t0)
	if err != nil {
		t.Fatal(err)
	}
	if got := hex.EncodeToString(sig); got != vetorAssinaturaDTLS {
		t.Fatalf("assinatura Ed25519 e deterministica; esperava\n%s\nveio\n%s", vetorAssinaturaDTLS, got)
	}
	if !VerificarImpressaoDTLS(c.Publica(), disp, sid, fp, t0, sig) {
		t.Fatal("o navegador deveria aceitar")
	}
	// impressao trocada por um intermediario, outra sessao, outro dispositivo, outro carimbo: tudo recusado
	trocada := "sha-256 FF:11:22:33:44:55:66:77:88:99:AA:BB:CC:DD:EE:FF:00:11:22:33:44:55:66:77:88:99:AA:BB:CC:DD:EE:FF"
	if VerificarImpressaoDTLS(c.Publica(), disp, sid, trocada, t0, sig) ||
		VerificarImpressaoDTLS(c.Publica(), disp, "outra-sessao", fp, t0, sig) ||
		VerificarImpressaoDTLS(c.Publica(), "outro-disp", sid, fp, t0, sig) ||
		VerificarImpressaoDTLS(c.Publica(), disp, sid, fp, t0+1, sig) {
		t.Fatal("assinatura nao pode valer para outra impressao, sessao, dispositivo ou carimbo")
	}
}

// Ed25519 e deterministico (RFC 8032): o navegador deve chegar a esta mesma assinatura.
const vetorAssinaturaDTLS = "33322c92354df78eb24948de54e33b3eb9b9f6eabd2e7b4e45430de993bab3fb0bed1a5d470838974a90dc13584c1c066797a21d059c3c82c41cbcaf30ce9a09"

// Vetor fixo da prova de posse v2 (contexto senha-errada), o MESMO que a Edge Function
// reipairsys-remoto-agente confere em scripts/testar-acesso-remoto.ts (WebCrypto Ed25519).
func TestProvaDePosseVetorFixoParaOServidor(t *testing.T) {
	semente := make([]byte, 32)
	for i := range semente {
		semente[i] = byte(i + 1)
	}
	c, err := DaSemente(semente)
	if err != nil {
		t.Fatal(err)
	}
	const (
		disp = "5f1c0f3e-0000-4000-8000-000000000001"
		host = "zfnfqcbnxzguforojabq.supabase.co"
		t0   = int64(1_800_000_000)
	)
	desafio := bytes.Repeat([]byte{0xAB}, 32)
	if got := c.PublicaTexto(); got != "ebVWLo_mVPlAeLES6KmLp5AfhTrmlb7X4OORC60ElmQ" {
		t.Fatalf("chave publica do vetor mudou: %s", got)
	}
	m, err := Mensagem(ContextoSenhaErrada, disp, host, t0, desafio)
	if err != nil {
		t.Fatal(err)
	}
	quer := "reipair-remoto/v2/senha-errada\n" + disp + "\n" + host + "\n1800000000\nq6urq6urq6urq6urq6urq6urq6urq6urq6urq6urq6s"
	if string(m) != quer {
		t.Fatalf("mensagem mudou (a Edge remonta igual):\n%q", m)
	}
	sig, err := c.Assinar(ContextoSenhaErrada, disp, host, t0, desafio)
	if err != nil {
		t.Fatal(err)
	}
	const querSig = "f0d7545bf580f91d6bea1cf70fdc1c92a5b10a354d915af97597408820858927b2b29ab0116e6aba686f7d74f21487f0f1abe4cfe2f9be08ce1f879e71426905"
	if hex.EncodeToString(sig) != querSig {
		t.Fatalf("assinatura deterministica mudou: %x", sig)
	}
}

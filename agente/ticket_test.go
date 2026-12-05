package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/pion/webrtc/v4"

	"github.com/reipair/reipair-remoto/protocolo"
)

const (
	sidTeste = "123e4567-e89b-42d3-a456-426614174000"
	impTec   = "00:07:0E:15:1C:23:2A:31:38:3F:46:4D:54:5B:62:69:70:77:7E:85:8C:93:9A:A1:A8:AF:B6:BD:C4:CB:D2:D9"
	impAg    = "FF:FA:F5:F0:EB:E6:E1:DC:D7:D2:CD:C8:C3:BE:B9:B4:AF:AA:A5:A0:9B:96:91:8C:87:82:7D:78:73:6E:69:64"
	// Mesmo vetor de protocolo/sas_test.go e de sinal-worker/test/regras.test.mjs.
	nonceTeste  = "00112233445566778899aabbccddeeff"
	codigoTeste = "054085"
)

func sdpImp(hex string) string {
	return "v=0\r\na=fingerprint:sha-256 " + hex + "\r\nm=video 9 UDP/TLS/RTP/SAVPF 96\r\n"
}

func ticketTeste() string {
	p := base64.RawURLEncoding.EncodeToString([]byte(`{"v":1,"sid":"` + sidTeste + `"}`))
	return "rr1." + p + ".assinatura"
}

func TestTicketFixoUsoUnico(t *testing.T) {
	f, err := NovoTicketFixo(ticketTeste())
	if err != nil {
		t.Fatal(err)
	}
	if tk, err := f.Proximo(context.Background()); err != nil || tk != ticketTeste() {
		t.Fatalf("primeira chamada: %q %v", tk, err)
	}
	if _, err := f.Proximo(context.Background()); !errors.Is(err, errTicketEsgotado) {
		t.Fatalf("segunda chamada deveria esgotar, veio %v", err)
	}
}

func TestNovoTicketFixoRecusaForma(t *testing.T) {
	for _, ruim := range []string{"", "teste-e0", "rr1.x.y", "rr2." + strings.Repeat("a", 10) + ".b"} {
		if _, err := NovoTicketFixo(ruim); err == nil {
			t.Errorf("%q deveria falhar", ruim)
		}
	}
}

func TestVerificacaoVetorEComprometimento(t *testing.T) {
	v := &verificacao{sid: sidTeste, impTecnico: "sha-256 " + impTec, nonce: nonceTeste, compromisso: protocolo.Compromisso(nonceTeste)}
	if v.Codigo() != "" {
		t.Fatal("o codigo so existe depois da resposta")
	}
	if err := v.Responder(sdpImp(impAg)); err != nil {
		t.Fatal(err)
	}
	if v.Codigo() != codigoTeste {
		t.Fatalf("codigo = %s, quer %s", v.Codigo(), codigoTeste)
	}
	if v.Compromisso() != "5584e1992937e0ba46764819f1181df7ac209a6173c34f9b3169ddb5787b18d4" {
		t.Fatalf("compromisso = %s", v.Compromisso())
	}
	if err := v.Responder("v=0\r\n"); err == nil {
		t.Fatal("resposta sem impressao deveria falhar")
	}
}

func TestNovaVerificacaoSorteiaNonceEConfereOferta(t *testing.T) {
	a, err := novaVerificacao(sidTeste, sdpImp(impTec))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := novaVerificacao(sidTeste, sdpImp(impTec))
	if a.nonce == b.nonce || !protocolo.NonceValido(a.nonce) {
		t.Fatalf("nonce deve ser aleatorio e valido: %q %q", a.nonce, b.nonce)
	}
	if a.compromisso != protocolo.Compromisso(a.nonce) {
		t.Fatal("compromisso tem de ser H(nonce)")
	}
	for _, ruim := range []string{"v=0\r\n", "v=0\r\na=fingerprint:sha-256 AA:BB\r\n", sdpImp(impTec) + "a=fingerprint:sha-256 " + impAg + "\r\n"} {
		if _, err := novaVerificacao(sidTeste, ruim); err == nil {
			t.Errorf("oferta ruim aceita: %q", ruim)
		}
	}
}

// pecheia faz uma negociacao completa entre dois PeerConnections reais (pion) e devolve o SDP.
func negociar(t *testing.T, ofertante, respondente *webrtc.PeerConnection) (oferta, resposta string) {
	t.Helper()
	o, err := ofertante.CreateOffer(nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := ofertante.SetLocalDescription(o); err != nil {
		t.Fatal(err)
	}
	if err := respondente.SetRemoteDescription(o); err != nil {
		t.Fatal(err)
	}
	r, err := respondente.CreateAnswer(nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := respondente.SetLocalDescription(r); err != nil {
		t.Fatal(err)
	}
	if err := ofertante.SetRemoteDescription(r); err != nil {
		t.Fatal(err)
	}
	return o.SDP, r.SDP
}

func novoPC(t *testing.T, cert *webrtc.Certificate) *webrtc.PeerConnection {
	t.Helper()
	conf := webrtc.Configuration{}
	if cert != nil {
		conf.Certificates = []webrtc.Certificate{*cert}
	}
	var se webrtc.SettingEngine
	ajustarICELoopback(&se)
	pc, err := webrtc.NewAPI(webrtc.WithSettingEngine(se)).NewPeerConnection(conf)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pc.Close() })
	return pc
}

// A3, com renegociacao REAL: com o certificado estavel por conexao de sinalizacao a impressao nao muda entre
// a primeira oferta e a renegociacao, e bate com a do certificado; sem ele cada PeerConnection traz outra.
func TestCertificadoEstavelNaRenegociacaoReal(t *testing.T) {
	certTec, err := NovoCertificadoDTLS()
	if err != nil {
		t.Fatal(err)
	}
	certAg, err := NovoCertificadoDTLS()
	if err != nil {
		t.Fatal(err)
	}
	tec, ag := novoPC(t, certTec), novoPC(t, certAg)
	if _, err := tec.AddTransceiverFromKind(webrtc.RTPCodecTypeVideo, webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionRecvonly}); err != nil {
		t.Fatal(err)
	}
	if _, err := tec.CreateDataChannel("entrada", nil); err != nil {
		t.Fatal(err)
	}
	oferta1, resposta1 := negociar(t, tec, ag)
	if _, err := tec.CreateDataChannel("extra", nil); err != nil { // renegociacao: novo canal, nova oferta
		t.Fatal(err)
	}
	oferta2, resposta2 := negociar(t, tec, ag)

	imp := func(sdp string) string {
		v, err := protocolo.ImpressaoDoSDP(sdp)
		if err != nil {
			t.Fatalf("SDP real sem impressao valida: %v\n%s", err, sdp)
		}
		return v
	}
	fpCert := func(c *webrtc.Certificate) string {
		fps, err := c.GetFingerprints()
		if err != nil || len(fps) == 0 {
			t.Fatalf("fingerprints: %v", err)
		}
		return "sha-256 " + strings.ToUpper(fps[0].Value)
	}
	if imp(oferta1) != imp(oferta2) || imp(oferta1) != fpCert(certTec) {
		t.Fatalf("impressao do tecnico mudou na renegociacao: %s / %s / cert %s", imp(oferta1), imp(oferta2), fpCert(certTec))
	}
	if imp(resposta1) != imp(resposta2) || imp(resposta1) != fpCert(certAg) {
		t.Fatalf("impressao do agente mudou na renegociacao: %s / %s / cert %s", imp(resposta1), imp(resposta2), fpCert(certAg))
	}
	// Sem certificado estavel (cada PeerConnection gera o seu) a impressao muda: e o que o pin do Worker barraria.
	soltoA, soltoB := novoPC(t, nil), novoPC(t, nil)
	_, _ = soltoA.CreateDataChannel("entrada", nil)
	_, _ = soltoB.CreateDataChannel("entrada", nil)
	oa, _ := soltoA.CreateOffer(nil)
	ob, _ := soltoB.CreateOffer(nil)
	if imp(oa.SDP) == imp(ob.SDP) {
		t.Fatal("PeerConnections sem certificado compartilhado deveriam ter impressoes diferentes")
	}
	// Fixture para os testes do Worker com SDP real (GERAR_FIXTURE_SDP=<arquivo>).
	if caminho := os.Getenv("GERAR_FIXTURE_SDP"); caminho != "" {
		b, _ := json.MarshalIndent(map[string]string{
			"oferta1": oferta1, "oferta2": oferta2, "resposta1": resposta1, "resposta2": resposta2, "ofertaOutroCertificado": oa.SDP,
		}, "", "  ")
		if err := os.WriteFile(caminho, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

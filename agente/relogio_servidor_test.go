package main

import (
	"context"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/reipair/reipair-remoto/agente/permanente/dispositivo"
)

// servidorComHora imita a Edge: recusa carimbo fora de 60 s do relogio DELA, que difere do relogio do computador por `desvio`.
func servidorComHora(t *testing.T, desvio time.Duration, pedidos *int) *Computador {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*pedidos++
		agora := time.Now().Add(desvio)
		w.Header().Set("Date", agora.UTC().Format(http.TimeFormat))
		var c struct {
			Carimbo int64 `json:"carimbo"`
		}
		_ = json.NewDecoder(r.Body).Decode(&c)
		if d := agora.Unix() - c.Carimbo; d > 60 || d < -60 {
			fmt.Fprint(w, `{"ok":false,"erro":"link_invalido"}`)
			return
		}
		fmt.Fprintf(w, `{"ok":true,"computador_id":"11111111-1111-4111-8111-111111111111","id_publico":"%s","credencial":"rc1.b.c"}`, idTeste)
	}))
	t.Cleanup(s.Close)
	chave, err := dispositivo.Gerar(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return &Computador{Edge: &clienteEdge{Base: s.URL, HTTP: s.Client()}, Chave: chave, Pasta: t.TempDir(), Versao: "t", HostAPI: "h"}
}

func TestRegistraComRelogioErradoUsandoAHoraDoServidor(t *testing.T) {
	for _, c := range []struct {
		nome    string
		desvio  time.Duration
		pedidos int
	}{{"certo", 0, 1}, {"adiantado 2 min", -2 * time.Minute, 2}, {"atrasado 2 h", 2 * time.Hour, 2}, {"fuso errado", -3 * time.Hour, 2}} {
		n := 0
		pc := servidorComHora(t, c.desvio, &n)
		err := pc.Registrar(context.Background())
		if err != nil || n != c.pedidos || pc.IDPublico() != idTeste {
			t.Errorf("%s: erro=%v pedidos=%d (esperava %d)", c.nome, err, n, c.pedidos)
		}
		if d := time.Until(pc.agora()) - c.desvio; d.Abs() > 3*time.Second {
			t.Errorf("%s: a hora usada ficou %s longe da do servidor", c.nome, d)
		}
	}
}

func TestRecusaVerdadeiraNaoViraLaco(t *testing.T) {
	n := 0
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		n++
		w.Header().Set("Date", time.Now().Add(-time.Hour).UTC().Format(http.TimeFormat))
		fmt.Fprint(w, `{"ok":false,"erro":"link_invalido"}`)
	}))
	defer s.Close()
	chave, _ := dispositivo.Gerar(rand.Reader)
	pc := &Computador{Edge: &clienteEdge{Base: s.URL, HTTP: s.Client()}, Chave: chave, Pasta: t.TempDir(), HostAPI: "h"}
	if err := pc.Registrar(context.Background()); err == nil || n != 2 {
		t.Fatalf("recusa: erro=%v, %d pedidos (no maximo 2)", err, n)
	}
}

func TestDiferencaPequenaOuSemDataNaoMudaAHora(t *testing.T) {
	var r relogioServidor
	agora := time.Now()
	resp := func(v string) *http.Response { return &http.Response{Header: http.Header{"Date": {v}}} }
	if r.aprender(nil, agora, agora) || r.aprender(resp(""), agora, agora) || r.aprender(resp("ontem"), agora, agora) ||
		r.aprender(resp(agora.Add(3*time.Second).UTC().Format(http.TimeFormat)), agora, agora) || r.desvio.Load() != 0 {
		t.Fatal("nao devia mudar a hora")
	}
}

func TestCadaFalhaDoCadastroTemOSeuTexto(t *testing.T) {
	pc := &Computador{Edge: &clienteEdge{Base: "http://127.0.0.1:1", HTTP: &http.Client{Timeout: time.Second}}, Pasta: t.TempDir(), HostAPI: "h"}
	pc.Chave, _ = dispositivo.Gerar(rand.Reader)
	casos := map[string]error{
		"Sem internet":      pc.Registrar(context.Background()),
		"Muitas tentativas": mensagemErroEdge(429, "limite"),
		"está com problema": mensagemErroEdge(503, "falha"),
		"recusou":           mensagemErroEdge(200, "link_invalido"),
		"data deste":        fmt.Errorf("%w: %w", errEdgeIndisponivel, errDataErrada),
	}
	for trecho, err := range casos {
		if got := textoFalhaRegistro(err); !strings.Contains(got, trecho) {
			t.Errorf("%v -> %q, esperava %q", err, got, trecho)
		}
	}
	if !erroDeData(fmt.Errorf("x: %w", x509.CertificateInvalidError{Reason: x509.Expired})) || erroDeData(errors.New("outro")) {
		t.Error("certificado fora da data = data errada")
	}
}

func TestTextoDoIconeCabeNoWindows(t *testing.T) {
	for _, c := range []bool{true, false} {
		s := textoIconeSessao(strings.Repeat("ã", 300), c)
		if n := len([]rune(s)); n > 127 {
			t.Errorf("dica com %d letras", n)
		}
	}
	if s := textoIconeSessao("Loja X", true); s != "ReiPair Remoto: a loja Loja X está vendo e controlando este computador" {
		t.Error(s)
	}
}

//go:build reipair_teste

package api

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/reipair/reipair-remoto/agente/permanente/destinos"
	"github.com/reipair/reipair-remoto/agente/permanente/dispositivo"
)

const inst = int64(1_800_000_000)

func cliente(srv *httptest.Server) *Cliente {
	return &Cliente{D: destinos.ParaTeste(srv.URL), Agora: func() time.Time { return time.Unix(inst, 0) }}
}

func TestIniciarVinculoConfereImpressao(t *testing.T) {
	chave, _ := dispositivo.Gerar(rand.Reader)
	var visto VinculoPedido
	adulterar := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/functions/v1/"+destinos.FuncAgente || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		_ = json.NewDecoder(r.Body).Decode(&visto)
		imp := dispositivo.ImpressaoDoTexto(visto.ChavePublica)
		if adulterar {
			imp = dispositivo.ImpressaoDoTexto("outra-chave")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "codigo_aprovacao": "123456", "impressao_digital": imp})
	}))
	defer srv.Close()
	c := cliente(srv)
	p := VinculoPedido{Dispositivo: "d1", TokenInstalador: "tok", ChavePublica: chave.PublicaTexto(), SenhaDefinida: true, PrivacidadePermitidaDono: true}
	r, err := c.IniciarVinculo(context.Background(), p)
	if err != nil || r.CodigoAprovacao != "123456" || r.ImpressaoDigital != chave.Impressao() {
		t.Fatalf("vinculo: %+v %v", r, err)
	}
	if visto.Dispositivo != "d1" || !visto.SenhaDefinida || !visto.PrivacidadePermitidaDono || visto.TokenInstalador != "tok" {
		t.Fatalf("o servidor recebeu campos errados: %+v", visto)
	}
	adulterar = true
	if _, err := c.IniciarVinculo(context.Background(), p); err == nil {
		t.Fatal("impressao divergente deveria ser recusada")
	}
}

func TestInfoConviteVemDoServidor(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var p pedidoConvite
		_ = json.NewDecoder(r.Body).Decode(&p)
		if p.TokenInstalador != "tok-bom" {
			w.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "erro": "convite_invalido"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "loja_nome": "Loja Real", "apelido": "Balcao"})
	}))
	defer srv.Close()
	c := cliente(srv)
	i, err := c.InfoConvite(context.Background(), "d1", "tok-bom")
	if err != nil || i.LojaNome != "Loja Real" || i.Apelido != "Balcao" {
		t.Fatalf("convite: %+v %v", i, err)
	}
	var ea *ErroAPI
	if _, err := c.InfoConvite(context.Background(), "d1", "tok-ruim"); !errors.As(err, &ea) || ea.Codigo != "convite_invalido" {
		t.Fatalf("token ruim deveria dar ErroAPI: %v", err)
	}
}

func TestRedirecionamentoERecusado(t *testing.T) {
	alvo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("o redirecionamento foi seguido")
	}))
	defer alvo.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, alvo.URL+"/roubo", http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	c := cliente(srv)
	if _, err := c.IniciarVinculo(context.Background(), VinculoPedido{ChavePublica: "x"}); err == nil {
		t.Fatal("deveria falhar")
	}
	// Mesmo com http.Client injetado que seguiria redirecionamentos.
	c.HTTP = &http.Client{}
	if _, err := c.IniciarVinculo(context.Background(), VinculoPedido{ChavePublica: "x"}); err == nil {
		t.Fatal("deveria falhar com cliente injetado tambem")
	}
}

func TestHostForaDaListaNaoEChamado(t *testing.T) {
	c := &Cliente{D: destinos.Destinos{APIBase: "https://evil.example/functions/v1"}}
	// A lista de destinos aceita o host do proprio Destinos; o gate real e destinos.Producao().
	// Aqui so conferimos que um host nao-loopback sem https e recusado em teste.
	c.D.APIBase = "http://evil.example/functions/v1"
	if _, err := c.InfoConvite(context.Background(), "d", "t"); err == nil {
		t.Fatal("http para host externo deveria ser recusado")
	}
}

// M10 + B6: a senha errada so e aceita com assinatura valida sobre host, carimbo e desafio do servidor.
func TestSenhaErradaAssinadaM10B6(t *testing.T) {
	chave, _ := dispositivo.Gerar(rand.Reader)
	desafio := make([]byte, 32)
	_, _ = rand.Read(desafio)
	var aceitou bool
	var hostEsperado string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/functions/v1/"+destinos.FuncAgente {
			http.NotFound(w, r)
			return
		}
		var p provaPosse
		_ = json.NewDecoder(r.Body).Decode(&p)
		switch p.Acao {
		case destinos.AcaoDesafio:
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "desafio": base64.RawURLEncoding.EncodeToString(desafio), "validade_s": 120})
		case destinos.AcaoSenhaErrada:
			sig, _ := base64.RawURLEncoding.DecodeString(p.Assinatura)
			d, _ := base64.RawURLEncoding.DecodeString(p.Desafio)
			// O servidor usa o SEU host e o relogio dele, nunca o que o cliente diz.
			aceitou = p.Contexto == dispositivo.ContextoSenhaErrada &&
				p.Carimbo >= inst-60 && p.Carimbo <= inst+60 &&
				dispositivo.Verificar(chave.Publica(), dispositivo.ContextoSenhaErrada, p.Dispositivo, hostEsperado, p.Carimbo, d, sig)
			if !aceitou {
				w.WriteHeader(http.StatusForbidden)
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "erro": "assinatura_invalida"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := cliente(srv)
	hostEsperado = c.Host()
	if err := c.ReportarSenhaErrada(context.Background(), "d1", chave); err != nil || !aceitou {
		t.Fatalf("aviso assinado recusado: %v", err)
	}
	// Chave de outro dispositivo: o servidor recusa.
	outra, _ := dispositivo.Gerar(rand.Reader)
	aceitou = false
	if err := c.ReportarSenhaErrada(context.Background(), "d1", outra); err == nil || aceitou {
		t.Fatalf("assinatura de outra chave nao pode ser aceita: %v", err)
	}
	// Servidor com outro host (prova feita para outro destino): recusada.
	hostEsperado = "outro.host.exemplo"
	if err := c.ReportarSenhaErrada(context.Background(), "d1", chave); err == nil {
		t.Fatal("prova assinada para outro host nao pode valer")
	}
	// Carimbo velho (relogio do agente atrasado 5 min): recusada.
	hostEsperado = c.Host()
	c.Agora = func() time.Time { return time.Unix(inst-300, 0) }
	if err := c.ReportarSenhaErrada(context.Background(), "d1", chave); err == nil {
		t.Fatal("carimbo fora da janela nao pode valer")
	}
}

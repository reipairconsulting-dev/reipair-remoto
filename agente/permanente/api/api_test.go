package api

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/reipair/reipair-remoto/agente/permanente/destinos"
)

// Sem a tag de teste, so os hosts fixos de producao existem (B1).
func TestClienteDeProducaoNaoChamaHostDeFora(t *testing.T) {
	c := &Cliente{D: destinos.Destinos{APIBase: "https://evil.example/functions/v1"}}
	if _, err := c.InfoConvite(context.Background(), "d", "t"); err == nil {
		t.Fatal("host fora da lista fixa deveria ser recusado antes de qualquer rede")
	}
}

func TestEfetivosEmProducaoSaoOsFixos(t *testing.T) {
	d := destinos.Efetivos()
	if destinos.LoopbackPermitido() {
		t.Skip("build de teste")
	}
	if d.HostAPIv() != destinos.HostAPI {
		t.Fatalf("host da API: %s", d.HostAPIv())
	}
}

// Contrato 2.3.65.23: uma Edge so, acao no corpo, nomes de campo do banco. Se alguem renomear um campo,
// a Edge reipairsys-remoto-agente deixa de entender o agente: este teste trava antes.
func TestContratoDeCamposComAEdgeFunction(t *testing.T) {
	if destinos.FuncAgente != "reipairsys-remoto-agente" {
		t.Fatalf("Edge Function: %s", destinos.FuncAgente)
	}
	casos := []struct {
		nome   string
		corpo  any
		campos []string
	}{
		{"info_convite", pedidoConvite{Acao: destinos.AcaoInfoConvite}, []string{"acao", "dispositivo_id", "token"}},
		{"iniciar_vinculo", VinculoPedido{Acao: destinos.AcaoIniciarVinculo}, []string{"acao", "dispositivo_id", "token", "chave_publica", "senha_definida", "privacidade_permitida"}},
		{"desafio_presenca", pedidoDesafio{Acao: destinos.AcaoDesafio}, []string{"acao", "dispositivo_id", "contexto"}},
		{"prova", provaPosse{Acao: destinos.AcaoSenhaErrada}, []string{"acao", "dispositivo_id", "contexto", "desafio", "host", "carimbo", "assinatura"}},
	}
	for _, k := range casos {
		b, _ := json.Marshal(k.corpo)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		if len(m) != len(k.campos) {
			t.Errorf("%s: campos %v", k.nome, m)
		}
		for _, c := range k.campos {
			if _, ok := m[c]; !ok {
				t.Errorf("%s: falta o campo %q", k.nome, c)
			}
		}
	}
	for acao, quer := range map[string]string{
		destinos.AcaoInfoConvite: "info_convite", destinos.AcaoIniciarVinculo: "iniciar_vinculo", destinos.AcaoDesafio: "desafio_presenca",
		destinos.AcaoSenhaErrada: "senha_errada", destinos.AcaoSenhaCorreta: "senha_correta", destinos.AcaoRevogado: "revogado",
	} {
		if acao != quer {
			t.Errorf("acao %q != %q", acao, quer)
		}
	}
}

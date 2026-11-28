package api

import (
	"context"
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

//go:build !reipair_teste

package main

import (
	"flag"
	"strings"
	"testing"

	"github.com/reipair/reipair-remoto/agente/permanente/destinos"
)

// No build de producao o sinal e fixo, so existe o modo computador e nenhuma flag leva endereco, sala ou ticket.
func TestProducaoSinalFixoESoModoComputador(t *testing.T) {
	var c config
	registrarFlagsLab(&c)
	if construcaoDeTeste || !c.computador || c.parear {
		t.Fatal("producao deve abrir sempre no modo computador, sem pareamento colado")
	}
	if c.sinal != destinos.Producao().SinalURL || !strings.HasPrefix(c.sinal, "wss://") {
		t.Fatalf("sinal de producao: %q", c.sinal)
	}
	if c.edge != baseEdgeProducao {
		t.Fatalf("edge de producao: %q", c.edge)
	}
	for _, nome := range []string{"sinal", "sala", "ticket", "edge", "parear", "computador", "presenca"} {
		if flag.Lookup(nome) != nil {
			t.Errorf("flag -%s nao pode existir em producao", nome)
		}
	}
}

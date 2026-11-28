//go:build !reipair_teste

package destinos

import "testing"

func TestBuildDeProducaoNaoPermiteLoopback(t *testing.T) {
	if LoopbackPermitido() {
		t.Fatal("loopback so existe com a tag reipair_teste")
	}
	if Efetivos() != Producao() {
		t.Fatal("em producao os destinos efetivos sao os fixos")
	}
}

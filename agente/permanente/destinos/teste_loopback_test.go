//go:build reipair_teste

package destinos

import "testing"

func TestLoopbackSoNoBuildDeTeste(t *testing.T) {
	d := ParaTeste("http://127.0.0.1:8788")
	if _, err := d.Validar(d.APIBase + "/x"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Validar("http://127.0.0.1:9999/x"); err == nil {
		t.Fatal("porta diferente do destino de teste deve ser recusada")
	}
	if _, err := d.Validar("http://evil.example/x"); err == nil {
		t.Fatal("host de fora deve ser recusado")
	}
}

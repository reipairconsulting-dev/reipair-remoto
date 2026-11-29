package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func montar(t *testing.T, servico bool) string {
	d := t.TempDir()
	arqs := map[string]string{"ReiPairRemoto.exe": "A"}
	if servico {
		arqs["reipair-servico.exe"] = "S"
	}
	for n, c := range arqs {
		if err := os.WriteFile(filepath.Join(d, n), []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return d
}

func TestReleaseUmArquivoSoEReproduzivel(t *testing.T) {
	d := montar(t, true)
	if err := gerar(d); err != nil {
		t.Fatal(err)
	}
	a, _ := os.ReadFile(filepath.Join(d, "SHA256SUMS.txt"))
	d2 := montar(t, true)
	if err := gerar(d2); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(d2, "SHA256SUMS.txt"))
	if string(a) != string(b) || strings.Count(string(a), "\n") != 2 || !strings.Contains(string(a), "  ReiPairRemoto.exe\n") {
		t.Fatalf("hashes divergem ou formato errado:\n%s\n%s", a, b)
	}
	if _, err := os.Stat(filepath.Join(d, "ReiPairRemoto-agente.zip")); err == nil {
		t.Fatal("nao deve gerar zip")
	}
}

func TestReleaseSemOExeFalha(t *testing.T) {
	if err := gerar(t.TempDir()); err == nil {
		t.Fatal("sem ReiPairRemoto.exe deveria falhar")
	}
}

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func montar(t *testing.T) string {
	d := t.TempDir()
	_ = os.MkdirAll(filepath.Join(d, "licencas"), 0o755)
	for n, c := range map[string]string{"agente.exe": "A", "reipair-servico.exe": "S", "LEIAME-cliente.txt": "L", "licencas/x.txt": "X", "licencas/a.txt": "A2"} {
		if err := os.WriteFile(filepath.Join(d, n), []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return d
}

func TestReleaseReproduzivel(t *testing.T) {
	d := montar(t)
	if err := gerar(d); err != nil {
		t.Fatal(err)
	}
	a, _ := os.ReadFile(filepath.Join(d, "SHA256SUMS.txt"))
	// Mesmo conteudo, outra data de modificacao e outra pasta: mesmo hash.
	d2 := montar(t)
	_ = os.Chtimes(filepath.Join(d2, "agente.exe"), dataFixa.AddDate(1, 0, 0), dataFixa.AddDate(1, 0, 0))
	if err := gerar(d2); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(d2, "SHA256SUMS.txt"))
	if string(a) != string(b) || strings.Count(string(a), "\n") != 3 {
		t.Fatalf("hashes divergem:\n%s\n%s", a, b)
	}
}

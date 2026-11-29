package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMesclarAceitoDeduplicaOrdenaELimita(t *testing.T) {
	t0 := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	var l []aceito
	l = mesclarAceito(l, "Loja A", "Ana", t0)
	l = mesclarAceito(l, "Loja B", "Bia", t0.Add(time.Hour))
	l = mesclarAceito(l, "Loja A", "Ana", t0.Add(2*time.Hour)) // mesma dupla: sobe para o topo, sem duplicar
	if len(l) != 2 || l[0].Loja != "Loja A" || l[1].Loja != "Loja B" || l[0].Quando != t0.Add(2*time.Hour).Unix() {
		t.Fatalf("ordem ou deduplicacao erradas: %+v", l)
	}
	for i := 0; i < 20; i++ {
		l = mesclarAceito(l, "Loja "+string(rune('C'+i)), "Fulano", t0)
	}
	if len(l) != aceitosMax {
		t.Fatalf("lista deveria parar em %d, veio %d", aceitosMax, len(l))
	}
	if got := mesclarAceito(l, "", "x", t0); len(got) != len(l) {
		t.Fatal("loja vazia nao entra")
	}
}

func TestAceitosGravaELeSemConfiarNoArquivo(t *testing.T) {
	d := t.TempDir()
	l := registrarAceito(d, "Loja\x00 X", "Téc\nnico", time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC))
	if len(l) != 1 || strings.ContainsAny(l[0].Loja+l[0].Tecnico, "\x00\n") {
		t.Fatalf("controle deveria sair: %+v", l)
	}
	lido := lerAceitos(d)
	if len(lido) != 1 || lido[0].Loja != "Loja  X" {
		t.Fatalf("leitura diferente da gravacao: %+v", lido)
	}
	// arquivo editado ou estragado: sem panico, lista vazia ou so as linhas validas
	_ = os.WriteFile(filepath.Join(d, "aceitos.json"), []byte(`[{"loja":"","tecnico":"x"},{"loja":"`+strings.Repeat("a", 500)+`","tecnico":"t"}]`), 0o600)
	l = lerAceitos(d)
	if len(l) != 1 || len([]rune(l[0].Loja)) != aceitosTextoMax {
		t.Fatalf("texto longo deveria ser cortado: %+v", l)
	}
	_ = os.WriteFile(filepath.Join(d, "aceitos.json"), []byte(`nao e json`), 0o600)
	if got := lerAceitos(d); got != nil {
		t.Fatalf("arquivo estragado deveria dar lista vazia: %+v", got)
	}
	if lerAceitos(t.TempDir()) != nil {
		t.Fatal("sem arquivo = sem lista")
	}
}

func TestLogRotativoLimitaOTamanho(t *testing.T) {
	d := t.TempDir()
	l, err := abrirLogRotativo(filepath.Join(d, "remoto.log"), 100)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 30; i++ {
		if _, err := l.Write([]byte("linha de log numero 0123456789\n")); err != nil {
			t.Fatal(err)
		}
	}
	l.Close()
	for _, n := range []string{"remoto.log", "remoto.log.antigo"} {
		st, err := os.Stat(filepath.Join(d, n))
		if err != nil || st.Size() > 100 {
			t.Fatalf("%s: err=%v tamanho=%v (deveria ficar no maximo 100)", n, err, st)
		}
	}
}

package main

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/reipair/reipair-remoto/protocolo"
)

func TestGerarCodigoSala(t *testing.T) {
	vistos := map[string]bool{}
	for i := 0; i < 500; i++ {
		c, err := GerarCodigoSala(tamanhoSalaGerada)
		if err != nil {
			t.Fatal(err)
		}
		if len(c) != tamanhoSalaGerada || len(c) < 24 {
			t.Fatalf("tamanho %d", len(c))
		}
		if !protocolo.CodigoSalaForte(c, protocolo.SalaMinimaPadrao) {
			t.Fatalf("o servidor recusaria %q", c)
		}
		if strings.ContainsAny(c, "0o1liOIL") {
			t.Fatalf("caractere ambiguo em %q", c)
		}
		for _, r := range c {
			if !strings.ContainsRune(alfabetoSala, r) {
				t.Fatalf("%q fora do alfabeto", c)
			}
		}
		if vistos[c] {
			t.Fatalf("codigo repetido: %q", c)
		}
		vistos[c] = true
	}
}

func TestGerarCodigoSalaDistribuicaoUniforme(t *testing.T) {
	cont := map[rune]int{}
	const n = 200
	for i := 0; i < n; i++ {
		c, _ := GerarCodigoSala(32)
		for _, r := range c {
			cont[r]++
		}
	}
	total := n * 32
	esperado := float64(total) / float64(len(alfabetoSala))
	for _, r := range alfabetoSala {
		if f := float64(cont[r]); f < esperado*0.7 || f > esperado*1.3 {
			t.Errorf("simbolo %q aparece %d vezes (esperado ~%.0f): sorteio com vies?", r, cont[r], esperado)
		}
	}
}

func TestGerarCodigoSalaRecusaTamanhoFraco(t *testing.T) {
	for _, n := range []int{0, 8, 23, 33, 100} {
		if _, err := GerarCodigoSala(n); err == nil {
			t.Errorf("tamanho %d deveria ser recusado", n)
		}
	}
}

func TestGerarCodigoSalaConcorrente(t *testing.T) {
	var wg sync.WaitGroup
	var mu sync.Mutex
	vistos := map[string]bool{}
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 100; i++ {
				c, err := GerarCodigoSala(26)
				if err != nil {
					t.Error(err)
					return
				}
				mu.Lock()
				if vistos[c] {
					t.Errorf("repetido: %s", c)
				}
				vistos[c] = true
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
}

func TestValidarSalaInformada(t *testing.T) {
	if ValidarSalaInformada("teste-e0") == nil {
		t.Error("o antigo codigo de teste (8 caracteres) nao pode mais ser usado")
	}
	if ValidarSalaInformada("abcdefghijklmno") == nil { // 15
		t.Error("15 caracteres e pouco")
	}
	if err := ValidarSalaInformada("abcdefghijklmnop"); err != nil { // 16
		t.Errorf("16 caracteres deveria passar: %v", err)
	}
	if ValidarSalaInformada("sala com espaco 123456") == nil {
		t.Error("espaco nao pode")
	}
}

func TestValidarURLSinal(t *testing.T) {
	ok := []string{
		"wss://remoto.exemplo.com/ws", "wss://algo.trycloudflare.com/ws",
		"ws://127.0.0.1:8787/ws", "ws://localhost:8787/ws", "ws://[::1]:8787/ws",
		"ws://192.168.0.20:8787/ws", "ws://10.1.2.3:8787/ws", "ws://172.16.5.5/ws", "ws://169.254.1.1/ws",
		"ws://servidor:8787/ws", "ws://notebook.local:8787/ws",
	}
	ruim := []string{
		"ws://remoto.exemplo.com/ws", "ws://8.8.8.8/ws", "ws://algo.trycloudflare.com/ws",
		"ws://172.32.0.1/ws", // fora do bloco privado 172.16/12
		"http://127.0.0.1/ws", "https://x.com/ws", "ftp://x/ws", "", "wss://", "::::",
	}
	for _, s := range ok {
		if _, err := ValidarURLSinal(s); err != nil {
			t.Errorf("%s deveria passar: %v", s, err)
		}
	}
	for _, s := range ruim {
		if _, err := ValidarURLSinal(s); err == nil {
			t.Errorf("%s deveria ser recusado", s)
		}
	}
}

func TestBackoffCresceELimitaEZera(t *testing.T) {
	b := novoBackoff(time.Second, 10*time.Second)
	var got []time.Duration
	for i := 0; i < 6; i++ {
		got = append(got, b.proxima())
	}
	quer := []time.Duration{1, 2, 4, 8, 10, 10}
	for i := range quer {
		if got[i] != quer[i]*time.Second {
			t.Fatalf("passo %d: %v, queria %v", i, got[i], quer[i]*time.Second)
		}
	}
	b.zerar()
	if d := b.proxima(); d != time.Second {
		t.Fatalf("depois de zerar: %v", d)
	}
}

func TestLogLimitadoSuprimeEConta(t *testing.T) {
	agora := time.Unix(100, 0)
	var linhas []string
	l := &logLimitado{intervalo: 2 * time.Second, agora: func() time.Time { return agora }, saida: func(s string) { linhas = append(linhas, s) }}
	l.Printf("erro %d", 1)
	l.Printf("erro %d", 2)
	l.Printf("erro %d", 3)
	if len(linhas) != 1 || linhas[0] != "erro 1" {
		t.Fatalf("so a primeira deveria sair: %v", linhas)
	}
	agora = agora.Add(3 * time.Second)
	l.Printf("erro %d", 4)
	if len(linhas) != 2 || !strings.Contains(linhas[1], "erro 4") || !strings.Contains(linhas[1], "+2") {
		t.Fatalf("deveria sair com o contador de suprimidas: %v", linhas)
	}
}

func TestLogLimitadoConcorrente(t *testing.T) {
	var mu sync.Mutex
	n := 0
	l := novoLogLimitado(time.Hour)
	l.saida = func(string) { mu.Lock(); n++; mu.Unlock() }
	var wg sync.WaitGroup
	for g := 0; g < 10; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 100; i++ {
				l.Printf("x")
			}
		}()
	}
	wg.Wait()
	if n != 1 {
		t.Fatalf("com intervalo de 1h so 1 linha deveria sair, saíram %d", n)
	}
}

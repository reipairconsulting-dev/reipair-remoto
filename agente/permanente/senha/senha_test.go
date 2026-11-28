package senha

import (
	"strings"
	"testing"
)

// Parametros leves so para os testes ficarem rapidos; o padrao real e testado
// uma vez em TestPadraoFunciona.
var leve = Parametros{MemoriaKiB: 8, Passadas: 1, Faixas: 1, TamSal: 16, TamChave: 32}

func TestHashEConferir(t *testing.T) {
	h, err := Hash("Uma-Senha-Forte-123", leve)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "$argon2id$v=19$m=8,t=1,p=1$") {
		t.Fatalf("formato inesperado: %s", h)
	}
	if strings.Contains(h, "Uma-Senha") {
		t.Fatal("a senha apareceu no hash")
	}
	if ok, err := Conferir("Uma-Senha-Forte-123", h); err != nil || !ok {
		t.Fatalf("senha certa recusada: %v", err)
	}
	if ok, _ := Conferir("Uma-Senha-Forte-124", h); ok {
		t.Fatal("senha errada aceita")
	}
	h2, _ := Hash("Uma-Senha-Forte-123", leve)
	if h == h2 {
		t.Fatal("o sal precisa ser diferente a cada hash")
	}
	if _, err := Hash("", leve); err == nil {
		t.Fatal("senha vazia deveria falhar")
	}
}

func TestPadraoFunciona(t *testing.T) {
	h, err := Hash("Frase longa para o teste do padrao", Padrao)
	if err != nil {
		t.Fatal(err)
	}
	if ok, _ := Conferir("Frase longa para o teste do padrao", h); !ok {
		t.Fatal("padrao: senha certa recusada")
	}
	if PrecisaRehash(h, Padrao) {
		t.Fatal("hash recem-feito nao precisa de rehash")
	}
}

func TestPrecisaRehash(t *testing.T) {
	h, _ := Hash("Uma-Senha-Forte-123", leve)
	if !PrecisaRehash(h, Padrao) {
		t.Fatal("parametros fracos deveriam pedir rehash")
	}
	if !PrecisaRehash("lixo", Padrao) {
		t.Fatal("formato invalido deveria pedir rehash")
	}
}

func TestHashAdulteradoNaoPedeMemoriaAbsurda(t *testing.T) {
	ruins := []string{
		"",
		"$argon2id$v=19$m=65536,t=3,p=2$AAAA$AAAA",
		"$argon2i$v=19$m=8,t=1,p=1$c2FsdHNhbHRzYWx0c2FsdA$aGFzaGhhc2hoYXNoaGFzaGhhc2g",
		"$argon2id$v=19$m=99999999,t=1,p=1$c2FsdHNhbHRzYWx0c2FsdA$aGFzaGhhc2hoYXNoaGFzaGhhc2g",
		"$argon2id$v=19$m=8,t=999,p=1$c2FsdHNhbHRzYWx0c2FsdA$aGFzaGhhc2hoYXNoaGFzaGhhc2g",
		"$argon2id$v=19$m=8,t=1,p=0$c2FsdHNhbHRzYWx0c2FsdA$aGFzaGhhc2hoYXNoaGFzaGhhc2g",
		"$argon2id$v=19$m=8,t=1,x=1$c2FsdHNhbHRzYWx0c2FsdA$aGFzaGhhc2hoYXNoaGFzaGhhc2g",
	}
	for _, h := range ruins {
		if ok, err := Conferir("qualquer", h); ok || err == nil {
			t.Errorf("hash %q deveria dar erro de formato", h)
		}
	}
}

func TestPoliticaDeSenha(t *testing.T) {
	boas := []string{"Abc!2345xyZq", "minha frase longa de senha", "Tr0ub4dor&3x!", "correct horse battery staple"}
	for _, s := range boas {
		if err := Validar(s); err != nil {
			t.Errorf("%q deveria ser aceita: %v", s, err)
		}
	}
	ruins := map[string]error{
		"Curta1!":                  ErrCurta,
		strings.Repeat("Ab1!", 40): ErrLonga,
		"aaaaaaaaaaaaaaaa":         ErrRepetida,
		"abcdefghijklmnop":         ErrRepetida,
		"1234567890123":            ErrComum,
		"somenteminusculas":        ErrFraca,
		"SENHASENHA12":             ErrComum,
		"ababababababab":           ErrRepetida,
	}
	for s, quer := range ruins {
		if err := Validar(s); err != quer {
			t.Errorf("%q: esperava %v, veio %v", s, quer, err)
		}
	}
}

// B13: "acao" com c-cedilha e til digitados composto (NFC) ou decomposto (NFD) tem de ser a mesma senha.
func TestNormalizacaoNFC(t *testing.T) {
	composta := "Ação-Forte-2026!"
	decomposta := "Ação-Forte-2026!"
	if composta == decomposta {
		t.Fatal("o teste precisa de formas diferentes")
	}
	h, err := Hash(composta, leve)
	if err != nil {
		t.Fatal(err)
	}
	if ok, _ := Conferir(decomposta, h); !ok {
		t.Fatal("a forma decomposta deveria conferir com a composta")
	}
	h2, _ := Hash(decomposta, leve)
	if ok, _ := Conferir(composta, h2); !ok {
		t.Fatal("e vice-versa")
	}
	if err := Validar(decomposta); err != nil {
		t.Fatalf("a politica conta caracteres depois da normalizacao: %v", err)
	}
}

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Regra (item 4 da revisao final): a tag reipair_teste (loopback, -sinal, -sala, -ticket) NUNCA entra no que vai
// para o cliente. Falha se:
//   - o instalador (.iss) citar a tag ou um binario de teste;
//   - um "go build"/"go install" com a tag nao escrever em bin-teste/ (ou escrever em dist/);
//   - um passo de release (go build com -o dist/...) usar a tag;
//   - GOFLAGS (no ambiente de quem roda o gate ou em qualquer script/CI) conter a tag.
// "go test" e "go vet" com a tag sao permitidos (nao geram binario).

const tagTeste = "reipair_teste"

var reDestinoO = regexp.MustCompile(`(?:^|\s)-o\s+"?([^\s"]+)"?`)

// avaliarTagTeste confere o conteudo de UM arquivo de build/instalador e devolve os problemas.
func avaliarTagTeste(nome, conteudo string) []string {
	var probs []string
	ehISS := strings.HasSuffix(strings.ToLower(nome), ".iss")
	if ehISS {
		for i, l := range strings.Split(conteudo, "\n") {
			ll := strings.ToLower(l)
			if strings.Contains(ll, tagTeste) || strings.Contains(ll, "bin-teste") || strings.Contains(ll, "-teste.exe") {
				probs = append(probs, fmt.Sprintf("%s:%d: o instalador nao pode citar a tag %s nem binario de teste", nome, i+1, tagTeste))
			}
		}
		return probs
	}
	for i, l := range strings.Split(conteudo, "\n") {
		if !strings.Contains(l, tagTeste) {
			continue
		}
		t := strings.ToLower(l)
		if strings.Contains(t, "goflags") { // GOFLAGS com a tag liga o loopback em TODO build, inclusive o de release
			probs = append(probs, fmt.Sprintf("%s:%d: GOFLAGS nao pode conter %s", nome, i+1, tagTeste))
			continue
		}
		if !(strings.Contains(t, "go build") || strings.Contains(t, "go install")) {
			continue // go test / go vet: sem binario
		}
		m := reDestinoO.FindStringSubmatch(l)
		if m == nil {
			probs = append(probs, fmt.Sprintf("%s:%d: go build com %s sem -o bin-teste/...", nome, i+1, tagTeste))
			continue
		}
		dest := strings.ToLower(strings.ReplaceAll(m[1], `\`, "/"))
		dest = strings.TrimPrefix(dest, "./")
		if !strings.HasPrefix(dest, "bin-teste/") {
			probs = append(probs, fmt.Sprintf("%s:%d: o binario com %s deve sair em bin-teste/, nao em %q", nome, i+1, tagTeste, m[1]))
		}
	}
	return probs
}

// arquivosDeBuild lista o que descreve build, release ou instalador.
func arquivosDeBuild() []string {
	var arqs []string
	for _, padrao := range []string{".github/workflows/*.yml", ".github/workflows/*.yaml", "instalador/*.iss", "scripts/*.ps1", "scripts/*.bat", "scripts/*.cmd", "scripts/*.sh", "*.bat", "*.ps1", "Makefile"} {
		m, _ := filepath.Glob(padrao)
		arqs = append(arqs, m...)
	}
	return arqs
}

func verificarTagTeste() int {
	fmt.Println("== tag de teste fora do build de release e do instalador ==")
	falhas := 0
	if p := avaliarAmbienteGOFLAGS(os.Getenv("GOFLAGS")); p != "" {
		fmt.Println("  FALHA:", p)
		falhas++
	}
	for _, a := range arquivosDeBuild() {
		b, err := os.ReadFile(a)
		if err != nil {
			continue
		}
		probs := avaliarTagTeste(a, strings.ReplaceAll(string(b), "\r\n", "\n"))
		for _, p := range probs {
			fmt.Println("  FALHA:", p)
		}
		falhas += len(probs)
	}
	if falhas == 0 {
		fmt.Println("  ok")
	}
	return falhas
}

// avaliarAmbienteGOFLAGS: o ambiente de quem roda o gate (CI ou maquina de release) nao pode ter a tag em GOFLAGS.
func avaliarAmbienteGOFLAGS(valor string) string {
	if strings.Contains(valor, tagTeste) {
		return "variavel de ambiente GOFLAGS contem " + tagTeste + " (o build de release sairia com loopback e -sinal)"
	}
	return ""
}

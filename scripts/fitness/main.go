// Fitness functions do ReiPair Remoto (2.3.65.11). Uso:
//
//	go run ./scripts/fitness licencas   # licencas das dependencias Go (item 9)
//	go run ./scripts/fitness dominio    # dominio puro sem dependencia externa (item 3)
//	go run ./scripts/fitness todas
//
// Sai com codigo 1 se alguma regra falhar. So usa a biblioteca padrao e o
// comando "go" (nenhum download alem do cache de modulos ja resolvido).
package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

const moduloRaiz = "github.com/reipair/reipair-remoto"

func main() {
	cmd := "todas"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	falhas := 0
	if cmd == "licencas" || cmd == "todas" {
		falhas += verificarLicencas()
	}
	if cmd == "dominio" || cmd == "todas" {
		falhas += verificarDominioPuro()
	}
	if falhas > 0 {
		fmt.Printf("\nFALHOU: %d problema(s)\n", falhas)
		os.Exit(1)
	}
	fmt.Println("\nOK")
}

func executarGo(dir string, env []string, args ...string) (string, error) {
	c := exec.Command("go", args...)
	c.Dir = dir
	c.Env = append(os.Environ(), env...)
	var out, errb bytes.Buffer
	c.Stdout, c.Stderr = &out, &errb
	if err := c.Run(); err != nil {
		return "", fmt.Errorf("go %s: %v: %s", strings.Join(args, " "), err, errb.String())
	}
	return out.String(), nil
}

// verificarLicencas junta os modulos que entram no build (e nos testes) para
// Windows, Linux e macOS e confere o LICENSE de cada um no cache de modulos.
func verificarLicencas() int {
	fmt.Println("== licencas das dependencias Go ==")
	modulos := map[string]string{} // caminho -> diretorio
	for _, so := range []string{"windows", "linux", "darwin"} {
		for _, raiz := range []string{".", "protocolo"} {
			out, err := executarGo(raiz, []string{"GOOS=" + so, "CGO_ENABLED=0"}, "list", "-deps", "-test", "-f", "{{with .Module}}{{.Path}}|{{.Dir}}{{end}}", "./...")
			if err != nil {
				fmt.Println("ERRO:", err)
				return 1
			}
			for _, l := range strings.Split(out, "\n") {
				p := strings.SplitN(strings.TrimSpace(l), "|", 2)
				if len(p) == 2 && p[0] != "" {
					modulos[p[0]] = p[1]
				}
			}
		}
	}
	nomes := make([]string, 0, len(modulos))
	for m := range modulos {
		nomes = append(nomes, m)
	}
	sort.Strings(nomes)
	doc, _ := os.ReadFile("LICENCAS-TERCEIROS.md")
	falhas := 0
	for _, m := range nomes {
		if strings.HasPrefix(m, moduloRaiz) {
			continue // codigo proprio
		}
		lic, arq := licencaDoModulo(modulos[m])
		status := "ok"
		switch {
		case !lic.Permitida():
			status = "FALHA (licenca nao permitida)"
			falhas++
		case !documentado(string(doc), m):
			status = "FALHA (falta em LICENCAS-TERCEIROS.md)"
			falhas++
		}
		fmt.Printf("  %-45s %-26s %s [%s]\n", m, lic, status, arq)
	}
	return falhas
}

// documentado: o modulo aparece na tabela de LICENCAS-TERCEIROS.md (direto, sem
// o sufixo /vN, ou dentro da linha agrupada github.com/pion/{...}).
func documentado(doc, modulo string) bool {
	if strings.Contains(doc, modulo) {
		return true
	}
	if i := strings.LastIndex(modulo, "/v"); i > 0 && strings.Contains(doc, modulo[:i]) {
		return true
	}
	if strings.HasPrefix(modulo, "github.com/pion/") {
		resto := strings.SplitN(strings.TrimPrefix(modulo, "github.com/pion/"), "/", 2)[0]
		return strings.Contains(doc, "github.com/pion/{") && strings.Contains(doc, resto)
	}
	return false
}

func licencaDoModulo(dir string) (Licenca, string) {
	if dir == "" {
		return Desconhecida, "sem diretorio (modulo nao baixado)"
	}
	for _, nome := range []string{"LICENSE", "LICENSE.md", "LICENSE.txt", "LICENCE", "COPYING", "COPYING.md", "UNLICENSE"} {
		b, err := os.ReadFile(filepath.Join(dir, nome))
		if err == nil {
			return Classificar(string(b)), nome
		}
	}
	return Desconhecida, "sem arquivo de licenca"
}

// Pacotes do dominio puro: so podem importar a biblioteca padrao e outros
// pacotes puros do proprio repositorio (nada de pion, cgo, Windows).
var dominioPuro = []struct{ dir, pacote string }{
	{"protocolo", "./..."},
	{".", "./agente/taxa"},
	{".", "./agente/imagem"},
}

func verificarDominioPuro() int {
	fmt.Println("== dominio puro sem dependencia externa ==")
	falhas := 0
	for _, d := range dominioPuro {
		out, err := executarGo(d.dir, []string{"GOOS=windows", "CGO_ENABLED=0"}, "list", "-deps", "-f", "{{if not .Standard}}{{.ImportPath}}{{end}}", d.pacote)
		if err != nil {
			fmt.Println("ERRO:", err)
			falhas++
			continue
		}
		var proibidos []string
		for _, l := range strings.Fields(out) {
			if !strings.HasPrefix(l, moduloRaiz+"/protocolo") && !strings.HasPrefix(l, moduloRaiz+"/agente/imagem") && !strings.HasPrefix(l, moduloRaiz+"/agente/taxa") {
				proibidos = append(proibidos, l)
			}
		}
		if len(proibidos) > 0 {
			fmt.Printf("  %s %s: FALHA, importa %v\n", d.dir, d.pacote, proibidos)
			falhas++
		} else {
			fmt.Printf("  %s %s: ok\n", d.dir, d.pacote)
		}
	}
	return falhas
}

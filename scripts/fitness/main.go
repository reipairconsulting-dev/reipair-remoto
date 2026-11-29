// Fitness functions do ReiPair Remoto (2.3.65.11). Uso:
//
//	go run ./scripts/fitness licencas   # licencas Go (Windows com e sem cgo, Linux, macOS) e nativas
//	go run ./scripts/fitness dominio    # dominio puro: sem dependencia externa, sem cgo, sem rede/SO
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
	"regexp"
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
		falhas += verificarNativas()
	}
	if cmd == "dominio" || cmd == "todas" {
		falhas += verificarDominioPuro()
	}
	if cmd == "tagteste" || cmd == "todas" {
		falhas += verificarTagTeste()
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
// Windows (sem e com cgo), Linux e macOS e confere o LICENSE de cada um no cache
// de modulos. O build real do agente e Windows com CGO_ENABLED=1: so ele traz
// os pacotes que dependem de cgo, entao ele tambem precisa ser analisado.
func verificarLicencas() int {
	fmt.Println("== licencas das dependencias Go ==")
	modulos := map[string]string{} // caminho -> diretorio
	alvos := []struct{ so, cgo string }{
		{"windows", "0"}, {"windows", "1"}, {"linux", "0"}, {"darwin", "0"},
	}
	for _, a := range alvos {
		for _, raiz := range []string{".", "protocolo"} {
			out, err := executarGo(raiz, []string{"GOOS=" + a.so, "CGO_ENABLED=" + a.cgo}, "list", "-deps", "-test", "-f", "{{with .Module}}{{.Path}}|{{.Dir}}{{end}}", "./...")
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

// celulasDaTabela devolve a primeira coluna de cada linha de tabela Markdown.
func primeirasCelulas(doc string) []string {
	var out []string
	for _, l := range strings.Split(doc, "\n") {
		l = strings.TrimSpace(l)
		if !strings.HasPrefix(l, "|") {
			continue
		}
		cols := strings.Split(strings.Trim(l, "|"), "|")
		if len(cols) > 0 {
			out = append(out, strings.TrimSpace(cols[0]))
		}
	}
	return out
}

// dividirFora separa s por sep ignorando o que esta dentro de chaves.
func dividirFora(s string, sep rune) []string {
	var partes []string
	prof, ini := 0, 0
	for i, r := range s {
		switch {
		case r == '{':
			prof++
		case r == '}':
			prof--
		case r == sep && prof == 0:
			partes = append(partes, s[ini:i])
			ini = i + len(string(r))
		}
	}
	return append(partes, s[ini:])
}

// expandirCelula expande "github.com/pion/{a, b/v3}" em caminhos completos e
// tira marcas de Markdown e o sufixo " (versao)".
func expandirCelula(c string) []string {
	var out []string
	for _, item := range dividirFora(c, ',') {
		item = strings.TrimSpace(strings.ReplaceAll(item, "`", ""))
		if i := strings.Index(item, " ("); i > 0 {
			item = item[:i]
		}
		if a, b := strings.Index(item, "{"), strings.LastIndex(item, "}"); a >= 0 && b > a {
			prefixo := item[:a]
			for _, sub := range strings.Split(item[a+1:b], ",") {
				if sub = strings.TrimSpace(sub); sub != "" {
					out = append(out, prefixo+sub)
				}
			}
			continue
		}
		if item != "" {
			out = append(out, item)
		}
	}
	return out
}

// modulosDocumentados le o documento e devolve o conjunto EXATO de caminhos de
// modulo listados na primeira coluna das tabelas.
func modulosDocumentados(doc string) map[string]bool {
	set := map[string]bool{}
	for _, c := range primeirasCelulas(doc) {
		for _, m := range expandirCelula(c) {
			set[m] = true
		}
	}
	return set
}

// documentado: o modulo aparece, com o caminho exato (inclusive o sufixo /vN),
// numa celula da tabela de LICENCAS-TERCEIROS.md. Nada de "contem a palavra":
// github.com/pion/ice-malicioso nao passa por causa de github.com/pion/ice/v4.
func documentado(doc, modulo string) bool {
	return modulosDocumentados(doc)[modulo]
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

// --- Bibliotecas nativas (ligadas estaticamente ao dist/ReiPairRemoto.exe) ---

// exigencia: um arquivo da pasta licencas/ e o que o gate espera achar nele.
type exigencia struct {
	arquivo string
	ok      func(texto string) bool
	motivo  string
}

// contem confere um trecho ignorando caixa e quebras de linha.
func contem(texto, trecho string) bool {
	t := strings.ToLower(strings.Join(strings.Fields(texto), " "))
	return strings.Contains(t, trecho)
}

var ehClasse = func(l Licenca) func(string) bool {
	return func(t string) bool { return Classificar(t) == l }
}

// nativasObrigatorias: toda biblioteca nativa que entra no .exe, com os textos
// de licenca que precisam acompanhar o binario. O texto do MinGW-w64 cita partes
// LGPL (cabecalhos importados do Wine, so declaracoes de compilacao, nao codigo
// ligado), por isso a regra dele e por marcador e nao pela classificacao geral.
var nativasObrigatorias = map[string][]exigencia{
	"libvpx": {
		{"libvpx-LICENSE.txt", ehClasse(BSD), "BSD-3-Clause"},
		{"libvpx-PATENTS.txt", func(t string) bool { return strings.Contains(strings.ToLower(t), "patent") }, "concessao de patentes"},
	},
	"winpthreads": {
		{"winpthreads-COPYING.txt", ehClasse(MIT), "MIT"},
	},
	"libgcc": {
		{"libgcc-COPYING.RUNTIME.txt", TemExcecaoRuntimeGCC, "GCC Runtime Library Exception"},
		{"libgcc-COPYING3.txt", func(t string) bool { return Classificar(t) == Copyleft }, "texto da GPLv3 a que a excecao se refere"},
	},
	"mingw-w64-crt": {
		{"mingw-w64-crt-COPYING.txt", func(t string) bool { return contem(t, "zope public license") }, "ZPL-2.1"},
		{"mingw-w64-crt-COPYING.MinGW-w64-runtime.txt", func(t string) bool {
			return contem(t, "statically linked against the mingw-w64 runtime")
		}, "avisos do runtime MinGW-w64"},
	},
}

func verificarNativas() int {
	fmt.Println("== bibliotecas nativas (licencas/) ==")
	doc, err := os.ReadFile("LICENCAS-TERCEIROS.md")
	if err != nil {
		fmt.Println("ERRO:", err)
		return 1
	}
	falhas := verificarNativasEm(string(doc), "licencas")
	for _, f := range falhas {
		fmt.Println("  FALHA:", f)
	}
	if len(falhas) == 0 {
		fmt.Println("  ok")
	}
	return len(falhas)
}

var arquivoLic = regexp.MustCompile(`[A-Za-z0-9._-]+\.txt`)

// verificarNativasEm confere, para cada biblioteca nativa obrigatoria: a linha
// existe na tabela do documento, cada arquivo exigido esta citado nela, existe
// na pasta e tem o conteudo esperado. Devolve a lista de problemas.
func verificarNativasEm(doc, pasta string) []string {
	var falhas []string
	linhas := map[string]string{} // nome -> linha da tabela
	for _, l := range strings.Split(doc, "\n") {
		l = strings.TrimSpace(l)
		if !strings.HasPrefix(l, "|") {
			continue
		}
		cols := strings.Split(strings.Trim(l, "|"), "|")
		linhas[strings.TrimSpace(strings.ReplaceAll(cols[0], "`", ""))] = l
	}
	nomes := make([]string, 0, len(nativasObrigatorias))
	for n := range nativasObrigatorias {
		nomes = append(nomes, n)
	}
	sort.Strings(nomes)
	for _, nome := range nomes {
		linha, ok := linhas[nome]
		if !ok {
			falhas = append(falhas, nome+": falta a linha na tabela de bibliotecas nativas de LICENCAS-TERCEIROS.md")
			continue
		}
		citados := map[string]bool{}
		for _, a := range arquivoLic.FindAllString(linha, -1) {
			citados[a] = true
		}
		for _, ex := range nativasObrigatorias[nome] {
			if !citados[ex.arquivo] {
				falhas = append(falhas, fmt.Sprintf("%s: o documento nao cita %s", nome, ex.arquivo))
				continue
			}
			b, err := os.ReadFile(filepath.Join(pasta, ex.arquivo))
			switch {
			case err != nil:
				falhas = append(falhas, fmt.Sprintf("%s: falta %s/%s", nome, pasta, ex.arquivo))
			case len(bytes.TrimSpace(b)) == 0:
				falhas = append(falhas, fmt.Sprintf("%s: %s esta vazio", nome, ex.arquivo))
			case !ex.ok(string(b)):
				falhas = append(falhas, fmt.Sprintf("%s: %s nao tem o texto esperado (%s)", nome, ex.arquivo, ex.motivo))
			}
		}
	}
	return falhas
}

// --- Dominio puro ---

// Pacotes do dominio puro: so podem importar a biblioteca padrao (sem rede, SO,
// relogio nem unsafe) e outros pacotes puros do proprio repositorio (nada de
// pion, cgo, Windows).
var dominioPuro = []struct{ dir, pacote string }{
	{"protocolo", "./..."},
	{".", "./agente/taxa"},
	{".", "./agente/imagem"},
}

// Pacotes da biblioteca padrao que ligam o dominio ao mundo de fora.
var stdProibidos = map[string]bool{"net": true, "os": true, "os/exec": true, "syscall": true, "unsafe": true, "time": true}

func ehPuroDoRepo(path string) bool {
	return strings.HasPrefix(path, moduloRaiz+"/protocolo") || strings.HasPrefix(path, moduloRaiz+"/agente/imagem") || strings.HasPrefix(path, moduloRaiz+"/agente/taxa")
}

// avaliarPacotesPuros recebe linhas "importPath|imports separados por espaco|numero de arquivos cgo"
// (so pacotes que nao sao da biblioteca padrao) e devolve os problemas.
func avaliarPacotesPuros(saida string) []string {
	var probs []string
	for _, l := range strings.Split(saida, "\n") {
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		p := strings.SplitN(l, "|", 3)
		if len(p) != 3 {
			continue
		}
		caminho, imports, cgo := p[0], strings.Fields(p[1]), strings.TrimSpace(p[2])
		if !ehPuroDoRepo(caminho) {
			probs = append(probs, "importa pacote externo "+caminho)
			continue
		}
		if cgo != "0" {
			probs = append(probs, caminho+" usa cgo")
		}
		for _, imp := range imports {
			if stdProibidos[imp] {
				probs = append(probs, caminho+" importa "+imp)
			}
		}
	}
	return probs
}

func verificarDominioPuro() int {
	fmt.Println("== dominio puro (sem dependencia externa, cgo, rede, SO, relogio) ==")
	falhas := 0
	for _, d := range dominioPuro {
		// CGO_ENABLED=1: com 0 o go list esconde os arquivos cgo em IgnoredGoFiles.
		out, err := executarGo(d.dir, []string{"GOOS=windows", "CGO_ENABLED=1"}, "list", "-deps", "-f",
			"{{if not .Standard}}{{.ImportPath}}|{{join .Imports \" \"}}|{{len .CgoFiles}}{{end}}", d.pacote)
		if err != nil {
			fmt.Println("ERRO:", err)
			falhas++
			continue
		}
		if probs := avaliarPacotesPuros(out); len(probs) > 0 {
			fmt.Printf("  %s %s: FALHA, %v\n", d.dir, d.pacote, probs)
			falhas++
		} else {
			fmt.Printf("  %s %s: ok\n", d.dir, d.pacote)
		}
	}
	return falhas
}

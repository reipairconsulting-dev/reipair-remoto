package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const docModelo = `# Licencas

| Biblioteca | Uso | Licenca |
|---|---|---|
| github.com/pion/webrtc/v4 (v4.2.29) | WebRTC | MIT |
| github.com/gorilla/websocket (v1.5.3) | ws | BSD |

| Biblioteca | Licenca |
|---|---|
| github.com/pion/{datachannel, dtls/v3, ice/v4, interceptor} | MIT |
| golang.org/x/crypto, golang.org/x/net, golang.org/x/time | BSD |
| github.com/google/uuid | BSD |

Texto solto citando github.com/pion/rtp/v2 fora de tabela.
`

func TestDocumentadoPelaCelulaExata(t *testing.T) {
	ok := []string{
		"github.com/pion/webrtc/v4", "github.com/gorilla/websocket",
		"github.com/pion/datachannel", "github.com/pion/dtls/v3", "github.com/pion/ice/v4", "github.com/pion/interceptor",
		"golang.org/x/crypto", "golang.org/x/net", "golang.org/x/time", "github.com/google/uuid",
	}
	for _, m := range ok {
		if !documentado(docModelo, m) {
			t.Errorf("%s deveria estar documentado", m)
		}
	}
	ruim := []string{
		"github.com/pion/ice",           // sem o /v4
		"github.com/pion/ice-malicioso", // prefixo parecido
		"github.com/pion/ic",
		"github.com/pion/webrtc",    // sem versao
		"github.com/pion/webrtc/v5", // outra versao maior
		"github.com/pion/rtp/v2",    // so aparece em texto solto
		"github.com/pion/datachannel/v9",
		"github.com/google/uuid-evil",
		"evil.com/github.com/google/uuid",
	}
	for _, m := range ruim {
		if documentado(docModelo, m) {
			t.Errorf("%s NAO deveria passar", m)
		}
	}
}

func TestExpandirCelula(t *testing.T) {
	got := expandirCelula("github.com/pion/{a, b/v3}, golang.org/x/net (v1)")
	quer := []string{"github.com/pion/a", "github.com/pion/b/v3", "golang.org/x/net"}
	if len(got) != len(quer) {
		t.Fatalf("%v", got)
	}
	for i := range quer {
		if got[i] != quer[i] {
			t.Errorf("%d: %q != %q", i, got[i], quer[i])
		}
	}
}

func TestAvaliarPacotesPuros(t *testing.T) {
	limpo := moduloRaiz + "/protocolo|encoding/json errors fmt math|0\n" + moduloRaiz + "/agente/taxa||0\n"
	if p := avaliarPacotesPuros(limpo); len(p) != 0 {
		t.Fatalf("dominio limpo nao pode falhar: %v", p)
	}
	for nome, saida := range map[string]string{
		"net":     moduloRaiz + "/protocolo|net fmt|0",
		"os":      moduloRaiz + "/agente/taxa|os|0",
		"os/exec": moduloRaiz + "/agente/imagem|os/exec|0",
		"syscall": moduloRaiz + "/protocolo|syscall|0",
		"unsafe":  moduloRaiz + "/protocolo|unsafe|0",
		"time":    moduloRaiz + "/agente/taxa|time sync|0",
		"cgo":     moduloRaiz + "/agente/imagem|sync|1",
		"externo": "github.com/pion/webrtc/v4|fmt|0",
		"de fora": moduloRaiz + "/agente/vp8|fmt|1",
	} {
		if p := avaliarPacotesPuros(saida); len(p) == 0 {
			t.Errorf("%s: deveria falhar", nome)
		}
	}
	// "sync" e "math" sao permitidos
	if p := avaliarPacotesPuros(moduloRaiz + "/agente/imagem|sync math|0"); len(p) != 0 {
		t.Errorf("sync e math sao puros: %v", p)
	}
}

func escreverLic(t *testing.T, dir string, arqs map[string]string) {
	t.Helper()
	for n, c := range arqs {
		if err := os.WriteFile(filepath.Join(dir, n), []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestNativasDaPastaLicencasDoRepositorio(t *testing.T) {
	doc, err := os.ReadFile("../../LICENCAS-TERCEIROS.md")
	if err != nil {
		t.Fatal(err)
	}
	if f := verificarNativasEm(string(doc), "../../licencas"); len(f) != 0 {
		t.Fatalf("o repositorio deveria estar em dia: %v", f)
	}
}

func TestNativasFalhaQuandoFaltaArquivoOuTextoErrado(t *testing.T) {
	doc, _ := os.ReadFile("../../LICENCAS-TERCEIROS.md")
	dir := t.TempDir()
	// copia tudo e depois estraga
	ents, _ := os.ReadDir("../../licencas")
	for _, e := range ents {
		b, _ := os.ReadFile("../../licencas/" + e.Name())
		escreverLic(t, dir, map[string]string{e.Name(): string(b)})
	}
	if f := verificarNativasEm(string(doc), dir); len(f) != 0 {
		t.Fatalf("copia fiel deveria passar: %v", f)
	}
	os.Remove(filepath.Join(dir, "libvpx-LICENSE.txt"))
	escreverLic(t, dir, map[string]string{
		"winpthreads-COPYING.txt":    "GNU General Public License version 3",
		"libgcc-COPYING.RUNTIME.txt": "   ",
		"mingw-w64-crt-COPYING.txt":  "Todos os direitos reservados",
	})
	f := strings.Join(verificarNativasEm(string(doc), dir), "\n")
	for _, quer := range []string{"falta", "winpthreads", "libgcc-COPYING.RUNTIME.txt esta vazio", "mingw-w64-crt-COPYING.txt"} {
		if !strings.Contains(f, quer) {
			t.Errorf("faltou apontar %q em:\n%s", quer, f)
		}
	}
	// documento sem a biblioteca
	if f := verificarNativasEm("| libvpx | x | BSD | libvpx-LICENSE.txt |", dir); len(f) < 3 {
		t.Errorf("faltam linhas das outras bibliotecas: %v", f)
	}
}

func TestAvaliarTagTeste(t *testing.T) {
	bons := map[string]string{
		"ci.yml":   "run: go test -race -tags reipair_teste ./agente/permanente/...\nrun: go vet -tags reipair_teste ./...\nrun: go build -trimpath -o dist/agente.exe ./agente",
		"teste.sh": "go build -tags reipair_teste -o bin-teste/agente-teste.exe ./agente",
		"t.ps1":    `go build -tags reipair_teste -o .\bin-teste\x.exe ./agente`,
		"a.iss":    `Source: "..\dist\agente.exe"; DestDir: "{app}"`,
	}
	for n, c := range bons {
		if p := avaliarTagTeste(n, c); len(p) != 0 {
			t.Errorf("%s nao deveria falhar: %v", n, p)
		}
	}
	ruins := map[string]string{
		"ci.yml":  "run: go build -tags reipair_teste -o dist/agente.exe ./agente",
		"ci2.yml": "run: go build -tags reipair_teste ./agente",
		"ci3.yml": `run: go build -tags=reipair_teste -o "dist\reipair-servico.exe" ./cmd/reipair-servico`,
		"x.iss":   `Source: "..\bin-teste\agente-teste.exe"; DestDir: "{app}"`,
		"y.iss":   "; compilado com reipair_teste",
		"ci4.yml": "env:\n  GOFLAGS: -tags=reipair_teste\nrun: go build -o dist/agente.exe ./agente",
		"s.ps1":   `$env:GOFLAGS = "-tags=reipair_teste"`,
		"s.sh":    "export GOFLAGS='-tags=reipair_teste -trimpath'",
		"s2.sh":   "go env -w GOFLAGS=-tags=reipair_teste",
	}
	for n, c := range ruins {
		if p := avaliarTagTeste(n, c); len(p) == 0 {
			t.Errorf("%s deveria falhar", n)
		}
	}
}

func TestTagTesteNoRepositorioReal(t *testing.T) {
	for _, a := range []string{"../../.github/workflows/ci.yml", "../../instalador/reipair-remoto.iss"} {
		b, err := os.ReadFile(a)
		if err != nil {
			t.Fatal(err)
		}
		if p := avaliarTagTeste(a, strings.ReplaceAll(string(b), "\r\n", "\n")); len(p) != 0 {
			t.Errorf("%v", p)
		}
	}
}

func TestAmbienteGOFLAGS(t *testing.T) {
	if avaliarAmbienteGOFLAGS("-tags=reipair_teste") == "" || avaliarAmbienteGOFLAGS("-trimpath -tags=a,reipair_teste") == "" {
		t.Error("GOFLAGS com a tag deveria falhar")
	}
	if avaliarAmbienteGOFLAGS("") != "" || avaliarAmbienteGOFLAGS("-trimpath") != "" {
		t.Error("GOFLAGS sem a tag nao deveria falhar")
	}
}

package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Fitness estatica: nenhum teste do agente pode abrir socket fora do loopback nem criar PeerConnection sem o ICE restrito,
// senao o Windows mostra o aviso do Firewall na tela do dono do computador a cada novo .test.exe.

var (
	reEscuta       = regexp.MustCompile(`(?:^|[^A-Za-z0-9_])(?:net\.|\.)?(Listen|ListenUDP|ListenTCP|ListenPacket|ListenMulticastUDP)\(`)
	reNewPC        = regexp.MustCompile(`webrtc\.NewPeerConnection\(`)
	reNewAPI       = regexp.MustCompile(`webrtc\.NewAPI\(`)
	literaisLocais = []string{"127.0.0.1", "[::1]", "localhost"}
)

// arquivosDeTeste lista os *_test.go de agente/** e cmd/** (a pasta do pacote e agente; cmd fica um nivel acima).
func arquivosDeTeste(t *testing.T) []string {
	t.Helper()
	var lista []string
	for _, raiz := range []string{".", filepath.Join("..", "cmd")} {
		if _, err := os.Stat(raiz); err != nil {
			continue
		}
		err := filepath.WalkDir(raiz, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !d.IsDir() && strings.HasSuffix(p, "_test.go") {
				lista = append(lista, p)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(lista) == 0 {
		t.Fatal("nenhum arquivo de teste encontrado")
	}
	return lista
}

// chamada devolve o texto da chamada que comeca em ini (o '(' esta em ini+tam-1), ate o parentese que fecha.
func chamada(src string, ini int) string {
	prof := 0
	for i := ini; i < len(src); i++ {
		switch src[i] {
		case '(':
			prof++
		case ')':
			prof--
			if prof == 0 {
				return src[ini : i+1]
			}
		}
	}
	return src[ini:]
}

func semComentarios(linhas []string) string {
	var b strings.Builder
	for _, l := range linhas {
		if i := strings.Index(l, "//"); i >= 0 && !strings.Contains(l[:i], `"`) {
			l = l[:i]
		}
		b.WriteString(l)
		b.WriteByte('\n')
	}
	return b.String()
}

func TestFitnessRedeNosTestes(t *testing.T) {
	for _, arq := range arquivosDeTeste(t) {
		base := filepath.Base(arq)
		if base == "fitness_rede_test.go" {
			continue
		}
		bruto, err := os.ReadFile(arq)
		if err != nil {
			t.Fatal(err)
		}
		src := semComentarios(strings.Split(strings.ReplaceAll(string(bruto), "\r\n", "\n"), "\n"))

		if reNewPC.MatchString(src) {
			t.Errorf("%s: webrtc.NewPeerConnection( proibido em teste; use webrtc.NewAPI com ajustarICELoopback", arq)
		}
		if reNewAPI.MatchString(src) && !strings.Contains(src, "ajustarICELoopback") {
			t.Errorf("%s: usa webrtc.NewAPI( sem citar ajustarICELoopback", arq)
		}
		// O envelope do loopback repassa enderecos ja validados; ele proprio e coberto por TestICEDosTestesSoNoLoopback.
		if base == "ice_loopback_test.go" {
			continue
		}
		for _, m := range reEscuta.FindAllStringSubmatchIndex(src, -1) {
			ini := m[2]
			linhaIni := strings.LastIndex(src[:ini], "\n") + 1
			if strings.HasPrefix(strings.TrimSpace(src[linhaIni:ini]), "func ") {
				continue // definicao de metodo, nao chamada
			}
			texto := chamada(src, m[1]-1)
			ok := false
			for _, lit := range literaisLocais {
				if strings.Contains(texto, lit) {
					ok = true
					break
				}
			}
			if !ok {
				t.Errorf("%s: %s%s escuta fora de 127.0.0.1, [::1] ou localhost literal", arq, src[ini:m[3]], texto)
			}
		}
	}
}

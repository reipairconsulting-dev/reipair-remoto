package main

// Liberacao no Firewall do Windows (2.3.65.25.19). UMA regra chamada "ReiPair Remoto": ENTRADA, UDP, so para o caminho do proprio executavel,
// perfis Privado e Publico. Nao ha regra de entrada TCP nem de saida: a saida do Windows ja e permitida por padrao e o programa nao escuta em TCP.
// Nada aqui passa por shell: o netsh e chamado (por caminho absoluto) com argumentos separados e o unico texto variavel e o caminho do executavel,
// que vem do sistema (os.Executable), nunca de fora. Apagar e verificar sempre incluem o caminho, para a copia portatil e a instalada nao
// apagarem as regras uma da outra.

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

const (
	nomeRegraFirewall = "ReiPair Remoto"
	flagLiberarFW     = "--liberar-firewall"
	arquivoFWPergunta = "firewall.json"
)

func caminhoValidoParaFirewall(exe string) error {
	if !filepath.IsAbs(exe) || strings.ContainsAny(exe, "\"\r\n\x00") {
		return errors.New("caminho do executavel invalido")
	}
	return nil
}

// argsCriarRegra monta os argumentos do netsh para a regra de ENTRADA UDP deste executavel, perfis Privado e Publico.
func argsCriarRegra(exe string) ([]string, error) {
	if err := caminhoValidoParaFirewall(exe); err != nil {
		return nil, err
	}
	return []string{"advfirewall", "firewall", "add", "rule",
		"name=" + nomeRegraFirewall, "dir=in", "action=allow", "program=" + exe,
		"protocol=UDP", "profile=private,public", "enable=yes"}, nil
}

// argsRemoverRegras apaga so as regras com o nome fixo E o caminho deste executavel (antes de criar, para nunca duplicar; e na desinstalacao).
func argsRemoverRegras(exe string) ([]string, error) {
	if err := caminhoValidoParaFirewall(exe); err != nil {
		return nil, err
	}
	return []string{"advfirewall", "firewall", "delete", "rule", "name=" + nomeRegraFirewall, "program=" + exe}, nil
}

func argsMostrarRegras() []string {
	return []string{"advfirewall", "firewall", "show", "rule", "name=" + nomeRegraFirewall, "verbose"}
}

// regraCobre le a saida de "show rule ... verbose" (em qualquer idioma: o campo do caminho termina em ".exe" e e comparado sem diferenciar
// maiusculas) e diz se ha regra para o executavel. Sem regra alguma o netsh devolve texto sem caminhos: falso.
func regraCobre(saida, exe string) bool {
	alvo := strings.ToLower(filepath.Clean(exe))
	for _, l := range strings.Split(strings.ReplaceAll(saida, "\r", ""), "\n") {
		i := strings.Index(l, ":")
		if i < 0 {
			continue
		}
		v := strings.ToLower(filepath.Clean(strings.TrimSpace(l[i+1:])))
		if strings.HasSuffix(v, ".exe") && v == alvo {
			return true
		}
	}
	return false
}

// ---- "ja perguntei" (no portatil o programa nao insiste a cada abertura) ----

type estadoFirewall struct {
	Perguntou bool   `json:"perguntou"`
	Exe       string `json:"exe"` // a pergunta vale para este caminho; se o exe mudar de lugar, pergunta de novo
}

func jaPerguntouFirewall(pasta, exe string) bool {
	b, err := os.ReadFile(filepath.Join(pasta, arquivoFWPergunta))
	if err != nil {
		return false
	}
	var e estadoFirewall
	if json.Unmarshal(b, &e) != nil {
		return false
	}
	return e.Perguntou && strings.EqualFold(filepath.Clean(e.Exe), filepath.Clean(exe))
}

func marcarPerguntouFirewall(pasta, exe string) error {
	b, _ := json.Marshal(estadoFirewall{Perguntou: true, Exe: exe})
	return os.WriteFile(filepath.Join(pasta, arquivoFWPergunta), b, 0o600)
}

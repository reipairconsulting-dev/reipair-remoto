package main

import (
	"path/filepath"
	"strings"
	"testing"
)

const exeFW = `C:\Users\Fulano\ReiPairRemoto.exe`

// So existe UMA regra: ENTRADA, UDP, presa ao programa, perfis Privado e Publico. Nada de entrada TCP nem de regra de saida (2.3.65.25.19 item 1).
func TestRegraDoFirewallEUmaSoDeEntradaUDPPresaAoPrograma(t *testing.T) {
	a, err := argsCriarRegra(exeFW)
	if err != nil {
		t.Fatal(err)
	}
	j := strings.Join(a, " ")
	for _, p := range []string{"name=ReiPair Remoto", "dir=in", "action=allow", "protocol=UDP", "program=" + exeFW, "profile=private,public", "enable=yes"} {
		if !strings.Contains(j, p) {
			t.Errorf("falta %q em %v", p, a)
		}
	}
	for _, proibido := range []string{"dir=out", "protocol=TCP", "profile=domain", "profile=any"} {
		if strings.Contains(j, proibido) {
			t.Errorf("nao pode ter %q: %v", proibido, a)
		}
	}
	if a[0] != "advfirewall" || strings.ContainsAny(j, "&|<>") {
		t.Errorf("argumentos inesperados: %v", a)
	}
}

// A regra e apagada pelo nome E pelo caminho: a copia portatil e a instalada nao apagam as regras uma da outra.
func TestApagarRegraUsaNomeECaminho(t *testing.T) {
	r, err := argsRemoverRegras(exeFW)
	if err != nil {
		t.Fatal(err)
	}
	j := strings.Join(r, " ")
	if !strings.Contains(j, "name=ReiPair Remoto") || !strings.Contains(j, "program="+exeFW) || r[2] != "delete" {
		t.Fatalf("apagar pelo nome e pelo caminho: %v", r)
	}
	outro, _ := argsRemoverRegras(`C:\Program Files\ReiPair Remoto\ReiPairRemoto.exe`)
	if strings.Join(outro, " ") == j {
		t.Fatal("caminhos diferentes apagam regras diferentes")
	}
	if _, err := argsRemoverRegras("relativo.exe"); err == nil {
		t.Fatal("apagar sem caminho absoluto nunca (apagaria as regras de todos)")
	}
}

func TestArgsDoFirewallRecusamEntradaRuim(t *testing.T) {
	for _, exe := range []string{"", "relativo.exe", `C:\a" & calc & "b.exe`, "C:\a\nb.exe"} {
		if _, err := argsCriarRegra(exe); err == nil {
			t.Errorf("caminho %q deveria ser recusado", exe)
		}
		if _, err := argsRemoverRegras(exe); err == nil {
			t.Errorf("apagar com caminho %q deveria ser recusado", exe)
		}
	}
}

func TestRegraCobreOCaminhoDoExecutavel(t *testing.T) {
	bloco := "Rule Name: ReiPair Remoto\r\n----\r\nProgram: " + exeFW + "\r\nAction: Allow\r\n\r\n"
	if !regraCobre(bloco, strings.ToLower(exeFW)) {
		t.Fatal("a regra do caminho (sem diferenciar maiusculas)")
	}
	if regraCobre(bloco, `C:\Outro\ReiPairRemoto.exe`) {
		t.Fatal("regra de outro caminho nao vale")
	}
	if regraCobre("No rules match the specified criteria.", exeFW) {
		t.Fatal("sem regra")
	}
}

func TestJaPerguntouFirewallPorCaminho(t *testing.T) {
	pasta := t.TempDir()
	if jaPerguntouFirewall(pasta, exeFW) {
		t.Fatal("nunca perguntou")
	}
	if err := marcarPerguntouFirewall(pasta, exeFW); err != nil {
		t.Fatal(err)
	}
	if !jaPerguntouFirewall(pasta, exeFW) {
		t.Fatal("perguntou: nao insiste")
	}
	if jaPerguntouFirewall(pasta, filepath.Join(`C:\Outra`, "ReiPairRemoto.exe")) {
		t.Fatal("outro caminho pergunta de novo")
	}
}

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/reipair/reipair-remoto/agente/permanente/dispositivo"
)

// Lojas e tecnicos que ja foram ACEITOS neste computador (R3b, 2.3.65.25). So entra aqui o que o servidor assinou e o dono aceitou (o pedido e
// conferido contra a chave publica fixa no binario ANTES da janela Aceitar/Recusar): nunca texto do navegador do tecnico nem do Worker.
// Fica no perfil do usuario (aceitos.json, mesma pasta e mesma protecao do registro.json). So a tela le; nada disso sai do computador.

const (
	aceitosMax      = 10 // lista curta e simples: as 10 mais recentes
	aceitosTextoMax = 80 // o servidor ja limita a 80; defesa se o arquivo for editado
)

type aceito struct {
	Loja    string `json:"loja"`
	Tecnico string `json:"tecnico"`
	Quando  int64  `json:"quando"` // segundos Unix do ultimo aceite
}

func arquivoAceitos(pasta string) string { return filepath.Join(pasta, "aceitos.json") }

// limparTexto tira caracteres de controle e corta no tamanho maximo (em runas).
func limparTexto(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > aceitosTextoMax {
		s = string(r[:aceitosTextoMax])
	}
	return s
}

// lerAceitos devolve a lista (mais recente primeiro). Arquivo ausente, estragado ou editado vira lista vazia ou so as linhas validas.
func lerAceitos(pasta string) []aceito {
	b, err := os.ReadFile(arquivoAceitos(pasta))
	if err != nil {
		return nil
	}
	var l []aceito
	if json.Unmarshal(b, &l) != nil {
		return nil
	}
	var ok []aceito
	for _, a := range l {
		a.Loja, a.Tecnico = limparTexto(a.Loja), limparTexto(a.Tecnico)
		if a.Loja != "" && a.Tecnico != "" && len(ok) < aceitosMax {
			ok = append(ok, a)
		}
	}
	return ok
}

// mesclarAceito poe (loja, tecnico) no topo; a mesma dupla so aparece uma vez (com a data do ultimo aceite). Pura: sem disco.
func mesclarAceito(l []aceito, loja, tecnico string, agora time.Time) []aceito {
	n := aceito{Loja: limparTexto(loja), Tecnico: limparTexto(tecnico), Quando: agora.Unix()}
	if n.Loja == "" || n.Tecnico == "" {
		return l
	}
	r := []aceito{n}
	for _, a := range l {
		if a.Loja == n.Loja && a.Tecnico == n.Tecnico {
			continue
		}
		r = append(r, a)
	}
	if len(r) > aceitosMax {
		r = r[:aceitosMax]
	}
	return r
}

// registrarAceito grava o aceite e devolve a lista nova. Falha de disco nao derruba a sessao: a lista so deixa de crescer.
func registrarAceito(pasta, loja, tecnico string, agora time.Time) []aceito {
	l := mesclarAceito(lerAceitos(pasta), loja, tecnico, agora)
	if b, err := json.Marshal(l); err == nil {
		_ = dispositivo.GravarRestrito(arquivoAceitos(pasta), b, nil)
	}
	return l
}

// linhasAceitos monta o texto da janela: "Loja X, tecnico Fulano (29/11/2026)".
func linhasAceitos(l []aceito) []string {
	var r []string
	for _, a := range l {
		r = append(r, a.Loja+", técnico "+a.Tecnico+" ("+time.Unix(a.Quando, 0).Format("02/01/2006")+")")
	}
	return r
}

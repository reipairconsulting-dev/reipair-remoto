//go:build reipair_teste

package destinos

import (
	"net/url"
	"os"
)

// LoopbackPermitido e verdadeiro so com `-tags reipair_teste`. NUNCA use esta tag no
// binario que vai para o cliente (o gate `fitness` confere o CI e o roteiro avisa).
func LoopbackPermitido() bool { return true }

// ParaTeste aponta tudo para um servidor local, ex.: http://127.0.0.1:8788.
func ParaTeste(base string) Destinos {
	u, _ := url.Parse(base)
	ws := "ws://" + u.Host
	return Destinos{APIBase: base + CaminhoAPI, PresencaURL: ws + CaminhoPres, SinalURL: ws + CaminhoSala}
}

// Efetivos: em build de teste, REIPAIR_TESTE_BASE=http://127.0.0.1:porta troca os destinos.
func Efetivos() Destinos {
	if b := os.Getenv("REIPAIR_TESTE_BASE"); b != "" {
		return ParaTeste(b)
	}
	return Producao()
}

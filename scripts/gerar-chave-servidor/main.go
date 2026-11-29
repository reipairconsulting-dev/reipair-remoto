// Gera o par Ed25519 do SERVIDOR do ReiPair Remoto (2.3.65.25, D7). A chave PRIVADA e gravada num arquivo FORA do
// repositorio (nunca impressa); a PUBLICA vai para agente/permanente/servidor/chaves.go (constante no binario).
// O agente principal sobe a privada como secret REMOTO_SERVIDOR_CHAVE_PRIVADA das Edge Functions
// (conteudo do arquivo: semente de 32 bytes em base64url). Nunca sobrescreve sem -forcar (trocar a chave
// invalida todos os binarios ja distribuidos; use o kid seguinte).
//
//	go run ./scripts/gerar-chave-servidor [-kid s1] -saida <arquivo> [-go agente/permanente/servidor/chaves.go] [-forcar]
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func main() {
	kid := flag.String("kid", "s1", "identificador da chave")
	saida := flag.String("saida", "", "OBRIGATORIO: arquivo da chave privada (fora do repositorio)")
	goArq := flag.String("go", filepath.Join("agente", "permanente", "servidor", "chaves.go"), "arquivo Go com a chave publica")
	forcar := flag.Bool("forcar", false, "sobrescreve")
	flag.Parse()
	if strings.TrimSpace(*saida) == "" {
		fmt.Fprintln(os.Stderr, "erro: informe -saida <arquivo> (fora do repositorio); nao ha caminho padrao")
		os.Exit(2)
	}
	if _, err := os.Stat(*saida); err == nil && !*forcar {
		fmt.Fprintln(os.Stderr, "a chave privada ja existe; nada foi alterado (use -forcar so se for trocar de verdade)")
		os.Exit(1)
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		fmt.Fprintln(os.Stderr, "erro:", err)
		os.Exit(1)
	}
	if err := os.MkdirAll(filepath.Dir(*saida), 0o700); err != nil {
		fmt.Fprintln(os.Stderr, "erro:", err)
		os.Exit(1)
	}
	semente := base64.RawURLEncoding.EncodeToString(priv.Seed())
	if err := os.WriteFile(*saida, []byte(semente+"\n"), 0o600); err != nil {
		fmt.Fprintln(os.Stderr, "erro:", err)
		os.Exit(1)
	}
	p := base64.RawURLEncoding.EncodeToString(pub)
	codigo := fmt.Sprintf(`// Codigo GERADO por scripts/gerar-chave-servidor. So a chave PUBLICA do servidor fica aqui (fixa no binario);
// a privada vive so no segredo REMOTO_SERVIDOR_CHAVE_PRIVADA das Edge Functions.
package servidor

// KidAtual e a chave que o servidor usa para assinar hoje.
const KidAtual = %q

// Publicas: kid -> chave publica Ed25519 (base64url sem preenchimento). Para trocar a chave, acrescente a nova
// ANTES de o servidor passar a assinar com ela (o binario leva a atual e a proxima).
var Publicas = map[string]string{
	%q: %q,
}
`, *kid, *kid, p)
	if err := os.WriteFile(*goArq, []byte(codigo), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "erro:", err)
		os.Exit(1)
	}
	fmt.Printf("chave privada gravada em %s (conteudo nao exibido)\nchave publica (kid %s): %s\n", *saida, *kid, p)
}

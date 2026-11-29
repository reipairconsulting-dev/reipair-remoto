// Release do cliente em UM arquivo so (como o AnyDesk): dist/ReiPairRemoto.exe, sem zip e sem DLL ao lado. Este comando confere que o .exe existe e grava
// dist/SHA256SUMS.txt com o SHA-256 dele (e do reipair-servico.exe, se estiver na pasta; o servico so entra no cliente na etapa R7). Uso (depois de compilar):
//
//	go build -trimpath -buildvcs=false -ldflags "-s -w -H=windowsgui -extldflags=-static" -o dist/ReiPairRemoto.exe ./agente
//	go run ./scripts/release [pasta-dist]
//
// Os textos de licenca das bibliotecas nativas continuam em licencas/ (e em LICENCAS-TERCEIROS.md); a pagina de downloads do ReiPairSyS os referencia.
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const nomeCliente = "ReiPairRemoto.exe"

func main() {
	dist := "dist"
	if len(os.Args) > 1 {
		dist = os.Args[1]
	}
	if err := gerar(dist); err != nil {
		fmt.Fprintln(os.Stderr, "erro:", err)
		os.Exit(1)
	}
}

func gerar(dist string) error {
	nomes := []string{nomeCliente}
	if _, err := os.Stat(filepath.Join(dist, "reipair-servico.exe")); err == nil {
		nomes = append(nomes, "reipair-servico.exe")
	}
	var linhas []string
	for _, n := range nomes {
		h, err := hashArquivo(filepath.Join(dist, n))
		if err != nil {
			return err
		}
		linhas = append(linhas, h+"  "+n)
	}
	return os.WriteFile(filepath.Join(dist, "SHA256SUMS.txt"), []byte(strings.Join(linhas, "\n")+"\n"), 0o644)
}

func hashArquivo(caminho string) (string, error) {
	f, err := os.Open(caminho)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

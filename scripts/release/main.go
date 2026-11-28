// Empacota o release do cliente de forma REPRODUZIVEL: dist/ReiPairRemoto-agente.zip (agente.exe, LEIAME.txt,
// licencas/) com data fixa, ordem fixa e sem metadados da maquina, e dist/SHA256SUMS.txt com o SHA-256 de
// agente.exe, reipair-servico.exe e do zip. Uso (depois de compilar com -trimpath -buildvcs=false):
//
//	go run ./scripts/release [pasta-dist]
package main

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

var dataFixa = time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC)

type entrada struct{ origem, destino string }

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
	ents := []entrada{{filepath.Join(dist, "agente.exe"), "agente.exe"}, {filepath.Join(dist, "LEIAME-cliente.txt"), "LEIAME.txt"}}
	lic, err := os.ReadDir(filepath.Join(dist, "licencas"))
	if err != nil {
		return err
	}
	for _, f := range lic {
		if !f.IsDir() {
			ents = append(ents, entrada{filepath.Join(dist, "licencas", f.Name()), "licencas/" + f.Name()})
		}
	}
	sort.Slice(ents, func(i, j int) bool { return ents[i].destino < ents[j].destino })
	zipPath := filepath.Join(dist, "ReiPairRemoto-agente.zip")
	if err := escreverZip(zipPath, ents); err != nil {
		return err
	}
	var linhas []string
	for _, n := range []string{"agente.exe", "reipair-servico.exe", "ReiPairRemoto-agente.zip"} {
		h, err := hashArquivo(filepath.Join(dist, n))
		if err != nil {
			return err
		}
		linhas = append(linhas, h+"  "+n)
	}
	return os.WriteFile(filepath.Join(dist, "SHA256SUMS.txt"), []byte(strings.Join(linhas, "\n")+"\n"), 0o644)
}

func escreverZip(caminho string, ents []entrada) error {
	f, err := os.Create(caminho)
	if err != nil {
		return err
	}
	defer f.Close()
	zw := zip.NewWriter(f)
	for _, e := range ents {
		src, err := os.Open(e.origem)
		if err != nil {
			return err
		}
		cab := &zip.FileHeader{Name: e.destino, Method: zip.Deflate, Modified: dataFixa}
		cab.SetMode(0o644)
		w, err := zw.CreateHeader(cab)
		if err == nil {
			_, err = io.Copy(w, src)
		}
		src.Close()
		if err != nil {
			return err
		}
	}
	if err := zw.Close(); err != nil {
		return err
	}
	return f.Close()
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

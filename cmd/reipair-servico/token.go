package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// O token do convite NAO vai por argumento (a linha de comando de um processo e visivel a outros processos e fica
// em log de auditoria): o instalador grava um arquivo temporario e passa so o CAMINHO em -token-arquivo. O
// "configurar" le o arquivo e o APAGA na hora, antes de abrir o terminal (a senha vem do console).

const tokenMax = 256

var errTokenInvalido = errors.New("token do convite ausente ou invalido (so letras, numeros e - _ . ~)")

// validarToken confere o conteudo lido (primeira linha, aparada).
func validarToken(bruto string) (string, error) {
	if i := strings.IndexAny(bruto, "\r\n"); i >= 0 {
		bruto = bruto[:i]
	}
	t := strings.TrimSpace(bruto)
	if t == "" || len(t) > tokenMax {
		return "", errTokenInvalido
	}
	for _, c := range t {
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || strings.ContainsRune("-_.~", c)
		if !ok {
			return "", errTokenInvalido
		}
	}
	return t, nil
}

// lerTokenArquivo le e apaga o arquivo do token. Recusa caminho relativo, o que nao e arquivo comum, link
// simbolico ou ponto de reanalise (junction) e arquivo grande. O arquivo e apagado em QUALQUER desfecho depois
// de aberto (inclusive token invalido), para o token nunca ficar em disco.
func lerTokenArquivo(caminho string) (string, error) {
	if !filepath.IsAbs(caminho) {
		return "", errors.New("-token-arquivo exige caminho absoluto")
	}
	caminho = filepath.Clean(caminho)
	if reparse, err := ehPontoDeReanalise(caminho); err != nil {
		return "", fmt.Errorf("arquivo do token: %w", err)
	} else if reparse {
		return "", errors.New("arquivo do token recusado: e um link ou ponto de reanalise")
	}
	st, err := os.Lstat(caminho)
	if err != nil {
		return "", fmt.Errorf("arquivo do token: %w", err)
	}
	if !st.Mode().IsRegular() {
		return "", errors.New("arquivo do token recusado: nao e um arquivo comum")
	}
	f, err := os.Open(caminho)
	if err != nil {
		return "", fmt.Errorf("arquivo do token: %w", err)
	}
	dados, errLer := io.ReadAll(io.LimitReader(f, tokenMax+16))
	_ = f.Close()
	if errRem := os.Remove(caminho); errRem != nil && errLer == nil {
		return "", fmt.Errorf("nao consegui apagar o arquivo do token: %w", errRem)
	}
	if errLer != nil {
		return "", errLer
	}
	return validarToken(string(dados))
}

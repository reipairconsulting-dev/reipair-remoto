//go:build !windows

package main

import (
	"errors"
	"io"
)

// Fora do Windows nao ha ajudante de tela segura.
func abrirCanalAjudante() (io.ReadWriteCloser, error) {
	return nil, errors.New("ajudante so existe no Windows")
}

func rodarAjudanteSeguro() int { return 2 }

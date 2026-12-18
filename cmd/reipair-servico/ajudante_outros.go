//go:build !windows

package main

import "errors"

func sidDoProcessoAtual() (string, error) { return "", errors.New("so existe no Windows") }

func caminhoRegistroDoUsuario() (string, error) { return "", errors.New("so existe no Windows") }

//go:build !windows

package main

import "errors"

// Fora do Windows (so desenvolvimento e testes) nao ha inicio automatico.
type inicioNulo struct{}

func novoInicioAutomatico() InicioAutomatico { return inicioNulo{} }

func (inicioNulo) Ligado() bool { return false }
func (inicioNulo) Ligar() error {
	return errors.New("o início junto com o Windows só existe no Windows")
}
func (inicioNulo) Desligar() error { return nil }

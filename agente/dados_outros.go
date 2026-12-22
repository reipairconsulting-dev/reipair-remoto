//go:build !windows

package main

// novoCanalDados: so ha area de transferencia no Windows; sem ele o tecnico nao recebe o "ola" e a pagina nao oferece copiar e colar.
func novoCanalDados(func(bool, []byte) error) canalDados { return nil }

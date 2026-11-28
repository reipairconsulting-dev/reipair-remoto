//go:build !windows

package main

// confirmarPareamentoLocal: sem janela nativa fora do Windows, nunca permite.
func confirmarPareamentoLocal(string) bool { return false }

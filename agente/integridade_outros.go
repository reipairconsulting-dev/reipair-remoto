//go:build !windows

package main

// Fora do Windows nao ha UIPI: o SendInput local sempre serve.
func janelaElevadaParaOPrograma() bool { return false }

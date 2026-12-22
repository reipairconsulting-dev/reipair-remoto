package main

import (
	"log"

	"github.com/reipair/reipair-remoto/agente/dados"
)

// novoCanalDados liga copiar, colar e arquivos (0.8.0) a area de transferencia e a pasta Downloads do usuario que roda o PROGRAMA. Nunca roda no backend SYSTEM.
func novoCanalDados(enviar func(binario bool, quadro []byte) error) canalDados {
	g := dados.Novo(dados.Config{Area: dados.AreaDoWindows{}, Pasta: dados.PastaDownloads, Enviar: enviar, MarcarInternet: dados.MarcarInternet, Registrar: log.Printf})
	g.Ola()
	return g
}

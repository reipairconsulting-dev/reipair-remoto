//go:build !windows

package main

import "github.com/reipair/reipair-remoto/agente/ajudante"

// Fora do Windows nao ha area de trabalho segura: sempre a comum.
func observarDesktopEntrada() ajudante.Desktop { return ajudante.DesktopPadrao }

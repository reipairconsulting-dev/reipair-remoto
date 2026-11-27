//go:build !windows

package main

import "github.com/reipair/reipair-remoto/agente/imagem"

type leitorCursor struct{}

func novoLeitorCursor() *leitorCursor { return &leitorCursor{} }

// Ler: fora do Windows ainda nao ha leitura do ponteiro (E11/E12).
func (*leitorCursor) Ler() (estadoCursor, *imagem.Sprite) { return estadoCursor{}, nil }

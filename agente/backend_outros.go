//go:build !windows

package main

import (
	"errors"
	"io"
	"log"
)

// Fora do Windows nao ha backend SYSTEM nem porteiro.

func rodarBackend(config) int {
	log.Print("o backend SYSTEM so existe no Windows")
	return saidaBackendSemSystem
}

var errSemPorteiro = errors.New("o porteiro do servico so existe no Windows")

func abrirCanalPorteiro() (io.ReadWriteCloser, error) { return nil, errSemPorteiro }

func abrirCanalDoBackend(string, uint32) (io.ReadWriteCloser, error) { return nil, errSemPorteiro }

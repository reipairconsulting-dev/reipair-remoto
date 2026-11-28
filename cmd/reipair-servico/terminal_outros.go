//go:build !windows

package main

import "errors"

type terminalConsole struct{}

var errSoWindows = errors.New("o acesso permanente so existe no Windows")

func novoTerminal() (*terminalConsole, func(), error) { return nil, nil, errSoWindows }

func (*terminalConsole) Escrever(string)                 {}
func (*terminalConsole) LerLinha(string) (string, error) { return "", errSoWindows }
func (*terminalConsole) LerSenha(string) (string, error) { return "", errSoWindows }

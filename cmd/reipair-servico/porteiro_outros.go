//go:build !windows

package main

import "errors"

func conferirClientePorteiro(string) func(pid, sessaoConsole uint32) error {
	return func(uint32, uint32) error { return errors.New("so existe no Windows") }
}

//go:build !windows

package main

import "os"

func ehPontoDeReanalise(caminho string) (bool, error) {
	st, err := os.Lstat(caminho)
	if err != nil {
		return false, err
	}
	return st.Mode()&os.ModeSymlink != 0, nil
}

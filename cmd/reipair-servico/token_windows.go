//go:build windows

package main

import "golang.org/x/sys/windows"

// ehPontoDeReanalise diz se o caminho (ou o arquivo final) e link simbolico, junction ou outro ponto de reanalise.
func ehPontoDeReanalise(caminho string) (bool, error) {
	p, err := windows.UTF16PtrFromString(caminho)
	if err != nil {
		return false, err
	}
	a, err := windows.GetFileAttributes(p)
	if err != nil {
		return false, err
	}
	return a&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0, nil
}

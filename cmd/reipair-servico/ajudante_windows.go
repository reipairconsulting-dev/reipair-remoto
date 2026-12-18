//go:build windows

package main

import (
	"path/filepath"

	"golang.org/x/sys/windows"
)

// sidDoProcessoAtual e o SID do usuario do token deste processo (o administrador que elevou).
func sidDoProcessoAtual() (string, error) {
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return "", err
	}
	return u.User.Sid.String(), nil
}

// caminhoRegistroDoUsuario e %LOCALAPPDATA%\ReiPair\Remoto\registro.json do usuario do token (SHGetKnownFolderPath, nao variavel de ambiente), o mesmo lugar
// que o programa usa (agente/modo_computador.go: pastaDados).
func caminhoRegistroDoUsuario() (string, error) {
	base, err := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, windows.KF_FLAG_DEFAULT)
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "ReiPair", "Remoto", "registro.json"), nil
}

//go:build windows

package main

import (
	"golang.org/x/sys/windows/registry"
)

// "Iniciar o ReiPair Remoto junto com o Windows" (2.3.65.25.8 item 7): entrada em HKCU\Software\Microsoft\Windows\CurrentVersion\Run. E por usuario,
// nao pede administrador e o programa sobe so depois do login, aberto minimizado (-minimizado).
const (
	chaveRun = `Software\Microsoft\Windows\CurrentVersion\Run`
	nomeRun  = "ReiPairRemoto"
)

type inicioRegistro struct{}

func novoInicioAutomatico() InicioAutomatico {
	if noPacote() {
		return inicioPacote{tarefaWinRT{}} // Store: startupTask do manifesto, nada no registro
	}
	return inicioRegistro{}
}

func (inicioRegistro) Ligado() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, chaveRun, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	v, _, err := k.GetStringValue(nomeRun)
	return err == nil && v != ""
}

func (inicioRegistro) Ligar() error {
	exe, err := caminhoDoPrograma()
	if err != nil {
		return err
	}
	k, _, err := registry.CreateKey(registry.CURRENT_USER, chaveRun, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	return k.SetStringValue(nomeRun, linhaInicio(exe))
}

func (inicioRegistro) Desligar() error {
	k, err := registry.OpenKey(registry.CURRENT_USER, chaveRun, registry.SET_VALUE)
	if err != nil {
		return nil // chave ausente: nada ligado
	}
	defer k.Close()
	if err := k.DeleteValue(nomeRun); err != nil && err != registry.ErrNotExist {
		return err
	}
	return nil
}

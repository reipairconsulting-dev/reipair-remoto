//go:build windows

package main

import (
	"errors"

	"golang.org/x/sys/windows"
)

// instanciaUnica garante UM ReiPair Remoto por sessao do Windows (0.6.0): a copia portatil e a instalada nao respondem ao mesmo tempo (as duas usam a mesma
// identidade e a mesma presenca no servidor). Devolve false se ja ha outra instancia nesta sessao. O mutex vive ate o processo acabar.
func instanciaUnica() bool {
	nome, err := windows.UTF16PtrFromString(`Local\ReiPairRemoto-Agente-v1`)
	if err != nil {
		return true
	}
	h, err := windows.CreateMutex(nil, false, nome)
	if err != nil {
		if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
			if h != 0 {
				windows.CloseHandle(h)
			}
			return false
		}
		return true // nao conseguiu criar: nao trava o programa por causa disto
	}
	return true
}

func avisarJaAberto() {
	t, _ := windows.UTF16PtrFromString("O ReiPair Remoto já está aberto neste computador (veja o ícone perto do relógio). Esta cópia será fechada para não haver dois programas respondendo.")
	ti, _ := windows.UTF16PtrFromString("ReiPair Remoto")
	_, _ = windows.MessageBox(0, t, ti, windows.MB_OK|windows.MB_ICONINFORMATION|windows.MB_SETFOREGROUND)
}

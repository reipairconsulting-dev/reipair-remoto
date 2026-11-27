//go:build windows

package main

import (
	"time"

	"golang.org/x/sys/windows"
)

// cpuProcesso devolve o tempo de CPU (usuario + kernel) consumido pelo processo.
func cpuProcesso() time.Duration {
	var criado, saiu, kernel, usuario windows.Filetime
	if err := windows.GetProcessTimes(windows.CurrentProcess(), &criado, &saiu, &kernel, &usuario); err != nil {
		return 0
	}
	// Filetime em unidades de 100 ns.
	total := (uint64(kernel.HighDateTime)<<32 | uint64(kernel.LowDateTime)) + (uint64(usuario.HighDateTime)<<32 | uint64(usuario.LowDateTime))
	return time.Duration(total * 100)
}

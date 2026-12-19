//go:build windows

package main

import (
	"image"
	"time"
)

// novaCapturaSistema e o capturador do backend SYSTEM: anexa A THREAD ATUAL (a goroutine de captura, presa a ela por runtime.LockOSThread em cicloCaptura)
// a area de trabalho de entrada e cria a duplicacao dela. Um anexador novo por rodada: a rodada seguinte pode estar em outra thread.
func novaCapturaSistema(bounds image.Rectangle, monitor int) (Capturador, error) {
	a := &anexadorDesktop{}
	return novaCapturaDoDesktop(
		func() (string, error) {
			if err := a.AnexarBackend(); err != nil {
				return "", err
			}
			return a.Anexado(), nil
		},
		func() string { n, _ := lerDesktopEntrada(); return n },
		func() (Capturador, error) { return novaCaptura("dxgi", bounds, monitor) }, // DXGI; cai sozinho para GDI se a duplicacao falhar
		time.Now,
	)
}

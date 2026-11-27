//go:build !windows

package main

import (
	"errors"
	"image"
)

func novaCapturaGDI(image.Rectangle) (Capturador, error) {
	return nil, errors.New("captura GDI so existe no Windows; use -captura kbinani")
}

func novaCapturaDXGI(image.Rectangle, int) (Capturador, error) {
	return nil, errors.New("DXGI so existe no Windows; use -captura kbinani")
}

//go:build !windows

package main

import (
	"errors"
	"image"
)

func novaCapturaSistema(image.Rectangle, int) (Capturador, error) {
	return nil, errors.New("a captura do backend SYSTEM so existe no Windows")
}

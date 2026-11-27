package main

import (
	"errors"
	"image"

	"github.com/kbinani/screenshot"
)

// Capturador entrega os pixels do monitor. O slice devolvido so vale ate a
// proxima chamada.
type Capturador interface {
	Capturar() (pix []byte, stride int, bgra bool, err error)
	Fechar()
}

// capturaKbinani usa github.com/kbinani/screenshot (MIT): simples e portavel,
// mas aloca a cada quadro e passa por GetDIBits.
type capturaKbinani struct{ bounds image.Rectangle }

func (c capturaKbinani) Capturar() ([]byte, int, bool, error) {
	img, err := screenshot.CaptureRect(c.bounds)
	if err != nil {
		return nil, 0, false, err
	}
	return img.Pix, img.Stride, false, nil
}
func (capturaKbinani) Fechar() {}

func novaCaptura(modo string, bounds image.Rectangle, monitor int) (Capturador, error) {
	switch modo {
	case "dxgi":
		return novaCapturaDXGI(bounds, monitor)
	case "kbinani":
		return capturaKbinani{bounds}, nil
	case "gdi":
		return novaCapturaGDI(bounds)
	}
	return nil, errors.New("modo de captura desconhecido: " + modo)
}

//go:build windows

package main

import (
	"errors"
	"image"
	"unsafe"

	"github.com/kirides/go-d3d/d3d11"
	"github.com/kirides/go-d3d/outputduplication"
)

// capturaDXGI usa DXGI Desktop Duplication (github.com/kirides/go-d3d, MIT):
// a GPU entrega so quadros que mudaram e a copia para a CPU e uma so. Sem
// quadro novo, devolve o buffer anterior sem erro.
type capturaDXGI struct {
	disp *d3d11.ID3D11Device
	ctx  *d3d11.ID3D11DeviceContext
	dup  *outputduplication.OutputDuplicator
	w, h int
	buf  []byte
	temQ bool
}

func novaCapturaDXGI(b image.Rectangle, monitor int) (Capturador, error) {
	dev, ctx, err := d3d11.NewD3D11Device()
	if err != nil {
		return nil, err
	}
	dup, err := outputduplication.NewIDXGIOutputDuplication(dev, ctx, uint(monitor))
	if err != nil {
		return nil, err
	}
	return &capturaDXGI{disp: dev, ctx: ctx, dup: dup, w: b.Dx(), h: b.Dy(), buf: make([]byte, b.Dx()*b.Dy()*4)}, nil
}

func (c *capturaDXGI) Capturar(espera int) ([]byte, int, bool, bool, error) {
	unmap, rect, size, err := c.dup.Snapshot(uint(espera))
	if err != nil {
		if errors.Is(err, outputduplication.ErrNoImageYet) {
			if c.temQ {
				return c.buf, c.w * 4, true, false, nil // sem quadro novo: tela igual
			}
			return nil, 0, false, false, errSemQuadro
		}
		return nil, 0, false, false, err
	}
	defer unmap()
	if int(size.X) != c.w || int(size.Y) != c.h {
		return nil, 0, false, false, errors.New("resolucao do monitor mudou")
	}
	linha := c.w * 4
	origem := unsafe.Slice((*byte)(rect.PBits), int(rect.Pitch)*c.h)
	if int(rect.Pitch) == linha {
		copy(c.buf, origem)
	} else {
		for y := 0; y < c.h; y++ {
			copy(c.buf[y*linha:(y+1)*linha], origem[y*int(rect.Pitch):y*int(rect.Pitch)+linha])
		}
	}
	c.temQ = true
	return c.buf, linha, true, true, nil
}

func (c *capturaDXGI) Fechar() {
	if c.dup != nil {
		c.dup.Release()
	}
}

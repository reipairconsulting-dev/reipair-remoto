// Package imagem converte capturas RGBA em I420 (YUV 4:2:0, BT.601 faixa
// limitada) com reducao opcional por vizinho mais proximo. Codigo puro.
package imagem

import "sync"

// I420 guarda um quadro YUV 4:2:0 em um unico buffer contiguo: Y, U, V.
type I420 struct {
	W, H int
	Buf  []byte
}

// NovoI420 aloca um quadro; w e h devem ser pares.
func NovoI420(w, h int) *I420 {
	return &I420{W: w, H: h, Buf: make([]byte, w*h*3/2)}
}

func (f *I420) Y() []byte { return f.Buf[:f.W*f.H] }
func (f *I420) U() []byte { return f.Buf[f.W*f.H : f.W*f.H+f.W*f.H/4] }
func (f *I420) V() []byte { return f.Buf[f.W*f.H+f.W*f.H/4:] }

// DimensoesDestino devolve largura e altura pares, mantendo a proporcao e
// limitando a largura a maxLargura (0 = sem limite).
func DimensoesDestino(sw, sh, maxLargura int) (int, int) {
	dw, dh := sw, sh
	if maxLargura > 0 && sw > maxLargura {
		dw = maxLargura
		dh = sh * maxLargura / sw
	}
	dw &^= 1
	dh &^= 1
	if dw < 2 {
		dw = 2
	}
	if dh < 2 {
		dh = 2
	}
	return dw, dh
}

// ConverterRGBA preenche dst a partir de src (RGBA, stride em bytes), escalando
// por vizinho mais proximo para as dimensoes de dst. O croma de cada bloco 2x2
// e a media dos 4 pixels do destino.
func ConverterRGBA(dst *I420, src []byte, stride, sw, sh int) {
	ConverterPixels(dst, src, stride, sw, sh, false)
}

// ConverterPixels e como ConverterRGBA, mas aceita a ordem BGRA (GDI/DXGI).
func ConverterPixels(dst *I420, src []byte, stride, sw, sh int, bgra bool) {
	ro, bo := 0, 2
	if bgra {
		ro, bo = 2, 0
	}
	dw, dh := dst.W, dst.H
	xmap := make([]int, dw)
	for x := range xmap {
		xmap[x] = (x * sw / dw) * 4
	}
	ymap := make([]int, dh)
	for y := range ymap {
		ymap[y] = (y * sh / dh) * stride
	}
	yp, up, vp := dst.Y(), dst.U(), dst.V()

	const faixas = 4
	pares := dh / 2
	var wg sync.WaitGroup
	for f := 0; f < faixas; f++ {
		ini, fim := pares*f/faixas, pares*(f+1)/faixas
		wg.Add(1)
		go func(ini, fim int) {
			defer wg.Done()
			for py := ini; py < fim; py++ {
				y0, y1 := py*2, py*2+1
				r0, r1 := ymap[y0], ymap[y1]
				for px := 0; px < dw/2; px++ {
					x0, x1 := px*2, px*2+1
					a := r0 + xmap[x0]
					b := r0 + xmap[x1]
					c := r1 + xmap[x0]
					d := r1 + xmap[x1]
					ra, ga, ba := int(src[a+ro]), int(src[a+1]), int(src[a+bo])
					rb, gb, bb := int(src[b+ro]), int(src[b+1]), int(src[b+bo])
					rc, gc, bc := int(src[c+ro]), int(src[c+1]), int(src[c+bo])
					rd, gd, bd := int(src[d+ro]), int(src[d+1]), int(src[d+bo])
					yp[y0*dw+x0] = byte(((66*ra + 129*ga + 25*ba + 128) >> 8) + 16)
					yp[y0*dw+x1] = byte(((66*rb + 129*gb + 25*bb + 128) >> 8) + 16)
					yp[y1*dw+x0] = byte(((66*rc + 129*gc + 25*bc + 128) >> 8) + 16)
					yp[y1*dw+x1] = byte(((66*rd + 129*gd + 25*bd + 128) >> 8) + 16)
					sr := ra + rb + rc + rd
					sg := ga + gb + gc + gd
					sb := ba + bb + bc + bd
					sr, sg, sb = sr/4, sg/4, sb/4
					ci := py*(dw/2) + px
					up[ci] = byte(((-38*sr - 74*sg + 112*sb + 128) >> 8) + 128)
					vp[ci] = byte(((112*sr - 94*sg - 18*sb + 128) >> 8) + 128)
				}
			}
		}(ini, fim)
	}
	wg.Wait()
}

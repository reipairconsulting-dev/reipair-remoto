// Package yuv converte BGRA para I420 (BT.601, faixa limitada) em C com
// auto-vetorizacao (SSE2, presente em todo x86-64). Codigo proprio, sem
// biblioteca de terceiros: a conversao 1:1 de 1080p cai de ~8 ms (4 goroutines
// em Go) para poucos ms numa thread so. A versao em Go (imagem.ConverterPixels)
// continua sendo a referencia dos testes e atende o caso com reducao de escala.
package yuv

/*
#cgo CFLAGS: -O3 -fno-strict-aliasing
#include <stdint.h>

static inline uint8_t clampb(int v) { return (uint8_t)(v < 0 ? 0 : (v > 255 ? 255 : v)); }

// bgra_para_i420 converte linhas [y0, y1) (y0 e y1 pares). stride em bytes.
void bgra_para_i420(const uint8_t *src, int stride, int w, int y0, int y1,
                    uint8_t *yp, uint8_t *up, uint8_t *vp) {
	int cw = w / 2;
	for (int y = y0; y < y1; y += 2) {
		const uint8_t *r0 = src + (size_t)y * stride;
		const uint8_t *r1 = r0 + stride;
		uint8_t *y0p = yp + (size_t)y * w;
		uint8_t *y1p = y0p + w;
		for (int x = 0; x < w; x++) {
			const uint8_t *p = r0 + 4 * x;
			int b = p[0], g = p[1], r = p[2];
			y0p[x] = (uint8_t)(((66 * r + 129 * g + 25 * b + 128) >> 8) + 16);
		}
		for (int x = 0; x < w; x++) {
			const uint8_t *p = r1 + 4 * x;
			int b = p[0], g = p[1], r = p[2];
			y1p[x] = (uint8_t)(((66 * r + 129 * g + 25 * b + 128) >> 8) + 16);
		}
		uint8_t *u = up + (size_t)(y / 2) * cw;
		uint8_t *v = vp + (size_t)(y / 2) * cw;
		for (int x = 0; x < cw; x++) {
			const uint8_t *a = r0 + 8 * x;
			const uint8_t *c = r1 + 8 * x;
			int sb = (a[0] + a[4] + c[0] + c[4]) / 4;
			int sg = (a[1] + a[5] + c[1] + c[5]) / 4;
			int sr = (a[2] + a[6] + c[2] + c[6]) / 4;
			u[x] = (uint8_t)(((-38 * sr - 74 * sg + 112 * sb + 128) >> 8) + 128);
			v[x] = (uint8_t)(((112 * sr - 94 * sg - 18 * sb + 128) >> 8) + 128);
		}
	}
}
*/
import "C"

import (
	"errors"
	"unsafe"
)

// ErrDimensoes: dimensoes ou buffers incompativeis (stride menor que w*4, buffer
// curto, tamanho impar). A conversao em C leria fora do buffer, entao recusa.
var ErrDimensoes = errors.New("yuv: dimensoes ou buffers invalidos")

// BGRAParaI420 converte src (BGRA, stride em bytes, w x h, ambos pares) para
// o buffer I420 contiguo dst (Y, U, V). Sem escala: use so quando origem e
// destino tem a mesma dimensao. Recusa (ErrDimensoes) em vez de ler fora do buffer.
func BGRAParaI420(dst []byte, src []byte, stride, w, h int) error {
	if w <= 0 || h <= 0 || w%2 != 0 || h%2 != 0 || stride < w*4 || len(src) < stride*(h-1)+w*4 || len(dst) < w*h*3/2 {
		return ErrDimensoes
	}
	yp := (*C.uint8_t)(unsafe.Pointer(&dst[0]))
	up := (*C.uint8_t)(unsafe.Pointer(&dst[w*h]))
	vp := (*C.uint8_t)(unsafe.Pointer(&dst[w*h+w*h/4]))
	C.bgra_para_i420((*C.uint8_t)(unsafe.Pointer(&src[0])), C.int(stride), C.int(w), 0, C.int(h), yp, up, vp)
	return nil
}

//go:build windows

package main

import (
	"unsafe"

	"github.com/reipair/reipair-remoto/agente/imagem"
)

// A captura DXGI nao inclui o ponteiro do mouse. Aqui lemos posicao e forma
// pelo Win32 (barato: uma chamada por quadro; a forma so e remontada quando o
// ponteiro muda) e o agente desenha o sprite no quadro I420.

var (
	pGetCursorInfo    = u32.NewProc("GetCursorInfo")
	pGetIconInfo      = u32.NewProc("GetIconInfo")
	pDrawIconEx       = u32.NewProc("DrawIconEx")
	pGetDC            = u32.NewProc("GetDC")
	pReleaseDC        = u32.NewProc("ReleaseDC")
	pCreateCompatDC   = gdi32.NewProc("CreateCompatibleDC")
	pCreateDIBSection = gdi32.NewProc("CreateDIBSection")
	pSelectObject     = gdi32.NewProc("SelectObject")
	pDeleteObject     = gdi32.NewProc("DeleteObject")
	pDeleteDC         = gdi32.NewProc("DeleteDC")
	pGetObject        = gdi32.NewProc("GetObjectW")
)

type pontoWin struct{ X, Y int32 }

type cursorInfo struct {
	Tamanho uint32
	Flags   uint32
	Cursor  uintptr
	Pos     pontoWin
}

type iconInfo struct {
	Icone    int32
	HotX     uint32
	HotY     uint32
	Mascara  uintptr
	Colorido uintptr
}

type bitmapWin struct {
	Tipo, Largura, Altura, Bytes int32
	Planos, BitsPixel            uint16
	Bits                         uintptr
}

type leitorCursor struct {
	cache map[uintptr]*imagem.Sprite
}

func novoLeitorCursor() *leitorCursor { return &leitorCursor{cache: map[uintptr]*imagem.Sprite{}} }

// Ler devolve o estado atual do ponteiro e o sprite (nil se oculto).
func (l *leitorCursor) Ler() (estado estadoCursor, sp *imagem.Sprite) {
	ci := cursorInfo{Tamanho: uint32(unsafe.Sizeof(cursorInfo{}))}
	if r, _, _ := pGetCursorInfo.Call(uintptr(unsafe.Pointer(&ci))); r == 0 || ci.Flags&1 == 0 || ci.Cursor == 0 {
		return estadoCursor{}, nil
	}
	estado = estadoCursor{X: int(ci.Pos.X), Y: int(ci.Pos.Y), Handle: ci.Cursor, Visivel: true}
	sp, ok := l.cache[ci.Cursor]
	if !ok {
		sp = montarSprite(ci.Cursor)
		if sp == nil {
			sp = imagem.SetaPadrao()
		}
		if len(l.cache) > 64 { // ponteiros animados criam muitos handles
			l.cache = map[uintptr]*imagem.Sprite{}
		}
		l.cache[ci.Cursor] = sp
	}
	return estado, sp
}

// montarSprite desenha o ponteiro sobre fundo preto e sobre fundo branco; a
// diferenca entre os dois da o alfa e a cor real (tecnica classica, funciona
// para ponteiros coloridos, com alfa e monocromaticos).
func montarSprite(h uintptr) *imagem.Sprite {
	var ii iconInfo
	if r, _, _ := pGetIconInfo.Call(h, uintptr(unsafe.Pointer(&ii))); r == 0 {
		return nil
	}
	defer func() {
		if ii.Mascara != 0 {
			pDeleteObject.Call(ii.Mascara)
		}
		if ii.Colorido != 0 {
			pDeleteObject.Call(ii.Colorido)
		}
	}()
	ref := ii.Colorido
	if ref == 0 {
		ref = ii.Mascara
	}
	var bm bitmapWin
	if r, _, _ := pGetObject.Call(ref, unsafe.Sizeof(bm), uintptr(unsafe.Pointer(&bm))); r == 0 {
		return nil
	}
	w, hh := int(bm.Largura), int(bm.Altura)
	if ii.Colorido == 0 {
		hh /= 2 // mascara monocromatica guarda AND e XOR empilhados
	}
	if w <= 0 || hh <= 0 || w > 256 || hh > 256 {
		return nil
	}
	hdcTela, _, _ := pGetDC.Call(0)
	defer pReleaseDC.Call(0, hdcTela)
	dc, _, _ := pCreateCompatDC.Call(hdcTela)
	if dc == 0 {
		return nil
	}
	defer pDeleteDC.Call(dc)
	bih := bitmapInfoHeader{Size: uint32(unsafe.Sizeof(bitmapInfoHeader{})), Width: int32(w), Height: -int32(hh), Planes: 1, Bits: 32}
	var bits unsafe.Pointer
	dib, _, _ := pCreateDIBSection.Call(dc, uintptr(unsafe.Pointer(&bih)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if dib == 0 || bits == nil {
		return nil
	}
	defer pDeleteObject.Call(dib)
	antigo, _, _ := pSelectObject.Call(dc, dib)
	defer pSelectObject.Call(dc, antigo)
	buf := unsafe.Slice((*byte)(bits), w*hh*4)

	desenhar := func(fundo byte) []byte {
		for i := range buf {
			buf[i] = fundo
		}
		pDrawIconEx.Call(dc, 0, 0, h, uintptr(w), uintptr(hh), 0, 0, 3) // DI_NORMAL
		return append([]byte(nil), buf...)
	}
	preto := desenhar(0)
	branco := desenhar(255)

	pix := make([]byte, w*hh*4)
	for i := 0; i < w*hh; i++ {
		p := i * 4
		// BGRA nos dois buffers. alfa = 255 - (branco - preto), media dos canais.
		d := (int(branco[p]) - int(preto[p]) + int(branco[p+1]) - int(preto[p+1]) + int(branco[p+2]) - int(preto[p+2])) / 3
		a := 255 - d
		if a <= 0 {
			continue
		}
		a = min(a, 255)
		pix[p] = byte(min(int(preto[p+2])*255/a, 255))
		pix[p+1] = byte(min(int(preto[p+1])*255/a, 255))
		pix[p+2] = byte(min(int(preto[p])*255/a, 255))
		pix[p+3] = byte(a)
	}
	return &imagem.Sprite{W: w, H: hh, HotX: int(ii.HotX), HotY: int(ii.HotY), Pix: pix}
}

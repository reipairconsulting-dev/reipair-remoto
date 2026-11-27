//go:build windows

package main

import (
	"errors"
	"image"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	gdi32                  = windows.NewLazySystemDLL("gdi32.dll")
	u32                    = windows.NewLazySystemDLL("user32.dll")
	procCreateCompatibleDC = gdi32.NewProc("CreateCompatibleDC")
	procCreateDIBSection   = gdi32.NewProc("CreateDIBSection")
	procSelectObject       = gdi32.NewProc("SelectObject")
	procBitBlt             = gdi32.NewProc("BitBlt")
	procDeleteObject       = gdi32.NewProc("DeleteObject")
	procDeleteDC           = gdi32.NewProc("DeleteDC")
	procGetDC              = u32.NewProc("GetDC")
	procReleaseDC          = u32.NewProc("ReleaseDC")
)

const (
	srccopy    = 0x00CC0020
	captureblt = 0x40000000
)

type bitmapInfoHeader struct {
	Size          uint32
	Width, Height int32
	Planes, Bits  uint16
	Compression   uint32
	SizeImage     uint32
	XPels, YPels  int32
	ClrUsed       uint32
	ClrImportant  uint32
}

// capturaGDI faz BitBlt direto para um DIB section de 32 bits reaproveitado a
// cada quadro (sem alocacao, sem GetDIBits, sem troca de canais: devolve BGRA).
type capturaGDI struct {
	x, y, w, h int
	hdcTela    uintptr
	hdcMem     uintptr
	bmp        uintptr
	antigo     uintptr
	pix        []byte
}

func novaCapturaGDI(b image.Rectangle) (Capturador, error) {
	c := &capturaGDI{x: b.Min.X, y: b.Min.Y, w: b.Dx(), h: b.Dy()}
	// Qualquer falha libera o que ja foi criado (antes vazava DC e bitmap).
	falha := func(msg string) (Capturador, error) {
		c.Fechar()
		return nil, errors.New(msg)
	}
	c.hdcTela, _, _ = procGetDC.Call(0)
	if c.hdcTela == 0 {
		return falha("GetDC falhou")
	}
	c.hdcMem, _, _ = procCreateCompatibleDC.Call(c.hdcTela)
	if c.hdcMem == 0 {
		return falha("CreateCompatibleDC falhou")
	}
	hdr := bitmapInfoHeader{Size: uint32(unsafe.Sizeof(bitmapInfoHeader{})), Width: int32(c.w), Height: -int32(c.h), Planes: 1, Bits: 32}
	var bits unsafe.Pointer
	c.bmp, _, _ = procCreateDIBSection.Call(c.hdcMem, uintptr(unsafe.Pointer(&hdr)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if c.bmp == 0 || bits == nil {
		return falha("CreateDIBSection falhou")
	}
	c.antigo, _, _ = procSelectObject.Call(c.hdcMem, c.bmp)
	c.pix = unsafe.Slice((*byte)(bits), c.w*c.h*4)
	return c, nil
}

func (c *capturaGDI) Capturar(int) ([]byte, int, bool, bool, error) {
	r, _, _ := procBitBlt.Call(c.hdcMem, 0, 0, uintptr(c.w), uintptr(c.h), c.hdcTela, uintptr(int32(c.x)), uintptr(int32(c.y)), srccopy|captureblt)
	if r == 0 {
		return nil, 0, false, false, errors.New("BitBlt falhou")
	}
	return c.pix, c.w * 4, true, true, nil
}

// Fechar devolve o bitmap, o DC de memoria e o DC da tela. Idempotente e seguro
// em objeto parcialmente criado.
func (c *capturaGDI) Fechar() {
	if c.antigo != 0 && c.hdcMem != 0 {
		procSelectObject.Call(c.hdcMem, c.antigo)
	}
	c.antigo = 0
	if c.bmp != 0 {
		procDeleteObject.Call(c.bmp)
		c.bmp = 0
	}
	if c.hdcMem != 0 {
		procDeleteDC.Call(c.hdcMem)
		c.hdcMem = 0
	}
	if c.hdcTela != 0 {
		procReleaseDC.Call(0, c.hdcTela)
		c.hdcTela = 0
	}
	c.pix = nil
}

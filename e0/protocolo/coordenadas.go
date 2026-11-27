package protocolo

import "math"

// Retangulo em pixels de tela: [Min, Max).
type Retangulo struct {
	MinX, MinY, MaxX, MaxY int
}

func (r Retangulo) Largura() int { return r.MaxX - r.MinX }
func (r Retangulo) Altura() int  { return r.MaxY - r.MinY }

// PixelNaTela converte coordenadas normalizadas (0..1) relativas ao monitor
// capturado em pixels absolutos da area de trabalho virtual.
func PixelNaTela(x, y float64, monitor Retangulo) (int, int) {
	x, y = Limitar01(x), Limitar01(y)
	w, h := monitor.Largura(), monitor.Altura()
	px := monitor.MinX + int(math.Round(x*float64(w-1)))
	py := monitor.MinY + int(math.Round(y*float64(h-1)))
	return px, py
}

// AbsolutoVirtual converte um pixel da area de trabalho virtual para a escala
// 0..65535 que o SendInput espera com MOUSEEVENTF_ABSOLUTE|MOUSEEVENTF_VIRTUALDESK.
func AbsolutoVirtual(px, py int, virtual Retangulo) (int32, int32) {
	w, h := virtual.Largura(), virtual.Altura()
	if w <= 1 || h <= 1 {
		return 0, 0
	}
	ax := (px - virtual.MinX) * 65535 / (w - 1)
	ay := (py - virtual.MinY) * 65535 / (h - 1)
	return int32(clampInt(ax, 0, 65535)), int32(clampInt(ay, 0, 65535))
}

// NormalizarNoVideo converte um ponto do cliente (px, relativo ao elemento) em
// 0..1 relativo ao conteudo do video, descontando as faixas pretas de
// object-fit: contain. ok=false quando o ponto cai na faixa. Mesmo calculo do
// app.js.
func NormalizarNoVideo(cx, cy, elemW, elemH, videoW, videoH float64) (x, y float64, ok bool) {
	if elemW <= 0 || elemH <= 0 || videoW <= 0 || videoH <= 0 {
		return 0, 0, false
	}
	escala := math.Min(elemW/videoW, elemH/videoH)
	cw, ch := videoW*escala, videoH*escala
	ox, oy := (elemW-cw)/2, (elemH-ch)/2
	x = (cx - ox) / cw
	y = (cy - oy) / ch
	if x < 0 || x > 1 || y < 0 || y > 1 {
		return Limitar01(x), Limitar01(y), false
	}
	return x, y, true
}

// RolagemWindows converte o delta bruto do navegador em unidades WHEEL_DELTA
// (120 por "clique"). No navegador deltaY positivo e rolar para baixo; no
// Windows o sinal e invertido para a vertical. Horizontal mantem o sinal.
func RolagemWindows(delta float64, modo int, vertical bool) int32 {
	var u float64
	switch modo {
	case 1: // linhas: ~3 linhas por clique
		u = delta * 40
	case 2: // paginas
		u = delta * 360
	default: // pixels: ~100 px por clique
		u = delta * 1.2
	}
	if vertical {
		u = -u
	}
	if u > 1200 {
		u = 1200
	}
	if u < -1200 {
		u = -1200
	}
	return int32(math.Round(u))
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

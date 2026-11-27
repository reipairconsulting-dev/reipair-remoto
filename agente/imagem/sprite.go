package imagem

// Sprite e uma imagem pequena com transparencia (RGBA nao pre-multiplicado)
// usada para desenhar o ponteiro do mouse no quadro I420. Codigo puro.
type Sprite struct {
	W, H       int
	HotX, HotY int    // ponto de "clique" dentro do sprite
	Pix        []byte // RGBA, W*H*4
}

// Desfazer restaura os pixels que Sobrepor alterou.
type Desfazer func()

// Sobrepor mistura sp em dst com o ponto de clique em (x, y) do quadro (ja na
// escala de dst). Fora do quadro, recorta. Devolve a funcao que restaura os
// pixels originais, para o buffer base poder ser reaproveitado quando a tela
// nao muda. O croma e misturado so nas posicoes pares (4:2:0).
func Sobrepor(dst *I420, sp *Sprite, x, y int) Desfazer {
	if sp == nil || sp.W <= 0 || sp.H <= 0 {
		return func() {}
	}
	x0, y0 := x-sp.HotX, y-sp.HotY
	// Caixa visivel (alinhada a pares para o croma).
	ax, ay := max(x0, 0)&^1, max(y0, 0)&^1
	bx, by := min(x0+sp.W, dst.W), min(y0+sp.H, dst.H)
	if bx <= ax || by <= ay {
		return func() {}
	}
	bx, by = min((bx+1)&^1, dst.W), min((by+1)&^1, dst.H)
	yp, up, vp := dst.Y(), dst.U(), dst.V()
	cw := dst.W / 2

	salvoY := make([]byte, 0, (bx-ax)*(by-ay))
	for j := ay; j < by; j++ {
		salvoY = append(salvoY, yp[j*dst.W+ax:j*dst.W+bx]...)
	}
	cx0, cx1, cy0, cy1 := ax/2, bx/2, ay/2, by/2
	salvoU := make([]byte, 0, (cx1-cx0)*(cy1-cy0))
	salvoV := make([]byte, 0, (cx1-cx0)*(cy1-cy0))
	for j := cy0; j < cy1; j++ {
		salvoU = append(salvoU, up[j*cw+cx0:j*cw+cx1]...)
		salvoV = append(salvoV, vp[j*cw+cx0:j*cw+cx1]...)
	}

	for j := max(y0, 0); j < min(y0+sp.H, dst.H); j++ {
		for i := max(x0, 0); i < min(x0+sp.W, dst.W); i++ {
			p := ((j-y0)*sp.W + (i - x0)) * 4
			a := int(sp.Pix[p+3])
			if a == 0 {
				continue
			}
			r, g, b := int(sp.Pix[p]), int(sp.Pix[p+1]), int(sp.Pix[p+2])
			yy := ((66*r + 129*g + 25*b + 128) >> 8) + 16
			k := j*dst.W + i
			yp[k] = byte((yy*a + int(yp[k])*(255-a)) / 255)
			if i&1 == 0 && j&1 == 0 {
				uu := ((-38*r - 74*g + 112*b + 128) >> 8) + 128
				vv := ((112*r - 94*g - 18*b + 128) >> 8) + 128
				c := (j/2)*cw + i/2
				up[c] = byte((uu*a + int(up[c])*(255-a)) / 255)
				vp[c] = byte((vv*a + int(vp[c])*(255-a)) / 255)
			}
		}
	}

	return func() {
		n := bx - ax
		for j := ay; j < by; j++ {
			copy(yp[j*dst.W+ax:j*dst.W+bx], salvoY[(j-ay)*n:(j-ay+1)*n])
		}
		m := cx1 - cx0
		for j := cy0; j < cy1; j++ {
			copy(up[j*cw+cx0:j*cw+cx1], salvoU[(j-cy0)*m:(j-cy0+1)*m])
			copy(vp[j*cw+cx0:j*cw+cx1], salvoV[(j-cy0)*m:(j-cy0+1)*m])
		}
	}
}

// SetaPadrao devolve uma seta branca com contorno preto (12x19), usada se o
// sistema nao entregar a forma real do ponteiro.
func SetaPadrao() *Sprite {
	const w, h = 12, 19
	// 'x' = contorno preto, 'o' = preenchimento branco, '.' = transparente.
	linhas := [h]string{
		"x...........", "xx..........", "xox.........", "xoox........", "xooox.......", "xoooox......",
		"xooooox.....", "xoooooox....", "xooooooox...", "xoooooooox..", "xooooooooox.", "xoooooxxxxxx",
		"xoooxoox....", "xooxxoox....", "xoxx.xoox...", "xx...xoox...", "x.....xoox..", "......xoox..", ".......xx...",
	}
	pix := make([]byte, w*h*4)
	for j, l := range linhas {
		for i := 0; i < w; i++ {
			p := (j*w + i) * 4
			switch l[i] {
			case 'x':
				pix[p+3] = 255
			case 'o':
				pix[p], pix[p+1], pix[p+2], pix[p+3] = 255, 255, 255, 255
			}
		}
	}
	return &Sprite{W: w, H: h, Pix: pix}
}

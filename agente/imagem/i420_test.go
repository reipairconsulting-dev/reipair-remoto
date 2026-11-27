package imagem

import "testing"

func solido(w, h int, r, g, b byte) []byte {
	px := make([]byte, w*h*4)
	for i := 0; i < len(px); i += 4 {
		px[i], px[i+1], px[i+2], px[i+3] = r, g, b, 255
	}
	return px
}

func TestBrancoEPreto(t *testing.T) {
	dst := NovoI420(8, 8)
	ConverterRGBA(dst, solido(8, 8, 255, 255, 255), 32, 8, 8)
	if dst.Y()[0] != 235 || dst.U()[0] != 128 || dst.V()[0] != 128 {
		t.Fatalf("branco: Y=%d U=%d V=%d", dst.Y()[0], dst.U()[0], dst.V()[0])
	}
	ConverterRGBA(dst, solido(8, 8, 0, 0, 0), 32, 8, 8)
	if dst.Y()[63] != 16 || dst.U()[15] != 128 || dst.V()[15] != 128 {
		t.Fatalf("preto: Y=%d U=%d V=%d", dst.Y()[63], dst.U()[15], dst.V()[15])
	}
}

func TestVermelhoTemVAltoEUBaixo(t *testing.T) {
	dst := NovoI420(4, 4)
	ConverterRGBA(dst, solido(4, 4, 255, 0, 0), 16, 4, 4)
	if dst.V()[0] <= 200 || dst.U()[0] >= 100 {
		t.Fatalf("vermelho: U=%d V=%d", dst.U()[0], dst.V()[0])
	}
}

func TestReducaoMantemCorECobreTodoDestino(t *testing.T) {
	dst := NovoI420(4, 4)
	for i := range dst.Buf {
		dst.Buf[i] = 0
	}
	ConverterRGBA(dst, solido(16, 16, 255, 255, 255), 64, 16, 16)
	for i, v := range dst.Y() {
		if v != 235 {
			t.Fatalf("Y[%d]=%d apos reducao", i, v)
		}
	}
}

func TestDimensoesDestino(t *testing.T) {
	cases := []struct{ sw, sh, max, ew, eh int }{
		{1920, 1080, 0, 1920, 1080},
		{2560, 1440, 1920, 1920, 1080},
		{3840, 2160, 1280, 1280, 720},
		{1366, 768, 1920, 1366, 768},
		{1921, 1081, 0, 1920, 1080},
	}
	for _, c := range cases {
		w, h := DimensoesDestino(c.sw, c.sh, c.max)
		if w != c.ew || h != c.eh || w%2 != 0 || h%2 != 0 {
			t.Errorf("%dx%d max=%d: veio %dx%d, esperava %dx%d", c.sw, c.sh, c.max, w, h, c.ew, c.eh)
		}
	}
}

func TestBGRAEquivaleARGBATrocado(t *testing.T) {
	a, b := NovoI420(4, 4), NovoI420(4, 4)
	ConverterRGBA(a, solido(4, 4, 200, 50, 10), 16, 4, 4)
	ConverterPixels(b, solido(4, 4, 10, 50, 200), 16, 4, 4, true)
	for i := range a.Buf {
		if a.Buf[i] != b.Buf[i] {
			t.Fatalf("byte %d difere: %d x %d", i, a.Buf[i], b.Buf[i])
		}
	}
}

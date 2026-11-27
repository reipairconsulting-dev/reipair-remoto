//go:build windows

package main

import "testing"

// Carrega o ponteiro padrao do Windows (seta e I-beam) e confere que o sprite
// montado tem pixels opacos, tamanho plausivel e ponto de clique dentro dele.
func TestMontarSpriteDosPonteirosDoSistema(t *testing.T) {
	loadCursor := u32.NewProc("LoadCursorW")
	for nome, id := range map[string]uintptr{"seta": 32512, "ibeam": 32513, "mao": 32649} {
		h, _, _ := loadCursor.Call(0, id)
		if h == 0 {
			t.Fatalf("%s: LoadCursor falhou", nome)
		}
		sp := montarSprite(h)
		if sp == nil {
			t.Fatalf("%s: sprite nulo", nome)
		}
		if sp.W < 8 || sp.W > 128 || sp.H < 8 || sp.H > 128 {
			t.Fatalf("%s: tamanho estranho %dx%d", nome, sp.W, sp.H)
		}
		if sp.HotX < 0 || sp.HotX >= sp.W || sp.HotY < 0 || sp.HotY >= sp.H {
			t.Fatalf("%s: ponto de clique fora do sprite", nome)
		}
		opacos := 0
		for i := 3; i < len(sp.Pix); i += 4 {
			if sp.Pix[i] > 128 {
				opacos++
			}
		}
		if opacos < 20 {
			t.Fatalf("%s: so %d pixels opacos", nome, opacos)
		}
		t.Logf("%s: %dx%d, clique (%d,%d), %d pixels opacos", nome, sp.W, sp.H, sp.HotX, sp.HotY, opacos)
	}
}

func TestLerCursorDevolveEstado(t *testing.T) {
	l := novoLeitorCursor()
	est, sp := l.Ler()
	if est.Visivel && sp == nil {
		t.Fatal("ponteiro visivel sem sprite")
	}
}

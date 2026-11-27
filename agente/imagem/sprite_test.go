package imagem

import (
	"bytes"
	"testing"
)

func TestSobreporEDesfazerRestauraOQuadro(t *testing.T) {
	q := NovoI420(64, 48)
	for i := range q.Buf {
		q.Buf[i] = byte(i * 7)
	}
	orig := append([]byte(nil), q.Buf...)
	sp := SetaPadrao()
	for _, pos := range [][2]int{{10, 10}, {0, 0}, {63, 47}, {-5, -5}, {70, 20}, {31, 21}} {
		des := Sobrepor(q, sp, pos[0], pos[1])
		des()
		if !bytes.Equal(orig, q.Buf) {
			t.Fatalf("desfazer nao restaurou em %v", pos)
		}
	}
}

func TestSobreporDesenhaBrancoNoPonto(t *testing.T) {
	q := NovoI420(64, 48)
	sp := SetaPadrao()
	Sobrepor(q, sp, 20, 20)
	// pixel de preenchimento branco da seta: linha 2, coluna 1 (xox)
	y := q.Y()[(20+2)*64+(20+1)]
	if y < 200 {
		t.Fatalf("esperava luma alta no preenchimento, veio %d", y)
	}
	// contorno preto: linha 0, coluna 0
	if y0 := q.Y()[20*64+20]; y0 > 40 {
		t.Fatalf("esperava luma baixa no contorno, veio %d", y0)
	}
}

func TestSobreporForaDoQuadroNaoMexe(t *testing.T) {
	q := NovoI420(64, 48)
	orig := append([]byte(nil), q.Buf...)
	Sobrepor(q, SetaPadrao(), 500, 500)
	if !bytes.Equal(orig, q.Buf) {
		t.Fatal("mexeu fora do quadro")
	}
}

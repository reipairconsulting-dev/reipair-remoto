package yuv

import (
	"bytes"
	"math/rand"
	"testing"

	"github.com/reipair/reipair-remoto/agente/imagem"
)

func quadroAleatorio(w, h int) []byte {
	b := make([]byte, w*h*4)
	rand.New(rand.NewSource(7)).Read(b)
	return b
}

// A versao em C deve dar exatamente o mesmo resultado da referencia em Go.
func TestIgualAReferenciaEmGo(t *testing.T) {
	for _, d := range [][2]int{{64, 48}, {1920, 1080}, {1366, 768}} {
		w, h := d[0], d[1]
		src := quadroAleatorio(w, h)
		ref := imagem.NovoI420(w, h)
		imagem.ConverterPixels(ref, src, w*4, w, h, true)
		got := make([]byte, w*h*3/2)
		if err := BGRAParaI420(got, src, w*4, w, h); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(ref.Buf, got) {
			t.Fatalf("%dx%d: saida em C difere da referencia em Go", w, h)
		}
	}
}

func TestStrideMaiorQueALargura(t *testing.T) {
	w, h, stride := 64, 32, 64*4+32
	src := make([]byte, stride*h)
	rand.New(rand.NewSource(3)).Read(src)
	ref := imagem.NovoI420(w, h)
	imagem.ConverterPixels(ref, src, stride, w, h, true)
	got := make([]byte, w*h*3/2)
	if err := BGRAParaI420(got, src, stride, w, h); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(ref.Buf, got) {
		t.Fatal("difere com stride maior que a largura")
	}
}

func BenchmarkC1080p(b *testing.B) {
	src := quadroAleatorio(1920, 1080)
	dst := make([]byte, 1920*1080*3/2)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = BGRAParaI420(dst, src, 1920*4, 1920, 1080)
	}
}

func BenchmarkGo1080p(b *testing.B) {
	src := quadroAleatorio(1920, 1080)
	dst := imagem.NovoI420(1920, 1080)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		imagem.ConverterPixels(dst, src, 1920*4, 1920, 1080, true)
	}
}

func TestRecusaStrideEBuffersInvalidos(t *testing.T) {
	w, h := 64, 32
	dst := make([]byte, w*h*3/2)
	src := make([]byte, w*h*4)
	casos := map[string]func() error{
		"stride menor que w*4": func() error { return BGRAParaI420(dst, src, w*4-4, w, h) },
		"stride zero":          func() error { return BGRAParaI420(dst, src, 0, w, h) },
		"origem curta":         func() error { return BGRAParaI420(dst, src[:len(src)-1], w*4, w, h) },
		"destino curto":        func() error { return BGRAParaI420(dst[:len(dst)-1], src, w*4, w, h) },
		"largura impar":        func() error { return BGRAParaI420(dst, src, w*4, w-1, h) },
		"altura zero":          func() error { return BGRAParaI420(dst, src, w*4, w, 0) },
	}
	for nome, f := range casos {
		if err := f(); err != ErrDimensoes {
			t.Errorf("%s: esperava ErrDimensoes, veio %v", nome, err)
		}
	}
}

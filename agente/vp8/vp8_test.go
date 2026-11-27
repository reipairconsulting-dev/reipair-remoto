package vp8

import "testing"

func TestPrimeiroQuadroEChaveEOutrosPequenos(t *testing.T) {
	const w, h = 320, 240
	enc, err := Novo(Opcoes{Largura: w, Altura: h, FPS: 30, Kbps: 1000, Threads: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer enc.Fechar()
	quadro := make([]byte, w*h*3/2)
	for i := 0; i < w*h; i++ {
		quadro[i] = byte(i % 251)
	}
	for i := w * h; i < len(quadro); i++ {
		quadro[i] = 128
	}
	d, chave, err := enc.Codificar(quadro, 0, 33, false)
	if err != nil || len(d) == 0 || !chave {
		t.Fatalf("primeiro quadro deve ser chave: len=%d chave=%v err=%v", len(d), chave, err)
	}
	// VP8: quadro-chave comeca com o start code 9d 01 2a depois de 3 bytes de tag.
	if len(d) < 10 || d[3] != 0x9d || d[4] != 0x01 || d[5] != 0x2a {
		t.Fatalf("cabecalho VP8 inesperado: % x", d[:10])
	}
	tamChave := len(d)
	d2, chave2, err := enc.Codificar(quadro, 33, 33, false)
	if err != nil || chave2 {
		t.Fatalf("segundo quadro nao deve ser chave: chave=%v err=%v", chave2, err)
	}
	if len(d2) >= tamChave {
		t.Fatalf("quadro repetido (%d bytes) deveria ser menor que a chave (%d)", len(d2), tamChave)
	}
	_, chave3, _ := enc.Codificar(quadro, 66, 33, true)
	if !chave3 {
		t.Fatal("forcar chave deve gerar quadro-chave")
	}
}

func TestRecusaDimensoesImpares(t *testing.T) {
	if _, err := Novo(Opcoes{Largura: 321, Altura: 240, FPS: 30, Kbps: 1000, Threads: 1}); err == nil {
		t.Fatal("largura impar deve ser recusada")
	}
}

func TestMudarTaxaEmExecucao(t *testing.T) {
	enc, err := Novo(Opcoes{Largura: 320, Altura: 240, FPS: 30, Kbps: 1000, Threads: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer enc.Fechar()
	if err := enc.DefinirKbps(300); err != nil {
		t.Fatal(err)
	}
	quadro := make([]byte, 320*240*3/2)
	if _, _, err := enc.Codificar(quadro, 0, 33, false); err != nil {
		t.Fatal(err)
	}
}

// Erro -2 da libvpx: o pacote nao cabe no buffer de saida. O codificador deve
// crescer o buffer e devolver o mesmo quadro, sem perder nada.
func TestRecuperaQuandoOBufferDeSaidaECurto(t *testing.T) {
	const w, h = 320, 240
	enc, err := Novo(Opcoes{Largura: w, Altura: h, FPS: 30, Kbps: 1000, Threads: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer enc.Fechar()
	enc.saida = make([]byte, 16) // propositalmente minusculo
	quadro := make([]byte, w*h*3/2)
	for i := 0; i < w*h; i++ {
		quadro[i] = byte(i * 7 % 251)
	}
	d, chave, err := enc.Codificar(quadro, 0, 33, false)
	if err != nil || len(d) < 32 || !chave {
		t.Fatalf("deveria recuperar do erro -2: len=%d chave=%v err=%v", len(d), chave, err)
	}
	if d[3] != 0x9d || d[4] != 0x01 || d[5] != 0x2a {
		t.Fatalf("cabecalho VP8 inesperado: % x", d[:10])
	}
	if len(enc.saida) <= 16 {
		t.Fatal("o buffer deveria ter crescido")
	}
}

func TestBufferInicialFolgado(t *testing.T) {
	if n := tamanhoInicialSaida(1920, 1080); n < 1920*1080*2 {
		t.Fatalf("buffer inicial pequeno: %d", n)
	}
	if n := tamanhoInicialSaida(2, 2); n < 256<<10 {
		t.Fatalf("minimo de 256 KiB: %d", n)
	}
}

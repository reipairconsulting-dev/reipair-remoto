//go:build windows

package privacidade

import (
	"image"
	"os"
	"testing"
	"time"
)

func TestBuildDoWindowsLida(t *testing.T) {
	b := BuildDoWindows()
	t.Logf("build do Windows: %d (minima para a tela preta: %d)", b, BuildMinima)
	if b == 0 {
		t.Fatal("RtlGetVersion devolveu build 0")
	}
}

// Desenha de verdade uma janela preta por meio segundo, o que "pisca" a tela do
// desenvolvedor; por isso so roda com REIPAIR_TESTE_TELA_PRETA=1.
func TestTelaPretaDeVerdade(t *testing.T) {
	if os.Getenv("REIPAIR_TESTE_TELA_PRETA") != "1" {
		t.Skip("defina REIPAIR_TESTE_TELA_PRETA=1 para desenhar a janela de verdade (pisca a tela)")
	}
	tela := &TelaPretaWindows{Reserva: image.Rect(0, 0, 640, 40)}
	if err := tela.Ligar(); err != nil {
		t.Fatalf("ligar: %v", err)
	}
	time.Sleep(500 * time.Millisecond)
	if tela.hwnd == 0 {
		t.Fatal("sem janela")
	}
	tela.Desligar()
	tela.Desligar()                      // idempotente
	if err := tela.Ligar(); err != nil { // pode religar
		t.Fatalf("religar: %v", err)
	}
	tela.Desligar()
}

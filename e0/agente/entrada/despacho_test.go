package entrada

import (
	"fmt"
	"testing"

	"github.com/reipair/reipair-remoto/e0/protocolo"
)

type falso struct{ eventos []string }

func (f *falso) MoverAbsoluto(ax, ay int32) {
	f.eventos = append(f.eventos, fmt.Sprintf("mv %d %d", ax, ay))
}
func (f *falso) BotaoMouse(b int, baixo bool) {
	f.eventos = append(f.eventos, fmt.Sprintf("bt %d %v", b, baixo))
}
func (f *falso) Rolar(h bool, d int32) { f.eventos = append(f.eventos, fmt.Sprintf("rl %v %d", h, d)) }
func (f *falso) Tecla(t protocolo.Tecla, baixo bool) {
	f.eventos = append(f.eventos, fmt.Sprintf("tk %x/%v %v", t.Scan, t.Estendida, baixo))
}

var geo = Geometria{
	Monitor: protocolo.Retangulo{MinX: 0, MinY: 0, MaxX: 1920, MaxY: 1080},
	Virtual: protocolo.Retangulo{MinX: 0, MinY: 0, MaxX: 1920, MaxY: 1080},
}

func TestMouseCentroVaiParaMeioDaEscalaAbsoluta(t *testing.T) {
	f := &falso{}
	d := NovoDespachante(f, geo)
	d.Tratar(protocolo.Mensagem{T: protocolo.MouseMover, X: 0.5, Y: 0.5})
	var ax, ay int
	if len(f.eventos) != 1 {
		t.Fatalf("esperava 1 evento: %v", f.eventos)
	}
	_, _ = fmt.Sscanf(f.eventos[0], "mv %d %d", &ax, &ay)
	if ax < 32700 || ax > 32850 || ay < 32700 || ay > 32850 {
		t.Fatalf("centro fora do esperado: %v", f.eventos)
	}
}

func TestClicarMoveAntesEBotaoDepois(t *testing.T) {
	f := &falso{}
	d := NovoDespachante(f, geo)
	d.Tratar(protocolo.Mensagem{T: protocolo.MouseBaixo, B: 0, X: 0, Y: 0})
	if len(f.eventos) != 2 || f.eventos[0] != "mv 0 0" || f.eventos[1] != "bt 0 true" {
		t.Fatalf("ordem errada: %v", f.eventos)
	}
}

func TestLiberarTudoSoltaTeclasEBotoes(t *testing.T) {
	f := &falso{}
	d := NovoDespachante(f, geo)
	d.Tratar(protocolo.Mensagem{T: protocolo.TeclaBaixo, C: "ShiftLeft"})
	d.Tratar(protocolo.Mensagem{T: protocolo.TeclaBaixo, C: "ArrowUp"})
	d.Tratar(protocolo.Mensagem{T: protocolo.MouseBaixo, B: 2, X: 0.1, Y: 0.1})
	d.Tratar(protocolo.Mensagem{T: protocolo.TeclaCima, C: "ArrowUp"})
	f.eventos = nil
	d.LiberarTudo()
	if len(f.eventos) != 2 {
		t.Fatalf("esperava soltar Shift e botao direito: %v", f.eventos)
	}
	f.eventos = nil
	d.LiberarTudo()
	if len(f.eventos) != 0 {
		t.Fatalf("segunda chamada nao deve soltar nada: %v", f.eventos)
	}
}

func TestRolagemVerticalEHorizontal(t *testing.T) {
	f := &falso{}
	d := NovoDespachante(f, geo)
	d.Tratar(protocolo.Mensagem{T: protocolo.Rolagem, DX: 0, DY: 100})
	d.Tratar(protocolo.Mensagem{T: protocolo.Rolagem, DX: 100, DY: 0})
	if len(f.eventos) != 2 || f.eventos[0] != "rl false -120" || f.eventos[1] != "rl true 120" {
		t.Fatalf("rolagem: %v", f.eventos)
	}
}

func TestMonitorSecundarioComOrigemNegativa(t *testing.T) {
	g := Geometria{
		Monitor: protocolo.Retangulo{MinX: -1920, MinY: 0, MaxX: 0, MaxY: 1080},
		Virtual: protocolo.Retangulo{MinX: -1920, MinY: 0, MaxX: 1920, MaxY: 1080},
	}
	f := &falso{}
	d := NovoDespachante(f, g)
	d.Tratar(protocolo.Mensagem{T: protocolo.MouseMover, X: 0, Y: 0})
	if f.eventos[0] != "mv 0 0" {
		t.Fatalf("canto do monitor da esquerda deve ser origem virtual: %v", f.eventos)
	}
}

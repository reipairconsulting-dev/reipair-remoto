package entrada

import (
	"fmt"
	"sync"
	"testing"

	"github.com/reipair/reipair-remoto/protocolo"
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
	Monitor: Retangulo{MinX: 0, MinY: 0, MaxX: 1920, MaxY: 1080},
	Virtual: Retangulo{MinX: 0, MinY: 0, MaxX: 1920, MaxY: 1080},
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
		Monitor: Retangulo{MinX: -1920, MinY: 0, MaxX: 0, MaxY: 1080},
		Virtual: Retangulo{MinX: -1920, MinY: 0, MaxX: 1920, MaxY: 1080},
	}
	f := &falso{}
	d := NovoDespachante(f, g)
	d.Tratar(protocolo.Mensagem{T: protocolo.MouseMover, X: 0, Y: 0})
	if f.eventos[0] != "mv 0 0" {
		t.Fatalf("canto do monitor da esquerda deve ser origem virtual: %v", f.eventos)
	}
}

func TestTratarIgnoraDepoisDeLiberarTudoEReabre(t *testing.T) {
	f := &falso{}
	d := NovoDespachante(f, geo)
	d.Tratar(protocolo.Mensagem{T: protocolo.TeclaBaixo, C: "ShiftLeft"})
	d.LiberarTudo()
	f.eventos = nil
	d.Tratar(protocolo.Mensagem{T: protocolo.TeclaBaixo, C: "KeyA"})
	d.Tratar(protocolo.Mensagem{T: protocolo.MouseBaixo, B: 0, X: 0.5, Y: 0.5})
	if len(f.eventos) != 0 {
		t.Fatalf("fechado nao pode injetar nada: %v", f.eventos)
	}
	d.Reabrir()
	d.Tratar(protocolo.Mensagem{T: protocolo.TeclaBaixo, C: "KeyA"})
	if len(f.eventos) != 1 {
		t.Fatalf("depois de Reabrir deve injetar: %v", f.eventos)
	}
}

func TestEncerrarEDefinitivo(t *testing.T) {
	f := &falso{}
	d := NovoDespachante(f, geo)
	d.Tratar(protocolo.Mensagem{T: protocolo.TeclaBaixo, C: "ControlLeft"})
	d.Encerrar()
	d.Reabrir() // nao pode ressuscitar
	f.eventos = nil
	d.Tratar(protocolo.Mensagem{T: protocolo.TeclaBaixo, C: "KeyA"})
	if len(f.eventos) != 0 {
		t.Fatalf("encerrado nao injeta: %v", f.eventos)
	}
}

func TestAtualizarGeometriaMudaOMapeamento(t *testing.T) {
	f := &falso{}
	d := NovoDespachante(f, geo)
	d.Tratar(protocolo.Mensagem{T: protocolo.MouseMover, X: 1, Y: 1})
	if f.eventos[0] != "mv 65535 65535" {
		t.Fatalf("canto inferior direito: %v", f.eventos)
	}
	// monitor passa a ocupar so a metade esquerda da area virtual
	d.AtualizarGeometria(Geometria{
		Monitor: Retangulo{MinX: 0, MinY: 0, MaxX: 961, MaxY: 1080},
		Virtual: Retangulo{MinX: 0, MinY: 0, MaxX: 1921, MaxY: 1080},
	})
	f.eventos = nil
	d.Tratar(protocolo.Mensagem{T: protocolo.MouseMover, X: 1, Y: 0})
	if f.eventos[0] != "mv 32767 0" && f.eventos[0] != "mv 32768 0" {
		t.Fatalf("depois da troca o canto deveria cair no meio: %v", f.eventos)
	}
}

// Roda com -race: eventos, liberacao e troca de geometria simultaneos.
func TestConcorrenciaTratarLiberarEGeometria(t *testing.T) {
	f := &falso{}
	d := NovoDespachante(f, geo)
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 300; i++ {
				switch (g + i) % 4 {
				case 0:
					d.Tratar(protocolo.Mensagem{T: protocolo.TeclaBaixo, C: "KeyA"})
				case 1:
					d.Tratar(protocolo.Mensagem{T: protocolo.MouseMover, X: 0.3, Y: 0.7})
				case 2:
					d.LiberarTudo()
					d.Reabrir()
				default:
					d.AtualizarGeometria(geo)
				}
			}
		}(g)
	}
	wg.Wait()
	d.Encerrar()
	f.eventos = nil
	d.Tratar(protocolo.Mensagem{T: protocolo.TeclaBaixo, C: "KeyB"})
	if len(f.eventos) != 0 {
		t.Fatal("encerrado deve ignorar")
	}
}

func TestPixelNaTelaMonitorSecundarioComOrigemNegativa(t *testing.T) {
	mon := Retangulo{-1920, 0, 0, 1080}
	x, y := PixelNaTela(0, 0, mon)
	if x != -1920 || y != 0 {
		t.Fatalf("canto sup. esq.: %d,%d", x, y)
	}
	x, y = PixelNaTela(1, 1, mon)
	if x != -1 || y != 1079 {
		t.Fatalf("canto inf. dir.: %d,%d", x, y)
	}
}

func TestAbsolutoVirtual(t *testing.T) {
	virt := Retangulo{-1920, 0, 1920, 1080}
	ax, ay := AbsolutoVirtual(-1920, 0, virt)
	if ax != 0 || ay != 0 {
		t.Fatalf("origem virtual deve ser 0,0: %d,%d", ax, ay)
	}
	ax, ay = AbsolutoVirtual(1919, 1079, virt)
	if ax != 65535 || ay != 65535 {
		t.Fatalf("extremo deve ser 65535: %d,%d", ax, ay)
	}
	ax, _ = AbsolutoVirtual(0, 0, virt)
	if ax < 32700 || ax > 32850 {
		t.Fatalf("meio fora do esperado: %d", ax)
	}
	if ax, ay := AbsolutoVirtual(5, 5, Retangulo{0, 0, 1, 1}); ax != 0 || ay != 0 {
		t.Fatal("area degenerada deve dar 0,0")
	}
}

func TestRolagemWindows(t *testing.T) {
	if v := RolagemWindows(100, 0, true); v != -120 {
		t.Errorf("rolar para baixo 1 clique = -120, veio %d", v)
	}
	if v := RolagemWindows(-100, 0, true); v != 120 {
		t.Errorf("rolar para cima = +120, veio %d", v)
	}
	if v := RolagemWindows(100, 0, false); v != 120 {
		t.Errorf("horizontal direita = +120, veio %d", v)
	}
	if v := RolagemWindows(1e9, 0, true); v != -1200 {
		t.Errorf("limite = -1200, veio %d", v)
	}
	if v := RolagemWindows(1, 1, true); v != -40 {
		t.Errorf("linha = -40, veio %d", v)
	}
}

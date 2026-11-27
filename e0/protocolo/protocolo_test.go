package protocolo

import (
	"strings"
	"testing"
)

func TestDecodificarMouseLimitaCoordenadas(t *testing.T) {
	m, err := Decodificar([]byte(`{"t":"mm","x":1.7,"y":-0.3}`))
	if err != nil || m.X != 1 || m.Y != 0 {
		t.Fatalf("esperava clamp para (1,0), veio %+v err=%v", m, err)
	}
}

func TestDecodificarRecusaInvalidos(t *testing.T) {
	casos := map[string]string{
		"tipo":    `{"t":"formatar"}`,
		"botao":   `{"t":"md","b":9,"x":0.5,"y":0.5}`,
		"tecla":   `{"t":"kd","c":"TeclaInventada"}`,
		"json":    `{t:`,
		"tamanho": `{"t":"ping","c":"` + strings.Repeat("a", 600) + `"}`,
	}
	for nome, entrada := range casos {
		if _, err := Decodificar([]byte(entrada)); err == nil {
			t.Errorf("%s: deveria recusar", nome)
		}
	}
}

func TestDecodificarAceitaTeclasEPing(t *testing.T) {
	for _, s := range []string{`{"t":"kd","c":"KeyA"}`, `{"t":"ku","c":"ArrowLeft"}`, `{"t":"ping","ts":123.5}`, `{"t":"wh","dx":0,"dy":100,"dm":0}`} {
		if _, err := Decodificar([]byte(s)); err != nil {
			t.Errorf("%s: %v", s, err)
		}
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
}

func TestNormalizarNoVideoComFaixas(t *testing.T) {
	_, _, ok := NormalizarNoVideo(500, 10, 1000, 1000, 1920, 1080)
	if ok {
		t.Fatal("ponto na faixa preta nao deve ser valido")
	}
	x, y, ok := NormalizarNoVideo(500, 500, 1000, 1000, 1920, 1080)
	if !ok || x < 0.499 || x > 0.501 || y < 0.499 || y > 0.501 {
		t.Fatalf("centro deve ser 0.5,0.5: %v %v %v", x, y, ok)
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

func TestMapaDeTeclas(t *testing.T) {
	casos := map[string]Tecla{
		"KeyA": {0x1E, false}, "Enter": {0x1C, false}, "NumpadEnter": {0x1C, true},
		"ArrowUp": {0x48, true}, "Numpad8": {0x48, false}, "ControlRight": {0x1D, true},
		"F12": {0x58, false}, "Delete": {0x53, true},
	}
	for code, esperado := range casos {
		got, ok := BuscarTecla(code)
		if !ok || got != esperado {
			t.Errorf("%s: %+v ok=%v, esperava %+v", code, got, ok, esperado)
		}
	}
	if _, ok := BuscarTecla("Foo"); ok {
		t.Error("tecla inexistente nao deveria mapear")
	}
	vistos := map[Tecla]string{}
	for code, tk := range teclas {
		if outro, dup := vistos[tk]; dup {
			t.Errorf("%s e %s mapeiam para a mesma tecla %+v", code, outro, tk)
		}
		vistos[tk] = code
	}
}

func TestCodigoSala(t *testing.T) {
	ok := []string{"abcd", "SALA-1234", "a1b2c3d4"}
	ruim := []string{"abc", "", "sala com espaco", "sala/../x", strings.Repeat("a", 33)}
	for _, s := range ok {
		if !CodigoSalaValido(s) {
			t.Errorf("%q deveria ser valido", s)
		}
	}
	for _, s := range ruim {
		if CodigoSalaValido(s) {
			t.Errorf("%q deveria ser invalido", s)
		}
	}
}

func TestTipoRepassavel(t *testing.T) {
	for _, s := range []string{"oferta", "resposta", "candidato"} {
		if !TipoRepassavel(s) {
			t.Errorf("%s deveria repassar", s)
		}
	}
	for _, s := range []string{"par", "video", "", "entrada"} {
		if TipoRepassavel(s) {
			t.Errorf("%s nao deveria repassar", s)
		}
	}
}

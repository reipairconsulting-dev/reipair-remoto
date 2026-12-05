package protocolo

import (
	"errors"
	"strings"
	"testing"
)

func TestDecodificarMouseLimitaCoordenadas(t *testing.T) {
	m, err := Decodificar([]byte(`{"v":1,"t":"mm","x":1.7,"y":-0.3}`))
	if err != nil || m.X != 1 || m.Y != 0 {
		t.Fatalf("esperava clamp para (1,0), veio %+v err=%v", m, err)
	}
}

func TestDecodificarRecusaInvalidos(t *testing.T) {
	casos := map[string]string{
		"tipo":    `{"v":1,"t":"formatar"}`,
		"botao":   `{"v":1,"t":"md","b":9,"x":0.5,"y":0.5}`,
		"tecla":   `{"v":1,"t":"kd","c":"TeclaInventada"}`,
		"json":    `{t:`,
		"tamanho": `{"v":1,"t":"ping","c":"` + strings.Repeat("a", 600) + `"}`,
	}
	for nome, entrada := range casos {
		if _, err := Decodificar([]byte(entrada)); err == nil {
			t.Errorf("%s: deveria recusar", nome)
		}
	}
}

func TestDecodificarRecusaVersaoDesconhecida(t *testing.T) {
	for _, s := range []string{
		`{"t":"mm","x":0.5,"y":0.5}`,       // sem versao
		`{"v":0,"t":"mm","x":0.5,"y":0.5}`, // zero
		`{"v":2,"t":"mm","x":0.5,"y":0.5}`, // futura
		`{"v":-1,"t":"ping"}`,
	} {
		if _, err := Decodificar([]byte(s)); !errors.Is(err, ErrVersao) {
			t.Errorf("%s: esperava ErrVersao, veio %v", s, err)
		}
	}
}

func TestDecodificarAceitaTeclasEPing(t *testing.T) {
	for _, s := range []string{`{"v":1,"t":"kd","c":"KeyA"}`, `{"v":1,"t":"ku","c":"ArrowLeft"}`, `{"v":1,"t":"ping","ts":123.5}`, `{"v":1,"t":"wh","dx":0,"dy":100,"dm":0}`} {
		if _, err := Decodificar([]byte(s)); err != nil {
			t.Errorf("%s: %v", s, err)
		}
	}
}

func TestDecodificarRecusaNumeroInvalido(t *testing.T) {
	if _, err := Decodificar([]byte(`{"v":1,"t":"wh","dy":1e999}`)); err == nil {
		t.Error("infinito deveria ser recusado")
	}
}

func TestDecodificarSinal(t *testing.T) {
	s, err := DecodificarSinal([]byte(`{"v":1,"tipo":"entrar","sala":"abcdefghijklmnop"}`))
	if err != nil || s.Tipo != SinalEntrar || s.Sala != "abcdefghijklmnop" {
		t.Fatalf("entrar: %+v %v", s, err)
	}
	if _, err := DecodificarSinal([]byte(`{"tipo":"oferta","sdp":"x"}`)); !errors.Is(err, ErrVersao) {
		t.Errorf("sem versao deveria dar ErrVersao: %v", err)
	}
	if _, err := DecodificarSinal([]byte(`{"v":9,"tipo":"oferta"}`)); !errors.Is(err, ErrVersao) {
		t.Errorf("versao futura deveria dar ErrVersao: %v", err)
	}
	if _, err := DecodificarSinal([]byte(`nao e json`)); err == nil {
		t.Error("json invalido deveria falhar")
	}
	if _, err := DecodificarSinal([]byte(`{"v":1,"tipo":"oferta","sdp":"` + strings.Repeat("a", SinalTamanhoMax) + `"}`)); !errors.Is(err, ErrTamanho) {
		t.Errorf("tamanho: %v", err)
	}
}

func TestNovoSinalJaNaVersaoAtual(t *testing.T) {
	if s := NovoSinal(SinalPar); s.V != Versao || s.Tipo != SinalPar {
		t.Fatalf("%+v", s)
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
	if CodigoSalaForte("abcdefghijklmno", SalaMinimaPadrao) { // 15
		t.Error("15 caracteres nao passa no minimo de 16")
	}
	if !CodigoSalaForte("abcdefghijklmnop", SalaMinimaPadrao) {
		t.Error("16 caracteres deveria passar")
	}
}

func TestTipoRepassavel(t *testing.T) {
	for _, s := range []string{"oferta", "resposta", "candidato"} {
		if !TipoRepassavel(s) {
			t.Errorf("%s deveria repassar", s)
		}
	}
	for _, s := range []string{"par", "video", "", "entrada", "entrar", "erro"} {
		if TipoRepassavel(s) {
			t.Errorf("%s nao deveria repassar", s)
		}
	}
}

func TestDecodificarSenha(t *testing.T) {
	ok := []byte(`{"v":1,"t":"senha","s":"uma senha qualquer","ct":"123456"}`)
	m, err := DecodificarSenha(ok)
	if err != nil || m.S != "uma senha qualquer" || m.CT != "123456" {
		t.Fatalf("senha valida: %+v %v", m, err)
	}
	ruins := map[string]string{
		"sem senha":     `{"v":1,"t":"senha"}`,
		"outro tipo":    `{"v":1,"t":"kd","s":"x"}`,
		"outra versao":  `{"v":2,"t":"senha","s":"x"}`,
		"codigo grande": `{"v":1,"t":"senha","s":"x","ct":"123456789"}`,
		"nao e json":    `senha`,
	}
	for nome, txt := range ruins {
		if _, err := DecodificarSenha([]byte(txt)); err == nil {
			t.Errorf("%s: deveria recusar", nome)
		}
	}
	if _, err := DecodificarSenha(append([]byte(`{"v":1,"t":"senha","s":"`), make([]byte, SenhaTamMax)...)); err == nil {
		t.Error("mensagem acima do limite deveria ser recusada")
	}
	// a mensagem de entrada comum nunca aceita o tipo senha
	if _, err := Decodificar(ok); err == nil {
		t.Error("Decodificar (entrada) nao pode aceitar mensagem de senha")
	}
}

func TestDecodificarAtestado(t *testing.T) {
	ok := []byte(`{"v":1,"t":"atestado","kid":"s1","sess":"aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee","imp":"00:01","exp":1800000090,"sig":"abc"}`)
	m, err := DecodificarAtestado(ok)
	if err != nil || m.Kid != "s1" || m.Exp != 1800000090 || m.Sig != "abc" {
		t.Fatalf("atestado valido: %+v %v", m, err)
	}
	ruins := map[string]string{
		"tipo errado":    `{"v":1,"t":"senha","kid":"s1","sess":"x","imp":"y","exp":1,"sig":"z"}`,
		"versao":         `{"v":2,"t":"atestado","kid":"s1","sess":"x","imp":"y","exp":1,"sig":"z"}`,
		"sem assinatura": `{"v":1,"t":"atestado","kid":"s1","sess":"x","imp":"y","exp":1}`,
		"sem validade":   `{"v":1,"t":"atestado","kid":"s1","sess":"x","imp":"y","sig":"z"}`,
		"kid longo":      `{"v":1,"t":"atestado","kid":"01234567890123456","sess":"x","imp":"y","exp":1,"sig":"z"}`,
		"lixo":           `nada`,
	}
	for nome, j := range ruins {
		if _, err := DecodificarAtestado([]byte(j)); err == nil {
			t.Errorf("%s: deveria ser recusado", nome)
		}
	}
	if _, err := DecodificarAtestado(make([]byte, AtestadoTamMax+1)); err == nil {
		t.Error("grande demais")
	}
}

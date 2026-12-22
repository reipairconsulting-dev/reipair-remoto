package dados

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type areaFalsa struct {
	mu       sync.Mutex
	texto    string
	arquivos []string
	err      error
}

func (a *areaFalsa) LerTexto() (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.texto, a.err
}
func (a *areaFalsa) EscreverTexto(t string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.texto = t
	return a.err
}
func (a *areaFalsa) LerArquivos() ([]string, error) { return a.arquivos, a.err }
func (a *areaFalsa) DefinirArquivos(n []string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.arquivos = n
	return nil
}

type fio struct {
	mu   sync.Mutex
	msgs []msg
	bin  [][]byte
}

func (f *fio) enviar(b bool, q []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if b {
		f.bin = append(f.bin, q)
		return nil
	}
	var m msg
	_ = json.Unmarshal(q, &m)
	f.msgs = append(f.msgs, m)
	return nil
}
func (f *fio) blocos() int { f.mu.Lock(); defer f.mu.Unlock(); return len(f.bin) }
func (f *fio) tem(t, m string) (msg, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, x := range f.msgs {
		if x.T == t && (m == "" || x.M == m) {
			return x, true
		}
	}
	return msg{}, false
}

func esperar(t *testing.T, o string, f func() bool) {
	t.Helper()
	for i := 0; i < 400; i++ {
		if f() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("nao aconteceu: %s", o)
}

func novo(t *testing.T) (*Gerente, *fio, *areaFalsa, string) {
	t.Helper()
	d, a, f := t.TempDir(), &areaFalsa{}, &fio{}
	g := Novo(Config{Area: a, Pasta: func() (string, error) { return d, nil }, Enviar: f.enviar})
	t.Cleanup(g.Fechar)
	return g, f, a, d
}

func ctl(g *Gerente, m msg) { m.V = Versao; b, _ := json.Marshal(m); g.Receber(false, b) }
func manda(g *Gerente, id uint32, corpo []byte) {
	for len(corpo) > 0 {
		n := min(len(corpo), BlocoMax)
		q := binary.BigEndian.AppendUint32(nil, id)
		g.Receber(true, append(q, corpo[:n]...))
		corpo = corpo[n:]
	}
}

func TestTextoDoTecnicoVaiParaAArea(t *testing.T) {
	g, f, a, _ := novo(t)
	txt := strings.Repeat("ação €\n", 2000)
	ctl(g, msg{T: "ini", ID: 1, Tipo: "texto", Tam: int64(len(txt))})
	manda(g, 1, []byte(txt))
	ctl(g, msg{T: "fim", ID: 1})
	if a.texto != txt {
		t.Fatal("texto diferente")
	}
	if _, ok := f.tem("ok", ""); !ok {
		t.Fatal("sem ok")
	}
}

func TestArquivoRecebidoNaoSobrescreveEFicaInteiro(t *testing.T) {
	g, f, a, d := novo(t)
	_ = os.WriteFile(filepath.Join(d, "nota.pdf"), []byte("do usuario"), 0o600)
	corpo := bytes.Repeat([]byte("0123456789"), 30000)
	ctl(g, msg{T: "ini", ID: 1, Tipo: "arquivo", Nome: `..\..\Windows\nota.pdf`, Tam: int64(len(corpo))})
	manda(g, 1, corpo)
	ctl(g, msg{T: "fim", ID: 1})
	b, err := os.ReadFile(filepath.Join(d, "nota (2).pdf"))
	if err != nil || !bytes.Equal(b, corpo) {
		t.Fatalf("arquivo errado: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(d, "nota.pdf")); string(b) != "do usuario" {
		t.Fatal("sobrescreveu o arquivo do usuario")
	}
	if m, _ := f.tem("ok", ""); m.Nome != "nota (2).pdf" {
		t.Fatalf("ok sem o nome final: %+v", m)
	}
	if len(a.arquivos) != 1 {
		t.Fatal("arquivo nao foi para a area de transferencia")
	}
	if m, ok := f.tem("ac", ""); !ok || m.N != ConfirmarA {
		t.Fatal("sem confirmacao de blocos")
	}
}

func TestPelaMetadeNadaFicaNoDisco(t *testing.T) {
	for nome, parar := range map[string]func(*Gerente){
		"cancelar":   func(g *Gerente) { ctl(g, msg{T: "cancelar", ID: 1}) },
		"incompleto": func(g *Gerente) { ctl(g, msg{T: "fim", ID: 1}) },
		"a mais":     func(g *Gerente) { manda(g, 1, make([]byte, 100)) },
		"fechar":     func(g *Gerente) { g.Fechar() },
	} {
		g, _, _, d := novo(t)
		ctl(g, msg{T: "ini", ID: 1, Tipo: "arquivo", Nome: "a.bin", Tam: 50})
		manda(g, 1, make([]byte, 20))
		parar(g)
		if l, _ := os.ReadDir(d); len(l) != 0 {
			t.Fatalf("%s: sobrou %v", nome, l)
		}
	}
}

func TestLimitesEPedidosInvalidos(t *testing.T) {
	g, f, _, d := novo(t)
	ctl(g, msg{T: "ini", ID: 1, Tipo: "arquivo", Tam: ArquivoMax + 1})
	ctl(g, msg{T: "ini", ID: 3, Tipo: "texto", Tam: TextoMax + 1})
	ctl(g, msg{T: "ini", ID: 2, Tipo: "texto", Tam: 1})
	ctl(g, msg{T: "ini", ID: 5, Tipo: "outro", Tam: 1})
	g.Receber(false, []byte("lixo"))
	g.Receber(true, []byte{1, 2})
	if len(f.msgs) != 4 {
		t.Fatalf("respostas: %+v", f.msgs)
	}
	for _, m := range f.msgs {
		if m.T != "erro" {
			t.Fatalf("aceitou: %+v", m)
		}
	}
	if l, _ := os.ReadDir(d); len(l) != 0 {
		t.Fatal("criou arquivo")
	}
}

func TestEnvioRespeitaAJanelaEChegaInteiro(t *testing.T) {
	g, f, a, d := novo(t)
	corpo := bytes.Repeat([]byte("abcdefg"), 300000) // ~2 MiB, mais que a janela
	p := filepath.Join(d, "x.bin")
	_ = os.WriteFile(p, corpo, 0o600)
	a.arquivos = []string{d, p} // a pasta e recusada, o arquivo vai
	ctl(g, msg{T: "pedir_arquivos"})
	esperar(t, "encher a janela", func() bool { return f.blocos() == Janela })
	time.Sleep(30 * time.Millisecond)
	if f.blocos() != Janela {
		t.Fatal("passou da janela sem confirmacao")
	}
	ctl(g, msg{T: "pedir_texto"})
	if _, ok := f.tem("erro", "ocupado"); !ok {
		t.Fatal("dois envios ao mesmo tempo")
	}
	ctl(g, msg{T: "ac", ID: 2, N: 100000})
	esperar(t, "terminar", func() bool { _, ok := f.tem("fim", ""); return ok })
	var junto []byte
	for _, q := range f.bin {
		junto = append(junto, q[4:]...)
	}
	if !bytes.Equal(junto, corpo) {
		t.Fatal("conteudo diferente")
	}
	if _, ok := f.tem("erro", "pasta_nao"); !ok {
		t.Fatal("pasta nao foi recusada")
	}
}

func TestFecharSoltaEnvioPresoNaJanela(t *testing.T) {
	g, f, a, d := novo(t)
	p := filepath.Join(d, "x.bin")
	_ = os.WriteFile(p, make([]byte, (Janela+10)*BlocoMax), 0o600)
	a.arquivos = []string{p}
	ctl(g, msg{T: "pedir_arquivos"})
	esperar(t, "encher a janela", func() bool { return f.blocos() == Janela })
	feito := make(chan struct{})
	go func() { g.Fechar(); close(feito) }()
	select {
	case <-feito:
	case <-time.After(2 * time.Second):
		t.Fatal("Fechar travou")
	}
}

func TestTextoProtegidoNuncaSai(t *testing.T) {
	g, f, a, _ := novo(t)
	a.texto, a.err = "senha", ErrProtegido
	ctl(g, msg{T: "pedir_texto"})
	esperar(t, "erro protegido", func() bool { _, ok := f.tem("erro", "protegido"); return ok })
	if f.blocos() != 0 {
		t.Fatal("vazou")
	}
}

func TestNomeSeguro(t *testing.T) {
	for de, para := range map[string]string{
		"nota.pdf": "nota.pdf", `C:\a\b.txt`: "b.txt", "../../x.exe": "x.exe", "": "arquivo", "...": "arquivo", "con.txt": "_con.txt",
		"CON.a.txt": "_CON.a.txt", "com1": "_com1", "comum.txt": "comum.txt", "a:b.txt": "a_b.txt", "x.txt. . ": "x.txt",
		"foto\u202egnp.exe": "fotognp.exe", "a\x00b\n.txt": "ab.txt", "relatório final.docx": "relatório final.docx",
	} {
		if r := NomeSeguro(de); r != para {
			t.Errorf("%q -> %q, esperado %q", de, r, para)
		}
	}
	if n := NomeSeguro(strings.Repeat("a", 400) + ".txt"); len(n) != 124 {
		t.Errorf("nome longo: %d", len(n))
	}
}
